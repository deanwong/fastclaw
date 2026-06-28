package turnlifecycle

import (
	"context"
	"testing"
)

type capturePublisher struct {
	payloads [][]byte
}

func (p *capturePublisher) Publish(_ context.Context, msg []byte) error {
	p.payloads = append(p.payloads, append([]byte(nil), msg...))
	return nil
}

func TestRequestStopDispatchesLocalAndBroadcasts(t *testing.T) {
	reg := NewRegistry()
	key := Key("u-1", "agent-a", "session-a")
	called := false
	reg.Register(key, "turn-a", func() {
		called = true
	})

	pub := &capturePublisher{}
	coord := NewCoordinator(pub, nil, reg)
	err := coord.RequestStop(context.Background(), Event{
		UserID:    "u-1",
		AgentID:   "agent-a",
		SessionID: "session-a",
		TurnID:    "turn-a",
		Reason:    "user_cancelled",
		Source:    "test",
	})
	if err != nil {
		t.Fatalf("RequestStop returned error: %v", err)
	}
	if !called {
		t.Fatal("RequestStop did not dispatch local cancel")
	}
	if len(pub.payloads) != 1 {
		t.Fatalf("published payload count = %d, want 1", len(pub.payloads))
	}
	ev, err := Decode(pub.payloads[0])
	if err != nil {
		t.Fatalf("decode published event: %v", err)
	}
	if ev.Type != EventTypeStopRequested || ev.TurnID != "turn-a" {
		t.Fatalf("published event mismatch: type=%q turn=%q", ev.Type, ev.TurnID)
	}
}
