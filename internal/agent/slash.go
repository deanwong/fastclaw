package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

// slashResult holds the result of a slash command.
//
// continuationQueued flags slashes that pushed a follow-up message onto
// bus.Inbound (currently /goal foo and /goal resume). HandleMessage uses
// it to emit a `turn_pending` event instead of `done`, which keeps the
// caller's SSE stream open until the continuation's own `done` arrives —
// so the typing indicator stays visible during the model-thinking gap.
type slashResult struct {
	handled            bool
	reply              string
	continuationQueued bool
}

// handleSlashCommand checks if the message is a slash command and handles it.
func (a *Agent) handleSlashCommand(msg bus.InboundMessage) slashResult {
	text := strings.TrimSpace(msg.Text)
	if !strings.HasPrefix(text, "/") {
		return slashResult{}
	}

	parts := strings.Fields(text)
	cmd := strings.ToLower(parts[0])
	// Strip @botname suffix: /status@mybot → /status
	if idx := strings.Index(cmd, "@"); idx > 0 {
		cmd = cmd[:idx]
	}
	args := parts[1:]

	// Owner/admin gate for write commands. Read-only inspections (/status,
	// /usage, /insights, /help, /version, /start, /whoami) stay open so
	// any group member can self-serve info. Mutators that change the
	// agent's runtime state (model, personality) or the session history
	// (new/reset/undo/retry/compact) are restricted unless the command is
	// explicitly safe for the current peer shape.
	if slashRequiresAdmin(cmd, msg) && !a.isAdminChatter(msg) {
		return slashResult{
			handled: true,
			reply:   fmt.Sprintf("🔒 `%s` 只有 agent owner / admin 能用。让 owner 把你的 platform 用户 ID 加进 agent.json 的 `admins.%s` 里(用 `/whoami` 查自己的 ID)。", cmd, msg.Channel),
		}
	}

	switch cmd {
	case "/start":
		return slashResult{
			handled: true,
			reply:   fmt.Sprintf("👋 Hi! I'm %s, your AI assistant.\n\nJust send me a message to chat. Use /help to see available commands.", a.name),
		}

	case "/new":
		// Clear any goal attached to the OLD session_key — design
		// §6 chose "fresh session = clean state" over "goal follows
		// chat". Runs before the web short-circuit too, so frontend-
		// driven /new also reaps the goal row.
		if a.goalStore != nil {
			oldKey := a.resolveSessionKey(msg)
			a.clearGoalForSession(oldKey)
		}
		if msg.Channel == "web" {
			// For web channel, don't delete the session file — frontend handles new session creation
			return slashResult{handled: true, reply: "__NEW_SESSION__"}
		}
		// Mint a fresh session under the same (channel, account, chat)
		// triple so this conversation thread starts blank but the prior
		// thread is preserved as history. Subsequent inbound messages
		// resolve to the new (max updated_at) row via Manager.Get's
		// active-session lookup.
		a.sessions.OpenNewSession(msg.Channel, msg.AccountID, msg.ChatID)
		return slashResult{handled: true, reply: "🔄 New session started. Previous conversation kept as history."}

	case "/reset":
		if a.goalStore != nil {
			oldKey := a.resolveSessionKey(msg)
			a.clearGoalForSession(oldKey)
		}
		sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
		sess.ResetWithMarker(provider.Message{
			Role:    "system",
			Content: "Session reset",
			Metadata: map[string]any{
				"command": "/reset",
			},
		})
		if msg.Channel == "web" {
			return slashResult{handled: true, reply: "__RESET_SESSION__"}
		}
		return slashResult{handled: true, reply: "🔄 Session reset. Future turns will start with a clean context."}

	case "/retry":
		return a.slashRetry(msg)

	case "/undo":
		return a.slashUndo(msg)

	case "/compact":
		return a.slashCompact(msg)

	case "/status":
		return a.slashStatus(msg)

	case "/usage":
		return a.slashUsage(msg)

	case "/insights":
		days := 7
		if len(args) > 0 {
			fmt.Sscanf(args[0], "%d", &days)
		}
		return a.slashInsights(msg, days)

	case "/personality":
		if len(args) == 0 {
			return a.slashPersonalityList(msg)
		}
		return a.slashPersonalitySet(msg, args[0])

	case "/model":
		if len(args) == 0 {
			return slashResult{handled: true, reply: fmt.Sprintf("Current model: `%s`\n\nUsage: /model <model-name>\nExample: /model gpt-4o-mini", a.model)}
		}
		return a.slashModel(msg, args[0])

	case "/goal":
		return a.slashGoal(msg, args)

	case "/plan":
		return a.slashPlan(msg, args)

	case "/help":
		return slashResult{handled: true, reply: a.slashHelp()}

	case "/version":
		return slashResult{handled: true, reply: fmt.Sprintf("⚡ FastClaw\nAgent: %s\nModel: %s", a.name, a.model)}

	case "/whoami":
		return slashResult{
			handled: true,
			reply: fmt.Sprintf("Channel: `%s`\nYour user ID: `%s`\nSender name: `%s`\n\n(Add this ID to `admins.%s` in the agent config to grant write-slash access.)",
				msg.Channel, msg.UserID, msg.SenderName, msg.Channel),
		}

	default:
		return slashResult{}
	}
}

