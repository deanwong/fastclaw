package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/agent/sandboxtokens"
	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/turnlifecycle"
	"github.com/fastclaw-ai/fastclaw/internal/usage"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// providerForAgent picks an LLM provider for a single agent. Resolution:
//
//  1. Parse `rc.Model` as "<providerKey>/<modelId>".
//  2. Look up `rc.Providers[providerKey]`. `Providers` is the merged view
//     (global ← agent.json), so agent-exclusive providers shadow global
//     ones with the same key.
//  3. Fall back to the shared provider (the one the Manager/UserSpace
//     picked from global defaults) so old deployments without per-agent
//     providers keep working.
//
// This is what makes per-agent credentials real at runtime — each agent
// builds its own provider.Provider from its own API key+base, not the
// user-space-wide one.
func providerForAgent(rc config.ResolvedAgent, shared provider.Provider) provider.Provider {
	parts := strings.SplitN(rc.Model, "/", 2)
	if len(parts) == 2 {
		if pc, ok := rc.Providers[parts[0]]; ok && pc.APIKey != "" {
			return provider.NewProviderForConfig(parts[0], pc)
		}
	}
	return shared
}

// ManagerOption configures optional Manager behavior.
type ManagerOption func(*managerOpts)

type managerOpts struct {
	sessionStore          session.SessionStore
	memoryStore           MemoryStore
	workspaceStore        workspace.Store
	archiveRestorer       session.ArchiveRestorer
	archiveAutoRestore    *bool
	dataStore             store.Store
	turnLifecycleRegistry turnlifecycle.Registry
	meter                 usage.Meter
	userID                string
	globalSkillsCfg       config.SkillsCfg
	unitTokenCfg          config.UnitTokenCfg
	htSkillTokenCfg       config.HTSkillTokenCfg
	runtimeTracer         observability.RuntimeTracer
	obsCfg                observability.Config
}

func WithSessionStore(st session.SessionStore) ManagerOption {
	return func(o *managerOpts) { o.sessionStore = st }
}

func WithMemoryStore(st MemoryStore) ManagerOption {
	return func(o *managerOpts) { o.memoryStore = st }
}

// WithUserID tags every agent the Manager loads with the owning user, so
// store-backed Memory + Session calls scope rows by user_id. UserSpace
// passes the resolved user; local-mode gateway uses config.DefaultUserID.
func WithUserID(userID string) ManagerOption {
	return func(o *managerOpts) { o.userID = userID }
}

// WithWorkspaceStore installs a durable blob store on every agent's tool
// registry so file operations (write_file / read_file / list_dir) land in
// shared storage instead of pod-local filesystem.
func WithWorkspaceStore(ws workspace.Store) ManagerOption {
	return func(o *managerOpts) { o.workspaceStore = ws }
}

func WithSessionArchiveRestorer(restorer session.ArchiveRestorer) ManagerOption {
	return func(o *managerOpts) { o.archiveRestorer = restorer }
}

func WithSessionArchiveAutoRestoreOnAccess(enabled bool) ManagerOption {
	return func(o *managerOpts) { o.archiveAutoRestore = &enabled }
}

// WithDataStore exposes the platform's relational store to agents. The
// cron tool needs it to persist scheduled jobs that the cron.Scheduler
// later picks up; without it create_cron_job is omitted from the
// agent's tool list and time-bound requests fall back to natural-
// language reminders in HEARTBEAT.md (which only get a lazy 30-minute
// review and are wrong for short-fuse reminders).
func WithDataStore(st store.Store) ManagerOption {
	return func(o *managerOpts) { o.dataStore = st }
}

func WithTurnLifecycleRegistry(reg turnlifecycle.Registry) ManagerOption {
	return func(o *managerOpts) { o.turnLifecycleRegistry = reg }
}

// WithMeter installs the admin-level token meter on every agent so each
// provider.Chat / ChatStream call records into token_usage_daily. Omit
// to disable metering (tests, single-user dev runs).
func WithMeter(m usage.Meter) ManagerOption {
	return func(o *managerOpts) { o.meter = m }
}

