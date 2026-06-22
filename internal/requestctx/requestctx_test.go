package requestctx

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestAttrsIncludesTurnID(t *testing.T) {
	ctx := WithMeta(context.Background(), Meta{
		RequestID: "req-1",
		TurnID:    "turn-1",
	})

	attrs := Attrs(ctx)
	got := map[string]any{}
	for i := 0; i+1 < len(attrs); i += 2 {
		key, ok := attrs[i].(string)
		if !ok {
			t.Fatalf("attr key at %d is %T, want string", i, attrs[i])
		}
		got[key] = attrs[i+1]
	}

	if got["request_id"] != "req-1" {
		t.Fatalf("request_id = %v, want req-1", got["request_id"])
	}
	if got["turn_id"] != "turn-1" {
		t.Fatalf("turn_id = %v, want turn-1", got["turn_id"])
	}
}

func TestAttrsIncludesTraceIDs(t *testing.T) {
	traceID, err := trace.TraceIDFromHex("11111111111111111111111111111111")
	if err != nil {
		t.Fatal(err)
	}
	spanID, err := trace.SpanIDFromHex("2222222222222222")
	if err != nil {
		t.Fatal(err)
	}
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID,
		SpanID:  spanID,
	}))

	got := attrsMap(Attrs(ctx))
	if got["trace_id"] != traceID.String() {
		t.Fatalf("trace_id = %v, want %s", got["trace_id"], traceID.String())
	}
	if got["span_id"] != spanID.String() {
		t.Fatalf("span_id = %v, want %s", got["span_id"], spanID.String())
	}
}

func TestWithAttrsExplicitFieldsOverrideContextFields(t *testing.T) {
	ctx := WithMeta(context.Background(), Meta{
		RequestID: "ctx-req",
		AgentID:   "ctx-agent",
	})

	got := attrsMap(WithAttrs(ctx, "agent_id", "explicit-agent", "path", "todo.md"))
	if got["request_id"] != "ctx-req" {
		t.Fatalf("request_id = %v, want ctx-req", got["request_id"])
	}
	if got["agent_id"] != "explicit-agent" {
		t.Fatalf("agent_id = %v, want explicit-agent", got["agent_id"])
	}
	if got["path"] != "todo.md" {
		t.Fatalf("path = %v, want todo.md", got["path"])
	}
}

func attrsMap(attrs []any) map[string]any {
	got := map[string]any{}
	for i := 0; i+1 < len(attrs); i += 2 {
		key, ok := attrs[i].(string)
		if !ok {
			continue
		}
		got[key] = attrs[i+1]
	}
	return got
}
