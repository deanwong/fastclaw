package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codeany-ai/open-agent-sdk-go/costtracker"
	"github.com/google/uuid"

	"github.com/fastclaw-ai/fastclaw/internal/agent/goal"
	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/mcp"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/privacy"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/requestctx"
	"github.com/fastclaw-ai/fastclaw/internal/sandbox"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
	"github.com/fastclaw-ai/fastclaw/internal/turnlifecycle"
	"github.com/fastclaw-ai/fastclaw/internal/usage"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// Agent is the ReAct agent loop.
type Agent struct {
	name                 string
	provider             provider.Provider
	registry             *tools.Registry
	sessions             *session.Manager
	memory               *Memory
	ctxBuilder           *ContextBuilder
	mcpMgr               *mcp.Manager
	hooks                *HookRegistry
	model                string
	maxTokens            int
	contextWindow        int // model's total context size; 0 → DefaultContextWindow
	temperature          float64
	maxToolIterations    int
	maxParallelToolCalls int // 0 = unlimited
	thinking             string
	// promptMode is kept on Agent so ReloadWorkspaceFiles can re-apply it
	// when it rebuilds ctxBuilder — without this, every skill install /
	// dashboard reload silently drops the agent back to agent-mode prompt
	// even after the operator explicitly chose chatbot/customize.
	// PromptMode also drives the per-turn tool filter via
	// builtinAllowForMode below.
	promptMode    string
	homePath      string // agent's home: SOUL.md, sessions, memory, skills
	workspacePath string // working dir where agent creates user files
	homeDir       string // FastClaw root, ~/.fastclaw
	ownerUserID   string // the user that owns this agent (for hook namespacing)
	// admins is the per-channel allowlist of chatters who can run write-
	// mode slash commands (/new /undo /retry /compact /model /personality).
	// Keyed by channel name (e.g. "discord" → ["123...", "456..."]). Empty
	// or absent → no gate, anyone can run the command (legacy default).
	admins          map[string][]string
	skillsCfg       config.SkillsConfig
	globalSkillsCfg config.SkillsCfg
	// extraSkillPacks is the agent's resolved EXTRA skill-pack selection
	// (the reserved "global" pack always loads on top of it), kept so
	// ReloadWorkspaceFiles / refreshSkillsFromStore can re-apply it when
	// they rebuild the SkillsLoader. Populated from rc.ExtraSkillPacks;
	// empty = global only.
	extraSkillPacks []string
	messageBus      *bus.MessageBus
	subAgentSpawner tools.SubAgentSpawner
	ftsStore        *store.FTSStore
	piiScrubEnabled bool
	memoryCfg       config.MemoryCfg
	// splitReplies is the per-agent multi-bubble toggle. Gates the
	// per-turn system-prompt hint that advertises SplitMessageMarker
	// to the LLM (see renderChannelHints) AND stamps
	// OutboundMessage.AllowSplit so the dispatcher splits the reply at
	// the marker before handing each chunk to the channel adapter.
	// Per-agent only — there's no system-level fallback.
	splitReplies bool
	// memoryStore is the optional Store-backed source of identity files
	// (SOUL.md, IDENTITY.md, ...). Kept on the Agent so ReloadWorkspaceFiles
	// can rewire a fresh ContextBuilder to keep reading from the Store
	// instead of silently falling back to pod-local filesystem.
	memoryStore MemoryStore
	// displayName mirrors agents.name (the operator-given name). Stamped
	// on the ContextBuilder for the IDENTITY.md fallback line — kept on
	// Agent too so ReloadWorkspaceFiles can re-apply after rebuilding
	// the ContextBuilder from scratch.
	displayName string
	// dataStore is the full relational Store (when wired by the
	// manager). Used for per-turn durable lookups that can't go through
	// the narrower MemoryStore — currently just the autoPersist gate
	// counting (chatter, agent) user-message rows so the cadence
	// survives daemon restarts / UserSpace invalidations / idle
	// evictions that all reset the in-memory turnCount.
	dataStore store.Store
	// workspaceStore is optional; when set, SkillsLoader hydrates per-agent
	// and global skill dirs from the shared workspace store on every turn
	// so skills uploaded post-boot or on a sibling replica become visible
	// here.
	workspaceStore workspace.Store
	skillsLearner  *SkillsLearner
	turnCount      int
	engine         *sdkEngine
	costTracker    *costtracker.Tracker
	agentID        string
	// meter is the admin-level token meter. Non-nil only when the
	// gateway wires it in via SetMeter at boot — local-only dev runs
	// leave it nil and metering becomes a no-op via meterTokens().
	meter usage.Meter
	// sandboxPool is the per-user (agent + session) sandbox pool. Set
	// once at boot/hot-reload by attachSandboxToAgents; bindSession
	// pulls a session-scoped executor from it at the top of every turn
	// so concurrent sessions of the same agent get isolated containers
	// + isolated /workspace mounts.
	sandboxPool           sandbox.ExecutorPool
	turnLifecycleRegistry turnlifecycle.Registry
	// enterpriseIdentityResolver lazily resolves the current chatter's
	// enterprise identity when a boundary needs it. The result is cached
	// on TurnState, so one request/turn only reads external_identities once.
	enterpriseIdentityResolver tools.EnterpriseIdentityResolver
	unitTokenClient            sandboxTokenClient
	htSkillTokenClient         sandboxTokenClient

	// goalStore is the /goal feature's per-Agent state. Wired by
	// WireGoals; nil on agents whose Manager didn't provide a data
	// store (legacy single-user installs). When nil, the goal tools
	// and hook are simply not registered, so a missing store silently
	// degrades to "feature off" rather than crashing.
	goalStore goal.Store

	// runtimeTracer is the observability tracer for this agent.
	// Defaults to a noop tracer (never nil). Wire it at boot via
	// SetRuntimeTracer after the gateway initialises observability.
	runtimeTracer observability.RuntimeTracer
	// obsCfg is the resolved observability config for this agent.
	// Used to gate capture of payload content (prompts, tool args, etc.)
	// independently of whether tracing is enabled at all.
	obsCfg observability.Config
}

// SetSandboxPool wires the per-(agent,session) executor pool. Called by
// attachSandboxToAgents on boot and by hot-reload's reloadSandbox after
// onboarding flips sandbox on. The pool is consulted by bindSession at
// the start of every chat turn — there's no eager Get at boot anymore
// because session IDs only exist once a chat starts.
//
// Also flips the context builder's sandbox flag so the system prompt's
// "Working Directory" / filesystem-layout description matches reality.
// Without this, an agent whose rc.Sandbox.Enabled=false but who got a
// pool reference (attachSandboxToAgents wires the pool to ALL agents
// once any one of them wants sandbox) ends up with exec routed through
// the container while the prompt still advertises host paths. The two
// states must agree.
func (a *Agent) SetSandboxPool(p sandbox.ExecutorPool) {
	a.sandboxPool = p
	if a.ctxBuilder != nil {
		a.ctxBuilder.sandboxEnabled = p != nil
	}
	// Tell the tool registry sandbox is required so its host-shell exec
	// fallback refuses to run when bindSession can't bind an executor.
	// The two states (system prompt advertising /workspace + /skills,
	// exec actually using sandbox) must agree — without this, a Docker
	// daemon hiccup turns into "sh: python: command not found" on the
	// host instead of a clear "sandbox required but unavailable" error.
	if a.registry != nil {
		a.registry.SetSandboxRequired(p != nil)
	}
}

// bindSession wires per-turn session state into the tool registry: the
// session-scoped sandbox executor (when a pool is configured), the
// workspaceSessionID workspace.Store calls use to namespace artifacts,
// and the (channel, chatID) bus address so deferred-work tools
// (create_cron_job) can stamp it onto persisted rows for later replay.
// Called at the top of HandleMessage / HandleMessageStream before any
// tool runs.
//
// Mutating the shared registry across concurrent chats would race, but
// the current invariant is one chat-in-flight per agent — the gateway
// serializes per-agent turns. Documenting it here in case that changes.
func (a *Agent) bindSession(ctx context.Context, ts *tools.TurnState, channel, chatID, workspaceSessionID, projectID string) *tools.TurnState {
	if ts == nil {
		ts = a.registry.NewTurnState()
	}
	ts.AgentID = a.agentID
	ts.SessionID = workspaceSessionID
	ts.ProjectID = projectID
	ts.WorkspaceMode = a.projectWorkspaceMode(ctx, projectID)
	ts.MessageChannel = channel
	ts.MessageChatID = chatID
	ts.WorkingDir = a.scopeWorkingDir(ctx, projectID, workspaceSessionID)
	if a.sandboxPool == nil {
		return ts
	}
	ctx = tools.WithTurnState(ctx, ts)
	ctx = a.withSandboxProvisionEnv(ctx, workspaceSessionID)
	ctx = sandbox.WithDisabledSkills(ctx, ts.DisabledSkills)
	// Stamp the project's workspace mode so the pool mounts the
	// mode-aware view: shared-mode project sessions cwd into /workspace
	// (project root) instead of /workspace/<sid>. The pool key stays
	// per-session so containers never share shell state.
	ctx = sandbox.WithProjectWorkspaceMode(ctx, a.projectWorkspaceMode(ctx, projectID))
	ex, err := a.sandboxPool.Get(ctx, a.name, projectID, workspaceSessionID)
	if err != nil {
		// Error level (not warn) — when sandbox is required and we
		// can't bind, the next exec call will refuse with the
		// "sandboxRequired but no executor" message; log here so the
		// upstream cause (docker daemon down, image pull failed, …) is
		// captured next to the user-facing error.
		logx.Error(ctx, "sandbox executor unavailable; exec will refuse host fallback",
			"agent", a.name, "session", workspaceSessionID, "error", err)
		return ts
	}
	ts.Executor = ex
	return ts
}

