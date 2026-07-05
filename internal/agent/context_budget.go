package agent

import (
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
)

// CompactionThresholdRatio is the fraction of the context window at which
// automatic compaction kicks in. 0.8 leaves 20% headroom for the model's
// own output and for the next user turn before a hard overflow.
const CompactionThresholdRatio = 0.8

// ContextBudget is a snapshot of how much of a model's context window the
// current session is using. It's the single value object the compaction
// decision and the frontend context meter both read from.
type ContextBudget struct {
	// Used is the current context size in tokens — the provider-reported
	// InputTokens when available, otherwise a chars/4 estimate.
	Used int `json:"used"`
	// Window is the model's total context size in tokens (never 0 — falls
	// back to config.DefaultContextWindow).
	Window int `json:"window"`
	// Percent is Used/Window in [0,1+] (can exceed 1.0 if a request already
	// overflowed). Frontend renders it as a ring fill / percentage.
	Percent float64 `json:"percent"`
	// Threshold is the token count at which auto-compaction triggers
	// (Window * CompactionThresholdRatio).
	Threshold int `json:"threshold"`
}

// OverThreshold reports whether used has reached the compaction trigger.
func (b ContextBudget) OverThreshold() bool { return b.Used >= b.Threshold }

// ComputeBudget builds a ContextBudget from a raw used-token count and a
// model context window. A zero/negative window falls back to
// config.DefaultContextWindow so Percent never divides by zero.
func ComputeBudget(used, window int) ContextBudget {
	if window <= 0 {
		window = config.DefaultContextWindow
	}
	if used < 0 {
		used = 0
	}
	return ContextBudget{
		Used:      used,
		Window:    window,
		Percent:   float64(used) / float64(window),
		Threshold: int(float64(window) * CompactionThresholdRatio),
	}
}

// contextUsedTokens returns the best available estimate of the current
// context size for a session: the provider-reported InputTokens from the
// last response when present (accurate — includes system prompt + tool
// defs the model actually saw), otherwise a chars/4 estimate over the
// message list (used on the very first turn before any usage lands).
func contextUsedTokens(sess *session.Session, messages []provider.Message) int {
	if sess != nil {
		if n := sess.LastInputTokens(); n > 0 {
			return n
		}
	}
	return EstimateTokens(messages)
}

// budgetForSession is the Agent-level convenience that combines the
// session's used tokens with the agent's effective context window.
func (a *Agent) budgetForSession(sess *session.Session, messages []provider.Message) ContextBudget {
	return ComputeBudget(contextUsedTokens(sess, messages), a.effectiveContextWindow())
}