// writeSlashCommands are the slash commands that mutate the agent's runtime
// state or session history and therefore need the owner/admin gate. Anything
// not in this set is treated as read-only and runs unrestricted.
var writeSlashCommands = map[string]bool{
	"/new":         true,
	"/reset":       true,
	"/undo":        true,
	"/retry":       true,
	"/compact":     true,
	"/model":       true,
	"/personality": true,
}

// isAdminChatter decides whether the chatter is allowed to run a write-mode
// slash command on this channel.
//
// Web / api: the chatter's UserID is the FastClaw user UUID — owner is
// identified by direct equality with the agent's ownerUserID. No
// per-platform allowlist needed.
//
// IM channels (discord, telegram, slack, ...): UserID is normalized at
// the gateway boundary to a FastClaw user id when possible. Explicit
// admins[channel] entries still grant access; when no allowlist is
// configured, fall back to owner equality rather than treating every
// chatter as an admin.
func (a *Agent) isAdminChatter(msg bus.InboundMessage) bool {
	// Web / api carry FastClaw UUIDs directly; owner check is sufficient.
	if msg.Channel == "web" || msg.Channel == "api" {
		return msg.UserID != "" && msg.UserID == a.ownerUserID
	}
	list, ok := a.admins[msg.Channel]
	if !ok || len(list) == 0 {
		return msg.UserID != "" && msg.UserID == a.ownerUserID
	}
	for _, id := range list {
		if id == msg.UserID {
			return true
		}
	}
	return false
}

// slashRetry re-runs the last user message, discarding the last assistant response.
func (a *Agent) slashRetry(msg bus.InboundMessage) slashResult {
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	msgs := sess.GetMessages()

	// Find the last user message
	lastUserIdx := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return slashResult{handled: true, reply: "No previous message to retry."}
	}

	// Save snapshot for undo
	sess.Snapshot()

	// Trim to just before the last user message
	sess.ReplaceMessages(msgs[:lastUserIdx])

	// Re-inject the user message as a new inbound
	lastUserText := msgs[lastUserIdx].Content
	retryMsg := msg
	retryMsg.Text = lastUserText

	// Signal that we want to re-process this message (return not-handled so gateway retries)
	// But we return handled here to avoid double-processing — gateway should re-send
	return slashResult{
		handled: true,
		reply:   fmt.Sprintf("🔁 Retrying: *%s*", truncateSlash(lastUserText, 80)),
	}
}

