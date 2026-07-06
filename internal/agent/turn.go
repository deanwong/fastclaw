package agent

import (
	"context"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type ClientCaps struct {
	SupportsSplitReply bool
	SupportsMedia      bool
}

type TurnOutputMode string

const (
	TurnOutputBuffered TurnOutputMode = "buffered"
	TurnOutputStream   TurnOutputMode = "stream"
)

type TurnRequest struct {
	Inbound  bus.InboundMessage
	Output   TurnOutputMode
	Options  TurnOptions
	Delivery TurnDelivery
	Session  *session.Session
}

type TurnOptions struct {
	StreamModelOutput bool
	CaptureDeltas     bool
	EnableSteering    bool
	ClientCaps        ClientCaps
}

func newBufferedTurnRequest(msg bus.InboundMessage) TurnRequest {
	req := newTurnRequest(msg, TurnOutputBuffered)
	req.Delivery = EventTurnDelivery{}
	return req
}

func newStreamTurnRequest(msg bus.InboundMessage) TurnRequest {
	req := newTurnRequest(msg, TurnOutputStream)
	req.Options.StreamModelOutput = true
	req.Options.CaptureDeltas = true
	req.Delivery = EventTurnDelivery{}
	return req
}

func newTurnRequest(msg bus.InboundMessage, output TurnOutputMode) TurnRequest {
	return TurnRequest{
		Inbound: msg,
		Output:  output,
		Options: TurnOptions{
			EnableSteering: true,
			ClientCaps:     defaultClientCapsForInbound(msg),
		},
	}
}

func (req TurnRequest) WithSession(sess *session.Session) TurnRequest {
	req.Session = sess
	return req
}

func (req TurnRequest) AttachDelivery(ctx context.Context) context.Context {
	if req.Delivery == nil {
		return ctx
	}
	deliverySink := req.Delivery.Sink()
	if deliverySink == nil {
		return ctx
	}
	if existing := TurnSinkFromContext(ctx); existing != nil {
		return ContextWithTurnSink(ctx, NewCompositeTurnSink(existing, deliverySink))
	}
	return ContextWithTurnSink(ctx, deliverySink)
}

type TurnDelivery interface {
	Attach(ctx context.Context) context.Context
	Sink() TurnSink
}

type TurnDeliveryFunc func(ctx context.Context) TurnSink

func (f TurnDeliveryFunc) Attach(ctx context.Context) context.Context {
	return ContextWithTurnSink(ctx, f.Sink())
}

func (f TurnDeliveryFunc) Sink() TurnSink {
	if f == nil {
		return nil
	}
	return f(context.Background())
}

type BufferedTurnDelivery struct {
	Buffer *BufferedTurnSink
}

func NewBufferedTurnDelivery() *BufferedTurnDelivery {
	return &BufferedTurnDelivery{Buffer: NewBufferedTurnSink()}
}

func (d *BufferedTurnDelivery) Attach(ctx context.Context) context.Context {
	return ContextWithTurnSink(ctx, d.Sink())
}

func (d *BufferedTurnDelivery) Sink() TurnSink {
	if d == nil {
		return nil
	}
	return d.Buffer
}

type EventTurnDelivery struct{}

func (EventTurnDelivery) Attach(ctx context.Context) context.Context {
	return ContextWithTurnSink(ctx, ContextTurnSink{})
}

func (EventTurnDelivery) Sink() TurnSink {
	return ContextTurnSink{}
}

type CompositeTurnDelivery struct {
	Deliveries []TurnDelivery
}

func NewCompositeTurnDelivery(deliveries ...TurnDelivery) CompositeTurnDelivery {
	return CompositeTurnDelivery{Deliveries: deliveries}
}

func (d CompositeTurnDelivery) Attach(ctx context.Context) context.Context {
	return ContextWithTurnSink(ctx, d.Sink())
}

func (d CompositeTurnDelivery) Sink() TurnSink {
	sink := &CompositeTurnSink{}
	for _, delivery := range d.Deliveries {
		if delivery == nil {
			continue
		}
		s := delivery.Sink()
		if s == nil {
			continue
		}
		sink.Add(s)
	}
	if len(sink.sinks) == 0 {
		return nil
	}
	return sink
}

type activeTurnContext struct {
	ctx                 context.Context
	stopCtx             context.Context
	stopCancel          context.CancelFunc
	msg                 bus.InboundMessage
	sess                *session.Session
	chatterUID          string
	turnID              string
	requestID           string
	handle              observability.TurnHandle
	leaseHeld           bool
	releaseTurnLease    func()
	waitTurnHeartbeat   func()
	unregisterLifecycle func()
}

func (a *Agent) beginTurnContext(ctx context.Context, req TurnRequest) (activeTurnContext, string) {
	msg := req.Inbound
	sess := req.Session
	if sess == nil {
		sess = a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	}
	if err := sess.LoadError(); err != nil {
		return activeTurnContext{ctx: ctx, msg: msg, sess: sess}, "session archive restore failed: " + err.Error()
	}

	chatterUID := a.chatterUserID(msg)
	sess.SetChatter(chatterUID)
	ctx = store.WithChatterUserID(ctx, chatterUID)
	turnID := newTurnID()
	ctx = store.WithTurnID(ctx, turnID)
	ctx = contextWithTurnOutputBuffer(ctx, turnOutputBufferMaxBytesFromEnv())
	sess.SetTurnID(turnID)
	ctx, requestID := a.bindRequestLogContext(ctx, msg, chatterUID, turnID, sess.SessionKey())

	var turnInput string
	if a.obsCfg.Capture.Input {
		turnInput = observability.RedactText(truncateObsText(msg.Text, 2000), a.obsCfg.Redaction)
	}
	turnMeta := observability.TurnMeta{
		TurnID:        turnID,
		AgentID:       a.agentID,
		AgentName:     a.name,
		OwnerUserID:   a.ownerUserID,
		ChatterUserID: chatterUID,
		SessionKey:    sess.SessionKey(),
		Channel:       msg.Channel,
		AccountID:     msg.AccountID,
		ChatID:        msg.ChatID,
		ProjectID:     msg.ProjectID,
		Source:        msg.Source,
		PromptMode:    a.promptMode,
		Model:         a.model,
		Input:         turnInput,
	}

	tracer := a.runtimeTracerOrNoop()
	ctx, turnHandle := tracer.StartTurn(ctx, turnMeta)
	stopCtx, stopCancel := context.WithCancel(ctx)
	ctx = stopCtx

	leaseHeld, releaseTurnLease := a.acquireTurnLease(ctx, a.ownerUserID, turnID, sess.SessionKey())
	active := activeTurnContext{
		ctx:              ctx,
		stopCtx:          stopCtx,
		stopCancel:       stopCancel,
		msg:              msg,
		sess:             sess,
		chatterUID:       chatterUID,
		turnID:           turnID,
		requestID:        requestID,
		handle:           turnHandle,
		leaseHeld:        leaseHeld,
		releaseTurnLease: releaseTurnLease,
	}
	if !leaseHeld {
		return active, ""
	}
	active.waitTurnHeartbeat = a.startTurnLeaseHeartbeat(stopCtx, a.ownerUserID, turnID, sess.SessionKey(), msg.ProjectID, stopCancel)
	active.unregisterLifecycle = a.registerTurnLifecycle(stopCtx, a.ownerUserID, turnID, sess.SessionKey(), msg.ProjectID, stopCancel)
	return active, ""
}

func (t activeTurnContext) cleanup() {
	if t.unregisterLifecycle != nil {
		t.unregisterLifecycle()
	}
	if t.waitTurnHeartbeat != nil {
		t.waitTurnHeartbeat()
	}
	if t.releaseTurnLease != nil {
		t.releaseTurnLease()
	}
	if t.stopCancel != nil {
		t.stopCancel()
	}
}
