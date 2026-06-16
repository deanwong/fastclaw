package goal

import (
	"context"
	"log/slog"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

// ResumeActiveGoals scans for goals with status="active" that were
// mid-flight when the server was last stopped and re-injects their
// continuation prompts onto the message bus.
//
// Call order: after all agents have been constructed and WireGoals'd,
// but BEFORE the message-bus worker goroutines start processing. This
// ensures the resumed continuations are the first messages the workers
// see, restoring the autonomous loop without a user needing to
// manually send a message.
//
// In a multi-replica deployment each replica calls this at startup.
// Duplicate continuations are harmless: the agent's PostTurn hook
// calls TryFireContinuation again at turn end anyway, and
// TryFireContinuation re-reads the goal status — if it's no longer
// active (already completed on the other replica) it bails silently.
//
// A short startup delay is added so the HTTP server and agent registry
// are fully ready before the first continuation turn arrives.
func ResumeActiveGoals(ctx context.Context, st Store, mb *bus.MessageBus, agentID string) {
	if st == nil || mb == nil {
		return
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	goals, err := st.ListActiveGoals(lookupCtx, agentID)
	if err != nil {
		slog.Warn("goal resume: list active goals failed",
			"agent_id", agentID, "error", err)
		return
	}
	if len(goals) == 0 {
		return
	}

	slog.Info("goal resume: found active goals, re-firing continuations",
		"agent_id", agentID, "count", len(goals))

	for _, g := range goals {
		if g.Channel == "" && g.ChatID == "" {
			slog.Warn("goal resume: skipping goal with no routing info",
				"goal_id", g.ID, "agent_id", agentID)
			continue
		}
		slog.Info("goal resume: continuation published",
			"goal_id", g.ID, "session_key", g.SessionKey, "agent_id", agentID)
		PublishWithRetry(ctx, mb, g, ContinuationPrompt(g),
			"goal resume", agentID, g.SessionKey)
	}
}
