// Package gateway is the runtime orchestrator. It opens the store, hosts
// per-user UserSpaces (lazy-loaded on first auth), and starts the channel
// manager / cron scheduler / webhook server / plugin manager.
package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/buildinfo"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/cron"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/plugin"
	"github.com/fastclaw-ai/fastclaw/internal/sandbox"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/taskqueue"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders/imagegen"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders/tts"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders/webfetch"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders/websearch"
	"github.com/fastclaw-ai/fastclaw/internal/turnlifecycle"
	"github.com/fastclaw-ai/fastclaw/internal/usage"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/webhook"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

var toolProviderRegistry = func() *toolproviders.Registry {
	r := toolproviders.NewRegistry()
	websearch.RegisterAll(r)
	webfetch.RegisterAll(r)
	imagegen.RegisterAll(r)
	tts.RegisterAll(r)
	return r
}()

// ToolProviderRegistry exposes the registry for callers that want to list
// available providers (admin API).
func ToolProviderRegistry() *toolproviders.Registry { return toolProviderRegistry }

// registerAgentToolChains wires every provider-backed tool category onto
// the given agents using their merged config view (system + user + agent
// scopes overlaid by the resolver).
func registerAgentToolChains(cfg *config.Config, agents []*agent.Agent) {
	envSearxNG := strings.TrimSpace(os.Getenv("FASTCLAW_SEARXNG_ENDPOINT"))
	for _, ag := range agents {
		resolved := cfg.MergedAgentConfig(config.AgentEntry{ID: ag.Name()})
		chain := buildToolChainFromResolved(resolved, "web_search")
		// Fallback: if no web_search chain is configured AND
		// FASTCLAW_SEARXNG_ENDPOINT is set in the environment,
		// synthesize a one-provider chain pointing at that endpoint.
		// One-line setup ("docker run searxng …" + an env var) is the
		// difference between an agent that can find the right URL on
		// the first try and one that burns 11 rounds guessing — we
		// observed the latter in the wild and the cost of leaving
		// users without search is not worth the cost of injecting a
		// sensible default.
		if chain == nil && envSearxNG != "" {
			chain = synthesizeSearxNGChain(envSearxNG)
		}
		if chain != nil {
			ag.RegisterWebSearchChain(chain)
		}
		if chain := buildToolChainFromResolved(resolved, "image_gen"); chain != nil {
			ag.RegisterImageGenChain(chain)
		}
		if chain := buildToolChainFromResolved(resolved, "tts"); chain != nil {
			ag.RegisterTTSChain(chain)
		}
		// web_fetch: chain-first, otherwise the agent keeps the
		// built-in direct fetcher already registered at construction
		// time (RegisterWebFetch in loop.go), so this call only swaps
		// the backend when an admin actually configured a chain.
		if chain := buildToolChainFromResolved(resolved, "web_fetch"); chain != nil {
			ag.RegisterWebFetchChain(chain)
		}
	}
}

// synthesizeSearxNGChain builds an ad-hoc web_search chain backed
// solely by the SearxNG provider, configured from FASTCLAW_SEARXNG_ENDPOINT.
// Lets a fresh install enable search without going through the
// dashboard's tool-providers config — the most common reason a user
// in the wild never sees web_search is that they didn't realize they
// had to wire it up in two places (provider entry + category chain).
func synthesizeSearxNGChain(endpoint string) *toolproviders.Chain {
	chain := &toolproviders.Chain{
		Category:     "web_search",
		Order:        []string{"searxng"},
		AutoFallback: false,
		Registry:     toolProviderRegistry,
		GetConfig: func(name string) toolproviders.ProviderConfig {
			if name != "searxng" {
				return toolproviders.ProviderConfig{}
			}
			return toolproviders.ProviderConfig{Endpoint: endpoint}
		},
	}
	if !chain.Available() {
		return nil
	}
	return chain
}

func buildToolChainFromResolved(resolved config.ResolvedAgent, category string) *toolproviders.Chain {
	cat, ok := resolved.Tools[category]
	if !ok {
		return nil
	}
	order := cat.Chain()
	if len(order) == 0 {
		return nil
	}
	providers := resolved.ToolProviders
	chain := &toolproviders.Chain{
		Category:     category,
		Order:        order,
		AutoFallback: cat.FallbackEnabled(),
		Registry:     toolProviderRegistry,
		GetConfig: func(name string) toolproviders.ProviderConfig {
			pc := providers[name]
			return toolproviders.ProviderConfig{
				APIKey:   pc.APIKey,
				Endpoint: pc.Endpoint,
				Options:  pc.Options,
			}
		},
	}
	if !chain.Available() {
		return nil
	}
	return chain
}

// Gateway is the runtime orchestrator. It does not load any agents at
// boot; UserSpaces are constructed lazily when an authenticated request
// resolves to their owner.
//
// `sandboxPool` is the gateway-wide executor pool. Built once from the
// system-scope sandbox config and shared by every UserSpace. The
// per-UserSpace `SandboxPool` field is just a borrowed reference;
// shutdown closes this single pool.
type Gateway struct {
	bus                   *bus.MessageBus
	users                 *userSpaceRegistry
	chanMgr               *channels.Manager
	webChan               *channels.WebChannel
	scheduler             *cron.Scheduler
	webhookSrv            *webhook.Server
	pluginMgr             *plugin.Manager
	taskQueue             *taskqueue.Queue
	store                 store.Store
	accounts              *users.Accounts
	holderID              string
	workspace             *workspace.WorkspaceRuntime
	archiveCfg            config.SessionArchiveCfg
	usageScanner          *workspace.DirectFSUsageScanner
	sandboxPool           sandbox.ExecutorPool
	turnLifecycleRegistry turnlifecycle.Registry
	usage                 usage.Meter
	envCfg                *config.EnvConfig
	// chatEvents, when set, lets bus-fired web turns (cron / goal
	// continuation / heartbeat / sub-agent) stream through the same
	// SSE hub a user-typed POST /api/chat turn uses. Nil-safe: unset
	// keeps the legacy bus.Outbound → WebChannel async-bubble path.
	chatEvents *agent.EventHub
	mu         sync.RWMutex
	dedup      sync.Map
	// tracer is the runtime observability tracer. Initialised at boot from
	// the observability config; never nil (noop when disabled).
	tracer observability.RuntimeTracer
}

