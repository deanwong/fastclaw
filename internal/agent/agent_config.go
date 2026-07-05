package agent

import (
	"context"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
)

// HomePath returns the agent's home directory (identity/metadata).
func (a *Agent) HomePath() string {
	return a.homePath
}

// SplitReplies returns the effective per-agent split-reply setting
// — used by the gateway when constructing OutboundMessage so the WeChat
// adapter knows whether to honor SplitMessageMarker. Populated at
// agent boot from the merged config (per-agent override else system
// WeChatCfg.SplitReplies); refreshed on UpdateConfig.
func (a *Agent) SplitReplies() bool {
	return a.splitReplies
}

// RegisteredTools returns the live tool registry projection — name +
// description + source — for the dashboard's Tools tab. Reflects what
// THIS agent currently has loaded: built-ins always, plus any MCP or
// plugin tools attached at boot / hot-reload. Order is stable (builtins
// first, then MCP, then plugin, sorted by name within each group).
//
// Returns the FULL registry. Mode-based filtering happens client-side
// in the dashboard so the operator can see "what would be active in
// chatbot mode" without committing.
func (a *Agent) RegisteredTools() []tools.ToolInfo {
	if a.registry == nil {
		return nil
	}
	return a.registry.RegisteredTools()
}

// chatbotBuiltinAllowlist is the curated set of built-in tools exposed
// to the LLM in chatbot mode. Picked for IM-native companion / customer-
// support / role-play products:
//
//   - image_gen     : self-generated images (registered only if a
//     provider is configured; absence is fine)
//   - tts           : voice messages (same conditional registration)
//   - write_file    : persist USER.md / MEMORY.md when the LLM learns
//     something worth keeping. Routing in
//     systemFileUserID sends USER.md/MEMORY.md to the
//     per-chatter row, so each chatter accrues their
//     own profile / memory. Path resolution rejects
//     arbitrary paths via identityFileBlocked +
//     workspace scoping, so this isn't a general
//     "let the chatbot write anywhere" hole — just
//     the canonical per-chatter notes.
//   - edit_file     : same rationale; preferred over write_file when
//     surgically updating MEMORY.md so the model
//     doesn't accidentally clobber prior entries.
//
// Notably absent: `read_file` / `list_dir` — chatbot mode shouldn't
// browse the filesystem; USER.md / MEMORY.md content is already loaded
// into the system prompt by the bootstrap pass, so read tools would
// only enable poking at things the chatter shouldn't see. apply_patch
// is also out (multi-file batch is agent-mode territory).
//
// Also notably absent: `memory_search`. It scans
// <workspace>/memory/logs/*.jsonl, which chatbot mode never writes —
// so the tool ALWAYS returns "No matching entries found" and the
// model reads that as "I have no memory of you", overriding the
// in-prompt MEMORY.md section it should have trusted. Removing it
// forces the model to rely on the USER.md / MEMORY.md sections
// rendered into the system prompt, which is the only persistence
// path chatbot mode actually exposes.
//
// Notably absent — the `message` tool. The main reply is emitted via
// the LLM's normal `content` channel (the gateway's task callback turns
// that into an OutboundMessage automatically) and multi-bubble output
// uses SplitMessageMarker inline, not tool calls. Letting `message`
// into chatbot mode tempts the LLM into agent-style "I'll send a
// 'thinking...' message first, then my real reply" patterns that look
// jarring in a companion product. Operators who need OOB messaging
// (cron-triggered greetings, multi-recipient broadcasts) should fall
// back to `agent` mode or write a plugin.
//
// Also absent: exec, web_fetch / web_search, scheduling, delegation
// — all agent-loop machinery that doesn't belong in a chat persona's
// voice. Add new built-ins here only when they're universally useful
// for chatbot products; everything else belongs in a plugin.
var chatbotBuiltinAllowlist = []string{
	"image_gen",
	"tts",
	"write_file",
	"edit_file",
	// set_timezone keeps "their local time" right for chat (greetings,
	// "晚安" timing) — chatbots need it as much as full agents do.
	"set_timezone",
}

// builtinAllowForMode returns the built-in tool name allowlist for the
// given prompt mode. Plugin / MCP tools are always included regardless
// — see Registry.DefinitionsForMode. nil means "all built-ins";
// []string{} means "no built-ins"; a non-empty slice means "only these".
func builtinAllowForMode(mode string) []string {
	switch mode {
	case config.PromptModeChatbot:
		return chatbotBuiltinAllowlist
	case config.PromptModeCustomize:
		return []string{} // explicit empty — no built-ins
	default: // agent (or empty/unknown — defaults to agent for back-compat)
		return nil // nil = all built-ins exposed
	}
}

// WorkspacePath returns the agent's working directory for user-facing files.
func (a *Agent) WorkspacePath() string {
	return a.workspacePath
}

// chatterLocation resolves the effective timezone for a chatter via
// scope prefs (chatter pref → agent default → system default). Server-
// local when no relational store is wired or nothing is configured —
// the legacy single-tenant behavior. Passed to the ContextBuilder as
// the tzResolver so the system prompt's date line renders in the
// chatter's wall clock; the cron tool runs the same resolution at
// job-creation time.
func (a *Agent) chatterLocation(chatterUID string) *time.Location {
	if a.dataStore == nil {
		return time.Local
	}
	tz := scope.Timezone(context.Background(), a.dataStore, chatterUID, a.agentID)
	return scope.LoadLocationOrLocal(tz)
}

// UpdateConfig updates the agent's runtime config (model, temperature, etc.)
func (a *Agent) UpdateConfig(rc config.ResolvedAgent) {
	a.model = rc.Model
	a.maxTokens = rc.MaxTokens
	a.contextWindow = rc.ContextWindow
	a.temperature = rc.Temperature
	a.maxToolIterations = resolvedMaxToolIterations(rc.MaxToolIterations)
	a.maxParallelToolCalls = rc.MaxParallelToolCalls
	// Sandbox flags drive the system prompt's "Working Directory" / "home
	// dir" description and the sandbox-capabilities block. Without this
	// propagation an agent that existed before sandbox was enabled keeps
	// telling the LLM its home is the host absolute path, even after the
	// executor itself has been swapped to Docker — model dutifully calls
	// list_dir /Users/idoubi/.fastclaw/agents/<id>/agent and 404s in the
	// container.
	a.ctxBuilder.sandboxEnabled = rc.Sandbox.Enabled
	a.ctxBuilder.sandboxBackend = rc.Sandbox.Backend
	// Propagate per-agent prompt mode updates from dashboard saves.
	// Without this, an operator switching an agent to chatbot mode in
	// the UI would have to restart the binary for the change to take
	// effect. The tool filter follows promptMode automatically via
	// builtinAllowForMode at request time, so no separate hot-reload
	// hook is needed for the tool surface.
	a.promptMode = rc.PromptMode
	a.ctxBuilder.SetPromptMode(rc.PromptMode)
	// Per-agent WeChat split-replies. Nil override = keep whatever the
	// system layer initialized at boot (don't reset to false). Non-nil
	// = authoritative for this agent.
	if rc.SplitReplies != nil {
		a.splitReplies = *rc.SplitReplies
	}
}