// WithGlobalSkillsCfg propagates cfg.Skills (entries + agentEntries
// holding skill apiKey/env per skill or per (agent,skill)) into agents
// the manager constructs. Without this, buildAgent → NewAgent passes a
// zero-value SkillsCfg and SkillsLoader.SkillEnvVars sees empty
// entries — every skill runs without its configured FAL_KEY /
// REPLICATE_API_TOKEN regardless of what's saved in the DB.
func WithGlobalSkillsCfg(cfg config.SkillsCfg) ManagerOption {
	return func(o *managerOpts) { o.globalSkillsCfg = cfg }
}

// WithUnitTokenCfg enables optional getUnitToken injection before sandbox
// provisioning.
func WithUnitTokenCfg(cfg config.UnitTokenCfg) ManagerOption {
	return func(o *managerOpts) { o.unitTokenCfg = cfg }
}

// WithHTSkillTokenCfg enables optional HTSKILL token injection before sandbox
// provisioning.
func WithHTSkillTokenCfg(cfg config.HTSkillTokenCfg) ManagerOption {
	return func(o *managerOpts) { o.htSkillTokenCfg = cfg }
}

// WithRuntimeTracer installs the observability tracer on every agent the
// manager constructs. The tracer is also used to wrap each agent's
// provider with an ObservedProvider so LLM generation spans are emitted.
func WithRuntimeTracer(t observability.RuntimeTracer, cfg observability.Config) ManagerOption {
	return func(o *managerOpts) {
		o.runtimeTracer = t
		o.obsCfg = cfg
	}
}

// Manager loads and manages all agent instances.
type Manager struct {
	agents       map[string]*Agent
	defaultAgent *Agent
	// opts is retained so AddAgent (hot-reload after onboard / agent
	// create) can apply the same store wiring the constructor did.
	// Without this the freshly-added agent's tool registry never gets
	// SetSystemFileStore, so read_file falls through to host FS and
	// 404s on identity files (SOUL/IDENTITY/...) that live only in DB.
	opts managerOpts
	uid  string
}

// NewManager creates agents from resolved configs.
func NewManager(resolved []config.ResolvedAgent, prov provider.Provider, mb *bus.MessageBus, opts ...ManagerOption) (*Manager, error) {
	m := &Manager{
		agents: make(map[string]*Agent),
	}
	for _, o := range opts {
		o(&m.opts)
	}

	if _, err := config.HomeDir(); err != nil {
		return nil, err
	}

	m.uid = m.opts.userID
	if m.uid == "" {
		return nil, fmt.Errorf("agent.NewManager: WithUserID is required")
	}
	for _, rc := range resolved {
		ag := m.buildAgent(rc, prov, mb)
		m.agents[rc.ID] = ag

		logx.Info(context.Background(), "loaded agent",
			"id", rc.ID,
			"model", rc.Model,
			"agent_home", rc.Home,
			"workspace_scope_root", resolvedWorkspaceScopeRoot(rc, m.opts.workspaceStore),
		)
	}

	// If only one agent, make it the default
	if len(m.agents) == 1 {
		for _, ag := range m.agents {
			m.defaultAgent = ag
		}
	}

	return m, nil
}

// resolvedWorkspaceScopeRoot returns the local workspace store root advertised
// in logs. DirectFS exposes the authoritative on-disk scope through LocalScoper;
// legacy backends fall back to the resolved workspace path from config, then to
// the agent home.
func resolvedWorkspaceScopeRoot(rc config.ResolvedAgent, ws workspace.Store) string {
	if ws != nil {
		if scoper, ok := ws.(workspace.LocalScoper); ok {
			if dir, ok := scoper.LocalScopeDir(rc.ID, "", ""); ok && dir != "" {
				return dir
			}
		}
	}
	if rc.Workspace != "" {
		return rc.Workspace
	}
	return rc.Home
}

