package agent

import (
	"context"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func (a *Agent) runFTSIndexerPostTurnHook(ctx context.Context, hc *HookContext) {
	if hc == nil || hc.Point != PostTurn || a.ftsStore == nil {
		return
	}
	// Index user/assistant messages in FTS. Skip runtime-injected
	// messages (e.g. goal_context continuations) — they're synthetic
	// audit prompts, not searchable conversation content.
	for _, m := range hc.Messages {
		if m.Origin != provider.OriginUser {
			continue
		}
		if m.Role == "user" || m.Role == "assistant" {
			_ = a.ftsStore.Index(a.name, "", m.Role, m.Content, time.Now())
		}
	}
}

func (a *Agent) runAutoPersistPostTurnHook(ctx context.Context, hc *HookContext) {
	if hc == nil || hc.Point != PostTurn {
		return
	}

	// Auto-persist memory every N user turns.
	//
	// Cadence is keyed on a DURABLE counter — `session_messages.role='user'`
	// rows for this (agent, chatter). Originally this was `a.turnCount`,
	// an int field on Agent that resets to 0 on daemon restart,
	// UserSpace invalidation (any agent-scope dashboard save fires
	// InvalidateAgent), and 30-minute idle eviction. That made it
	// practically untestable — flipping the dashboard toggle to
	// observe the next fire reset the counter to 0 every time. Reading
	// from the DB removes the reset entirely and also gives a natural
	// per-chatter cadence (the in-memory counter was shared across
	// all chatters of the same agent).
	//
	// Falls back to skipping fire when dataStore isn't wired
	// (single-user local mode without persistence) — autoPersist
	// without persistence is meaningless anyway.
	chatterMem := hc.ChatterMemory
	var chatterUID string
	if chatterMem != nil {
		chatterUID = chatterMem.UserID()
	}
	willFire := false
	chatterTurns := 0
	if a.dataStore != nil && a.memoryCfg.AutoPersist.Enabled && a.memoryCfg.AutoPersist.EveryNTurns > 0 && chatterUID != "" {
		n, err := a.dataStore.CountChatterUserMessages(ctx, a.name, chatterUID)
		if err != nil {
			logx.Warn(ctx, "auto-persist: count query failed", "agent", a.name, "chatter", chatterUID, "error", err)
		} else {
			chatterTurns = n
			willFire = n > 0 && n%a.memoryCfg.AutoPersist.EveryNTurns == 0
		}
	}
	logx.Info(ctx, "auto-persist gate",
		"agent", a.name,
		"chatter", chatterUID,
		"enabled", a.memoryCfg.AutoPersist.Enabled,
		"chatter_turns", chatterTurns,
		"every_n_turns", a.memoryCfg.AutoPersist.EveryNTurns,
		"will_fire", willFire)
	if !willFire {
		return
	}
	model := a.memoryCfg.AutoPersist.Model
	if model == "" {
		model = a.model
	}
	logx.Info(ctx, "auto-persist firing", "agent", a.name, "chatter", chatterUID, "model", model, "chatter_turns", chatterTurns, "messages", len(hc.Messages))
	go AutoPersistMemory(ctx, chatterMem, a.provider, model, hc.Messages)
}

func (a *Agent) runSkillsLearnerPostTurnHook(ctx context.Context, hc *HookContext) {
	if hc == nil || hc.Point != PostTurn || a.skillsLearner == nil {
		return
	}
	go func() {
		if err := a.skillsLearner.MaybeExtract(ctx, hc.Messages, hc.ToolCallCount); err != nil {
			logx.Debug(ctx, "skills learner error", "error", err)
		}
	}()
}
