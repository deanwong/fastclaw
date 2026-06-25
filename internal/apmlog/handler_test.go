package apmlog

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestHandlerRoutesLevelsAndForwardsRecord(t *testing.T) {
	next := &captureSlogHandler{}
	apm := &captureLogger{}
	handler := NewHandler(next, apm)

	ctx := context.WithValue(context.Background(), testContextKey{}, "ctx-value")
	record := slog.NewRecord(testTime(), slog.LevelWarn, "hello", 0)
	record.AddAttrs(slog.String("path", "todo.md"))

	if err := handler.Handle(ctx, record); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	if apm.level != "warn" {
		t.Fatalf("apm level = %q, want warn", apm.level)
	}
	if apm.ctx.Value(testContextKey{}) != "ctx-value" {
		t.Fatal("apm did not receive the original context")
	}
	if apm.msg != "hello" {
		t.Fatalf("apm msg = %q, want hello", apm.msg)
	}
	if got := zapFieldString(t, apm.fields, "path"); got != "todo.md" {
		t.Fatalf("apm path field = %q, want todo.md", got)
	}
	if next.msg != "hello" {
		t.Fatalf("next msg = %q, want hello", next.msg)
	}
}

func TestHandlerConvertsSlogAttrs(t *testing.T) {
	apm := &captureLogger{}
	handler := NewHandler(&captureSlogHandler{}, apm).WithGroup("req").WithAttrs([]slog.Attr{
		slog.String("id", "req-1"),
	})

	record := slog.NewRecord(testTime(), slog.LevelError, "failed", 0)
	err := errors.New("boom")
	record.AddAttrs(
		slog.Int("count", 3),
		slog.Bool("ok", false),
		slog.Any("cause", err),
		slog.Group("nested", slog.String("name", "fastclaw")),
	)

	if err := handler.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	if apm.level != "error" {
		t.Fatalf("apm level = %q, want error", apm.level)
	}
	if got := zapFieldString(t, apm.fields, "req.id"); got != "req-1" {
		t.Fatalf("req.id = %q, want req-1", got)
	}
	if got := zapFieldInt64(t, apm.fields, "req.count"); got != 3 {
		t.Fatalf("req.count = %d, want 3", got)
	}
	if got := zapFieldBool(t, apm.fields, "req.ok"); got {
		t.Fatal("req.ok = true, want false")
	}
	if got := zapFieldString(t, apm.fields, "req.nested.name"); got != "fastclaw" {
		t.Fatalf("req.nested.name = %q, want fastclaw", got)
	}
	if got := zapFieldError(t, apm.fields, "req.cause"); got != err {
		t.Fatalf("req.cause = %v, want %v", got, err)
	}
}

type testContextKey struct{}

type captureLogger struct {
	level  string
	ctx    context.Context
	msg    string
	fields []zap.Field
}

func (l *captureLogger) Debug(ctx context.Context, msg string, fields ...zap.Field) {
	l.capture("debug", ctx, msg, fields...)
}

func (l *captureLogger) Info(ctx context.Context, msg string, fields ...zap.Field) {
	l.capture("info", ctx, msg, fields...)
}

func (l *captureLogger) Warn(ctx context.Context, msg string, fields ...zap.Field) {
	l.capture("warn", ctx, msg, fields...)
}

func (l *captureLogger) Error(ctx context.Context, msg string, fields ...zap.Field) {
	l.capture("error", ctx, msg, fields...)
}

func (l *captureLogger) capture(level string, ctx context.Context, msg string, fields ...zap.Field) {
	l.level = level
	l.ctx = ctx
	l.msg = msg
	l.fields = append([]zap.Field{}, fields...)
}

type captureSlogHandler struct {
	ctx context.Context
	msg string
}

func (h *captureSlogHandler) Enabled(context.Context, slog.Level) bool {
	return true
}

func (h *captureSlogHandler) Handle(ctx context.Context, record slog.Record) error {
	h.ctx = ctx
	h.msg = record.Message
	return nil
}

func (h *captureSlogHandler) WithAttrs([]slog.Attr) slog.Handler {
	next := *h
	return &next
}

func (h *captureSlogHandler) WithGroup(string) slog.Handler {
	next := *h
	return &next
}

func zapFieldString(t *testing.T, fields []zap.Field, key string) string {
	t.Helper()
	for _, field := range fields {
		if field.Key == key {
			return field.String
		}
	}
	t.Fatalf("missing zap field %q", key)
	return ""
}

func zapFieldInt64(t *testing.T, fields []zap.Field, key string) int64 {
	t.Helper()
	for _, field := range fields {
		if field.Key == key {
			return field.Integer
		}
	}
	t.Fatalf("missing zap field %q", key)
	return 0
}

func zapFieldBool(t *testing.T, fields []zap.Field, key string) bool {
	t.Helper()
	for _, field := range fields {
		if field.Key == key {
			return field.Integer == 1
		}
	}
	t.Fatalf("missing zap field %q", key)
	return false
}

func zapFieldError(t *testing.T, fields []zap.Field, key string) error {
	t.Helper()
	for _, field := range fields {
		if field.Key == key {
			err, _ := field.Interface.(error)
			return err
		}
	}
	t.Fatalf("missing zap field %q", key)
	return nil
}

func testTime() time.Time {
	return time.Unix(123, 0)
}