// buildAgent constructs an Agent and wires every store the Manager
// was configured with. Shared between NewManager's bootstrap loop and
// AddAgent's hot-reload path so a freshly-onboarded agent picks up the
// same DB-backed identity / memory / workspace plumbing.
func (m *Manager) buildAgent(rc config.ResolvedAgent, prov provider.Provider, mb *bus.MessageBus) *Agent {
	homeDir, _ := config.HomeDir()
	// Pass the global SkillsCfg through so SkillsLoader sees the
	// admin-UI-configured per-skill apiKey + env (and the per-agent
	// override map). Plain NewAgent constructs the loader with a
	// zero-value SkillsCfg, which is why FAL_KEY / REPLICATE_API_TOKEN
	// were never reaching the sandbox.
	rawProv := providerForAgent(rc, prov)

	// Wrap provider with observability decorator when tracing is enabled.
	var instrumentedProv provider.Provider = rawProv
	if m.opts.runtimeTracer != nil && m.opts.runtimeTracer.Enabled() {
		_, model := provider.SplitProviderModel(rc.Model)
		provKey, _ := func() (string, string) {
			parts := strings.SplitN(rc.Model, "/", 2)
			if len(parts) == 2 {
				return parts[0], parts[1]
			}
			return "", rc.Model
		}()
		instrumentedProv = observability.WrapProvider(rawProv, m.opts.runtimeTracer, observability.ProviderAgentMeta{
			AgentID:     rc.ID,
			AgentName:   rc.ID,
			Model:       model,
			ProviderKey: provKey,
		}, m.opts.obsCfg)
	}

	ag := NewAgentWithSkillsCfg(rc, instrumentedProv, mb, homeDir, m.opts.globalSkillsCfg)
	ag.SetOwnerUserID(m.uid)
	if client, err := sandboxtokens.NewUnitClient(m.opts.unitTokenCfg); err != nil {
		slog.Error("unit token disabled due to invalid config", "agent", rc.ID, "error", err)
	} else {
		ag.unitTokenClient = client
	}
	if client, err := sandboxtokens.NewHTSkillClient(m.opts.htSkillTokenCfg); err != nil {
		slog.Error("htskill token disabled due to invalid config", "agent", rc.ID, "error", err)
	} else {
		ag.htSkillTokenClient = client
	}
	// Per-user skills bucket: chat-time `skills/...` writes route to
	// ~/.fastclaw/users/<uid>/, where SkillsLoader's "personal" layer
	// also scans (see SkillsLoader.WithUserID). Set userID on the
	// registry up front (the systemFileStore branch below also sets
	// it, but only when memoryStore is wired — without this hoist a
	// non-cloud install would store-mirror skills under agentID
	// instead of the per-user owner key, splitting the same skill's
	// content between two store namespaces). Skipped on legacy /
	// single-user installs where m.uid is empty — file.go falls back
	// to systemRoot (agent home) so existing skill bundles still work.
	if m.uid != "" {
		ag.registry.SetOwnerUserID(m.uid)
		if base := userSkillsRootDir(m.uid); base != "" {
			ag.registry.SetUserSkillsRoot(base)
		}
	}
	if m.opts.sessionStore != nil {
		ag.sessions = session.NewManagerWithStoreForUser(rc.Home+"/sessions", m.opts.sessionStore, m.uid, rc.ID)
		ag.sessions.SetArchiveRestorer(m.opts.archiveRestorer)
		if m.opts.archiveAutoRestore != nil {
			ag.sessions.SetArchiveAutoRestoreOnAccess(*m.opts.archiveAutoRestore)
		}
	}
	if m.opts.memoryStore != nil {
		ag.memory = NewMemoryWithStoreForUser(rc.Home, m.opts.memoryStore, m.uid, rc.ID)
		ag.ctxBuilder.store = m.opts.memoryStore
		ag.ctxBuilder.agentID = rc.ID
		ag.ctxBuilder.userID = m.uid
		ag.memoryStore = m.opts.memoryStore
		// Identity files (SOUL/IDENTITY/USER/...) share the same DB
		// store as memory so write_file from the agent ends up in
		// the same rows the admin UI's Customize page reads.
		ag.registry.SetSystemFileStore(m.opts.memoryStore, rc.ID)
		// Tag the chatter (m.uid) for per-user files (USER.md /
		// MEMORY.md) and the agent's owner (rc.UserID) for identity
		// files (SOUL.md / IDENTITY.md / BOOTSTRAP.md / ...). Without
		// the second call, the agent's BOOTSTRAP flow would write
		// SOUL/IDENTITY/BOOTSTRAP under the chatter and the Customize
		// page (keyed on the agent owner) would never see them.
		ag.registry.SetOwnerUserID(m.uid)
		ag.registry.SetAgentOwnerUserID(rc.UserID)
	}
	if m.opts.workspaceStore != nil {
		ag.registry.SetWorkspaceStore(m.opts.workspaceStore, rc.ID)
		if usageStore, ok := m.opts.dataStore.(store.WorkspaceFSUsageStore); ok {
			ag.registry.SetWorkspaceUsageStore(usageStore)
		}
		// Also make the store available to SkillsLoader so object-store
		// skills (global + per-agent) are hydrated on every turn. Without
		// this, pods that didn't handle the original upload will never
		// see a new skill.
		ag.workspaceStore = m.opts.workspaceStore
		ag.agentID = rc.ID
		// Refresh skills now that workspaceStore is wired — the initial
		// NewAgent pass loaded only the filesystem, missing anything that
		// lives only in OSS.
		ag.ReloadWorkspaceFiles()
	}
	if m.opts.dataStore != nil {
		resolveEnterpriseIdentity := func(ctx context.Context, userID string) (tools.EnterpriseIdentityContext, error) {
			rec, err := m.opts.dataStore.GetExternalIdentityByUser(ctx, users.AuthSourceCorpGateway, userID)
			if err != nil {
				if err == store.ErrNotFound {
					return tools.EnterpriseIdentityContext{Resolved: true, Found: false, Provider: users.AuthSourceCorpGateway}, nil
				}
				return tools.EnterpriseIdentityContext{}, fmt.Errorf("lookup enterprise identity: %w", err)
			}
			externalID := strings.TrimSpace(rec.ExternalID)
			return tools.EnterpriseIdentityContext{
				Resolved:   true,
				Found:      externalID != "",
				Provider:   rec.Provider,
				ExternalID: externalID,
			}, nil
		}
		tools.RegisterSkillInstallWithWorkcodeResolver(
			ag.registry,
			rc.Home+"/skills",
			ag.ReloadWorkspaceFiles,
			tools.WorkcodeResolverFromEnterprise(resolveEnterpriseIdentity),
		)
		ag.RegisterWebSearchChainWithEnterpriseIdentityResolver(resolveEnterpriseIdentity)
		// Cron tools need the relational store to persist scheduled
		// jobs; the closure also reads channel/chatID off the registry
		// at execute time (bindSession stamps them per-turn) so the
		// fired message routes back to the originating chat.
		tools.RegisterCronTools(ag.registry, m.opts.dataStore, m.uid, rc.ID)
		// set_timezone persists the chatter's IANA timezone into scope
		// prefs — the same rows the system-prompt date line and cron
		// scheduling resolve through. Needs the relational store, so it
		// rides the same guard as cron.
		tools.RegisterTimezoneTool(ag.registry, m.opts.dataStore)
		// /goal feature: token-accounting hook + update_goal tool, all
		// keyed on the agent's owner (set above by SetOwnerUserID).
		// Same dataStore guard as cron because both features need the
		// relational store; agents without one degrade quietly.
		ag.WireGoals(m.opts.dataStore)
		// Stamp on Agent too so runtime checks (e.g. the autoPersist
		// cadence gate that counts session_messages instead of relying
		// on an in-memory counter that restart-clears) can hit the
		// store directly without re-plumbing through Manager.
		ag.dataStore = m.opts.dataStore
		// Date line in the chatter's timezone — needs dataStore for the
		// scope-prefs lookup, hence wired here and re-applied by
		// ReloadWorkspaceFiles after every ctxBuilder rebuild.
		ag.ctxBuilder.SetTimezoneResolver(ag.chatterLocation)
	}
	ag.turnLifecycleRegistry = m.opts.turnLifecycleRegistry
	// Stamp agentID even when no workspaceStore is wired (single-user
	// local mode), so usage metering can record per-agent rollups.
	ag.agentID = rc.ID
	if m.opts.meter != nil {
		ag.SetMeter(m.opts.meter)
	}
	// Wire runtime tracer and observability config for payload gating.
	if m.opts.runtimeTracer != nil {
		ag.SetRuntimeTracer(m.opts.runtimeTracer)
	}
	ag.obsCfg = m.opts.obsCfg
	return ag
}