// slashUndo reverts the last assistant response.
func (a *Agent) slashUndo(msg bus.InboundMessage) slashResult {
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)

	if !sess.HasSnapshot() {
		// No snapshot — try to remove last user+assistant turn manually
		msgs := sess.GetMessages()
		if len(msgs) < 2 {
			return slashResult{handled: true, reply: "Nothing to undo."}
		}
		// Trim trailing assistant messages + the user message before them
		end := len(msgs)
		for end > 0 && msgs[end-1].Role == "assistant" {
			end--
		}
		if end > 0 && msgs[end-1].Role == "user" {
			end--
		}
		sess.ReplaceMessages(msgs[:end])
		return slashResult{handled: true, reply: "↩️ Undid last turn."}
	}

	if sess.Undo() {
		return slashResult{handled: true, reply: "↩️ Undid last action."}
	}
	return slashResult{handled: true, reply: "Nothing to undo."}
}

func (a *Agent) slashCompact(msg bus.InboundMessage) slashResult {
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	sessionMsgs := sess.GetMessages()

	if len(sessionMsgs) == 0 {
		return slashResult{handled: true, reply: "No messages to compact."}
	}

	// A manual /compact always forces at least a prune pass, even when the
	// session is under threshold — the user explicitly asked to reclaim
	// context. budget.Used/Threshold still drive the "did it help" report.
	budget := a.budgetForSession(sess, sessionMsgs)
	result, err := CompactMessages(sessionMsgs, budget.Used, budget.Threshold, a.homePath, a.provider, a.model, true)
	if err != nil {
		return slashResult{handled: true, reply: fmt.Sprintf("Compaction error: %v", err)}
	}
	if result != nil && result.Pruned && len(result.Messages) < len(sessionMsgs) {
		sess.ReplaceMessages(result.Messages)
		after := a.budgetForSession(sess, result.Messages)
		return slashResult{handled: true, reply: fmt.Sprintf(
			"✅ Compacted: %d → %d messages (~%d%% → ~%d%% of context).",
			len(sessionMsgs), len(result.Messages),
			int(budget.Percent*100), int(after.Percent*100),
		)}
	}
	if result != nil && result.Pruned {
		// Pruned in place (same message count, tool results stripped).
		sess.ReplaceMessages(result.Messages)
	}
	return slashResult{handled: true, reply: fmt.Sprintf(
		"Nothing to compact — session is small (~%d%% of context).",
		int(budget.Percent*100),
	)}
}

func (a *Agent) slashStatus(msg bus.InboundMessage) slashResult {
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	sessionMsgs := sess.GetMessages()

	memContent := a.memory.LoadMemory()
	memLines := 0
	if memContent != "" {
		memLines = strings.Count(memContent, "\n") + 1
	}

	soul := a.loadSoulName()

	status := fmt.Sprintf("⚡ FastClaw Status\n"+
		"─────────────────\n"+
		"Agent:       %s\n"+
		"Model:       %s\n"+
		"Personality: %s\n"+
		"Max Tokens:  %d\n"+
		"Temperature: %.1f\n"+
		"Max Iter:    %d\n"+
		"Session Msgs:%d\n"+
		"Memory:      %d lines\n"+
		"Workspace:   %s",
		a.name, a.model, soul,
		a.maxTokens, a.temperature, a.maxToolIterations,
		len(sessionMsgs), memLines, a.homePath,
	)
	return slashResult{handled: true, reply: status}
}