func (a *Agent) registerTurnLifecycle(ctx context.Context, userID, turnID, sessionKey, projectID string, cancel context.CancelFunc) func() {
	reg := a.turnLifecycleRegistry
	if reg == nil {
		reg = turnlifecycle.RegistryFromContext(ctx)
	}
	if reg == nil || cancel == nil || turnID == "" || sessionKey == "" || userID == "" {
		return func() {}
	}
	key := turnlifecycle.Key(userID, a.name, sessionKey)
	reg.Register(key, turnID, func() {
		cancel()
		a.discardSandbox(projectID, sessionKey)
	})
	return func() { reg.Release(key, turnID) }
}

func (a *Agent) discardSandbox(projectID, sessionKey string) {
	if a.sandboxPool == nil {
		return
	}
	if discarder, ok := a.sandboxPool.(interface {
		Discard(agentID, projectID, sessionID string) error
	}); ok {
		_ = discarder.Discard(a.name, projectID, sessionKey)
		return
	}
	_ = a.sandboxPool.Release(a.name, projectID, sessionKey)
}

func (a *Agent) discardSandboxOnDeadline(ctx context.Context, projectID, sessionKey string) {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return
	}
	a.discardSandbox(projectID, sessionKey)
}

func (a *Agent) acquireTurnLease(ctx context.Context, userID, turnID, sessionKey string) (bool, func()) {
	ls, ok := a.dataStore.(store.SessionTurnLeaseStore)
	if !ok || ls == nil || userID == "" || turnID == "" || sessionKey == "" {
		return true, func() {}
	}
	held, err := ls.AcquireSessionTurnLease(ctx, userID, a.name, sessionKey, turnID, turnlifecycle.HolderID(), turnLeaseTTL)
	if err != nil {
		logx.Warn(ctx, "acquire session turn lease failed", "agent", a.name, "session", sessionKey, "error", err)
		return false, func() {}
	}
	if !held {
		logx.Warn(ctx, "session turn lease not acquired", "agent", a.name, "session", sessionKey, "turn", turnID)
		return false, func() {}
	}
	return true, func() {
		_ = ls.ReleaseSessionTurnLease(context.Background(), userID, a.name, sessionKey, turnID, turnlifecycle.HolderID())
	}
}

func (a *Agent) startTurnLeaseHeartbeat(ctx context.Context, userID, turnID, sessionKey, projectID string, cancel context.CancelFunc) func() {
	ls, ok := a.dataStore.(store.SessionTurnLeaseStore)
	if !ok || ls == nil || userID == "" || turnID == "" || sessionKey == "" || cancel == nil {
		return func() {}
	}
	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(turnLeaseHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
				rec, err := ls.RenewSessionTurnLease(heartbeatCtx, userID, a.name, sessionKey, turnID, turnlifecycle.HolderID(), turnLeaseTTL)
				if err != nil {
					logx.Warn(heartbeatCtx, "renew session turn lease failed", "agent", a.name, "session", sessionKey, "turn", turnID, "error", err)
					continue
				}
				if rec.StopRequested {
					logx.Info(heartbeatCtx, "session turn stop observed by lease heartbeat", "agent", a.name, "session", sessionKey, "turn", turnID, "reason", rec.StopReason)
					cancel()
					a.discardSandbox(projectID, sessionKey)
					return
				}
			}
		}
	}()
	return func() {
		stopHeartbeat()
		<-done
	}
}

func turnActiveMessage() string {
	return "Another turn is already running for this session."
}

func requestIDForMessage(msg bus.InboundMessage) string {
	if msg.MessageID != "" {
		return msg.MessageID
	}
	return uuid.NewString()
}

func newTurnID() string {
	return uuid.NewString()
}

const (
	turnLeaseTTL               = 90 * time.Second
	turnLeaseHeartbeatInterval = 10 * time.Second
)

func (a *Agent) bindRequestLogContext(ctx context.Context, msg bus.InboundMessage, chatterUID, turnID, sessionID string) (context.Context, string) {
	requestID := requestIDForMessage(msg)
	return requestctx.WithMeta(ctx, requestctx.Meta{
		RequestID: requestID,
		TurnID:    turnID,
		AgentID:   a.agentID,
		AgentName: a.name,
		Channel:   msg.Channel,
		ChatID:    msg.ChatID,
		Chatter:   chatterUID,
		ProjectID: msg.ProjectID,
		SessionID: sessionID,
	}), requestID
}

func (a *Agent) scopeWorkingDir(ctx context.Context, projectID, sessionID string) string {
	if a.workspaceStore != nil {
		if scoper, ok := a.workspaceStore.(workspace.LocalScoper); ok {
			// Mode-aware scope: in shared mode a project session collapses
			// onto the project root (WriteScope drops the SessionID), so
			// the host working dir is projects/<pid>/ and every session
			// lands in the same files. Isolated mode keeps the private
			// projects/<pid>/<sid>/ subdir.
			scope := workspace.ResolveWorkspace(a.agentID, projectID, sessionID, a.projectWorkspaceMode(ctx, projectID)).WriteScope
			if dir, ok := scoper.LocalScopeDir(a.agentID, scope.ProjectID, scope.SessionID); ok && dir != "" {
				return dir
			}
		}
	}
	return a.workspacePath
}

// projectWorkspaceMode resolves a project's workspace mode for the
// current chatter. Returns "" for loose (non-project) chats, which the
// resolver treats as the isolated default. A project row that can't be
// read falls back to isolated_sessions so a transient store error never
// silently flips a session onto a shared layout.
func (a *Agent) projectWorkspaceMode(ctx context.Context, projectID string) string {
	if projectID == "" || a.dataStore == nil {
		return ""
	}
	userID := sandbox.UserIDFromContext(ctx)
	if userID == "" {
		userID = a.ownerUserID
	}
	p, err := a.dataStore.GetProject(ctx, userID, a.agentID, projectID)
	if err != nil || p == nil || p.WorkspaceMode == "" {
		return store.ProjectWorkspaceModeIsolatedSessions
	}
	return p.WorkspaceMode
}

// NewAgent creates a new Agent from a resolved config.
func NewAgent(rc config.ResolvedAgent, prov provider.Provider, mb *bus.MessageBus, homeDir string) *Agent {
	return NewAgentWithSkillsCfg(rc, prov, mb, homeDir, config.SkillsCfg{})
}

// NewAgentWithFullCfg creates a new Agent with full config support (memory, privacy, skills learner).
func NewAgentWithFullCfg(rc config.ResolvedAgent, prov provider.Provider, mb *bus.MessageBus, homeDir string, fullCfg *config.Config) *Agent {
	ag := NewAgentWithSkillsCfg(rc, prov, mb, homeDir, fullCfg.Skills)
	ag.memoryCfg = fullCfg.Memory
	ag.piiScrubEnabled = fullCfg.Privacy.PIIScrubbing.Enabled
	// splitReplies is plumbed inside NewAgentWithSkillsCfg so foreign-
	// attached agents also pick up the toggle; don't re-stamp here.

	// Set up FTS store if configured
	if fullCfg.Memory.FTS.Enabled {
		dbPath := fullCfg.Memory.FTS.DBPath
		if dbPath == "" {
			dbPath = rc.Home + "/memory/fts.db"
		}
		if fts, err := store.NewFTSStore(dbPath); err == nil {
			if err := fts.Init(); err == nil {
				ag.ftsStore = fts
				slog.Info("FTS5 search enabled", "agent", rc.ID, "db", dbPath)
			} else {
				slog.Warn("FTS5 init failed, falling back to file scan", "error", err)
			}
		} else {
			slog.Warn("FTS5 store open failed, falling back to file scan", "error", err)
		}
	}

	// Set up skills learner if configured
	if fullCfg.SkillsLearner.Enabled {
		model := fullCfg.SkillsLearner.Model
		if model == "" {
			model = rc.Model
		}
		learnerLoader := NewSkillsLoaderWithGlobal(homeDir, rc.Home, "", rc.Skills, fullCfg.Skills).
			WithExtraPacks(rc.ExtraSkillPacks)
		learnerLoader.agentID = rc.ID
		ag.skillsLearner = NewSkillsLearner(rc.Home, prov, model, learnerLoader.AllSkillDirs()...)
		if fullCfg.SkillsLearner.MinToolCalls > 0 {
			ag.skillsLearner.minToolCalls = fullCfg.SkillsLearner.MinToolCalls
		}
	}

	// Set memory auto-persist defaults
	if ag.memoryCfg.AutoPersist.EveryNTurns == 0 {
		ag.memoryCfg.AutoPersist.EveryNTurns = 5
	}

	return ag
}

