package turnlifecycle

import (
	"context"

	"github.com/fastclaw-ai/fastclaw/internal/pubsub"
)

// Coordinator connects pub/sub transport to the local turn lifecycle registry.
type Coordinator struct {
	broadcaster pubsub.Publisher[[]byte]
	listener    pubsub.Subscriber[[]byte]
	registry    Registry
}

func NewCoordinator(b pubsub.Publisher[[]byte], l pubsub.Subscriber[[]byte], reg Registry) *Coordinator {
	return &Coordinator{
		broadcaster: b,
		listener:    l,
		registry:    reg,
	}
}

func (c *Coordinator) RequestStop(ctx context.Context, ev Event) error {
	if c == nil {
		return nil
	}
	if ev.Type == "" {
		ev.Type = EventTypeStopRequested
	}
	c.Dispatch(ev)
	return c.Broadcast(ctx, ev)
}

func (c *Coordinator) Broadcast(ctx context.Context, ev Event) error {
	if c == nil || c.broadcaster == nil {
		return nil
	}
	payload, err := Encode(ev)
	if err != nil {
		return err
	}
	return c.broadcaster.Publish(ctx, payload)
}

func (c *Coordinator) Start(ctx context.Context) error {
	if c == nil || c.listener == nil || c.registry == nil {
		return nil
	}
	sub, err := c.listener.Subscribe(ctx)
	if err != nil || sub == nil {
		return err
	}
	go func() {
		defer sub.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case payload, ok := <-sub.C():
				if !ok {
					return
				}
				ev, err := Decode(payload)
				if err != nil {
					continue
				}
				c.Dispatch(ev)
			}
		}
	}()
	return nil
}

func (c *Coordinator) Dispatch(ev Event) {
	if c == nil || c.registry == nil || ev.Type != EventTypeStopRequested {
		return
	}
	key := TurnKey(ev.UserID, ev.AgentID, ev.SessionID)
	if ev.TurnID != "" {
		_ = c.registry.Cancel(key, ev.TurnID)
		return
	}
	if cur, ok := c.registry.Current(key); ok {
		_ = c.registry.Cancel(key, cur)
	}
}
