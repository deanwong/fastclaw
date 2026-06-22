package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/requestctx"
	"go.opentelemetry.io/otel/trace"
)

func TestLogContextHandlerAddsCorrelationAttrs(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewLogContextHandler(slog.NewJSONHandler(&buf, nil)))

	traceID, err := trace.TraceIDFromHex("11111111111111111111111111111111")
	if err != nil {
		t.Fatal(err)
	}
	spanID, err := trace.SpanIDFromHex("2222222222222222")
	if err != nil {
		t.Fatal(err)
	}
	spanCtx := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID,
		SpanID:  spanID,
	})

	ctx := trace.ContextWithSpanContext(context.Background(), spanCtx)
	ctx = requestctx.WithMeta(ctx, requestctx.Meta{
		RequestID: "req-1",
		TurnID:    "turn-1",
		AgentID:   "agent-1",
		AgentName: "agent-name",
		Channel:   "web",
		ChatID:    "chat-1",
	})

	logger.InfoContext(ctx, "hello")

	got := decodeLogRecord(t, buf.Bytes())
	assertLogValue(t, got, "trace_id", traceID.String())
	assertLogValue(t, got, "span_id", spanID.String())
	assertLogValue(t, got, "request_id", "req-1")
	assertLogValue(t, got, "turn_id", "turn-1")
	assertLogValue(t, got, "agent_id", "agent-1")
	assertLogValue(t, got, "agent", "agent-name")
	assertLogValue(t, got, "channel", "web")
	assertLogValue(t, got, "chat_id", "chat-1")
}

func TestLogContextHandlerDoesNotOverrideExplicitAttrs(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewLogContextHandler(slog.NewJSONHandler(&buf, nil)))
	ctx := requestctx.WithMeta(context.Background(), requestctx.Meta{
		RequestID: "ctx-req",
		TurnID:    "ctx-turn",
	})

	logger.InfoContext(ctx, "hello", "request_id", "explicit-req")

	got := decodeLogRecord(t, buf.Bytes())
	assertLogValue(t, got, "request_id", "explicit-req")
	assertLogValue(t, got, "turn_id", "ctx-turn")
}

func TestLogContextHandlerKeepsRequestContextBeforeTurnMeta(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewLogContextHandler(slog.NewJSONHandler(&buf, nil)))
	ctx := requestctx.WithMeta(context.Background(), requestctx.Meta{
		TurnID:  "request-turn",
		AgentID: "request-agent",
	})
	ctx = ContextWithTurnMeta(ctx, TurnMeta{
		TurnID:  "turn-meta-turn",
		AgentID: "turn-meta-agent",
		Channel: "web",
	})

	logger.InfoContext(ctx, "hello")

	got := decodeLogRecord(t, buf.Bytes())
	assertLogValue(t, got, "turn_id", "request-turn")
	assertLogValue(t, got, "agent_id", "request-agent")
	assertLogValue(t, got, "channel", "web")
}

func decodeLogRecord(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode log record: %v; raw=%s", err, string(raw))
	}
	return got
}

func assertLogValue(t *testing.T, got map[string]any, key, want string) {
	t.Helper()
	if got[key] != want {
		t.Fatalf("%s = %v, want %s", key, got[key], want)
	}
}