// RuntimeTracer returns the gateway's runtime tracer.
// Always non-nil: returns a noop tracer when observability is disabled.
func (g *Gateway) RuntimeTracer() observability.RuntimeTracer { return g.tracer }

// SetTurnLifecycleRegistry wires the shared in-process lifecycle registry into
// the gateway so newly loaded user spaces can register turn cancel hooks.
func (g *Gateway) SetTurnLifecycleRegistry(reg turnlifecycle.Registry) {
	g.turnLifecycleRegistry = reg
	if g.users != nil {
		g.users.turnLifecycleRegistry = reg
	}
}

// SetChatEvents wires the agent event hub the setup server lazy-inits.
// Must be called before Run() so the very first bus-fired web turn
// streams through the hub rather than landing as one delayed async
// bubble. Safe to call once.
func (g *Gateway) SetChatEvents(h *agent.EventHub) { g.chatEvents = h }

// WebChannel returns the in-process fan-out for web SSE subscribers.
// Used by the setup server to register chat-stream subscribers so cron-
// fired (and other async) outbound messages reach live dashboard tabs.
func (g *Gateway) WebChannel() *channels.WebChannel { return g.webChan }

// Workspace returns the chat workspace runtime.
func (g *Gateway) Workspace() *workspace.WorkspaceRuntime { return g.workspace }

// Usage returns the per-tenant resource meter.
func (g *Gateway) Usage() usage.Meter { return g.usage }

// Store returns the gateway's storage backend.
func (g *Gateway) Store() store.Store { return g.store }

// TaskQueue returns the gateway's task queue.
func (g *Gateway) TaskQueue() *taskqueue.Queue { return g.taskQueue }

// PluginManager returns the shared plugin.Manager (or nil if plugins
// are disabled). Exposed so the admin HTTP handlers can query real
// runtime state instead of re-scanning plugins/ from disk.
func (g *Gateway) PluginManager() *plugin.Manager { return g.pluginMgr }

// EnvConfig returns the bootstrap config (FASTCLAW_* env vars).
func (g *Gateway) EnvConfig() *config.EnvConfig { return g.envCfg }

