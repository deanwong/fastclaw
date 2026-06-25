package apmlog

import (
	"context"
	"log/slog"
	"strings"

	"go.uber.org/zap"
)

// Logger is the subset of ht-apm/log.Logger used by the slog bridge.
type Logger interface {
	Debug(context.Context, string, ...zap.Field)
	Info(context.Context, string, ...zap.Field)
	Warn(context.Context, string, ...zap.Field)
	Error(context.Context, string, ...zap.Field)
}

// Handler mirrors slog records into ht-apm before passing them on.
type Handler struct {
	next   slog.Handler
	logger Logger
	attrs  []slog.Attr
	groups []string
}

func NewHandler(next slog.Handler, logger Logger) slog.Handler {
	if logger == nil {
		return next
	}
	return &Handler{next: next, logger: logger}
}

func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *Handler) Handle(ctx context.Context, record slog.Record) error {
	fields := h.zapFields(record)
	switch {
	case record.Level >= slog.LevelError:
		h.logger.Error(ctx, record.Message, fields...)
	case record.Level >= slog.LevelWarn:
		h.logger.Warn(ctx, record.Message, fields...)
	case record.Level <= slog.LevelDebug:
		h.logger.Debug(ctx, record.Message, fields...)
	default:
		h.logger.Info(ctx, record.Message, fields...)
	}
	return h.next.Handle(ctx, record)
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := *h
	next.next = h.next.WithAttrs(attrs)
	next.attrs = append(append([]slog.Attr{}, h.attrs...), attrs...)
	return &next
}

func (h *Handler) WithGroup(name string) slog.Handler {
	next := *h
	next.next = h.next.WithGroup(name)
	if name != "" {
		next.groups = append(append([]string{}, h.groups...), name)
	}
	return &next
}

func (h *Handler) zapFields(record slog.Record) []zap.Field {
	fields := make([]zap.Field, 0, len(h.attrs)+record.NumAttrs())
	for _, attr := range h.attrs {
		fields = appendZapAttr(fields, h.groups, attr)
	}
	record.Attrs(func(attr slog.Attr) bool {
		fields = appendZapAttr(fields, h.groups, attr)
		return true
	})
	return fields
}

func appendZapAttr(fields []zap.Field, groups []string, attr slog.Attr) []zap.Field {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return fields
	}
	if attr.Value.Kind() == slog.KindGroup {
		group := appendGroup(groups, attr.Key)
		for _, child := range attr.Value.Group() {
			fields = appendZapAttr(fields, group, child)
		}
		return fields
	}

	key := groupedKey(groups, attr.Key)
	if key == "" {
		return fields
	}

	switch attr.Value.Kind() {
	case slog.KindAny:
		if err, ok := attr.Value.Any().(error); ok {
			if key == "error" {
				return append(fields, zap.Error(err))
			}
			return append(fields, zap.NamedError(key, err))
		}
		return append(fields, zap.Any(key, attr.Value.Any()))
	case slog.KindBool:
		return append(fields, zap.Bool(key, attr.Value.Bool()))
	case slog.KindDuration:
		return append(fields, zap.Duration(key, attr.Value.Duration()))
	case slog.KindFloat64:
		return append(fields, zap.Float64(key, attr.Value.Float64()))
	case slog.KindInt64:
		return append(fields, zap.Int64(key, attr.Value.Int64()))
	case slog.KindString:
		return append(fields, zap.String(key, attr.Value.String()))
	case slog.KindTime:
		return append(fields, zap.Time(key, attr.Value.Time()))
	case slog.KindUint64:
		return append(fields, zap.Uint64(key, attr.Value.Uint64()))
	default:
		return append(fields, zap.Any(key, attr.Value.Any()))
	}
}

func appendGroup(groups []string, name string) []string {
	if name == "" {
		return groups
	}
	next := make([]string, 0, len(groups)+1)
	next = append(next, groups...)
	next = append(next, name)
	return next
}

func groupedKey(groups []string, key string) string {
	if len(groups) == 0 {
		return key
	}
	if key == "" {
		return strings.Join(groups, ".")
	}
	return strings.Join(append(append([]string{}, groups...), key), ".")
}

func slogLevelName(level slog.Level) string {
	switch {
	case level <= slog.LevelDebug:
		return "debug"
	case level >= slog.LevelError:
		return "error"
	case level >= slog.LevelWarn:
		return "warn"
	default:
		return "info"
	}
}
