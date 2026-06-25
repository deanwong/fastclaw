package apmlog

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestNewHandlerReturnsNextWhenLoggerIsNil(t *testing.T) {
	next := &captureSlogHandler{}
	got := NewHandler(next, nil)
	if got != slog.Handler(next) {
		t.Fatalf("nil logger should return next as-is, got %T", got)
	}
}

func TestNewZapHandlerReturnsNextWhenZapLoggerIsNil(t *testing.T) {
	next := &captureSlogHandler{}
	got := NewZapHandler(next, nil)
	if got != slog.Handler(next) {
		t.Fatalf("nil zap logger should return next as-is, got %T", got)
	}
}

func TestHandleFansOutToZapAndNext(t *testing.T) {
	next := &captureSlogHandler{}
	core, logs := observer.New(zapcore.DebugLevel)
	handler := NewZapHandler(next, zap.New(core))

	ctx := context.WithValue(context.Background(), testContextKey{}, "ctx-value")
	record := slog.NewRecord(testTime(), slog.LevelWarn, "hello", callerPC())
	record.AddAttrs(slog.String("path", "todo.md"))

	if err := handler.Handle(ctx, record); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	if next.msg != "hello" {
		t.Fatalf("next msg = %q, want hello", next.msg)
	}
	if next.ctx.Value(testContextKey{}) != "ctx-value" {
		t.Fatal("next did not receive the original context")
	}

	entry := onlyLog(t, logs)
	if entry.Level != zapcore.WarnLevel {
		t.Fatalf("level = %v, want warn", entry.Level)
	}
	if entry.Message != "hello" {
		t.Fatalf("message = %q, want hello", entry.Message)
	}
	if got := observedString(t, entry, "path"); got != "todo.md" {
		t.Fatalf("path = %q, want todo.md", got)
	}
	if !strings.HasSuffix(entry.Caller.File, "internal/apmlog/handler_test.go") {
		t.Fatalf("caller file = %q, want handler_test.go", entry.Caller.File)
	}
}

func TestWithAttrsAndGroupPropagateToBothHandlers(t *testing.T) {
	next := &captureSlogHandler{}
	core, logs := observer.New(zapcore.DebugLevel)
	handler := NewZapHandler(next, zap.New(core)).
		WithGroup("req").
		WithAttrs([]slog.Attr{slog.String("id", "req-1")})

	record := slog.NewRecord(testTime(), slog.LevelError, "failed", callerPC())
	record.AddAttrs(slog.Any("cause", errors.New("boom")))

	if err := handler.Handle(context.Background(), record); err != nil {
		t.Fatalf("Handle returned error: %v", err)
	}

	// next still receives the record (the slog.Handler chain underneath the
	// fanout is what writes to stderr in production).
	if next.msg != "failed" {
		t.Fatalf("next msg = %q, want failed", next.msg)
	}

	entry := onlyLog(t, logs)
	reqGroup, ok := entry.ContextMap()["req"].(map[string]any)
	if !ok {
		t.Fatalf("zap entry missing \"req\" group, ContextMap = %v", entry.ContextMap())
	}
	if reqGroup["id"] != "req-1" {
		t.Fatalf("req.id = %v, want req-1", reqGroup["id"])
	}
	if cause, _ := reqGroup["cause"].(string); cause != "boom" {
		t.Fatalf("req.cause = %v, want boom", reqGroup["cause"])
	}
}

func TestEnabledIsTrueIfEitherSideAccepts(t *testing.T) {
	core, _ := observer.New(zapcore.InfoLevel)
	handler := NewZapHandler(&captureSlogHandler{enabled: false}, zap.New(core))
	if !handler.Enabled(context.Background(), slog.LevelInfo) {
		t.Fatal("Enabled should report true when zap accepts the level")
	}
	if handler.Enabled(context.Background(), slog.LevelDebug) {
		t.Fatal("Enabled should report false when neither side accepts the level")
	}
}

type testContextKey struct{}

type captureSlogHandler struct {
	ctx     context.Context
	msg     string
	enabled bool
}

func (h *captureSlogHandler) Enabled(context.Context, slog.Level) bool {
	return h.enabled
}

func (h *captureSlogHandler) Handle(ctx context.Context, record slog.Record) error {
	h.ctx = ctx
	h.msg = record.Message
	return nil
}

// WithAttrs / WithGroup return the same instance so the test can keep observing
// what reaches the wrapped handler after fanout passes it through derivations.
func (h *captureSlogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureSlogHandler) WithGroup(string) slog.Handler      { return h }

func onlyLog(t *testing.T, logs *observer.ObservedLogs) observer.LoggedEntry {
	t.Helper()
	entries := logs.All()
	if len(entries) != 1 {
		t.Fatalf("log count = %d, want 1", len(entries))
	}
	return entries[0]
}

func observedString(t *testing.T, entry observer.LoggedEntry, key string) string {
	t.Helper()
	for _, field := range entry.Context {
		if field.Key == key {
			if field.Type == zapcore.ErrorType {
				err, _ := field.Interface.(error)
				if err != nil {
					return err.Error()
				}
			}
			return field.String
		}
	}
	t.Fatalf("missing zap field %q", key)
	return ""
}

func callerPC() uintptr {
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:])
	return pcs[0]
}

func testTime() time.Time {
	return time.Unix(123, 0)
}