func resolvedMaxToolIterations(value int) int {
	if value > 0 {
		return value
	}
	return 40
}

// NewAgentWithSkillsCfg creates a new Agent with global skills config for env injection.
func NewAgentWithSkillsCfg(rc config.ResolvedAgent, prov provider.Provider, mb *bus.MessageBus, homeDir string, globalSkillsCfg config.SkillsCfg) *Agent {
	workspace := rc.Workspace
	if workspace == "" {
		// Fallback for callers (tests, legacy configs) that don't populate
		// Workspace — use the agent's home as a single-dir fallback.
		workspace = rc.Home
	}
	// Ensure the workspace dir exists so the first write_file doesn't fail.
	if workspace != "" {
		_ = os.MkdirAll(workspace, 0o755)
	}

	memory := NewMemory(rc.Home)
	registry := tools.NewRegistry(rc.Home, workspace)
	// message tool is re-registered AFTER the Agent struct is built (see
	// below) so its outbound-side closure can read agent.splitReplies
	// at send time. The registerBuiltins pass inside NewRegistry already
	// stamped a placeholder; tools.RegisterMessage replaces it.
	tools.RegisterMemorySearch(registry, rc.Home)
	tools.RegisterWebFetch(registry)

	// Load skills with OpenClaw compatibility. We can't hydrate from OSS
	// here — the Agent isn't constructed yet and the manager hasn't wired
	// workspaceStore. The manager will call ReloadWorkspaceFiles after
	// wiring to refresh the summary with OSS-hosted skills, and runOnce
	// re-hydrates on every turn to pick up later uploads.
	loader := NewSkillsLoaderWithGlobal(homeDir, rc.Home, "", rc.Skills, globalSkillsCfg).
		WithExtraPacks(rc.ExtraSkillPacks)
	loader.agentID = rc.ID
	skills := loader.LoadSkills()
	skillsSummary := loader.BuildSkillsSummary(skills)

	// Set up skill env injection for exec tool. Pass an sbCfg carrying
	// just the Enabled flag so the host-mode closure (used until
	// bindSession swaps in a sandboxed executor on session start) knows
	// sandbox was REQUIRED for this agent — without that signal an
	// executor-pool failure would silently fall through to /bin/sh on the
	// host, defeating the security boundary the user asked for.
	skillDirs := loader.AllSkillDirs()
	tools.RegisterLoadSkillWithDisabled(registry, skillDirs, loader.DisabledSkills())
	var sbCfg *tools.SandboxConfig
	if rc.Sandbox.Enabled {
		sbCfg = &tools.SandboxConfig{Enabled: true}
	}
	tools.RegisterExecWithSkillEnv(registry, sbCfg, loader.SkillEnvVars, skillDirs)

	if len(skills) > 0 {
		slog.Info("loaded skills", "agent", rc.ID, "count", len(skills))
	}

	// Set up hooks with logging
	hooks := NewHookRegistry()
	hooks.Register(BeforeModelCall, LoggingHook())
	hooks.Register(AfterModelCall, LoggingHook())
	hooks.Register(BeforeToolCall, LoggingHook())
	hooks.Register(AfterToolCall, LoggingHook())

	eng := newSDKEngine(rc.ID)
	maxToolIterations := resolvedMaxToolIterations(rc.MaxToolIterations)

	ag := &Agent{
		name:                 rc.ID,
		provider:             prov,
		registry:             registry,
		sessions:             session.NewManager(rc.Home + "/sessions"),
		memory:               memory,
		ctxBuilder:           newContextBuilderWithSandbox(rc.Home, workspace, memory, skillsSummary, rc.Thinking, rc.Sandbox.Enabled, rc.Sandbox.Backend, rc.PromptMode),
		hooks:                hooks,
		model:                rc.Model,
		maxTokens:            rc.MaxTokens,
		contextWindow:        rc.ContextWindow,
		temperature:          rc.Temperature,
		maxToolIterations:    maxToolIterations,
		maxParallelToolCalls: rc.MaxParallelToolCalls,
		thinking:             rc.Thinking,
		promptMode:           rc.PromptMode,
		homePath:             rc.Home,
		workspacePath:        workspace,
		homeDir:              homeDir,
		admins:               rc.Admins,
		skillsCfg:            rc.Skills,
		globalSkillsCfg:      globalSkillsCfg,
		extraSkillPacks:      rc.ExtraSkillPacks,
		messageBus:           mb,
		engine:               eng,
		costTracker:          eng.costTracker,
	}

	// Multi-bubble split-replies: per-agent only — system-level toggle
	// was removed since "every agent splits the same way" is rarely
	// what an operator wants for a deployment running multiple personas.
	// nil override = off (default); non-nil = explicit value. Plumbed at
	// this layer (not just NewAgentWithFullCfg) so foreign-attached
	// agents — chatters reaching an agent they don't own via a channel
	// binding — also pick up the toggle. Without this the wechat
	// dispatcher hint never reaches the LLM for non-owner chatters and
	// the model falls back to markdown `---` separators that render as
	// one bubble.
	if rc.SplitReplies != nil {
		ag.splitReplies = *rc.SplitReplies
	}
	// Stamp the operator-given display name onto the context builder
	// so an empty IDENTITY.md doesn't leak the base-model identity
	// ("I am Claude") through to chatters — the system prompt's
	// identity-fallback line uses this. Also keep on the Agent so
	// ReloadWorkspaceFiles (which rebuilds the ContextBuilder from
	// scratch) can re-apply it instead of losing the value.
	ag.displayName = rc.DisplayName
	ag.ctxBuilder.SetDisplayName(rc.DisplayName)
	// Auto-persist memory toggle — per-agent override. The manager
	// today only ever calls NewAgentWithSkillsCfg (not the unused
	// NewAgentWithFullCfg), which means the system/user `memory`
	// configs row is effectively dead in production — per-agent
	// agents.defaults.autoPersist is the only working path. Set
	// EveryNTurns default here too so the modulo check at the
	// runPostTurn site doesn't panic when an operator enables
	// AutoPersist without specifying a cadence.
	if rc.AutoPersist != nil {
		ag.memoryCfg.AutoPersist.Enabled = *rc.AutoPersist
	}
	if ag.memoryCfg.AutoPersist.EveryNTurns == 0 {
		ag.memoryCfg.AutoPersist.EveryNTurns = 5
	}

	// message tool — registered HERE (post-Agent) so the closure can read
	// ag.splitReplies at every send. Per-agent setting can flip at
	// runtime (UpdateConfig); the getter pulls the current value each
	// time rather than capturing a stale snapshot.
	tools.RegisterMessage(registry, mb, func() bool { return ag.splitReplies })
	tools.RegisterSkillInstall(registry, filepath.Join(rc.Home, "skills"), ag.ReloadWorkspaceFiles)

	// delegate_task lets the parent agent fan a bounded subtask out to a
	// fresh sub-agent context (own iteration budget, isolated messages).
	// Registered after ag is built because the tool callback closes over
	// ag.RunSubagent — couldn't wire it inside RegisterExecWithSkillEnv's
	// pre-Agent block. Self-disables when runner is nil.
	tools.RegisterDelegateTask(registry, ag)

	// Connect MCP servers and register their tools
	if len(rc.MCPServers) > 0 {
		mcpMgr := mcp.NewManagerWithWorkcodeResolver(rc.MCPServers, ag.mcpWorkcodeForContext)
		ag.mcpMgr = mcpMgr

		for _, td := range mcpMgr.ToolDefs() {
			toolName := td.Name
			ag.registry.Register(toolName, td.Description, td.InputSchema,
				func(ctx context.Context, args json.RawMessage) (string, error) {
					return mcpMgr.CallTool(ctx, toolName, args)
				},
			)
		}

		if mcpMgr.HasTools() {
			slog.Info("registered MCP tools", "agent", rc.ID)
		}
	}

	return ag
}

func newContextBuilderWithThinking(home string, memory *Memory, skillsSummary string, thinking string) *ContextBuilder {
	cb := NewContextBuilder(home, memory, skillsSummary)
	if thinking != "" {
		cb.SetThinking(thinking)
	}
	return cb
}

