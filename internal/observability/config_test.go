package observability

import (
	"context"
	"reflect"
	"testing"
)

func TestDefaultConfigDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Enabled {
		t.Error("default config should have Enabled=false")
	}
	if cfg.SampleRatio != 1.0 {
		t.Errorf("default SampleRatio should be 1.0, got %v", cfg.SampleRatio)
	}
	if cfg.ServiceName != "fastclaw" {
		t.Errorf("default ServiceName should be 'fastclaw', got %q", cfg.ServiceName)
	}
	if cfg.Redaction.Mode != "strict" {
		t.Errorf("default Redaction.Mode should be 'strict', got %q", cfg.Redaction.Mode)
	}
}

func TestBootstrapDisabledReturnsNoop(t *testing.T) {
	tr, err := Bootstrap(Config{Enabled: false}, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.ValueOf(tr).IsValid() {
		t.Fatal("expected valid tracer")
	}
	if tr.Enabled() {
		t.Error("noop tracer should report Enabled()=false")
	}
	// Ensure it doesn't panic.
	ctx, turn := tr.StartTurn(context.Background(), TurnMeta{TurnID: "t-1"})
	if ctx == nil {
		t.Fatal("context must not be nil")
	}
	if turn == nil {
		t.Fatal("TurnHandle must not be nil")
	}
	turn.End(nil)
	turn.SetOutput("hello")
	turn.SetToolCallCount(3)
	turn.SetIterationCount(2)
	turn.SetAttrs(map[string]any{"k": "v"})

	ctx2, child := tr.StartChild(ctx, "test.span", nil)
	if ctx2 == nil || child == nil {
		t.Fatal("child context and span must not be nil")
	}
	child.End(nil)

	tr.RecordEvent(ctx, "test.event", map[string]any{"x": 1})
	if err := tr.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown returned error: %v", err)
	}
}
