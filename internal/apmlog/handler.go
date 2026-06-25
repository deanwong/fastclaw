package apmlog

import (
	"context"
	"log/slog"

	"go.uber.org/zap"
	"go.uber.org/zap/exp/zapslog"
)

// Logger is the subset of ht-apm/log.Logger used by the slog bridge.
type Logger interface {
	ZapLogger() *zap.Logger
}

// NewHandler returns a slog.Handler that mirrors every record into the ht-apm
// zap logger while still forwarding to next (typically stderr text output).
// If logger is nil, next is returned unchanged.
func NewHandler(next slog.Handler, logger Logger) slog.Handler {
	if logger == nil {
		return next
	}
	return NewZapHandler(next, logger.ZapLogger())
}

// NewZapHandler is like NewHandler but takes a *zap.Logger directly. It exists
// mainly for tests, which prefer building observers over real ht-apm loggers.
func NewZapHandler(next slog.Handler, logger *zap.Logger) slog.Handler {
	if logger == nil {
		return next
	}
	zapHandler := zapslog.NewHandler(logger.Core(), zapslog.WithCaller(true))
	return fanout{zap: zapHandler, next: next}
}

// fanout dispatches a single slog record to two handlers. We could not use
// slog.NewMultiHandler because the standard library does not ship one yet.
type fanout struct {
	zap  slog.Handler
	next slog.Handler
}

func (f fanout) Enabled(ctx context.Context, level slog.Level) bool {
	return f.zap.Enabled(ctx, level) || f.next.Enabled(ctx, level)
}

func (f fanout) Handle(ctx context.Context, record slog.Record) error {
	// Clone so a Handler that internally calls AddAttrs cannot leak state into
	// the second branch.
	if err := f.zap.Handle(ctx, record.Clone()); err != nil {
		return err
	}
	return f.next.Handle(ctx, record)
}

func (f fanout) WithAttrs(attrs []slog.Attr) slog.Handler {
	return fanout{
		zap:  f.zap.WithAttrs(attrs),
		next: f.next.WithAttrs(attrs),
	}
}

func (f fanout) WithGroup(name string) slog.Handler {
	return fanout{
		zap:  f.zap.WithGroup(name),
		next: f.next.WithGroup(name),
	}
}