func newContextBuilderWithSandbox(home, workspace string, memory *Memory, skillsSummary string, thinking string, sandboxEnabled bool, sandboxBackend string, promptMode string) *ContextBuilder {
	cb := newContextBuilderWithThinking(home, memory, skillsSummary, thinking)
	cb.SetWorkspace(workspace)
	cb.sandboxEnabled = sandboxEnabled
	cb.sandboxBackend = sandboxBackend
	cb.SetPromptMode(promptMode)
	return cb
}

// Name returns the agent's name.
func (a *Agent) Name() string {
	return a.name
}

// home returns the agent's home (metadata) directory path.
func (a *Agent) home() string {
	return a.homePath
}

// SetGroupContext configures group chat awareness for this agent's system prompt.
func (a *Agent) SetGroupContext(gc *GroupContext) {
	a.ctxBuilder.SetGroupContext(gc)
}

// InjectGroupMessage appends a message from another bot into the session history
// without triggering an LLM call. This gives the agent awareness of what other
// bots said in the group chat.
//
// The `\[name\]:` prefix escapes the brackets so the web UI's CommonMark
// renderer doesn't read short single-token messages (e.g. `[idoubi]: hello`)
// as a link reference definition and silently swallow them. The LLM still
// reads it as a bracketed sender label — the backslash escapes are well-
// understood markdown source.
func (a *Agent) InjectGroupMessage(ctx context.Context, msg bus.InboundMessage) {
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	label := msg.SenderName
	if label == "" {
		label = "Bot"
	}
	content := fmt.Sprintf("\\[%s\\]: %s", label, msg.Text)
	sess.Append(provider.Message{
		Role:     "user",
		Content:  content,
		Metadata: senderMetadata(msg),
	})
}

// SetSubAgentSpawner sets the sub-agent spawner for the spawn_subagent tool.
func (a *Agent) SetSubAgentSpawner(spawner tools.SubAgentSpawner) {
	a.subAgentSpawner = spawner
	tools.RegisterSubAgent(a.registry, spawner, a.name)
}

// ToolRegistry returns the agent's tool registry for external registration.
func (a *Agent) ToolRegistry() *tools.Registry {
	return a.registry
}

// SetOwnerUserID tags this agent with the owning user ID. The value is
// propagated into every HookContext so plugins like mem0 can namespace
// data per user.
func (a *Agent) SetOwnerUserID(uid string) {
	a.ownerUserID = uid
}

// OwnerUserID returns the agent's owning user ID — the user that
// created / owns this agent. Exposed so callers that mint records
// on the user's behalf (e.g. /goal slash) can stamp ownership
// without reaching into agent internals.
func (a *Agent) OwnerUserID() string { return a.ownerUserID }

// SetMeter wires the admin token meter onto this agent. Called by the
// gateway at boot / hot-reload so every Chat call lands a RecordTokens
// invocation. Nil is fine — meterTokens() is a no-op when unset.
func (a *Agent) SetMeter(m usage.Meter) { a.meter = m }

// SetRuntimeTracer wires the observability tracer onto this agent.
// Must be called before the first HandleMessage when tracing is desired.
// Passing nil is safe — it installs a noop tracer.
func (a *Agent) SetRuntimeTracer(t observability.RuntimeTracer) {
	if t == nil {
		a.runtimeTracer = observability.NewNoopTracer()
		return
	}
	a.runtimeTracer = t
}

// runtimeTracerOrNoop returns the agent's tracer, initialising to noop
// if it hasn't been set. This lazy init keeps the zero value safe.
func (a *Agent) runtimeTracerOrNoop() observability.RuntimeTracer {
	if a.runtimeTracer == nil {
		a.runtimeTracer = observability.NewNoopTracer()
	}
	return a.runtimeTracer
}

// effectiveContextWindow returns the model's context window, falling back
// to config.DefaultContextWindow when the model wasn't catalogued (0).
func (a *Agent) effectiveContextWindow() int {
	if a.contextWindow > 0 {
		return a.contextWindow
	}
	return config.DefaultContextWindow
}

// meterTokens records one Chat call's token counts. Safe to call with
// zero usage (still bumps request_count). Errors are logged but never
// propagated — metering must not break the chat path. The agent's
// configured model string carries the provider prefix when a per-agent
// override is set; we split it so the meter stores provider and model
// in their own columns rather than mashing them together.
func (a *Agent) meterTokens(ctx context.Context, sess *session.Session, u provider.Usage) {
	// Cache the real input-token count on the session regardless of whether
	// admin metering is wired — the context-budget UI reads it as the
	// ground-truth current context size. Ignores zero (provider didn't
	// report usage) so a good value isn't wiped.
	if sess != nil {
		// True prompt size = uncached input + cached-read + cache-creation.
		// Providers that cache (OpenAI-compat, DeepSeek, …) report only the
		// UNCACHED remainder in InputTokens and move the reused history into
		// CacheReadTokens; feeding InputTokens alone would make the context
		// ring collapse to just this turn's new tokens on every cached turn.
		// Anthropic (no cache_control) leaves the cache fields at 0, so the
		// sum equals InputTokens there. See openaiUsageToProvider.
		promptTokens := u.InputTokens + u.CacheReadTokens + u.CacheCreationTokens
		sess.SetLastInputTokens(promptTokens)
		// Push the fresh budget to the UI ring. This is the exact context
		// size the model just saw, so it's the most accurate update point.
		// Zero-usage responses skip (SetLastInputTokens ignored them, so the
		// budget would be stale/estimated anyway).
		if promptTokens > 0 {
			emitContextStatus(ctx, ComputeBudget(promptTokens, a.effectiveContextWindow()), false, 0, 0)
		}
	}
	if a.meter == nil {
		return
	}
	prov, mdl := provider.SplitProviderModel(a.model)
	err := a.meter.RecordTokens(ctx, a.ownerUserID, a.agentID, sess.Key(), prov, mdl,
		usage.Tokens{
			Input:         u.InputTokens,
			Output:        u.OutputTokens,
			CacheRead:     u.CacheReadTokens,
			CacheCreation: u.CacheCreationTokens,
		})
	if err != nil {
		logx.Warn(ctx, "meter record failed", "agent", a.name, "error", err)
	}
}

// streamChatToResponse is a drop-in replacement for provider.Chat that
// pipes text chunks to the chat-event channel in real time via
// content_delta events. The web UI subscriber appends each delta to
// the in-flight assistant bubble so users see the answer materialize
// token-by-token instead of waiting for the whole ReAct loop to
// finish.
//
// Tool-calls / thinking / RawAssistant / Usage are extracted from the
// final (Done=true) chunk so the returned *provider.Response matches
// what provider.Chat would have produced — the caller's downstream
// logic (HasToolCalls check, session.Append with thinking, meterTokens)
// doesn't have to change.
//
// Use this at every site that previously called provider.Chat in the
// HandleMessage path. Providers that don't actually stream still work
// — they just deliver one big chunk on Done.
func (a *Agent) streamChatToResponse(ctx context.Context, messages []provider.Message, tools []provider.Tool) (*provider.Response, error) {
	ctx = a.contextWithProviderWorkcodeResolver(ctx)
	sr, err := a.provider.ChatStream(ctx, messages, tools, a.model, a.maxTokens, a.temperature)
	if err != nil {
		return nil, err
	}
	var (
		contentBuilder strings.Builder
		toolCalls      []provider.ToolCall
		thinking       string
		thinkingSig    string
		rawAssistant   json.RawMessage
		streamUsage    provider.Usage
		finishReason   string
		dsmlFilter     streamDSMLFilter
	)
	for {
		chunk, ok := sr.Next()
		if !ok {
			break
		}
		if chunk.Content != "" {
			contentBuilder.WriteString(chunk.Content)
			// Push the incremental delta. Filter out leaked DSML /
			// function_calls XML blocks (DeepSeek-flash and similar
			// models echo their tool invocations as raw markup alongside
			// the structured tool_calls field — without filtering this
			// appears in the chat UI during streaming). The full
			// resp.Content is unaffected; maybeRecoverToolCalls cleans
			// it at turn end.
			if safe := dsmlFilter.Feed(chunk.Content); safe != "" {
				appendTurnOutput(ctx, safe)
				emitEvent(ctx, ChatEvent{
					Type: "content_delta",
					Data: map[string]any{"delta": safe},
				})
			}
		}
		if chunk.Done {
			toolCalls = chunk.ToolCalls
			if chunk.Thinking != "" {
				thinking = chunk.Thinking
			}
			if chunk.ThinkingSignature != "" {
				thinkingSig = chunk.ThinkingSignature
			}
			if len(chunk.RawAssistant) > 0 {
				rawAssistant = chunk.RawAssistant
			}
			if chunk.Usage.InputTokens > 0 || chunk.Usage.OutputTokens > 0 ||
				chunk.Usage.CacheReadTokens > 0 || chunk.Usage.CacheCreationTokens > 0 {
				streamUsage = chunk.Usage
			}
			if chunk.FinishReason != "" {
				finishReason = chunk.FinishReason
			}
		}
	}
	if err := sr.Err(); err != nil {
		return nil, err
	}
	// Flush any content the DSML filter held back (e.g. a '<' at the
	// very end of the stream that never completed a tag).
	if residue := dsmlFilter.Flush(); residue != "" {
		appendTurnOutput(ctx, residue)
		emitEvent(ctx, ChatEvent{
			Type: "content_delta",
			Data: map[string]any{"delta": residue},
		})
	}
	// Mirror what AnthropicProvider.parseSSE does when no
	// RawAssistant was emitted but we still captured thinking text:
	// pack {thinking, signature} as a thinking content-block so the
	// next turn replays it correctly to extended-thinking models.
	if len(rawAssistant) == 0 && thinking != "" {
		if raw, err := json.Marshal(map[string]string{
			"type":      "thinking",
			"thinking":  thinking,
			"signature": thinkingSig,
		}); err == nil {
			rawAssistant = raw
		}
	}
	resp := &provider.Response{
		Content:      contentBuilder.String(),
		ToolCalls:    toolCalls,
		Thinking:     thinking,
		Usage:        streamUsage,
		RawAssistant: rawAssistant,
		FinishReason: finishReason,
	}
	a.maybeRecoverToolCalls(resp)
	return resp, nil
}

