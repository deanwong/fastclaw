package observability

import (
	"context"
	"encoding/json"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "fastclaw.runtime"

// otelSpan wraps an OTel span to implement SpanHandle.
type otelSpan struct {
	span trace.Span
}

func (s *otelSpan) End(err error) {
	if err != nil {
		s.span.RecordError(err)
		s.span.SetStatus(codes.Error, err.Error())
	}
	s.span.End()
}

func (s *otelSpan) SetAttrs(attrs map[string]any) {
	s.span.SetAttributes(mapToAttrs(attrs)...)
}

// otelTurn wraps the root agent.turn span.
type otelTurn struct {
	span trace.Span
}

func (t *otelTurn) End(err error) {
	if err != nil {
		t.span.RecordError(err)
		t.span.SetStatus(codes.Error, err.Error())
	}
	t.span.End()
}

func (t *otelTurn) SetAttrs(attrs map[string]any) {
	t.span.SetAttributes(mapToAttrs(attrs)...)
}

func (t *otelTurn) SetOutput(text string) {
	if text != "" {
		// Set both the Langfuse-standard key and the internal key.
		t.span.SetAttributes(attribute.String(AttrLangfuseTraceOutput, text))
		t.span.SetAttributes(attribute.String("fastclaw.turn.output", text))
	}
}

func (t *otelTurn) SetToolCallCount(n int) {
	t.span.SetAttributes(attribute.Int(AttrFCToolCallCount, n))
}

func (t *otelTurn) SetIterationCount(n int) {
	t.span.SetAttributes(attribute.Int(AttrFCIterationCount, n))
}

// newOTelTracer wraps a TracerProvider as a RuntimeTracer.
func newOTelTracer(tp *sdktrace.TracerProvider, cfg Config) RuntimeTracer {
	return &otelTracerImpl{
		tp:  tp,
		tr:  tp.Tracer(tracerName),
		cfg: cfg,
	}
}

type otelTracerImpl struct {
	tp  *sdktrace.TracerProvider
	tr  trace.Tracer
	cfg Config
}

func (o *otelTracerImpl) Enabled() bool { return true }

func (o *otelTracerImpl) StartTurn(ctx context.Context, meta TurnMeta) (context.Context, TurnHandle) {
	ctx = ContextWithTurnMeta(ctx, meta)
	ctx, span := o.tr.Start(ctx, SpanAgentTurn)

	// Langfuse trace-level attributes.
	if meta.ChatterUserID != "" {
		span.SetAttributes(attribute.String(AttrLangfuseUserID, meta.ChatterUserID))
	}
	if meta.SessionKey != "" {
		span.SetAttributes(attribute.String(AttrLangfuseSessionID, meta.SessionKey))
	}
	span.SetAttributes(attribute.String(AttrLangfuseTraceName, SpanAgentTurn))

	// Trace-level input (user message text).
	if meta.Input != "" {
		span.SetAttributes(attribute.String(AttrLangfuseTraceInput, meta.Input))
	}

	// FastClaw metadata.
	attrs := []attribute.KeyValue{
		attribute.String(AttrFCAgentID, meta.AgentID),
		attribute.String(AttrFCAgentName, meta.AgentName),
		attribute.String(AttrFCChannel, meta.Channel),
		attribute.String(AttrFCSource, meta.Source),
		attribute.String(AttrFCPromptMode, meta.PromptMode),
		attribute.String(AttrFCModel, meta.Model),
	}
	if meta.TurnID != "" {
		attrs = append(attrs, attribute.String(AttrFCTurnID, meta.TurnID))
	}
	if meta.OwnerUserID != "" {
		attrs = append(attrs, attribute.String(AttrFCOwnerUserID, meta.OwnerUserID))
	}
	if meta.ChatID != "" {
		attrs = append(attrs, attribute.String(AttrFCChatID, meta.ChatID))
	}
	if meta.AccountID != "" {
		attrs = append(attrs, attribute.String(AttrFCAccountID, meta.AccountID))
	}
	if meta.ProjectID != "" {
		attrs = append(attrs, attribute.String(AttrFCProjectID, meta.ProjectID))
	}
	span.SetAttributes(attrs...)

	// Embed Langfuse tags as JSON array string for querying.
	// langfuse.trace.tags is the correct key for Langfuse v3+.
	tags := buildTurnTags(meta)
	if len(tags) > 0 {
		if raw, err := json.Marshal(tags); err == nil {
			// Set both the standard key and the alias used by older Langfuse versions.
			span.SetAttributes(attribute.String(AttrLangfuseTags, string(raw)))
			span.SetAttributes(attribute.String("langfuse.tags", string(raw)))
		}
	}

	return ctx, &otelTurn{span: span}
}

func (o *otelTracerImpl) StartChild(ctx context.Context, name string, attrs map[string]any) (context.Context, SpanHandle) {
	ctx, span := o.tr.Start(ctx, name)
	if len(attrs) > 0 {
		span.SetAttributes(mapToAttrs(attrs)...)
	}
	return ctx, &otelSpan{span: span}
}

func (o *otelTracerImpl) RecordEvent(ctx context.Context, name string, attrs map[string]any) {
	span := trace.SpanFromContext(ctx)
	if span == nil || !span.IsRecording() {
		return
	}
	evAttrs := mapToAttrs(attrs)
	span.AddEvent(name, trace.WithAttributes(evAttrs...))
}

func (o *otelTracerImpl) Shutdown(ctx context.Context) error {
	return o.tp.Shutdown(ctx)
}

// mapToAttrs converts a map[string]any to []attribute.KeyValue.
func mapToAttrs(m map[string]any) []attribute.KeyValue {
	if len(m) == 0 {
		return nil
	}
	attrs := make([]attribute.KeyValue, 0, len(m))
	for k, v := range m {
		switch val := v.(type) {
		case string:
			attrs = append(attrs, attribute.String(k, val))
		case int:
			attrs = append(attrs, attribute.Int(k, val))
		case int64:
			attrs = append(attrs, attribute.Int64(k, val))
		case float64:
			attrs = append(attrs, attribute.Float64(k, val))
		case bool:
			attrs = append(attrs, attribute.Bool(k, val))
		case []string:
			attrs = append(attrs, attribute.StringSlice(k, val))
		default:
			attrs = append(attrs, attribute.String(k, fmt.Sprintf("%v", val)))
		}
	}
	return attrs
}

// buildTurnTags constructs the standard tag slice for a turn.
func buildTurnTags(meta TurnMeta) []string {
	var tags []string
	if meta.AgentID != "" {
		tags = append(tags, "agent:"+meta.AgentID)
	}
	if meta.Channel != "" {
		tags = append(tags, "channel:"+meta.Channel)
	}
	if meta.Source != "" {
		tags = append(tags, "source:"+meta.Source)
	}
	if meta.PromptMode != "" {
		tags = append(tags, "mode:"+meta.PromptMode)
	}
	return tags
}
