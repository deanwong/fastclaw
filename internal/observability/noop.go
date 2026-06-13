package observability

import "context"

// noopSpan satisfies SpanHandle with zero overhead.
type noopSpan struct{}

func (noopSpan) End(_ error)               {}
func (noopSpan) SetAttrs(_ map[string]any) {}

// noopTurn satisfies TurnHandle with zero overhead.
type noopTurn struct{}

func (noopTurn) End(_ error)               {}
func (noopTurn) SetAttrs(_ map[string]any) {}
func (noopTurn) SetOutput(_ string)        {}
func (noopTurn) SetToolCallCount(_ int)    {}
func (noopTurn) SetIterationCount(_ int)   {}

// noopTracer is the RuntimeTracer returned when Enabled=false.
// All operations are no-ops so zero allocation is incurred on the hot path.
type noopTracer struct{}

// NewNoopTracer returns the shared no-op RuntimeTracer.
func NewNoopTracer() RuntimeTracer { return noopTracer{} }

func (noopTracer) Enabled() bool { return false }

func (noopTracer) StartTurn(ctx context.Context, _ TurnMeta) (context.Context, TurnHandle) {
	return ctx, noopTurn{}
}

func (noopTracer) StartChild(ctx context.Context, _ string, _ map[string]any) (context.Context, SpanHandle) {
	return ctx, noopSpan{}
}

func (noopTracer) RecordEvent(_ context.Context, _ string, _ map[string]any) {}

func (noopTracer) Shutdown(_ context.Context) error { return nil }