// HookRegistry returns the agent's hook registry for external hook registration.
func (a *Agent) HookRegistry() *HookRegistry {
	return a.hooks
}

// WireGoals turns the /goal feature on for this Agent. Side effects:
//
//   - Stash the store on the agent.
//   - Register the AfterModelCall token-accounting hook (folds
//     Response.Usage into the active goal, flips budget_limited on
//     exhaust).
//   - Register the model-callable update_goal tool.
//   - Register a PostTurn hook that, when allowed, fires the next
//     continuation synchronously.
//
// Must be called after SetOwnerUserID so the registered tool and
// hook carry the right owner. Called by manager.buildAgent when a
// data store is available; nil store turns the feature off cleanly.
func (a *Agent) WireGoals(st goal.Store) {
	if st == nil {
		return
	}
	a.goalStore = st

	if hook := NewTokenAccountingHook(st, a.messageBus, a.name); hook != nil {
		a.hooks.Register(AfterModelCall, hook)
	}
	tools.RegisterGoalTools(a.registry, st, a.name)

	// Trigger continuation only at turn boundaries (PostTurn), not
	// mid-turn from AfterToolCall. AfterToolCall publishing
	// optimistically while a turn is still running opens a window
	// where the next continuation lands in bus.Inbound before a
	// concurrent /goal pause can; PostTurn closes that window.
	//
	// PostTurn fires for every source — we accept user (a real reply
	// or a /goal resume) and goal_context (chain the loop). Other
	// sources (cron, heartbeat, sub-agent) must NOT auto-continue or
	// we'd loop. The budget_limit wrap-up arrives as goal_context too,
	// but TryFireContinuation re-reads the goal status and bails on
	// non-Active goals, so a wrap-up turn doesn't cause a chain.
	a.hooks.Register(PostTurn, a.goalTriggerHook(allowedContinuationSources))
}

// allowedContinuationSources is the whitelist of bus sources that
// may auto-fire the next continuation from a PostTurn hook. User
// turns start / resume the loop; goal_context turns chain it.
var allowedContinuationSources = map[string]bool{
	bus.SourceUser:        true,
	bus.SourceGoalContext: true,
}

// goalTriggerHook builds a HookFunc that fires the next continuation
// for the in-flight session, when all gates pass.
func (a *Agent) goalTriggerHook(allowed map[string]bool) HookFunc {
	return func(ctx context.Context, hc *HookContext) {
		if !allowed[hc.Source] {
			return
		}
		if hc.IsPlanMode {
			return
		}
		if hc.GoalSessionKey == "" {
			return
		}
		if a.goalStore == nil {
			return
		}
		goal.TryFireContinuation(ctx, a.goalStore, a.messageBus, a.name, hc.GoalSessionKey)
	}
}

// sessionHasActiveGoal reports whether the session this inbound is
// for has a goal in Active state. Used as a hard precedence rule
// over auto-plan-mode: an active goal is an autonomous loop; plan-mode
// is a "wait for human approval" gate. The two cannot coexist on the
// same turn without breaking the goal's autonomy guarantee.
//
// Best-effort: a store error or missing session returns false. One
// indexed read per inbound turn — cheap enough to skip caching.
func (a *Agent) sessionHasActiveGoal(ctx context.Context, msg bus.InboundMessage) bool {
	if a.goalStore == nil || a.sessions == nil {
		return false
	}
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	if sess == nil {
		return false
	}
	g, err := a.goalStore.GetGoalBySession(ctx, a.name, sess.SessionKey())
	if err != nil || g == nil {
		return false
	}
	return g.Status == goal.StatusActive
}

// RegisterWebSearchChain exposes the web_search tool to this agent using a
// provider chain (primary + fallbacks). Pass nil to skip — the tool won't
// appear in the agent's tool list, so the model can't try to call it.
func (a *Agent) RegisterWebSearchChain(chain *toolproviders.Chain) {
	if a.enterpriseIdentityResolver != nil {
		tools.RegisterWebSearchChainWithEnterpriseIdentityResolver(a.registry, chain, a.enterpriseIdentityResolver)
		return
	}
	tools.RegisterWebSearchChain(a.registry, chain)
}

func (a *Agent) RegisterWebSearchChainWithWorkcodeResolver(resolve tools.WorkcodeResolver) {
	a.enterpriseIdentityResolver = func(ctx context.Context, userID string) (tools.EnterpriseIdentityContext, error) {
		if resolve == nil {
			return tools.EnterpriseIdentityContext{}, nil
		}
		workcode, err := resolve(ctx, userID)
		if err != nil {
			return tools.EnterpriseIdentityContext{}, err
		}
		workcode = strings.TrimSpace(workcode)
		return tools.EnterpriseIdentityContext{Resolved: true, Found: workcode != "", Provider: "corp_gateway", ExternalID: workcode}, nil
	}
}

func (a *Agent) RegisterWebSearchChainWithEnterpriseIdentityResolver(resolve tools.EnterpriseIdentityResolver) {
	a.enterpriseIdentityResolver = resolve
}

// RegisterImageGenChain exposes the image_gen tool to this agent.
func (a *Agent) RegisterImageGenChain(chain *toolproviders.Chain) {
	tools.RegisterImageGenChain(a.registry, chain)
}

// RegisterWebFetchChain swaps the agent's web_fetch backend for a
// provider chain (e.g. direct → jina → firecrawl). Pass nil to keep the
// legacy direct-only fetcher already wired during agent construction.
func (a *Agent) RegisterWebFetchChain(chain *toolproviders.Chain) {
	tools.RegisterWebFetchChain(a.registry, chain)
}

// RegisterTTSChain exposes the tts tool to this agent.
func (a *Agent) RegisterTTSChain(chain *toolproviders.Chain) {
	tools.RegisterTTSChain(a.registry, chain)
}

// Sessions returns the session manager for this agent.
func (a *Agent) Sessions() *session.Manager {
	return a.sessions
}

// Model returns the agent's model name.
func (a *Agent) Model() string {
	return a.model
}

// CostTracker returns the agent's cost tracker for usage/billing queries.
func (a *Agent) CostTracker() *costtracker.Tracker {
	return a.costTracker
}