// New creates a Gateway. Storage + workspace + plugin manager + channel
// manager + cron scheduler + webhook all initialize here, but no agents
// are loaded until an authenticated request hits a user.
func New(env *config.EnvConfig) (*Gateway, error) {
	if env == nil {
		env = &config.EnvConfig{}
	}
	mb := bus.New()

	sqliteDir, err := config.SQLiteDir()
	if err != nil {
		return nil, fmt.Errorf("resolve sqlite dir: %w", err)
	}
	st, err := store.New(storageConfigFromEnv(env), sqliteDir)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	workspaceRoot, err := config.WorkspaceRootDir()
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}

	// Wire layer-3 agent config (per-agent overrides) to read from the DB.
	config.AgentFileConfigLoader = makeStoreFirstAgentFileLoader(st)

	// Blob backend for workspace content. Catalog metadata lives in SQL;
	// this config only selects where authoritative file bytes are stored.
	osCfg := readObjectStoreCfg(st, env)
	wsCfg := readWorkspaceStoreCfg(st, env)
	archiveCfg := readSessionArchiveCfg(st, env)
	workspaceStoreRoot := effectiveWorkspaceStoreRoot(wsCfg, workspaceRoot)
	logx.Info(context.Background(), "workspace blob backend", "type", defaultStr(osCfg.Type, "local"))

	// LLM token metering: SQLMeter UPSERTs into token_usage_daily on the
	// same DB the Store opened, so admin reports survive restart. Falls
	// back to MemMeter if the store doesn't expose a *sql.DB (shouldn't
	// happen in real installs — only an embedded test double would).
	var meter usage.Meter = usage.NewMemMeter()
	if dbs, ok := st.(*store.DBStore); ok {
		meter = usage.NewSQLMeter(dbs.DB(), dbs.Dialect())
	}
	wsRuntime, err := workspace.NewRuntimeFromConfig(context.Background(), st, wsCfg, osCfg, workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("open workspace runtime: %w", err)
	}
	if usageStore, ok := st.(store.WorkspaceFSUsageStore); ok && wsRuntime.Store != nil {
		guarded := workspace.NewQuotaGuardedStore(wsRuntime.Store, usageStore)
		wsRuntime.Store = guarded
		if backend, ok := guarded.(workspace.WorkspaceBackend); ok {
			wsRuntime.Backend = backend
		}
	}
	logWorkspaceRuntimeCapabilities(context.Background(), wsRuntime, wsCfg, workspaceStoreRoot, archiveCfg.Enabled)
	if archiveCfg.Enabled {
		archiveBlobs, err := workspace.NewConfiguredBlobStore(osCfg, filepath.Join(workspaceRoot, "session-archives"))
		if err != nil {
			return nil, fmt.Errorf("open session archive object store: %w", err)
		}
		if err := wsRuntime.ConfigureSessionArchive(archiveCfg, workspaceStoreRoot, st, archiveBlobs, osCfg.S3.Bucket); err != nil {
			return nil, fmt.Errorf("configure session archive: %w", err)
		}
		logx.Info(context.Background(), "session archive enabled", "idleDays", archiveCfg.IdleDays, "autoScan", archiveCfg.AutoScan)
	}
	var usageScanner *workspace.DirectFSUsageScanner
	if wsRuntime.Backend != nil && wsRuntime.Backend.BackendName() == "directfs" {
		usageStore, usageOK := st.(store.WorkspaceFSUsageStore)
		scoper, scoperOK := wsRuntime.Store.(workspace.SessionScoper)
		if usageOK && scoperOK {
			scanner, err := workspace.NewDirectFSUsageScanner(workspace.DirectFSUsageScannerOptions{
				Store:  usageStore,
				Scoper: scoper,
			})
			if err != nil {
				return nil, fmt.Errorf("configure directfs usage scanner: %w", err)
			}
			usageScanner = scanner
			logx.Info(context.Background(), "directfs workspace usage scanner enabled")
		} else {
			logx.Warn(context.Background(), "directfs workspace usage scanner disabled", "usageStore", usageOK, "scoper", scoperOK)
		}
	}

	// holderID is the per-process identifier stamped into
	// channel_leases.holder_id. Stable for the lifetime of this
	// gateway so renewals keep matching the row; a peer process
	// generates its own and can only steal the lease once ours
	// expires. Logged at boot so ops can correlate "who is currently
	// driving this WeChat bot" with a specific replica.
	holderID := uuid.NewString()
	slog.Info("gateway holder id", "id", holderID)
	chanMgr := channels.NewManagerWithLeaser(mb, storeLeaser{st: st}, holderID)
	// Always-on web channel: routes cron-fired (and any other
	// async-emitted) outbound messages to the dashboard's SSE
	// subscribers so the user sees the agent's reply live instead of
	// only on the next page reload.
	webChan := channels.NewWebChannel()
	chanMgr.Register(webChan)

	// Cron scheduler reads jobs directly from the DB on each tick — no
	// in-memory job list, no fastclaw.json copy. Each fired job carries
	// its OwnerUserID so processInbound can route into the right space.
	scheduler := cron.NewSchedulerFromStore(&cronStoreAdapter{st: st}, mb)
	scheduler.SetInstanceID(holderID)
	// Pre-flight delivery check: when the configured destination
	// channel adapter isn't registered (e.g. wechat token died and
	// the row got purged), the scheduler increments failure_count
	// instead of firing into the void; rows that miss too many
	// consecutive ticks are auto-deleted.
	scheduler.SetChannelChecker(chanMgr)

	systemHooks := readSystemHooks(st)
	var webhookSrv *webhook.Server
	if systemHooks.Enabled {
		webhookSrv = webhook.NewServer(systemHooks.Token, systemHooks.Path, nil, nil)
	}

	var pluginMgr *plugin.Manager
	systemPlugins := readSystemPlugins(st)
	if systemPlugins.Enabled {
		pluginMgr = plugin.NewManager(mb)
		pluginsDir, err := config.PluginsDir()
		if err != nil {
			return nil, fmt.Errorf("resolve plugins dir: %w", err)
		}
		pluginPaths := []string{pluginsDir}
		pluginPaths = append(pluginPaths, systemPlugins.Paths...)
		if err := pluginMgr.Discover(pluginPaths); err != nil {
			slog.Warn("plugin discovery error", "error", err)
		}
		if len(systemPlugins.Entries) > 0 {
			entries := make(map[string]plugin.PluginEntryCfg, len(systemPlugins.Entries))
			for k, v := range systemPlugins.Entries {
				entries[k] = plugin.PluginEntryCfg{Enabled: v.Enabled, Config: v.Config}
			}
			pluginMgr.ApplyConfig(entries)
		}
	}

	taskCfg := readSystemTaskQueue(st)
	maxConcurrent := taskCfg.MaxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = 10
	}
	taskTimeoutSec := taskCfg.TaskTimeoutSec
	if taskTimeoutSec <= 0 {
		taskTimeoutSec = 300
	}
	taskTimeout := time.Duration(taskTimeoutSec) * time.Second

	// System-wide sandbox pool. Built once at boot from the system-
	// scope sandbox config (env-merged) and shared across every
	// UserSpace. Lazy-injected agents (super_admin chat, app-mode
	// API-key callers whose `app_user` UserSpace owns no agents of
	// its own) need this — without a system-level pool, the per-user
	// builder produced nil for those spaces and the agent's exec tool
	// refused to run with "sandbox required but no executor available".
	systemSandboxPool := buildSystemSandboxPool(readSystemSandboxCfg(st, env), wsRuntime)

	// Accounts service is used by the inbound routing loop to lazy-mint
	// per-(channel, IM-sender) app_user rows so each chatter on an IM
	// channel ends up with their own stable fastclaw u_xxx id (and thus
	// their own per-chatter USER.md / MEMORY.md).
	accts, err := users.NewAccounts(st)
	if err != nil {
		return nil, fmt.Errorf("init accounts: %w", err)
	}

	// Bootstrap observability tracer. Non-fatal: a bad config logs a
	// warning and falls back to the noop tracer so the gateway keeps
	// running without Langfuse access.
	obsCfg := buildObservabilityConfig(st, env)
	tracer, tracerErr := observability.Bootstrap(obsCfg, buildinfo.Version)
	if tracerErr != nil {
		slog.Warn("observability bootstrap failed, using noop tracer", "error", tracerErr)
		tracer = observability.NewNoopTracer()
	} else if obsCfg.Enabled {
		slog.Info("observability enabled", "exporter", obsCfg.Exporter, "endpoint", obsCfg.OTLPEndpoint)
	}

	g := &Gateway{
		bus:          mb,
		store:        st,
		accounts:     accts,
		holderID:     holderID,
		workspace:    wsRuntime,
		archiveCfg:   archiveCfg,
		usageScanner: usageScanner,
		usage:        meter,
		sandboxPool:  systemSandboxPool,
		users:        newUserSpaceRegistry(mb, st, wsRuntime.Store, wsRuntime.Archive, meter, systemSandboxPool, pluginMgr, env, nil),
		chanMgr:      chanMgr,
		webChan:      webChan,
		scheduler:    scheduler,
		webhookSrv:   webhookSrv,
		pluginMgr:    pluginMgr,
		envCfg:       env,
		tracer:       tracer,
	}
	// Wire tracer into user space registry so newly loaded agents
	// receive the OTel instrumentation.
	g.users.tracer = tracer
	g.users.obsCfg = obsCfg

	if webhookSrv != nil {
		webhookSrv.SetHandler(&webhookAgentHandler{gateway: g})
	}

	tq := taskqueue.NewQueue(maxConcurrent, taskTimeout, func(ctx context.Context, task *taskqueue.Task) (string, error) {
		space, err := g.users.getOrLoad(ctx, task.OwnerUserID)
		if err != nil {
			return "", fmt.Errorf("load user space: %w", err)
		}
		ag := space.Agents.AgentByID(task.AgentID)
		if ag == nil {
			return "", fmt.Errorf("agent %q not found", task.AgentID)
		}
		chanMgr.SendTyping(task.Message.Channel, task.AccountID, task.Message.ChatID)
		typingDone := make(chan struct{})
		go func() {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-typingDone:
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					chanMgr.SendTyping(task.Message.Channel, task.AccountID, task.Message.ChatID)
				}
			}
		}()

		// IM channels show only the final reply — no per-tool_call
		// progress messages. Users see a typing indicator (above)
		// during the run; intermediate "calling X…" lines added too
		// much noise on multi-tool turns. Web UI subscribes to chat
		// events directly via HandleWebChatStream and is unaffected.

		task.Message = g.materializeInboundAttachments(ctx, ag, task.Message)
		sess := ag.Sessions().Get(task.Message.Channel, task.Message.AccountID, task.Message.ChatID, task.Message.ProjectID)
		workspaceSessionKey := task.Message.ChatID
		if sess != nil {
			workspaceSessionKey = sess.SessionKey()
		}
		slog.Info("workspace media scan scope",
			"agent", task.AgentID,
			"chat", task.Message.ChatID,
			"project", task.Message.ProjectID,
			"session_key", workspaceSessionKey)

		// Attach a stream pipeline for web-channel bus-fired turns so
		// events reach the same SSE hub the user-typed path uses. No-op
		// when the hub isn't wired (e.g. CLI/test harness) or the
		// session can't be resolved — the OutboundMessage push below
		// still delivers the final reply.
		webStreamed := false
		if g.chatEvents != nil && task.Message.Channel == "web" {
			if sess != nil {
				ctx = agent.ContextWithStream(ctx, nil, g.store, g.chatEvents, task.OwnerUserID, task.AgentID, sess.SessionKey())
				webStreamed = true
			}
		}
		ctx, imStreams := beginIMStreams(ctx, chanMgr, task)

		reply := ag.HandleMessage(ctx, task.Message)
		close(typingDone)
		// Extract `![alt](workspace/relative/path)` markdown image refs
		// from the agent's reply, resolve their bytes via the
		// workspace.Store, and ship them as MediaItems so IM channels
		// can upload as photos. The textual placeholders are stripped
		// from the body so users don't see the raw `![](...)` syntax.
		text, items := splitMediaFromReply(ctx, g.workspace.Store, task.AgentID, task.Message.ProjectID, workspaceSessionKey, reply)
		if finishIMStream(ctx, imStreams, text, items) {
			return reply, nil
		}
		// Web-streamed turns already delivered the reply via the hub.
		// Skip the outbound push entirely when there's no media; with
		// media, push with empty text so attachments still flow but
		// the chat panel doesn't double-render the text.
		if webStreamed && len(items) == 0 {
			return reply, nil
		}
		outText := text
		if webStreamed {
			outText = ""
		}
		out := bus.OutboundMessage{
			Channel:      task.Message.Channel,
			AccountID:    task.AccountID,
			AgentID:      task.AgentID,
			ChatID:       task.Message.ChatID,
			Text:         outText,
			ReplyToMsgID: task.Message.MessageID,
			ParseMode:    "Markdown",
			MediaItems:   items,
			// AllowSplit lets the WeChat adapter honor SplitMessageMarker
			// for multi-bubble output. Sourced from the originating
			// agent's per-agent setting (or the system fallback baked
			// into it at boot) — see Agent.SplitReplies.
			AllowSplit: ag.SplitReplies(),
		}
		// Bounded enqueue. If routeOutbound is wedged the task
		// shouldn't sit on its taskQueue slot forever — let ctx's
		// task-timeout serve as the upper bound and drop the reply
		// rather than blocking the next inbound from this user.
		select {
		case mb.Outbound <- out:
		case <-ctx.Done():
			logx.Warn(ctx, "outbound enqueue cancelled", "agent", task.AgentID, "chat", task.Message.ChatID)
		}
		return reply, nil
	})
	g.taskQueue = tq

	// Register all enabled channel rows from the DB.
	if err := registerChannelsFromStore(st, mb, chanMgr); err != nil {
		slog.Warn("registerChannelsFromStore", "error", err)
	}

	return g, nil
}