func (a *Agent) slashUsage(msg bus.InboundMessage) slashResult {
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	msgs := sess.GetMessages()

	userTurns, asstTurns, toolTurns := 0, 0, 0
	for _, m := range msgs {
		switch m.Role {
		case "user":
			userTurns++
		case "assistant":
			asstTurns++
		case "tool":
			toolTurns++
		}
	}

	reply := fmt.Sprintf("📊 Session Usage\n"+
		"User turns:      %d\n"+
		"Assistant turns: %d\n"+
		"Tool calls:      %d\n"+
		"Total messages:  %d",
		userTurns, asstTurns, toolTurns, len(msgs),
	)

	// Append cost tracking info from SDK engine
	if a.costTracker != nil {
		stats := a.costTracker.Stats()
		reply += fmt.Sprintf("\n─────────────────\n"+
			"Cost:            %s\n"+
			"Input tokens:    %v\n"+
			"Output tokens:   %v\n"+
			"API duration:    %vms\n"+
			"Tool duration:   %vms",
			a.costTracker.FormatCost(),
			stats["totalInputTokens"],
			stats["totalOutputTokens"],
			stats["totalAPIDurationMs"],
			stats["totalToolDurationMs"],
		)
	}

	return slashResult{handled: true, reply: reply}
}

func (a *Agent) slashInsights(msg bus.InboundMessage, days int) slashResult {
	logDir := filepath.Join(a.homePath, "memory", "logs")
	cutoff := time.Now().AddDate(0, 0, -days)

	files, _ := filepath.Glob(filepath.Join(logDir, "*.jsonl"))
	totalFiles, recentFiles := 0, 0
	for _, f := range files {
		totalFiles++
		info, err := os.Stat(f)
		if err == nil && info.ModTime().After(cutoff) {
			recentFiles++
		}
	}

	reply := fmt.Sprintf("🔍 Insights (last %d days)\n"+
		"─────────────────────────\n"+
		"Log files:       %d total, %d recent\n"+
		"Memory file:     %s\n"+
		"Workspace:       %s\n\n"+
		"Tip: Use /status for session info, /usage for token stats.",
		days, totalFiles, recentFiles,
		func() string {
			info, err := os.Stat(filepath.Join(a.homePath, "MEMORY.md"))
			if err != nil {
				return "not found"
			}
			return fmt.Sprintf("%.1f KB, updated %s", float64(info.Size())/1024, info.ModTime().Format("2006-01-02 15:04"))
		}(),
		a.homePath,
	)
	return slashResult{handled: true, reply: reply}
}

// slashPersonalityList lists available SOUL.md presets.
func (a *Agent) slashPersonalityList(msg bus.InboundMessage) slashResult {
	presets := a.listPersonalities()
	if len(presets) == 0 {
		return slashResult{handled: true, reply: "No personality presets found.\n\nCreate files named SOUL-<name>.md in your workspace to add presets.\nExample: SOUL-assistant.md, SOUL-dev.md"}
	}
	current := a.loadSoulName()
	var sb strings.Builder
	sb.WriteString("🎭 Personalities\n")
	sb.WriteString("─────────────────\n")
	for _, p := range presets {
		if p == current {
			sb.WriteString(fmt.Sprintf("• %s ← current\n", p))
		} else {
			sb.WriteString(fmt.Sprintf("• %s\n", p))
		}
	}
	sb.WriteString("\nUsage: /personality <name>")
	return slashResult{handled: true, reply: sb.String()}
}

// slashPersonalitySet switches the active SOUL.md.
func (a *Agent) slashPersonalitySet(msg bus.InboundMessage, name string) slashResult {
	// Look for SOUL-<name>.md in workspace
	srcPath := filepath.Join(a.homePath, fmt.Sprintf("SOUL-%s.md", name))
	if _, err := os.Stat(srcPath); os.IsNotExist(err) {
		return slashResult{handled: true, reply: fmt.Sprintf("Personality '%s' not found.\nExpected: %s", name, srcPath)}
	}

	data, err := os.ReadFile(srcPath)
	if err != nil {
		return slashResult{handled: true, reply: fmt.Sprintf("Error reading personality: %v", err)}
	}

	destPath := filepath.Join(a.homePath, "SOUL.md")
	if err := os.WriteFile(destPath, data, 0o644); err != nil {
		return slashResult{handled: true, reply: fmt.Sprintf("Error applying personality: %v", err)}
	}

	return slashResult{handled: true, reply: fmt.Sprintf("🎭 Personality set to: **%s**\nSOUL.md updated. Takes effect on the next message.", name)}
}