// filepathDir is a tiny inline helper to dodge importing path/filepath
// just for one Dir() call in this single function.
func filepathDir(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

// renderClientParams turns the per-request `params` blob the API
// caller submitted into a system message that nudges the LLM to
// honor those values when calling tools. Returns "" when params is
// empty so we don't add a noise message every turn.
//
// Why a system message and not a binding into tool args:
//
//	v1 trades determinism for simplicity. Apps don't know which
//	tools the agent has — they just send a flat key/value blob, and
//	the agent owner's system prompt tells the LLM what to do with
//	each known key. LLMs are reliable at copying JSON-shaped values
//	verbatim into tool calls (the failure mode is "ignored", not
//	"corrupted"); a stronger forcing layer is a v2 problem.
//
// Output shape: a `## Client Parameters` section with the JSON
// pretty-printed in a fenced block, plus a one-liner reminding the
// model these are constraints. The header + fence are deliberate —
// LLMs honor structured params framed as a separate document
// section much more reliably than as inline prose.
func renderClientParams(params map[string]any) string {
	if len(params) == 0 {
		return ""
	}
	blob, err := json.MarshalIndent(params, "", "  ")
	if err != nil {
		return ""
	}
	// Minimal by design — one fact, no behavioural prose. Earlier
	// versions tried to nudge the model with "treat as constraints" /
	// "don't shell out" / "look at the skills section" and each one
	// opened a new literal-misread surface (the model treated `model`
	// as a directive to call that API, refused outright "no skill
	// matches", or did `ls Skills/` looking for a directory). How to
	// pick a tool / skill is the agent's regular job, fully covered
	// by the system prompt's skills section and any per-agent SOUL.md.
	// The only thing the system has to say here is "here is the data
	// the client sent" — anything more is noise.
	return "## Client Parameters\n\n" +
		"The user's client app submitted these parameters alongside " +
		"the message. Forward them to whichever tool / skill you call.\n\n" +
		"```json\n" + string(blob) + "\n```"
}

// stripSenderPrefix removes the leading "\[name\]: " (or unescaped
// "[name]: ") attribution wrapper that the agent loop injects on
// IM-routed user turns. Used by the web history rendering so the
// nickname can be surfaced via dedicated metadata and the bubble body
// no longer double-shows "[idoubi]: hello" alongside an avatar header.
// Returns the original string when no prefix matches.
func stripSenderPrefix(text, senderName string) string {
	if senderName == "" {
		return text
	}
	for _, p := range []string{
		"\\[" + senderName + "\\]: ",
		"[" + senderName + "]: ",
	} {
		if strings.HasPrefix(text, p) {
			return text[len(p):]
		}
	}
	return text
}

func attachedFilesFromMessage(m provider.Message) []map[string]any {
	seen := make(map[string]bool)
	var out []map[string]any
	addFromText := func(text string) {
		for {
			const prefix = "[Attached: "
			i := strings.Index(text, prefix)
			if i < 0 {
				return
			}
			text = text[i+len(prefix):]
			j := strings.IndexByte(text, ']')
			if j < 0 {
				return
			}
			path := strings.TrimSpace(text[:j])
			text = text[j+1:]
			if path == "" || seen[path] {
				continue
			}
			seen[path] = true
			name := path
			if k := strings.LastIndex(name, "/"); k >= 0 {
				name = name[k+1:]
			}
			item := map[string]any{
				"name":    name,
				"path":    path,
				"isImage": isImageAttachmentPath(path),
			}
			out = append(out, item)
		}
	}
	addFromText(m.Content)
	for _, p := range m.ContentParts {
		if p.Type == "text" && p.Text != "" {
			addFromText(p.Text)
		}
	}
	return out
}

func isImageAttachmentPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".apng", ".avif", ".gif", ".jpg", ".jpeg", ".png", ".svg", ".webp", ".bmp":
		return true
	default:
		return false
	}
}

// logSystemPromptFingerprint emits one structured line per turn that
// proves what the LLM was *actually* told about skills. The refresh
// log up the call stack only proves the loader produced N skills; this
// confirms they survived the BuildSystemPromptAs assembly into the
// system message we're about to ship. Used to chase the "group chat
// doesn't see skills" report — diff this line between a DM turn and a
// group turn for the same agent and the divergence point becomes
// obvious.
func (a *Agent) logSystemPromptFingerprint(ctx context.Context, channel, chatID, userID, prompt string) {
	skillCount := strings.Count(prompt, "<skill name=")
	hasFeishu := strings.Contains(prompt, "feedback-to-feishu")
	// Per-chatter file presence — sized so we can tell at a glance
	// whether the chatter's USER.md / MEMORY.md actually reached the
	// model this turn. Zero on either means the section was omitted
	// (no row, empty content, or chatterUID didn't resolve). Match
	// against the canonical section header text used in context.go;
	// keep this in sync with that file or the diagnostic goes dark.
	hasUserMD := strings.Contains(prompt, "<current_chatter_profile")
	hasMemorySection := strings.Contains(prompt, "<chatter_long_term_memory")
	hasSoul := strings.Contains(prompt, "# SOUL.md")
	hasIdentity := strings.Contains(prompt, "# IDENTITY.md")
	// "Remembering things across conversations" is the chatbot-mode
	// instruction block telling the LLM it CAN persist via write_file.
	// If chatbot mode is misconfigured / not applied, this string
	// won't be in the prompt and the model defaults to "I have no
	// memory" reflexive replies.
	hasPersistenceInstr := strings.Contains(prompt, "Remembering things across conversations")
	mode := a.promptMode
	if mode == "" {
		mode = config.PromptModeAgent
	}
	logx.Info(ctx, "system prompt assembled",
		"agent", a.name, "channel", channel, "chat_id", chatID, "user", userID,
		"mode", mode,
		"bytes", len(prompt),
		"skill_blocks", skillCount,
		"has_user_md", hasUserMD,
		"has_memory", hasMemorySection,
		"has_soul", hasSoul,
		"has_identity", hasIdentity,
		"has_persistence_instr", hasPersistenceInstr,
		"has_feedback_to_feishu", hasFeishu)
}

// renderChatbotPersistenceReminder returns a terse imperative system
// message reminding the LLM that in chatbot mode it has write_file /
// edit_file available and MUST use them to persist chatter info.
//
// Why a per-turn reminder rather than relying on the big "Remembering
// things across conversations" block in the chatbotInfo prompt:
// Sonnet 4.x in chatbot mode (no other tools, simple persona) reverts
// to a strong training prior of "I am an AI without persistent
// memory" — observed lying to chatters with phrasings like
// "跨对话我没有记忆" even when the system prompt explicitly grants
// the capability. Putting a short, imperative reminder right before
// the user turn buys recency weight that outranks the training
// prior in practice.
//
// userMD / memoryMD are the CURRENT contents of those files (the same
// data that's already in the system prompt under <current_chatter_profile>
// / <chatter_long_term_memory>). We inline them again here for two
// reasons: 1) recency weight — they're now the very last system message
// before the user turn, so the model can't miss them; 2) Sonnet was
// observed reading the earlier system-prompt copies as schema docs
// rather than chatter facts and denying knowledge in fresh sessions
// even with "Name: 狗子" present. Double-rendering is wasted tokens
// but observably wins.
//
// Empty for non-chatbot modes (no tool surface mismatch there).
func renderChatbotPersistenceReminder(mode, displayName, userMD, memoryMD string) string {
	if mode != config.PromptModeChatbot {
		return ""
	}
	var sb strings.Builder

	// Identity reinforcement. Sonnet 4.x ignores "Your name is X" lines
	// in the middle of the system prompt and reverts to "I am Claude"
	// for "你是谁" / "who are you" questions. Putting the identity in
	// the per-turn reminder (last system message before the user turn)
	// + framing it as a violation-warning seems to be what's required
	// to override the training prior in practice.
	if displayName != "" {
		sb.WriteString("## Your identity (per-turn anchor)\n\n")
		sb.WriteString(fmt.Sprintf("In this runtime you ARE **%s**. When a chatter asks \"你是谁\" / \"who are you\", introduce yourself as **%s** — never \"Claude\" or \"AI 助手\" / \"AI assistant\". Saying \"我是 Claude\" / \"I am Claude\" is a role violation; do not do it. IDENTITY.md / SOUL.md below may add personality / role detail on top of this name, but the name itself is %s.\n\n", displayName, displayName, displayName))
	}

	sb.WriteString("## Chatter context (load-bearing — re-read every turn)\n\n")

	if strings.TrimSpace(userMD) != "" {
		sb.WriteString("These are facts about the person you're talking to RIGHT NOW (from USER.md you've persisted). Quote them verbatim when asked \"我是谁\" / \"你记得我吗\":\n\n")
		sb.WriteString("```\n")
		sb.WriteString(strings.TrimSpace(userMD))
		sb.WriteString("\n```\n\n")
	} else {
		sb.WriteString("USER.md is empty — you do not yet know who this chatter is. When they share their name / role / preferences, you MUST call write_file('USER.md', ...) in the SAME turn so the next conversation has them.\n\n")
	}

	if strings.TrimSpace(memoryMD) != "" {
		sb.WriteString("Long-term facts you've recorded about this chatter (from MEMORY.md):\n\n")
		sb.WriteString("```\n")
		sb.WriteString(strings.TrimSpace(memoryMD))
		sb.WriteString("\n```\n\n")
	}

	sb.WriteString("## Persistence rules\n\n")
	sb.WriteString("- You have `write_file` and `edit_file` in your tools — USE them whenever you learn something worth remembering.\n")
	sb.WriteString("- Identity (name, role, preferences, location, what to call them) → `write_file('USER.md', ...)` or `edit_file('USER.md', ...)`. ALWAYS USER.md. Never MEMORY.md for these.\n")
	sb.WriteString("- Recurring topics / decisions / project facts to hold across sessions → `MEMORY.md`.\n")
	sb.WriteString("- **If MEMORY.md already contains identity-shaped content** (e.g. \"关于<name>\" with name / role / preferences mixed in), that's a prior mistake — when the chatter shares an identity update, MIGRATE the identity bits out of MEMORY.md into USER.md (write USER.md with the consolidated profile, then edit_file MEMORY.md to remove the identity bullets that just moved). Don't perpetuate the wrong structure by tacking on more identity in MEMORY.md.\n")
	sb.WriteString("- NEVER say \"我记住了\" / \"I'll remember\" without actually calling the tool. The text is a lie; the tool call is the truth.\n")
	sb.WriteString("- NEVER say \"我没有跨对话记忆\" / \"I have no cross-session memory\" — that is FALSE; USER.md and MEMORY.md persist forever once you write them.\n")
	sb.WriteString("- When asked \"你记住我了吗\" / \"我是谁\", READ the USER.md block above this message. If it has content, the answer is yes — quote the name. If it's empty, the answer is \"not yet — tell me\" and then write whatever they say.")

	return sb.String()
}

