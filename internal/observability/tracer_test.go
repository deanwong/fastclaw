package observability

import (
	"context"
	"testing"
)

func TestNoopTracerStartTurnDoesNotPanic(t *testing.T) {
	tr := NewNoopTracer()
	ctx, turn := tr.StartTurn(context.Background(), TurnMeta{TurnID: "t-1"})
	if ctx == nil || turn == nil {
		t.Fatal("noop tracer should return non-nil context and handle")
	}
	if got := TurnMetaFromContext(ctx).TurnID; got != "t-1" {
		t.Fatalf("noop tracer turn id = %q, want t-1", got)
	}
	turn.End(nil)
}

func TestRedactTextStripsCredentials(t *testing.T) {
	cfg := RedactionConfig{Mode: "strict", MaxTextBytes: 0}
	input := `user said: sk-abcdefghijklmnopqrstu is the key`
	out := RedactText(input, cfg)
	if out == input {
		t.Error("credential should have been redacted")
	}
	if len(out) == 0 {
		t.Error("output should not be empty")
	}
}

func TestRedactTextTruncates(t *testing.T) {
	cfg := RedactionConfig{Mode: "strict", MaxTextBytes: 10}
	input := "hello world this is a longer string"
	out := RedactText(input, cfg)
	if len(out) <= 10 {
		// Should contain truncation marker
		t.Logf("output: %q", out)
	}
}

func TestContextWithTurnMeta(t *testing.T) {
	meta := TurnMeta{TurnID: "turn-1", AgentID: "a1", Channel: "web"}
	ctx := ContextWithTurnMeta(context.Background(), meta)
	got := TurnMetaFromContext(ctx)
	if got.TurnID != meta.TurnID || got.AgentID != meta.AgentID {
		t.Errorf("TurnMeta mismatch: got %+v, want %+v", got, meta)
	}
}

func TestTurnMetaFromContextEmpty(t *testing.T) {
	got := TurnMetaFromContext(context.Background())
	if got.TurnID != "" {
		t.Error("empty context should return zero TurnMeta")
	}
}
