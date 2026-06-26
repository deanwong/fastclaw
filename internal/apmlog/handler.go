package apmlog

import (
	"context"
	"log/slog"
	"reflect"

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
	// 修改：增加 typed-nil 检查，避免传入 *htapmlog.Logger(nil) 等接口包装的空指针时
	// 触发 ZapLogger() 空指针 panic； cron 创建日志等新加的 slog.Info 路径因此更稳健。
	if logger == nil || isNilValue(logger) {
		return next
	}
	return NewZapHandler(next, logger.ZapLogger())
}

// 新增：辅助函数，用于判断接口值是否包装了 nil 指针/切片/映射等，解决 Go 的接口-nil 陷阱。
// isNilValue reports whether v is an interface whose dynamic value is nil.
// This handles the Go interface-nil trap: a typed nil pointer (e.g.
// *htapmlog.Logger(nil)) wrapped in an interface is not == nil.
func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func:
		return rv.IsNil()
	}
	return false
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