// isPlanMode reports whether the inbound message asked for plan-only
// output (no tool calls, just a numbered plan the user reviews before
// authorizing real work). Truthy values: bool true, string "true"/"1",
// any non-zero number. The frontend posts `params: {planMode: true}`.
func isPlanMode(params map[string]any) bool {
	v, ok := params["planMode"]
	if !ok {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "1"
	case float64:
		return t != 0
	case int:
		return t != 0
	}
	return false
}

// planModeNudge is the system message we prepend on plan-mode turns.
// Spells out the contract: tools are server-side disabled THIS turn so
// don't attempt them; they WILL be available on the next turn when the
// user says "go" — so reference tool names by name in the plan when a
// step needs one. Earlier drafts only said "tools are disabled" without
// the "but they exist for execution" half, and the model dutifully
// wrote plans that didn't reference any tools (including delegate_task,
// which is exactly the tool we wrote to make these plans work). The
// model also gets a tool catalog injected as a separate system message
// so it has the full surface to reference, not just whatever it
// remembers from the global system prompt.
func planModeNudge() string {
	return "# PLAN MODE — output a plan only\n\n" +
		"The user has switched on plan mode for this message. They want " +
		"to see what you intend to do BEFORE any real work happens.\n\n" +
		"Tools are DISABLED for this response only — do not attempt to call " +
		"any tool, it will fail. They WILL be available on the next turn " +
		"when the user replies (the available set is listed in the tool " +
		"catalog system message). Reference tool names by name in the " +
		"plan so the execution turn knows what you intend to invoke at " +
		"each step.\n\n" +
		"For multi-chunk fan-out work (find N leads in K categories, " +
		"summarize each of M docs, draft P emails, etc.) explicitly plan " +
		"to use `delegate_task` and write out the per-call task scope. " +
		"That's the only way the execution turn stays inside its " +
		"iteration budget; trying to do all of it directly will burn the " +
		"cap on exploration and never reach synthesis.\n\n" +
		"Your VERY FIRST execution action (next turn) should be " +
		"`write_file('todo.md', <plan as - [ ] items>)` so the user sees " +
		"a live progress panel as you work. Mention this in the plan as " +
		"an explicit Step 0 (or fold it into Step 1) — the UI requires " +
		"the file to render anything.\n\n" +
		"Output a numbered plan with 3-7 steps. Each step is one or two " +
		"sentences describing the action plus the tool you'll use, e.g. " +
		"\"Step 3: Use `delegate_task` to find 10 solo insurance agents in " +
		"the US Sun Belt — owner-operated, mobile-phone preferred. " +
		"Expected output: a markdown table.\". Group related micro-" +
		"actions into a single step — a plan is a roadmap, not a " +
		"transcript.\n\n" +
		"End with exactly one line: \"Reply with 'go' to execute, or " +
		"tell me what to change.\"\n\n" +
		"Do not start the work. Do not apologize for needing a plan. " +
		"Just the plan."
}

// buildToolCatalogForPlan builds a compact "what tools are available
// for the execution turn" reference, injected as its own system message
// during plan mode. We pass tools=nil to the LLM in plan mode so the
// model can't accidentally call any — but that also means the model
// can't *see* the tool registry at all, which empirically caused it to
// write plans that omitted delegate_task entirely (it didn't know the
// tool existed). The catalog brings that knowledge back as plain text
// without surfacing a callable schema.
//
// Format: name + first-sentence summary, one per line. Truncate long
// descriptions hard — the model only needs enough to decide whether
// the tool fits a plan step, not enough to construct the call.
func buildToolCatalogForPlan(toolDefs []provider.Tool) string {
	if len(toolDefs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Tool catalog (reference only — tools are disabled THIS turn, available next turn)\n\n")
	b.WriteString("When your plan needs one of these, name it explicitly in the relevant step.\n\n")
	for _, t := range toolDefs {
		name := t.Function.Name
		desc := strings.TrimSpace(t.Function.Description)
		// First sentence only — keep the catalog scannable. Fall back to
		// the first 160 chars if no period is found (some tool descs are
		// run-on paragraphs).
		if idx := strings.IndexAny(desc, ".\n"); idx > 0 && idx < 200 {
			desc = strings.TrimSpace(desc[:idx])
		} else if len(desc) > 200 {
			desc = strings.TrimSpace(desc[:200]) + "…"
		}
		fmt.Fprintf(&b, "- `%s` — %s\n", name, desc)
	}
	return b.String()
}

// handlePlanMode is the single-shot plan-only path: store the user
// message, ask the model for a plan with tools disabled, persist + emit
// the response with planMode metadata so the UI can badge the bubble.
// No iteration loop, no cap, no tool execution. On the next turn (sent
// without the planMode flag) the regular HandleMessage path executes
// against the full session including this plan.
func (a *Agent) handlePlanMode(ctx context.Context, msg bus.InboundMessage) string {
	chatterUID := a.chatterUserID(msg)
	ctx = sandbox.WithUserID(ctx, chatterUID)
	ctx = store.WithChatterUserID(ctx, chatterUID)
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	// Session.ctx() builds its OWN context from session-held fields
	// rather than inheriting the caller's ctx — without binding the
	// chatter onto sess itself, the WithChatterUserID we just stamped
	// above never reaches AppendSessionMessage / SaveSession and the
	// chatter_user_id column stays empty.
	sess.SetChatter(chatterUID)
	sess.SetTurnID(store.TurnIDFromContext(ctx))
	// Steering during plan drafting: plan mode has no ReAct loop to drain
	// into, so a mid-draft steer is parked in history and answered on
	// the user's next turn — which matches the plan-mode contract
	// (review the plan, then reply to execute).
	planTurnID := store.TurnIDFromContext(ctx)
	sess.BeginTurn()
	defer a.flushLeftoverSteer(ctx, sess, planTurnID)
	defer padOrphanToolResults(ctx, sess, planTurnID)

	// Mirror the regular path's user-message construction so multimodal
	// + IM-bridge payloads (PhotoURL / PhotoURLs) land in session
	// history the same way they would on a non-plan turn.
	userMsg := buildUserMessage(msg)
	sess.Append(userMsg)

	if a.provider == nil {
		noProviderMsg := "Agent is not configured with a usable LLM provider. Check that cfg.Providers contains the prefix referenced by model `" + a.model + "`."
		appendAndEmitTerminatedTurn(ctx, sess, noProviderMsg, TurnTerminationReasonProviderMissing, noProviderMsg, nil)
		return noProviderMsg
	}

	systemPrompt := a.ctxBuilder.
		WithWorkspace(a.scopeWorkingDir(ctx, msg.ProjectID, sess.SessionKey())).
		BuildSystemPromptAs(chatterUID, a.memory.WithUserID(chatterUID))
	a.logSystemPromptFingerprint(ctx, msg.Channel, msg.ChatID, chatterUID, systemPrompt)
	// Tool catalog injection: plan mode passes tools=nil to the LLM so
	// it can't accidentally call anything, but that also hides the
	// registry from the planning model. Without this, plans were written
	// as if delegate_task / web_search / camoufox-cli didn't exist —
	// which defeated the whole point of having Plan mode set up fan-out
	// work for the execution turn.
	toolDefs := a.registry.DefinitionsForMode(builtinAllowForMode(a.promptMode))
	catalog := buildToolCatalogForPlan(toolDefs)
	messages := []provider.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "system", Content: planModeNudge()},
	}
	if catalog != "" {
		messages = append(messages, provider.Message{Role: "system", Content: catalog})
	}
	messages = append(messages, sess.GetMessages()...)
	if a.piiScrubEnabled {
		messages = privacy.ScrubMessages(messages)
	}

	resp, err := a.streamChatToResponse(ctx, messages, nil)
	if err != nil {
		logx.Error(ctx, "plan-mode chat failed", "agent", a.name, "error", err)
		reason, terminationContent, terminationMessage := terminationForModelError(ctx, err, "Sorry, I couldn't draft the plan — the LLM call failed.")
		appendAndEmitTerminatedTurn(ctx, sess, terminationContent, reason, terminationMessage, nil)
		if reason == TurnTerminationReasonContextTimeout {
			return terminationContent
		}
		content := "Sorry, I couldn't draft the plan — the LLM call failed."
		return content
	}
	a.meterTokens(ctx, sess, resp.Usage)

	planMeta := map[string]any{"planMode": true}
	sess.Append(provider.Message{
		Role:         "assistant",
		Content:      resp.Content,
		Thinking:     resp.Thinking,
		Metadata:     planMeta,
		Timestamp:    time.Now().UnixMilli(),
		RawAssistant: resp.RawAssistant,
	})
	emitEvent(ctx, ChatEvent{Type: "content", Data: map[string]any{
		"content":  resp.Content,
		"metadata": planMeta,
	}})
	emitEvent(ctx, ChatEvent{Type: "done"})
	return resp.Content
}