// slashModel switches the active model for this agent session.
func (a *Agent) slashModel(msg bus.InboundMessage, model string) slashResult {
	old := a.model
	a.model = model
	return slashResult{handled: true, reply: fmt.Sprintf("🤖 Model switched: `%s` → `%s`", old, model)}
}

// listPersonalities finds SOUL-<name>.md files in workspace.
func (a *Agent) listPersonalities() []string {
	pattern := filepath.Join(a.homePath, "SOUL-*.md")
	files, _ := filepath.Glob(pattern)
	var names []string
	for _, f := range files {
		base := filepath.Base(f)
		// SOUL-<name>.md → <name>
		name := strings.TrimPrefix(base, "SOUL-")
		name = strings.TrimSuffix(name, ".md")
		names = append(names, name)
	}
	return names
}

// loadSoulName returns the current personality name (default if standard SOUL.md).
func (a *Agent) loadSoulName() string {
	// Check if current SOUL.md is a known preset
	for _, p := range a.listPersonalities() {
		srcPath := filepath.Join(a.homePath, fmt.Sprintf("SOUL-%s.md", p))
		soulPath := filepath.Join(a.homePath, "SOUL.md")
		srcData, err1 := os.ReadFile(srcPath)
		soulData, err2 := os.ReadFile(soulPath)
		if err1 == nil && err2 == nil && string(srcData) == string(soulData) {
			return p
		}
	}
	return "default"
}

func (a *Agent) slashHelp() string {
	return `⚡ FastClaw Commands

Conversation
  /new, /reset    — Clear session history (self-service in DM)
  /retry          — Re-run last message
  /undo           — Undo last turn

Context
  /compact        — Compress context window
  /status         — Agent status & memory info
  /usage          — Session token/turn stats
  /insights [N]   — Activity insights (last N days, default 7)

Personality & Model
  /personality        — List available personalities
  /personality <name> — Switch personality (SOUL-<name>.md)
  /model <name>       — Switch LLM model

Goal (persistent multi-turn objective)
  /goal <objective> — Create a goal; agent self-continues until done
  /goal             — Show current goal status
  /goal pause       — Pause continuation
  /goal resume      — Resume a paused goal
  /goal clear       — Delete the goal

Plan
  /plan <task>      — Run <task> in plan mode: emit a numbered plan, no tool calls

Info
  /help           — Show this help
  /version        — Show version
  /whoami         — Show your platform user ID

🔒 Write commands are restricted to the agent owner + admins listed in
   agent.json's "admins" field. DM /new and /reset only affect your own
   session and do not require admin. Use /whoami to find your ID.`
}

// slashPlan handles `/plan <task>`: republish the rest of the message
// onto bus.Inbound with planMode=true so the regular HandleMessage path
// routes it into handlePlanMode. Manual replacement for the auto-plan
// heuristic — users opt in explicitly per turn rather than the server
// guessing from message shape.
func (a *Agent) slashPlan(msg bus.InboundMessage, args []string) slashResult {
	task := strings.TrimSpace(strings.Join(args, " "))
	if task == "" {
		return slashResult{handled: true, reply: "Usage: `/plan <task>`"}
	}

	// Clone the inbound msg so routing fields (channel, account, chat,
	// project, user, sender, owner) carry over verbatim. Rewrite only
	// Text and Params — the plan-mode flag is what handlePlanMode keys
	// on (see isPlanMode in loop.go).
	out := msg
	out.Text = task
	params := map[string]any{}
	for k, v := range msg.Params {
		params[k] = v
	}
	params["planMode"] = true
	out.Params = params

	select {
	case a.messageBus.Inbound <- out:
		return slashResult{handled: true, reply: "", continuationQueued: true}
	default:
		return slashResult{handled: true, reply: "Bus full, try again."}
	}
}

func truncateSlash(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
