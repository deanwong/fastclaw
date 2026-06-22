package logx

import (
	"context"
	"log/slog"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/requestctx"
)

func TestInfoUsesContextAwareDefaultLogger(t *testing.T) {
	handler := &captureHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	defer slog.SetDefault(previous)

	ctx := requestctx.WithMeta(context.Background(), requestctx.Meta{
		RequestID: "req-1",
		TurnID:    "turn-1",
	})

	Info(ctx, "hello", "path", "todo.md")

	meta := requestctx.FromContext(handler.ctx)
	if meta == (requestctx.Meta{}) {
		t.Fatal("handler did not receive request metadata")
	}
	if meta.RequestID != "req-1" {
		t.Fatalf("request_id = %v, want req-1", meta.RequestID)
	}
	if meta.TurnID != "turn-1" {
		t.Fatalf("turn_id = %v, want turn-1", meta.TurnID)
	}
	if handler.attrs["path"] != "todo.md" {
		t.Fatalf("path = %v, want todo.md", handler.attrs["path"])
	}
}

func TestInfoNormalizesNilContext(t *testing.T) {
	handler := &captureHandler{}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	defer slog.SetDefault(previous)

	Info(nil, "hello")

	if handler.ctx == nil {
		t.Fatal("handler received nil context")
	}
}

type captureHandler struct {
	ctx   context.Context
	attrs map[string]any
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool {
	return true
}

func (h *captureHandler) Handle(ctx context.Context, record slog.Record) error {
	h.ctx = ctx
	h.attrs = make(map[string]any)
	record.Attrs(func(attr slog.Attr) bool {
		h.attrs[attr.Key] = attr.Value.Any()
		return true
	})
	return nil
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := *h
	next.attrs = make(map[string]any, len(attrs))
	for _, attr := range attrs {
		next.attrs[attr.Key] = attr.Value.Any()
	}
	return &next
}

func (h *captureHandler) WithGroup(string) slog.Handler {
	return h
}
