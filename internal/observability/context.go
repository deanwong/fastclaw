package observability

import "context"

// TurnMeta carries per-turn identity metadata that the RuntimeTracer
// uses to set trace-level Langfuse attributes.
type TurnMeta struct {
	TurnID        string
	AgentID       string
	AgentName     string
	OwnerUserID   string
	ChatterUserID string
	SessionID     string
	SessionKey    string
	Channel       string
	AccountID     string
	ChatID        string
	ProjectID     string
	Source        string
	PromptMode    string
	Model         string
	// Input is the user-visible message text for this turn (truncated).
	// Mapped to langfuse.trace.input on the root span.
	Input string
}

type turnMetaKey struct{}

// ContextWithTurnMeta stamps TurnMeta onto ctx. Called once at the start of
// each HandleMessage / HandleMessageStream so all downstream helpers can
// read the metadata without receiving it as an explicit parameter.
func ContextWithTurnMeta(ctx context.Context, meta TurnMeta) context.Context {
	return context.WithValue(ctx, turnMetaKey{}, meta)
}

// TurnMetaFromContext retrieves TurnMeta from ctx. Returns zero value when
// no meta is present (e.g. in tests that don't wire the tracer).
func TurnMetaFromContext(ctx context.Context) TurnMeta {
	if ctx == nil {
		return TurnMeta{}
	}
	if v, ok := ctx.Value(turnMetaKey{}).(TurnMeta); ok {
		return v
	}
	return TurnMeta{}
}

// TraceAttrs groups the Langfuse-level attributes that should be copied
// onto the root span of every turn.
type TraceAttrs struct {
	UserID      string
	SessionID   string
	TraceName   string
	Release     string
	Environment string
	Tags        []string
	Metadata    map[string]any
}
