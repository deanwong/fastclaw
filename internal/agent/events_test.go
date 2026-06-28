package agent

import (
	"context"
	"testing"
)

type recordingEventSink struct {
	events []string
	errs   []error
}

func (s *recordingEventSink) AppendSessionEvent(ctx context.Context, userID, agentID, sessionKey, eventType string, data []byte) (int64, error) {
	s.events = append(s.events, eventType)
	s.errs = append(s.errs, ctx.Err())
	return int64(len(s.events)), nil
}

func TestEmitEventPersistsWithUncancelledContext(t *testing.T) {
	sink := &recordingEventSink{}
	base, cancel := context.WithCancel(context.Background())
	ctx := ContextWithStream(base, nil, sink, nil, "user-1", "agent-1", "session-1")
	cancel()

	emitEvent(ctx, ChatEvent{Type: "done"})

	if len(sink.events) != 1 || sink.events[0] != "done" {
		t.Fatalf("persisted events = %v, want [done]", sink.events)
	}
	if sink.errs[0] != nil {
		t.Fatalf("persist ctx err = %v, want nil", sink.errs[0])
	}
}