// AddAgent creates and registers a new agent dynamically (for hot-reload).
func (m *Manager) AddAgent(rc config.ResolvedAgent, prov provider.Provider, mb *bus.MessageBus) error {
	if _, exists := m.agents[rc.ID]; exists {
		return fmt.Errorf("agent %q already exists", rc.ID)
	}
	m.agents[rc.ID] = m.buildAgent(rc, prov, mb)
	slog.Info("agent added dynamically", "id", rc.ID, "model", rc.Model)
	return nil
}

// AddAgentWithSkillsCfg is AddAgent + a one-shot skills cfg override that
// replaces m.opts.globalSkillsCfg for just this build. EnsureAgent (which
// injects a foreign agent into a different user's UserSpace) uses this so
// the SkillsLoader closure baked into the new agent picks up the agent's
// own agent-scope skill env (e.g. image-tool's REPLICATE_API_TOKEN) — the
// caller's UserSpace cfg doesn't carry it because the agent isn't owned
// by the caller.
//
// The override is local: m.opts.globalSkillsCfg is restored before
// returning so the next AddAgent on the same manager goes back to the
// caller's own cfg. Held under no extra lock — callers (UserSpace.
// EnsureAgent) already serialize via sp.mu.
func (m *Manager) AddAgentWithSkillsCfg(rc config.ResolvedAgent, prov provider.Provider, mb *bus.MessageBus, cfg config.SkillsCfg) error {
	if _, exists := m.agents[rc.ID]; exists {
		return fmt.Errorf("agent %q already exists", rc.ID)
	}
	prev := m.opts.globalSkillsCfg
	m.opts.globalSkillsCfg = cfg
	m.agents[rc.ID] = m.buildAgent(rc, prov, mb)
	m.opts.globalSkillsCfg = prev
	slog.Info("agent added dynamically with override skills cfg", "id", rc.ID, "model", rc.Model)
	return nil
}