// UserSpaceFor returns the resolved user's UserSpace, lazy-loading on
// first call. There is no implicit/local user — userID must be a real
// users.id.
func (g *Gateway) UserSpaceFor(userID string) (*UserSpace, error) {
	return g.UserSpaceForCtx(context.Background(), userID)
}

// UserSpaceForCtx is the ctx-aware variant; HTTP handlers should prefer
// it so the underlying DB queries inherit the request deadline.
func (g *Gateway) UserSpaceForCtx(ctx context.Context, userID string) (*UserSpace, error) {
	if userID == "" {
		return nil, fmt.Errorf("UserSpaceFor: userID required")
	}
	return g.users.getOrLoad(ctx, userID)
}

// LocalAgentManager satisfies the api.UserResolver interface — but there
// is no longer a "local" pinned manager. Callers that legitimately need
// any agent manager should resolve the request's own user_id and call
// UserSpaceFor.
func (g *Gateway) LocalAgentManager() *agent.Manager { return nil }

// EnsureAgent loads an agent that does not belong to userID into that
// user's UserSpace. Used by super_admin chat handlers — see
// UserSpace.EnsureAgent.
func (g *Gateway) EnsureAgent(ctx context.Context, userID, agentID string) error {
	sp, err := g.UserSpaceForCtx(ctx, userID)
	if err != nil {
		return err
	}
	return sp.EnsureAgent(ctx, g.store, g.bus, g.workspace.Store, agentID)
}

// IsCloudMode is retained for a few callers that still branch on it but
// always returns true now: multi-user is unconditional.
func (g *Gateway) IsCloudMode() bool { return true }

