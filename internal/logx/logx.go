package logx

import (
	"context"
	"log/slog"
)

// Debug logs through the process logger while preserving context metadata.
func Debug(ctx context.Context, msg string, args ...any) {
	ctx = ctxOrBackground(ctx)
	slog.DebugContext(ctx, msg, args...)
}

// Info logs through the process logger while preserving context metadata.
func Info(ctx context.Context, msg string, args ...any) {
	ctx = ctxOrBackground(ctx)
	slog.InfoContext(ctx, msg, args...)
}

// Warn logs through the process logger while preserving context metadata.
func Warn(ctx context.Context, msg string, args ...any) {
	ctx = ctxOrBackground(ctx)
	slog.WarnContext(ctx, msg, args...)
}

// Error logs through the process logger while preserving context metadata.
func Error(ctx context.Context, msg string, args ...any) {
	ctx = ctxOrBackground(ctx)
	slog.ErrorContext(ctx, msg, args...)
}

func ctxOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