// appendSteer folds drained steer messages into the running turn: each
// is persisted to the session, added to the live LLM message slice, and
// echoed as a "steer" event so the web UI renders it as a user bubble
// (persisted → late-join backfill + seq-dedup work for free).
func (a *Agent) appendSteer(ctx context.Context, sess *session.Session, messages []provider.Message, steer []provider.Message) []provider.Message {
	for _, sm := range steer {
		sess.Append(sm)
		messages = append(messages, sm)
		emitEvent(ctx, ChatEvent{Type: "steer", Data: map[string]any{"content": sm.Content}})
		logx.Info(ctx, "steer message folded into running turn", "agent", a.name)
	}
	return messages
}

// flushLeftoverSteer handles the end-of-turn race: a steer accepted by
// PushSteerIfActive after the loop's last drain but before the turn was
// declared done (realistically only the max-iteration synthesis call,
// an errored turn, or a sub-millisecond window — the between-rounds and
// pre-done drains cover every normal path). It's persisted to history
// so it isn't lost and rides the next turn's context; we deliberately
// do NOT re-run a hidden turn for it (kept simple + avoids the
// IM-has-no-reply asymmetry of a recursive redispatch).
func (a *Agent) flushLeftoverSteer(ctx context.Context, sess *session.Session, turnID string) {
	leftover := sess.EndTurn()
	for _, m := range leftover {
		sess.AppendForTurn(turnID, m)
	}
	if len(leftover) > 0 {
		logx.Warn(ctx, "steer arrived at end of turn; parked in history for the next turn",
			"agent", a.name, "count", len(leftover))
	}
}

func goalSessionKeyFromContext(ctx context.Context) string {
	if ts := tools.TurnStateFromContext(ctx); ts != nil {
		return ts.GoalSessionKey
	}
	return ""
}

// truncateObsText limits text to maxRunes runes for Langfuse observation
// input/output fields. Adds "…[truncated]" when truncation occurs.
func truncateObsText(text string, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes]) + "…[truncated]"
}

// isFailedToolResult is the agent loop's heuristic for "this tool
// returned nothing useful". Used both to populate the per-turn failure
// map (so a later identical call can be refused up front) and to drive
// the consecutive-failed-rounds short-circuit. We deliberately stay
// conservative — empty exec output is legit for many shell commands —
// and only flag the high-signal patterns: tool error, HTTP 4xx/5xx,
// or the `[Analyze the error above…]` envelope our wrapper appends to
// upstream failures.
func isFailedToolResult(err error, content string) bool {
	if err != nil {
		return true
	}
	c := strings.TrimSpace(content)
	if strings.HasPrefix(c, "HTTP 4") || strings.HasPrefix(c, "HTTP 5") {
		return true
	}
	if strings.Contains(c, "[Analyze the error above and try a different approach.]") {
		return true
	}
	return false
}

func toolFailureSummary(err error, content string) string {
	if err != nil {
		if summary := err.Error(); summary != "" && summary != "<nil>" {
			return summary
		}
	}
	return firstNonEmptyLine(content)
}

// firstNonEmptyLine returns the first non-empty line of s, trimmed
// and capped at 120 chars. Used to make a stash-friendly summary of a
// tool result when err.Error() is empty. (Named distinctly from
// skills.firstLine to avoid the duplicate declaration.)
func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > 120 {
			return line[:120] + "…"
		}
		return line
	}
	return ""
}

// padOrphanToolResults walks the session and appends a synthetic
// tool_result for any tool_use id from the latest assistant message that
// doesn't already have a matching tool_result. Earlier rounds aren't
// scanned — once the loop has moved past them they're already
// well-formed, otherwise the previous turn's API call would have failed.
//
// Triggered by HandleMessage's defer so a client-side Stop (or any other
// premature exit) can't leave the conversation in a state where the next
// turn's API call gets a 400 for orphan tool_use ids and the UI keeps
// spinning a "Running tools" indicator that will never resolve.
func padOrphanToolResults(ctx context.Context, sess *session.Session, turnID string) {
	msgs := sess.GetMessages()
	// Walk back to the latest assistant message; if it has no tool_calls
	// or all tool_calls already have results after it, nothing to do.
	lastAssistantIdx := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" && len(msgs[i].ToolCalls) > 0 {
			lastAssistantIdx = i
			break
		}
	}
	if lastAssistantIdx < 0 {
		return
	}
	resolved := make(map[string]bool)
	for _, m := range msgs[lastAssistantIdx+1:] {
		if m.Role == "tool" && m.ToolCallID != "" {
			resolved[m.ToolCallID] = true
		}
	}
	for _, tc := range msgs[lastAssistantIdx].ToolCalls {
		if resolved[tc.ID] {
			continue
		}
		logx.Warn(ctx, "padding orphan tool_use with stopped result",
			"toolCallID", tc.ID, "tool", tc.Function.Name)
		sess.AppendForTurn(turnID, provider.Message{
			Role:       "tool",
			ToolCallID: tc.ID,
			Name:       tc.Function.Name,
			Content:    "(stopped — execution was interrupted before the tool returned)",
		})
	}
}

// msg is the InboundMessage that drove this turn — its (channel, account,
// chat, project) plus Source ride along on the HookContext so PostTurn
// hooks can route to session-scoped state and tell user-driven turns
// apart from runtime-originated ones (cron, heartbeat, sub-agent, goal
// continuation).
//
// chatterMem is the chatter-scoped Memory built at the top of the turn —
// auto-persist writes the extracted facts back through it so a visitor
// on a public agent accrues their *own* MEMORY.md / USER.md, not the
// owner's. nil falls back to the agent-scoped Memory (legacy behavior).
//
// Streaming (HandleMessageStream) and non-streaming (HandleMessage) both
// fire this. The streaming path calls it from inside the background
// goroutine that drains the SSE stream, after the final assistant
// message has been appended to the session — i.e. after the user's
// reply is fully on-record.
func (a *Agent) runPostTurn(ctx context.Context, msg bus.InboundMessage, messages []provider.Message, toolCallCount int, chatterMem *Memory) {
	if chatterMem == nil {
		chatterMem = a.memory
	}
	a.turnCount++

	// Observability: post_turn span.
	_, postSpan := a.runtimeTracerOrNoop().StartChild(ctx, observability.SpanPostTurn, map[string]any{
		observability.AttrFCToolCallCount: toolCallCount,
	})
	defer postSpan.End(nil)

	hc := &HookContext{
		AgentName:      a.name,
		Point:          PostTurn,
		Messages:       messages,
		TurnCount:      a.turnCount,
		ToolCallCount:  toolCallCount,
		Workspace:      a.homePath,
		UserID:         a.ownerUserID,
		Channel:        msg.Channel,
		AccountID:      msg.AccountID,
		ChatID:         msg.ChatID,
		Source:         msg.Source,
		GoalSessionKey: goalSessionKeyFromContext(ctx),
		IsPlanMode:     isPlanMode(msg.Params),
		ChatterMemory:  chatterMem,
	}

	a.runFTSIndexerPostTurnHook(ctx, hc)
	a.hooks.Run(ctx, hc)
	a.runAutoPersistPostTurnHook(ctx, hc)
	a.runSkillsLearnerPostTurnHook(ctx, hc)
}

// extractToolMeta strips a FC_META prefix (if present) from a tool result and
// returns the remaining content plus the parsed metadata. Today the only
// signal is whether exec ran in a sandbox. Keeping the helper shared so all
// tool-result handoff paths emit the same shape to the frontend.
func extractToolMeta(result string) (string, map[string]any) {
	if strings.HasPrefix(result, tools.MetaSandboxPrefix) {
		return strings.TrimPrefix(result, tools.MetaSandboxPrefix), map[string]any{"sandbox": true}
	}
	return result, nil
}

// stringStream creates a StreamReader that yields a single string.
func (a *Agent) stringStream(text string) *provider.StreamReader {
	ch := make(chan provider.StreamChunk, 2)
	go func() {
		ch <- provider.StreamChunk{Content: text, Done: true}
		close(ch)
	}()
	return provider.NewStreamReader(ch)
}

// chatterUserID picks the per-message chatter identity, falling back
// to the agent owner when the inbound message doesn't carry one
// (legacy channels, system-injected events, …). This is what we use
// as the per-user skills bucket key and the sandbox bind-mount target,
// so two different chatters of the same agent each see their own
// personal skill set and write installs into their own host dir.
func (a *Agent) chatterUserID(msg bus.InboundMessage) string {
	if msg.UserID != "" {
		return msg.UserID
	}
	return a.ownerUserID
}