// Run starts the gateway and blocks until ctx is canceled.
// On Unix, SIGHUP triggers a hot reload of every cached UserSpace so the
// next request picks up store mutations made by the CLI or another peer.
func (g *Gateway) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reloadCh := make(chan os.Signal, 1)
	notifyReloadSignal(reloadCh)
	go func() {
		for {
			select {
			case <-runCtx.Done():
				return
			case <-reloadCh:
				logx.Info(runCtx, "received reload signal, reloading agents")
				if err := g.ReloadAgents(); err != nil {
					logx.Warn(runCtx, "agent reload failed", "error", err)
				}
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); g.users.startEvictor(runCtx) }()
	wg.Add(1)
	go func() { defer wg.Done(); g.cleanupDedup(runCtx) }()
	if g.workspace != nil && g.workspace.Archive != nil && g.workspace.Archive.Enabled() && g.archiveCfg.AutoScan {
		wg.Add(1)
		go func() { defer wg.Done(); g.runSessionArchiveManager(runCtx) }()
	}
	if g.usageScanner != nil {
		wg.Add(1)
		go func() { defer wg.Done(); g.runDirectFSUsageScanner(runCtx) }()
	}
	wg.Add(1)
	go func() { defer wg.Done(); g.processInbound(runCtx) }()
	wg.Add(1)
	go func() { defer wg.Done(); g.chanMgr.Start(runCtx) }()
	if g.scheduler != nil {
		wg.Add(1)
		go func() { defer wg.Done(); g.scheduler.Start(runCtx) }()
	}
	if g.webhookSrv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			port := readSystemHooks(g.store).Port
			if port == 0 {
				port = 18954
			}
			addr := fmt.Sprintf(":%d", port)
			if err := g.webhookSrv.ListenAndServe(runCtx, addr); err != nil {
				logx.Error(runCtx, "webhook server error", "error", err)
			}
		}()
	}
	if g.pluginMgr != nil {
		if err := g.pluginMgr.StartAll(runCtx); err != nil {
			logx.Error(runCtx, "plugin start error", "error", err)
		}
		for _, inst := range g.pluginMgr.ChannelPlugins() {
			adapter := plugin.NewChannelAdapter(g.pluginMgr, inst.Manifest.ID)
			g.chanMgr.Register(adapter)
		}
		plugin.RegisterPluginProviders(runCtx, g.pluginMgr, toolProviderRegistry)
	}
	logx.Info(runCtx, "gateway started")
	<-ctx.Done()
	logx.Info(runCtx, "gateway draining")
	if g.taskQueue != nil {
		drainCtx, drainCancel := context.WithTimeout(context.Background(), g.drainTimeout())
		if err := g.taskQueue.Drain(drainCtx); err != nil {
			logx.Warn(runCtx, "task queue drain timeout", "error", err)
		}
		drainCancel()
	}
	cancel()
	wg.Wait()
	if g.pluginMgr != nil {
		g.pluginMgr.StopAll()
	}
	if g.sandboxPool != nil {
		logx.Info(runCtx, "gateway closing sandbox pool", "backend", g.sandboxPool.Backend())
		g.sandboxPool.CloseAll()
		logx.Info(runCtx, "gateway sandbox pool closed", "backend", g.sandboxPool.Backend())
	}
	// Flush remaining spans to the observability backend.
	if g.tracer != nil && g.tracer.Enabled() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutCancel()
		if err := g.tracer.Shutdown(shutCtx); err != nil {
			logx.Warn(runCtx, "observability tracer shutdown error", "error", err)
		}
	}
	logx.Info(runCtx, "gateway stopped")
	return nil
}

func (g *Gateway) drainTimeout() time.Duration {
	if g != nil && g.envCfg != nil && g.envCfg.Gateway.DrainTimeoutSec > 0 {
		return time.Duration(g.envCfg.Gateway.DrainTimeoutSec) * time.Second
	}
	return 25 * time.Second
}

func (g *Gateway) runSessionArchiveManager(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if g.workspace == nil || g.workspace.Archive == nil {
				continue
			}
			n, err := g.workspace.Archive.ArchiveIdleSessions(ctx, 100)
			if err != nil {
				logx.Warn(ctx, "session archive scan failed", "error", err)
				continue
			}
			if n > 0 {
				logx.Info(ctx, "session archive scan complete", "archived", n)
			}
		}
	}
}

// makeStoreFirstAgentFileLoader returns a loader that reads per-agent
// config from the agents.config column.
func makeStoreFirstAgentFileLoader(st store.Store) func(string, string) (config.AgentFileConfig, bool) {
	return func(agentID, _ string) (config.AgentFileConfig, bool) {
		if st == nil || agentID == "" {
			return config.AgentFileConfig{}, false
		}
		// We need user_id for GetAgent now; iterate every user is
		// expensive. Instead use ListAllAgents and pick.
		all, err := st.ListAllAgents(context.Background())
		if err != nil {
			return config.AgentFileConfig{}, false
		}
		for _, ar := range all {
			if ar.ID != agentID {
				continue
			}
			if len(ar.Config) == 0 {
				return config.AgentFileConfig{}, false
			}
			blob, _ := json.Marshal(ar.Config)
			var cfg config.AgentFileConfig
			if err := json.Unmarshal(blob, &cfg); err == nil {
				return cfg, true
			}
		}
		return config.AgentFileConfig{}, false
	}
}

func defaultStr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func effectiveWorkspaceStoreRoot(cfg config.WorkspaceStoreCfg, workspaceRoot string) string {
	root := strings.TrimSpace(cfg.Root)
	if root != "" {
		return root
	}
	return filepath.Join(workspaceRoot, "workspace-store")
}

func logWorkspaceRuntimeCapabilities(ctx context.Context, rt *workspace.WorkspaceRuntime, cfg config.WorkspaceStoreCfg, workspaceStoreRoot string, archiveRequested bool) {
	backend := defaultStr(strings.TrimSpace(cfg.Type), "directfs")
	if rt != nil && rt.Backend != nil && rt.Backend.BackendName() != "" {
		backend = rt.Backend.BackendName()
	}
	root := strings.TrimSpace(cfg.Root)
	if backend == "directfs" {
		root = workspaceStoreRoot
	}
	switch backend {
	case "directfs":
		logx.Info(ctx, "workspace store backend ready",
			"type", backend,
			"root", root,
			"primary", true,
			"skill_storage", "shared_home",
			"session_archive", archiveRequested,
			"fs_usage_scanner", true)
	case "catalog":
		logx.Warn(ctx, "workspace store backend deprecated",
			"type", backend,
			"primary", false,
			"deprecated", true,
			"skill_storage", "workspace_bundles",
			"session_archive", false,
			"fs_usage_scanner", false)
	default:
		logx.Info(ctx, "workspace store backend ready", "type", backend, "root", root)
	}
}

