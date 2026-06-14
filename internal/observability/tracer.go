package observability

import "context"

// SpanHandle represents an in-flight OTel span. Callers End() it when
// the operation completes. A nil SpanHandle is safe to call End on.
type SpanHandle interface {
	// End completes the span. Pass a non-nil err to record it as an error.
	End(err error)
	// SetAttrs sets additional attributes on the span after creation.
	SetAttrs(attrs map[string]any)
}

// TurnHandle extends SpanHandle with turn-specific enrichment.
type TurnHandle interface {
	SpanHandle
	// SetOutput records the final turn reply (after redaction).
	SetOutput(text string)
	// SetToolCallCount records the total tool calls this turn.
	SetToolCallCount(n int)
	// SetIterationCount records how many ReAct iterations ran.
	SetIterationCount(n int)
}

// RuntimeTracer is the main interface for FastClaw's observability layer.
// All methods are safe to call concurrently and on a nil receiver
// (the nil check is enforced by the noop implementation below via
// the interface dispatch, not by callers).
type RuntimeTracer interface {
	// Enabled reports whether tracing is active. When false callers
	// may skip building span attributes to reduce overhead.
	Enabled() bool
	// StartTurn creates the root agent.turn span for one HandleMessage
	// call. The returned context carries the span so child spans can
	// attach to it via StartChild.
	StartTurn(ctx context.Context, meta TurnMeta) (context.Context, TurnHandle)
	// StartChild creates a child span attached to whatever span is
	// active on ctx. attrs is an optional set of initial attributes.
	StartChild(ctx context.Context, name string, attrs map[string]any) (context.Context, SpanHandle)
	// RecordEvent records a point-in-time event on the active span.
	RecordEvent(ctx context.Context, name string, attrs map[string]any)
	// Shutdown flushes pending spans and closes the exporter.
	// Must be called once at process exit. Safe to call multiple times.
	Shutdown(ctx context.Context) error
}
