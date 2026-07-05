package agent

import (
	"context"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
)

// refreshSkillsFromStore mirrors OSS-hosted skills (global, per-agent,
// and per-user) to the local filesystem and rebuilds the skills summary
// baked into the system prompt. No-op when no workspace store is
// configured. Called at the top of every turn so a skill uploaded
// after pod start — or on a sibling replica — becomes visible here on
// the next message instead of requiring a pod restart.
//
// userID identifies whose per-user skill bucket to merge into the set;
// pass the chatter (not the agent owner) so a skill chatter A installs
// is visible only to chatter A even when both chat the same agent. Empty
// disables the per-user layer.
func (a *Agent) refreshSkillsFromStoreWithContext(ctx context.Context, userID, refreshReason string) (string, []string, map[string]bool) {
	if a.workspaceStore == nil {
		// IM-vs-web "missing agent skills" diagnostic: when this fires
		// on an IM turn but not the matching web turn for the same
		// agent, the chatter's UserSpace was built without a workspace
		// store, so agent-scope OSS skills never hydrate. Warn (not
		// debug) so it surfaces in default-level prod logs.
		logx.Warn(ctx, "refresh skills skipped: no workspace store",
			"agent", a.name, "agentID", a.agentID, "user", userID)
		return "", nil, nil
	}
	loader := NewSkillsLoaderWithGlobal(a.homeDir, a.homePath, "", a.skillsCfg, a.globalSkillsCfg).
		WithWorkspaceStore(a.workspaceStore, a.agentID).
		WithUserID(userID).
		WithExtraPacks(a.extraSkillPacks)
	skills := loader.LoadSkillsContext(ctx)
	summary := loader.BuildSkillsSummary(skills)
	skillDirs := loader.AllSkillDirs()
	disabledSkills := loader.DisabledSkills()
	// Per-turn fingerprint of the skill set the system prompt will
	// ship. Lets us diff IM vs web for the same (agent, chatter) and
	// confirm — or rule out — that agent-scope skills are reaching
	// every channel. count==bundled-only is the "missing agent skills"
	// signature.
	names := make([]string, 0, len(skills))
	for _, s := range skills {
		names = append(names, s.Name)
	}
	logx.Info(ctx, "skills summary refreshed",
		"agent", a.name, "agentID", a.agentID, "user", userID,
		"count", len(skills), "summary_bytes", len(summary), "names", names)

	// Observability: emit skill.catalog_refresh event on the active span.
	fingerprint := skillSetFingerprint(skills)
	a.runtimeTracerOrNoop().RecordEvent(ctx, observability.SpanSkillCatalogRefresh, map[string]any{
		observability.AttrFCSkillCount:    len(skills),
		observability.AttrFCSkillSetHash:  fingerprint,
		observability.AttrFCRefreshReason: refreshReason,
		"skill_names":                     names,
	})

	return summary, skillDirs, disabledSkills
}

// ReloadWorkspaceFiles re-reads workspace .md files (SOUL.md, AGENTS.md, etc.)
// and rebuilds the context builder.
func (a *Agent) ReloadWorkspaceFiles() {
	if a.memoryStore != nil {
		a.memory = NewMemoryWithStoreForUser(a.homePath, a.memoryStore, a.ownerUserID, a.name)
	} else {
		a.memory = NewMemory(a.homePath)
	}
	// Rebuild skills summary. When a workspace store is configured,
	// LoadSkills first hydrates global + per-agent + per-user skill dirs
	// from the workspace store so skills uploaded on another replica (or
	// post-boot on this one) become visible.
	loader := NewSkillsLoaderWithGlobal(a.homeDir, a.homePath, "", a.skillsCfg, a.globalSkillsCfg).
		WithUserID(a.ownerUserID).
		WithExtraPacks(a.extraSkillPacks)
	loader.agentID = a.agentID
	if a.workspaceStore != nil {
		loader.WithWorkspaceStore(a.workspaceStore, a.agentID)
	}
	skills := loader.LoadSkills()
	skillsSummary := loader.BuildSkillsSummary(skills)
	tools.RegisterLoadSkillWithDisabled(a.registry, loader.AllSkillDirs(), loader.DisabledSkills())
	a.ctxBuilder = NewContextBuilder(a.homePath, a.memory, skillsSummary)
	a.ctxBuilder.SetWorkspace(a.workspacePath)
	a.ctxBuilder.SetPromptMode(a.promptMode)
	a.ctxBuilder.SetDisplayName(a.displayName)
	// Preserve Store-backed identity reads across reload; without this,
	// Postgres-mode pods silently fall back to pod-local filesystem.
	// userID must also be re-pinned — the DB store requires a non-empty
	// user_id to scope the SOL/IDENTITY/AGENTS reads, and without it
	// the ContextBuilder's loadFile pass would fail on every shared
	// identity file after a reload (manifest as an "agent without a
	// name/soul" greeting).
	if a.memoryStore != nil {
		a.ctxBuilder.store = a.memoryStore
		a.ctxBuilder.agentID = a.agentID
		a.ctxBuilder.userID = a.ownerUserID
	}
	// Chatter-timezone date line — same re-apply rule as the Store
	// wiring above: the rebuilt ContextBuilder starts with a nil
	// resolver and would silently fall back to server-local time.
	if a.dataStore != nil {
		a.ctxBuilder.SetTimezoneResolver(a.chatterLocation)
	}
}