// readObjectStoreCfg pulls the "objectstore" setting namespace, then
// layers FASTCLAW_OBJECT_STORE_* env vars on top.
func readObjectStoreCfg(st store.Store, env *config.EnvConfig) config.ObjectStoreCfg {
	cfg := &config.Config{}
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, NSObjectStore, "", "", &cfg.ObjectStore)
	}
	if env == nil {
		env = config.LoadEnv()
	}
	env.ApplyToConfig(cfg)
	return cfg.ObjectStore
}

func readWorkspaceStoreCfg(st store.Store, env *config.EnvConfig) config.WorkspaceStoreCfg {
	cfg := &config.Config{}
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, NSWorkspaceStore, "", "", &cfg.WorkspaceStore)
	}
	if env == nil {
		env = config.LoadEnv()
	}
	env.ApplyToConfig(cfg)
	return cfg.WorkspaceStore
}

func readSessionArchiveCfg(st store.Store, env *config.EnvConfig) config.SessionArchiveCfg {
	cfg := &config.Config{SessionArchive: config.SessionArchiveCfg{IdleDays: 7}}
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, "sessionArchive", "", "", &cfg.SessionArchive)
	}
	if env == nil {
		env = config.LoadEnv()
	}
	env.ApplyToConfig(cfg)
	if cfg.SessionArchive.IdleDays <= 0 {
		cfg.SessionArchive.IdleDays = 7
	}
	return cfg.SessionArchive
}

func readSystemHooks(st store.Store) config.HooksCfg {
	var out config.HooksCfg
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, NSHooks, "", "", &out)
	}
	return out
}

func readSystemPlugins(st store.Store) config.PluginsCfg {
	var out config.PluginsCfg
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, NSPlugins, "", "", &out)
	}
	if path := strings.TrimSpace(os.Getenv("FASTCLAW_PLUGINS_FILE")); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			slog.Warn("read FASTCLAW_PLUGINS_FILE failed; using stored plugins config", "path", path, "error", err)
		} else {
			var fileCfg config.PluginsCfg
			if err := json.Unmarshal(data, &fileCfg); err != nil {
				slog.Warn("invalid FASTCLAW_PLUGINS_FILE; using stored plugins config", "path", path, "error", err)
			} else {
				out = fileCfg
			}
		}
	}
	if raw := strings.TrimSpace(os.Getenv("FASTCLAW_PLUGINS_JSON")); raw != "" {
		var envCfg config.PluginsCfg
		if err := json.Unmarshal([]byte(raw), &envCfg); err != nil {
			slog.Warn("invalid FASTCLAW_PLUGINS_JSON; using stored plugins config", "error", err)
		} else {
			out = envCfg
		}
	}
	return out
}

func readSystemTaskQueue(st store.Store) config.TaskQueueCfg {
	var out config.TaskQueueCfg
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, NSTaskQueue, "", "", &out)
	}
	return out
}

// readSystemSandboxCfg reads the system-scope sandbox setting and
// merges FASTCLAW_SANDBOX_* env vars on top. Source of truth for the
// gateway-wide sandbox pool.
func readSystemSandboxCfg(st store.Store, env *config.EnvConfig) config.SandboxCfg {
	cfg := &config.Config{}
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, NSSandbox, "", "", &cfg.Sandbox)
	}
	if env == nil {
		env = config.LoadEnv()
	}
	env.ApplyToConfig(cfg)
	return cfg.Sandbox
}

// Setting namespace constants. Each maps to one row in configs
// with kind="setting". Adding a new namespace is a one-line append; the
// scope.Setting / SettingInto helpers handle merging across scopes.
const (
	NSAgentDefaults  = "agents.defaults"
	NSSandbox        = "sandbox"
	NSObjectStore    = "objectstore"
	NSWorkspaceStore = "workspaceStore"
	NSHooks          = "hooks"
	NSPlugins        = "plugins"
	NSTaskQueue      = "taskqueue"
	NSToolProviders  = "tools.providers"
	NSToolCategories = "tools.categories"
	NSSkillsInstall  = "skills.install"
	NSSkillsEntries  = "skills.entries"
	NSMemory         = "memory"
	NSPrivacy        = "privacy"
	NSSkillsLearner  = "skillsLearner"
	NSHeartbeat      = "heartbeat"
	NSTeams          = "teams"
	NSBindings       = "bindings"
	NSObservability  = "observability"
)

// registerChannelsFromStore loads every enabled channel row from the
// dedicated channels table and starts an adapter for each.
func registerChannelsFromStore(st store.Store, mb *bus.MessageBus, chanMgr *channels.Manager) error {
	if st == nil {
		return nil
	}
	rows, err := st.ListAllChannels(context.Background())
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !r.Enabled {
			continue
		}
		if err := registerChannelFromRecord(r, mb, chanMgr, st, false); err != nil {
			slog.Warn("register channel failed",
				"type", r.Type, "user_id", r.UserID, "agent_id", r.AgentID, "error", err)
		}
	}
	return nil
}

// imgRefRegex matches markdown image references `![alt](path)`. We keep
// capture groups for both alt and path so the helper below can reuse them
// when building MediaItems and stripping the marker from the chat body.
var imgRefRegex = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)

