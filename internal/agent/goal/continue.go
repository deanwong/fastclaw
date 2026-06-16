package goal

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

// TryFireContinuation runs the gate cascade for one (agent, session)
// and, on success, publishes a continuation prompt back onto the bus.
// Safe to call synchronously from PostTurn / slash handlers — gates
// are cheap (one indexed read) and any failure is a silent no-op.
//
// Gates (in order):
//   - goal exists for this (agent, session)
//   - goal status is Active (Paused / BudgetLimited / Complete no-op)
//   - goal carries routing info (legacy rows missing routing fields
//     can't be auto-continued; the publish would emit an unroutable
//     inbound)
//
// Errors land at warn level rather than blocking the caller —
// continuation is best-effort, and the next PostTurn will retry.
func TryFireContinuation(ctx context.Context, st Store, mb *bus.MessageBus, agentID, sessionKey string) {
	// Continuation is background follow-up work triggered at turn end.
	// Detach from request cancellation so a client disconnect doesn't
	// suppress the next goal hop, but keep a short timeout so the
	// read can't block indefinitely if the store is unhealthy.
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	g, err := st.GetGoalBySession(lookupCtx, agentID, sessionKey)
	if errors.Is(err, ErrNotFound) {
		return
	}
	if err != nil {
		slog.Warn("goal continue: load goal failed",
			"agent_id", agentID, "session_key", sessionKey, "error", err)
		return
	}
	if g.Status != StatusActive {
		return
	}
	if g.Channel == "" && g.ChatID == "" {
		slog.Warn("goal continue: skipping — goal has no routing info",
			"agent_id", agentID, "session_key", sessionKey, "goal_id", g.ID)
		return
	}
	PublishWithRetry(context.WithoutCancel(ctx), mb, g, ContinuationPrompt(g),
		"goal continue", agentID, sessionKey)
}

// PublishWithRetry attempts to publish a goal message onto the bus. If the
// bus is full (all 100 slots taken), it retries up to 3 times with 500ms
// backoff before giving up and logging a warning. Called from background
// goroutines (PostTurn, startup) where a small delay is acceptable.
func PublishWithRetry(ctx context.Context, mb *bus.MessageBus, g *Goal, prompt, logPrefix, agentID, sessionKey string) {
	const maxAttempts = 3
	const backoff = 500 * time.Millisecond
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if Publish(mb, g, prompt) {
			return
		}
		slog.Warn(logPrefix+": bus full, retrying",
			"agent_id", agentID, "session_key", sessionKey,
			"attempt", attempt, "max", maxAttempts)
		if attempt < maxAttempts {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
		}
	}
	slog.Warn(logPrefix+": bus full after retries, continuation dropped — goal remains active and will resume on next restart or /goal resume",
		"agent_id", agentID, "session_key", sessionKey)
}

// Publish pushes a goal-context prompt (continuation or budget-limit
// wrap-up) onto the bus. Tagged with bus.SourceGoalContext so the
// agent loop can distinguish runtime-injected goal prompts from real
// user input and tag the resulting message with OriginGoalContext.
// Returns true when queued, false when the bus is full.
func Publish(mb *bus.MessageBus, g *Goal, prompt string) bool {
	if mb == nil || g == nil {
		return false
	}
	msg := bus.InboundMessage{
		Channel:     g.Channel,
		AccountID:   g.AccountID,
		ChatID:      g.ChatID,
		ProjectID:   g.ProjectID,
		UserID:      "goal",
		OwnerUserID: g.OwnerUserID,
		AgentID:     g.AgentID,
		Text:        prompt,
		PeerKind:    "dm",
		Source:      bus.SourceGoalContext,
	}
	select {
	case mb.Inbound <- msg:
		return true
	default:
		return false
	}
}
