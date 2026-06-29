package agent

import (
	"context"
	"errors"
	"sync"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

type TurnEvent struct {
	Type string
	Data map[string]any
}

func chatEventFromTurnEvent(event TurnEvent) ChatEvent {
	return ChatEvent{Type: event.Type, Data: event.Data}
}

func turnEventFromChatEvent(event ChatEvent) TurnEvent {
	return TurnEvent{Type: event.Type, Data: event.Data}
}

type TurnSink interface {
	Emit(ctx context.Context, event TurnEvent) error
}

type TurnSinkFunc func(ctx context.Context, event TurnEvent) error

func (f TurnSinkFunc) Emit(ctx context.Context, event TurnEvent) error {
	return f(ctx, event)
}

type turnSinkContextKey struct{}

func ContextWithTurnSink(ctx context.Context, sink TurnSink) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, turnSinkContextKey{}, sink)
}

func TurnSinkFromContext(ctx context.Context) TurnSink {
	sink, _ := ctx.Value(turnSinkContextKey{}).(TurnSink)
	return sink
}

func emitTurnEvent(ctx context.Context, event TurnEvent) error {
	if sink := TurnSinkFromContext(ctx); sink != nil {
		return sink.Emit(ctx, event)
	}
	emitEvent(ctx, chatEventFromTurnEvent(event))
	return nil
}

type BufferedTurnSink struct {
	mu      sync.Mutex
	events  []TurnEvent
	content []string
}

func NewBufferedTurnSink() *BufferedTurnSink {
	return &BufferedTurnSink{}
}

func (s *BufferedTurnSink) Emit(_ context.Context, event TurnEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, cloneTurnEvent(event))
	switch event.Type {
	case "content":
		if text, _ := event.Data["content"].(string); text != "" {
			s.content = append(s.content, text)
		}
	case "content_delta":
		if text, _ := event.Data["delta"].(string); text != "" {
			s.content = append(s.content, text)
		}
	}
	return nil
}

func (s *BufferedTurnSink) Events() []TurnEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TurnEvent, len(s.events))
	for i, evt := range s.events {
		out[i] = cloneTurnEvent(evt)
	}
	return out
}

func (s *BufferedTurnSink) Content() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	for _, part := range s.content {
		n += len(part)
	}
	buf := make([]byte, 0, n)
	for _, part := range s.content {
		buf = append(buf, part...)
	}
	return string(buf)
}

type CompositeTurnSink struct {
	sinks []compositeTurnSinkEntry
}

type compositeTurnSinkEntry struct {
	sink       TurnSink
	bestEffort bool
}

func NewCompositeTurnSink(sinks ...TurnSink) *CompositeTurnSink {
	c := &CompositeTurnSink{}
	for _, sink := range sinks {
		c.Add(sink)
	}
	return c
}

func (s *CompositeTurnSink) Add(sink TurnSink) {
	if sink == nil {
		return
	}
	s.sinks = append(s.sinks, compositeTurnSinkEntry{sink: sink})
}

func (s *CompositeTurnSink) AddBestEffort(sink TurnSink) {
	if sink == nil {
		return
	}
	s.sinks = append(s.sinks, compositeTurnSinkEntry{sink: sink, bestEffort: true})
}

func (s *CompositeTurnSink) Emit(ctx context.Context, event TurnEvent) error {
	var firstErr error
	for _, entry := range s.sinks {
		if entry.sink == nil {
			continue
		}
		if err := entry.sink.Emit(ctx, event); err != nil {
			if entry.bestEffort {
				logx.Warn(ctx, "best-effort turn sink failed", "event", event.Type, "error", err)
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

type ContextTurnSink struct{}

func (ContextTurnSink) Emit(ctx context.Context, event TurnEvent) error {
	emitEvent(ctx, chatEventFromTurnEvent(event))
	return nil
}

var ErrTurnSinkClosed = errors.New("turn sink closed")

func cloneTurnEvent(event TurnEvent) TurnEvent {
	return TurnEvent{Type: event.Type, Data: cloneAnyMap(event.Data)}
}

func cloneAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