// splitMediaFromReply pulls every local markdown image ref out of `reply` and
// turns it into a MediaItem the IM channel can upload directly:
//
//   - data:image/...;base64,…   → decode bytes inline, strip from text
//   - ![alt](/workspace/foo)    → fetch via workspace.Store, strip from text
//   - protocol links            → converted to normal link / left in place
//
// Broken data URLs are stripped so a 200KB fabricated blob never lands as raw
// chat text. Missing local image refs are kept as normal links so users still
// see what the model referenced when attachment resolution fails.
//
// sessionID = msgChatID since the gateway routes one chat per session.
func splitMediaFromReply(ctx context.Context, ws workspace.Store, agentID, projectID, sessionID, reply string) (string, []bus.MediaItem) {
	if reply == "" {
		return reply, nil
	}
	matches := imgRefRegex.FindAllStringSubmatchIndex(reply, -1)
	if len(matches) == 0 {
		return reply, nil
	}
	var items []bus.MediaItem
	var out strings.Builder
	cursor := 0
	for _, m := range matches {
		label := reply[m[2]:m[3]]
		path := reply[m[4]:m[5]]

		if imageRefHasExternalScheme(path) {
			out.WriteString(reply[cursor:m[0]])
			out.WriteString(markdownImageAsLink(label, path))
			cursor = m[1]
			continue
		}

		var bytes []byte
		var filename string

		if strings.HasPrefix(path, "data:") {
			b, name, err := decodeDataURL(path)
			if err != nil {
				// Common case: LLM hallucinates a data URL with a
				// truncated/abbreviated base64 ("...", placeholders,
				// random fake bytes). Expected — log at Debug and
				// avoid sending fabricated bytes.
				head := path
				if len(head) > 80 {
					head = head[:80] + "…"
				}
				logx.Debug(ctx, "data URL decode failed (LLM-fabricated bytes are expected; skipping fabricated image bytes)",
					"agent", agentID, "error", err, "len", len(path), "head", head)
			} else {
				bytes = b
				filename = name
			}
		} else if ws != nil {
			key := strings.TrimPrefix(path, "/workspace/")
			key = strings.TrimPrefix(key, "workspace/")
			key = strings.TrimPrefix(key, "/")
			if key != "" {
				rc, err := ws.Get(ctx, agentID, projectID, sessionID, key)
				if err != nil {
					logx.Warn(ctx, "split media: workspace get failed", "agent", agentID, "project", projectID, "session", sessionID, "key", key, "error", err)
				} else {
					data, rerr := io.ReadAll(rc)
					rc.Close()
					if rerr != nil {
						logx.Warn(ctx, "split media: read failed", "key", key, "error", rerr)
					} else {
						bytes = data
						filename = filepath.Base(key)
					}
				}
			}
		}

		if len(bytes) > 0 {
			if len(bytes) > maxAttachmentBytes {
				logx.Warn(ctx, "split media: skipping oversize attachment",
					"agent", agentID, "session", sessionID,
					"filename", filename, "size", len(bytes), "cap", maxAttachmentBytes)
			} else {
				contentType := mime.TypeByExtension(filepath.Ext(filename))
				if contentType == "" {
					contentType = http.DetectContentType(bytes)
				}
				if !strings.HasPrefix(strings.ToLower(contentType), "image/") {
					logx.Warn(ctx, "split media: skipping non-image attachment",
						"agent", agentID, "session", sessionID,
						"filename", filename, "content_type", contentType)
					bytes = nil
				} else {
					items = append(items, bus.MediaItem{
						Filename:    filename,
						ContentType: contentType,
						Bytes:       bytes,
					})
				}
			}
		}

		out.WriteString(reply[cursor:m[0]])
		if len(bytes) == 0 && path != "" && !strings.HasPrefix(path, "data:") {
			out.WriteString(markdownImageAsLink(label, path))
		}
		cursor = m[1]
		// Drop the trailing newline after the image ref if one
		// follows — keeps the body tidy when the LLM put the ref on
		// its own line.
		if cursor < len(reply) && reply[cursor] == '\n' {
			cursor++
		}
	}
	out.WriteString(reply[cursor:])
	return strings.TrimSpace(out.String()), items
}

func imageRefHasExternalScheme(path string) bool {
	u, err := url.Parse(strings.TrimSpace(path))
	return err == nil && u.Scheme != "" && !strings.EqualFold(u.Scheme, "data")
}

func markdownImageAsLink(alt, src string) string {
	alt = strings.TrimSpace(alt)
	src = strings.TrimSpace(src)
	if src == "" {
		return alt
	}
	if alt == "" {
		alt = filepath.Base(src)
	}
	if alt == "." || alt == "/" || alt == "" {
		alt = "image"
	}
	return "[" + alt + "](" + src + ")"
}

// decodeDataURL parses `data:image/png;base64,...` style URLs into raw
// bytes. Returns (bytes, suggested filename, error). Extension is
// derived from the MIME so IMs that sniff content-type by filename
// (Telegram does for documents) get a sensible default.
func decodeDataURL(dataURL string) ([]byte, string, error) {
	if !strings.HasPrefix(dataURL, "data:") {
		return nil, "", fmt.Errorf("not a data URL")
	}
	rest := dataURL[len("data:"):]
	commaIdx := strings.IndexByte(rest, ',')
	if commaIdx < 0 {
		return nil, "", fmt.Errorf("data URL missing payload")
	}
	meta := rest[:commaIdx]
	payload := rest[commaIdx+1:]
	mimeType := "application/octet-stream"
	isBase64 := false
	for _, part := range strings.Split(meta, ";") {
		switch {
		case part == "base64":
			isBase64 = true
		case strings.Contains(part, "/"):
			mimeType = part
		}
	}
	var raw []byte
	if isBase64 {
		// LLMs frequently soft-wrap long base64 payloads, putting
		// whitespace mid-string that stock StdEncoding rejects with
		// "illegal base64 data". Strip whitespace before decode and
		// fall through alternative alphabets / paddings so the
		// agent's markdown survives any of the common variants:
		// standard, URL-safe, with or without padding.
		clean := stripWhitespace(payload)
		decoded, err := decodeBase64Tolerant(clean)
		if err != nil {
			return nil, "", fmt.Errorf("base64 decode: %w", err)
		}
		raw = decoded
	} else {
		// URL-encoded text payload — rare for images but handle it.
		u, err := url.QueryUnescape(payload)
		if err != nil {
			return nil, "", fmt.Errorf("url unescape: %w", err)
		}
		raw = []byte(u)
	}
	return raw, "media" + mimeExt(mimeType), nil
}

func stripWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func decodeBase64Tolerant(s string) ([]byte, error) {
	// Try the std-alphabet variants first (LLM-emitted base64 almost
	// always uses `+/`). URL-alphabet variants are kept as long-shot
	// fallbacks but listed last so the reported error is the
	// std-alphabet failure (much more informative — URL alphabets
	// fail at byte 0 the moment they hit a `/` character, which is
	// useless for diagnosis).
	candidates := []struct {
		name string
		enc  *base64.Encoding
	}{
		{"std", base64.StdEncoding},
		{"raw_std", base64.RawStdEncoding},
		{"url", base64.URLEncoding},
		{"raw_url", base64.RawURLEncoding},
	}
	var errs []string
	for _, c := range candidates {
		if data, err := c.enc.DecodeString(s); err == nil {
			return data, nil
		} else {
			errs = append(errs, c.name+": "+err.Error())
		}
	}
	return nil, fmt.Errorf("all base64 encodings failed (%s)", strings.Join(errs, "; "))
}

// maxAttachmentBytes caps per-image outbound attachments before channel
// adapters run. Feishu image upload currently supports message images up to
// 10MB; file fallback is intentionally disabled.
const maxAttachmentBytes = 10 * 1024 * 1024

// mimeExt picks a filename extension from a MIME type — minimal table
// covering what image-tool / replicate / OpenAI image gen actually
// emit. Falls back to .bin for anything unknown.
func mimeExt(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	}
	return ".bin"
}

// buildObservabilityConfig assembles the observability.Config from the
// DB system settings (the source of truth) overlaid by env vars.
func buildObservabilityConfig(st store.Store, env *config.EnvConfig) observability.Config {
	cfg := observability.DefaultConfig()

	// Read system-level observability settings from DB if available.
	if st != nil {
		if dbCfg := readSystemObservabilityCfg(st); dbCfg != nil {
			if dbCfg.Enabled {
				cfg.Enabled = true
			}
			if dbCfg.Exporter != "" {
				cfg.Exporter = observability.ExporterKind(dbCfg.Exporter)
			}
			if dbCfg.OTLPEndpoint != "" {
				cfg.OTLPEndpoint = dbCfg.OTLPEndpoint
			}
			if dbCfg.Environment != "" {
				cfg.Environment = dbCfg.Environment
			}
			if dbCfg.ServiceName != "" {
				cfg.ServiceName = dbCfg.ServiceName
			}
			if dbCfg.SampleRatio > 0 {
				cfg.SampleRatio = dbCfg.SampleRatio
			}
			if dbCfg.LangfuseBaseURL != "" {
				cfg.LangfuseBaseURL = dbCfg.LangfuseBaseURL
			}
			if dbCfg.LangfusePublicKey != "" {
				cfg.LangfusePublicKey = dbCfg.LangfusePublicKey
			}
			if dbCfg.LangfuseSecretKey != "" {
				cfg.LangfuseSecretKey = dbCfg.LangfuseSecretKey
			}
			cfg.Capture.Input = dbCfg.CaptureInput
			cfg.Capture.Output = dbCfg.CaptureOutput
			cfg.Capture.ToolArgs = dbCfg.CaptureToolArgs
			if dbCfg.RedactionMode != "" {
				cfg.Redaction.Mode = dbCfg.RedactionMode
			}
			if dbCfg.MaxCaptureBytes > 0 {
				cfg.Redaction.MaxTextBytes = dbCfg.MaxCaptureBytes
			}
		}
	}

	// Env vars override DB values (deployment-time secrets).
	if env != nil {
		obs := &env.Observability
		if obs.Enabled {
			cfg.Enabled = true
		}
		if obs.Exporter != "" {
			cfg.Exporter = observability.ExporterKind(obs.Exporter)
		}
		if obs.OTLPEndpoint != "" {
			cfg.OTLPEndpoint = obs.OTLPEndpoint
		}
		if obs.Environment != "" {
			cfg.Environment = obs.Environment
		}
		if obs.ServiceName != "" {
			cfg.ServiceName = obs.ServiceName
		}
		if obs.SampleRatio > 0 {
			cfg.SampleRatio = obs.SampleRatio
		}
		if obs.LangfuseBaseURL != "" {
			cfg.LangfuseBaseURL = obs.LangfuseBaseURL
			cfg.Enabled = true
		}
		if obs.LangfusePublicKey != "" {
			cfg.LangfusePublicKey = obs.LangfusePublicKey
		}
		if obs.LangfuseSecretKey != "" {
			cfg.LangfuseSecretKey = obs.LangfuseSecretKey
		}
	}

	// Auto-select the Langfuse exporter when credentials are set.
	if cfg.LangfuseBaseURL != "" && cfg.LangfusePublicKey != "" && cfg.LangfuseSecretKey != "" {
		if cfg.Exporter == "" || cfg.Exporter == observability.ExporterNoop {
			cfg.Exporter = observability.ExporterLangfuseOTLPHTTP
		}
		cfg.Enabled = true
	}

	// When tracing is enabled but no capture flags were explicitly
	// configured in the DB or env, default all payload capture to on.
	// An operator who sets Langfuse credentials implicitly wants to see
	// input / output / tool details in the UI — all-dark is worse UX
	// than all-on, and they can opt individual fields out via the DB
	// system settings page once they've seen what's captured.
	if cfg.Enabled && !cfg.Capture.Input && !cfg.Capture.Output &&
		!cfg.Capture.ToolArgs && !cfg.Capture.ToolResult {
		cfg.Capture.Input = true
		cfg.Capture.Output = true
		cfg.Capture.ToolArgs = true
		cfg.Capture.ToolResult = true
	}

	return cfg
}

// readSystemObservabilityCfg reads observability config from system_settings.
// Returns nil when no settings are stored.
func readSystemObservabilityCfg(st store.Store) *config.ObservabilityCfg {
	if st == nil {
		return nil
	}
	var out config.ObservabilityCfg
	if err := scope.SettingInto(context.Background(), st, NSObservability, "", "", &out); err != nil {
		return nil
	}
	return &out
}
