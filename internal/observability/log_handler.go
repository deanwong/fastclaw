package observability

import (
	"context"
	"log/slog"

	"github.com/fastclaw-ai/fastclaw/internal/requestctx"
	"go.opentelemetry.io/otel/trace"
)

// LogContextHandler enriches context-aware slog records with correlation ids.
type LogContextHandler struct {
	next slog.Handler
}

func NewLogContextHandler(next slog.Handler) slog.Handler {
	return &LogContextHandler{next: next}
}

func (h *LogContextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *LogContextHandler) Handle(ctx context.Context, record slog.Record) error {
	for _, attr := range logContextAttrs(ctx, record) {
		record.AddAttrs(attr)
	}
	return h.next.Handle(ctx, record)
}

func (h *LogContextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &LogContextHandler{next: h.next.WithAttrs(attrs)}
}

func (h *LogContextHandler) WithGroup(name string) slog.Handler {
	return &LogContextHandler{next: h.next.WithGroup(name)}
}

func logContextAttrs(ctx context.Context, record slog.Record) []slog.Attr {
	attrs := make([]slog.Attr, 0, 12)
	seen := recordAttrKeys(record)
	add := func(key, value string) {
		if value == "" || seen[key] {
			return
		}
		seen[key] = true
		attrs = append(attrs, slog.String(key, value))
	}

	if spanCtx := trace.SpanContextFromContext(ctx); spanCtx.IsValid() {
		add("trace_id", spanCtx.TraceID().String())
		add("span_id", spanCtx.SpanID().String())
	}

	meta := requestctx.FromContext(ctx)
	add("request_id", meta.RequestID)
	add("turn_id", meta.TurnID)
	add("agent", meta.AgentName)
	add("agent_id", meta.AgentID)
	add("channel", meta.Channel)
	add("chat_id", meta.ChatID)
	add("chatter", meta.Chatter)
	add("project_id", meta.ProjectID)
	add("session_id", meta.SessionID)

	turnMeta := TurnMetaFromContext(ctx)
	add("turn_id", turnMeta.TurnID)
	add("agent", turnMeta.AgentName)
	add("agent_id", turnMeta.AgentID)
	add("channel", turnMeta.Channel)
	add("chat_id", turnMeta.ChatID)
	add("project_id", turnMeta.ProjectID)

	return attrs
}

func recordAttrKeys(record slog.Record) map[string]bool {
	keys := make(map[string]bool, record.NumAttrs())
	record.Attrs(func(attr slog.Attr) bool {
		keys[attr.Key] = true
		return true
	})
	return keys
}