// RemoveAgent unregisters an agent by ID. No-op if the agent is not loaded.
func (m *Manager) RemoveAgent(id string) {
	if _, ok := m.agents[id]; !ok {
		return
	}
	delete(m.agents, id)
	if m.defaultAgent != nil && m.defaultAgent.Name() == id {
		m.defaultAgent = nil
	}
	slog.Info("agent removed dynamically", "id", id)
}

// AgentByID returns an agent by its ID.
func (m *Manager) AgentByID(id string) *Agent {
	return m.agents[id]
}

// DefaultAgent returns the default agent (set when only one agent exists).
func (m *Manager) DefaultAgent() *Agent {
	return m.defaultAgent
}

// All returns all loaded agents.
func (m *Manager) All() []*Agent {
	result := make([]*Agent, 0, len(m.agents))
	for _, ag := range m.agents {
		result = append(result, ag)
	}
	return result
}

// Names returns all agent IDs.
func (m *Manager) Names() []string {
	names := make([]string, 0, len(m.agents))
	for name := range m.agents {
		names = append(names, name)
	}
	return names
}

// UpdateProvider replaces the LLM provider for all agents (hot-reload).
// Agents with their own per-agent provider override (agent.json providers
// shadowing the shared one) keep their dedicated provider — this call
// only affects agents that were using the shared instance.
func (m *Manager) UpdateProvider(prov provider.Provider) {
	for _, ag := range m.agents {
		ag.provider = prov
	}
}

// UpdateProviderResolved is like UpdateProvider but aware of per-agent
// provider overrides. For each agent it rebuilds the provider using the
// same rule NewManager applied at construction: agent-level `providers`
// in agent.json shadow the shared fallback.
func (m *Manager) UpdateProviderResolved(shared provider.Provider, resolved []config.ResolvedAgent) {
	byID := make(map[string]config.ResolvedAgent, len(resolved))
	for _, rc := range resolved {
		byID[rc.ID] = rc
	}
	for id, ag := range m.agents {
		if rc, ok := byID[id]; ok {
			ag.provider = providerForAgent(rc, shared)
		} else {
			ag.provider = shared
		}
	}
}
