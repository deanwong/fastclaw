package requestctx

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

type key struct{}

// Meta carries stable per-turn log context across agent, tool, workspace,
// and sandbox boundaries.
type Meta struct {
	RequestID string
	TurnID    string
	AgentID   string
	AgentName string
	Channel   string
	ChatID    string
	Chatter   string
	ProjectID string
	SessionID string
}

func WithMeta(ctx context.Context, meta Meta) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, key{}, meta)
}

func FromContext(ctx context.Context) Meta {
	if ctx == nil {
		return Meta{}
	}
	meta, _ := ctx.Value(key{}).(Meta)
	return meta
}

func Attrs(ctx context.Context) []any {
	meta := FromContext(ctx)
	attrs := make([]any, 0, 16)
	if spanCtx := trace.SpanContextFromContext(ctx); spanCtx.IsValid() {
		attrs = append(attrs, "trace_id", spanCtx.TraceID().String(), "span_id", spanCtx.SpanID().String())
	}
	if meta.RequestID != "" {
		attrs = append(attrs, "request_id", meta.RequestID)
	}
	if meta.TurnID != "" {
		attrs = append(attrs, "turn_id", meta.TurnID)
	}
	if meta.AgentName != "" {
		attrs = append(attrs, "agent", meta.AgentName)
	}
	if meta.AgentID != "" {
		attrs = append(attrs, "agent_id", meta.AgentID)
	}
	if meta.Channel != "" {
		attrs = append(attrs, "channel", meta.Channel)
	}
	if meta.ChatID != "" {
		attrs = append(attrs, "chat_id", meta.ChatID)
	}
	if meta.Chatter != "" {
		attrs = append(attrs, "chatter", meta.Chatter)
	}
	if meta.ProjectID != "" {
		attrs = append(attrs, "project_id", meta.ProjectID)
	}
	if meta.SessionID != "" {
		attrs = append(attrs, "session_id", meta.SessionID)
	}
	return attrs
}

func WithAttrs(ctx context.Context, attrs ...any) []any {
	base := Attrs(ctx)
	explicit := attrKeys(attrs)
	out := make([]any, 0, len(base)+len(attrs))
	for i := 0; i+1 < len(base); i += 2 {
		key, ok := base[i].(string)
		if ok && explicit[key] {
			continue
		}
		out = append(out, base[i], base[i+1])
	}
	out = append(out, attrs...)
	return out
}

func attrKeys(attrs []any) map[string]bool {
	keys := make(map[string]bool)
	for i := 0; i < len(attrs); i++ {
		switch attr := attrs[i].(type) {
		case string:
			if i+1 < len(attrs) {
				keys[attr] = true
				i++
			}
		case slog.Attr:
			keys[attr.Key] = true
		}
	}
	return keys
}
