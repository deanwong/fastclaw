package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/api"
	"github.com/fastclaw-ai/fastclaw/internal/apmlog"
	"github.com/fastclaw-ai/fastclaw/internal/apmtrace"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/daemon"
	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/gateway"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/plugin"
	"github.com/fastclaw-ai/fastclaw/internal/pubsub"
	"github.com/fastclaw-ai/fastclaw/internal/redisx"
	"github.com/fastclaw-ai/fastclaw/internal/setup"
	"github.com/fastclaw-ai/fastclaw/internal/shutdown"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/turnlifecycle"
)

// apiResolver adapts *gateway.Gateway to api.UserResolver.
type apiResolver struct {
	gw *gateway.Gateway
}

func (a *apiResolver) UserSpaceFor(userID string) (*api.UserSpaceView, error) {
	sp, err := a.gw.UserSpaceFor(userID)
	if err != nil {
		return nil, err
	}
	return &api.UserSpaceView{
		UserID: sp.UserID,
		Agents: sp.Agents,
		Config: sp.Config,
	}, nil
}

func (a *apiResolver) LocalAgentManager() *agent.Manager { return a.gw.LocalAgentManager() }
func (a *apiResolver) IsCloudMode() bool                 { return a.gw.IsCloudMode() }
func (a *apiResolver) InvalidateUser(userID string)      { a.gw.InvalidateUser(userID) }

// InvalidateAgent forwards to the gateway so agent-scope mutations
// (PUT /api/agents/{id} model change, agent-scope provider/setting
// writes) actually drop the cached UserSpace. Without this method on
// the resolver, setup.invalidateAgent's type assertion silently fails
// and chat keeps firing the pre-change model until the 30-min idle
// eviction kicks in.
func (a *apiResolver) InvalidateAgent(agentID string) { a.gw.InvalidateAgent(agentID) }

func (a *apiResolver) EnsureAgent(ctx context.Context, userID, agentID string) error {
	return a.gw.EnsureAgent(ctx, userID, agentID)
}

// ReloadAgents drops every cached UserSpace so each one reloads on the
// next request. setup.invalidateScope's system-scope branch type-
// asserts the resolver to this interface — without the method the
// assertion silently fails and a system-scope settings save (sandbox,
// agents.defaults, …) leaves the running gateway pinned to its pre-
// save snapshot, surfacing as "model is empty" mysteries on the next
// chat turn.
func (a *apiResolver) ReloadAgents() error { return a.gw.ReloadAgents() }

// RegisterChannelFromConfig hot-starts a freshly-saved channel row.
// Called by setup handlers after they persist a new bot config so the
// adapter starts polling without a process restart.
func (a *apiResolver) RegisterChannel(rec store.ChannelRecord) error {
	return a.gw.RegisterChannel(rec)
}

func (a *apiResolver) RegisterChannelFromConfig(rec store.ConfigRecord) error {
	return a.gw.RegisterChannelFromConfig(rec)
}

func (a *apiResolver) UnregisterChannel(channelType, accountID string) {
	a.gw.UnregisterChannel(channelType, accountID)
}

func (a *apiResolver) DispatchFeishuWebhook(ctx context.Context, accountID string, body []byte) ([]byte, int, error) {
	return a.gw.DispatchFeishuWebhook(ctx, accountID, body)
}

func (a *apiResolver) DispatchLINEWebhook(ctx context.Context, accountID string, body []byte, signature string) ([]byte, int, error) {
	return a.gw.DispatchLINEWebhook(ctx, accountID, body, signature)
}

// pluginController adapts the gateway's plugin.Manager to the
// interface setup.Server expects, so the admin plugin endpoints can
// query real runtime state and hot-apply config changes without
// setup importing internal/plugin directly.
type pluginController struct {
	mgr *plugin.Manager
}

func (p *pluginController) PluginsInfo() []setup.PluginInfo {
	if p == nil || p.mgr == nil {
		return nil
	}
	instances := p.mgr.Plugins()
	out := make([]setup.PluginInfo, 0, len(instances))
	for _, inst := range instances {
		if inst == nil || inst.Manifest == nil {
			continue
		}
		running := inst.Process != nil && inst.Process.IsRunning()
		out = append(out, setup.PluginInfo{
			ID:           inst.Manifest.ID,
			Name:         inst.Manifest.Name,
			Type:         inst.Manifest.Type,
			Version:      inst.Manifest.Version,
			Description:  inst.Manifest.Description,
			Capabilities: inst.Manifest.Capabilities,
			Enabled:      inst.Enabled,
			Running:      running,
		})
	}
	return out
}

func (p *pluginController) UpdatePluginConfig(ctx context.Context, id string, enabled bool, cfg map[string]interface{}) error {
	if p == nil || p.mgr == nil {
		return fmt.Errorf("plugin manager not available")
	}
	return p.mgr.UpdatePluginConfig(ctx, id, enabled, cfg)
}

func main() {
	rootCmd := &cobra.Command{
		Use:   "fastclaw",
		Short: "FastClaw - Multi-User AI Agent Platform",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGateway(18953)
		},
	}

	rootCmd.AddCommand(gatewayCmd())
	rootCmd.AddCommand(configCmd())
	rootCmd.AddCommand(skillCmd())
	rootCmd.AddCommand(versionCmd())
	rootCmd.AddCommand(upgradeCmd())
	rootCmd.AddCommand(pluginCmd())
	rootCmd.AddCommand(providerCmd())
	rootCmd.AddCommand(sandboxCmd())
	rootCmd.AddCommand(policyCmd())
	rootCmd.AddCommand(daemonCmd())
	rootCmd.AddCommand(adminCmd())
	rootCmd.AddCommand(apikeyCmd())
	rootCmd.AddCommand(agentsCmd())
	rootCmd.AddCommand(enterpriseAuthCmd())
	rootCmd.AddCommand(sessionCmd())
	rootCmd.AddCommand(migrateDBCmd())
	rootCmd.AddCommand(migrateChannelsCmd())
	rootCmd.AddCommand(migrateWorkspaceStoreCmd())

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func gatewayCmd() *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:   "gateway",
		Short: "Start the FastClaw gateway",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGateway(port)
		},
	}
	cmd.Flags().IntVar(&port, "port", 18953, "port for setup wizard / web UI")
	return cmd
}

func runGateway(port int) error {
	// Seed the plugin package's default host info before any manager
	// is constructed so manifest.minHostVersion checks run during
	// gateway.New()'s Discover() see the right host version.
	plugin.DefaultHostInfo = plugin.HostInfo{Name: "talentview", Version: version}
	env := config.LoadEnv()
	level, ok := parseLogLevel(env.Log.Level)
	baseLogHandler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: level,
	})
	apmLogger, flushAPM, apmErr := initializeAPMLogger(env, level)
	defer flushAPM()
	logHandler := observability.NewLogContextHandler(
		apmlog.NewHandler(baseLogHandler, apmLogger),
	)
	slog.SetDefault(slog.New(logHandler))
	if apmErr != nil {
		slog.Warn("ht-apm logger disabled", "error", apmErr)
	} else if apmLogger != nil {
		slog.Info("ht-apm logger enabled")
	}
	if env.Log.Level != "" && !ok {
		slog.Warn("invalid FASTCLAW_LOG_LEVEL; falling back to info",
			"value", env.Log.Level)
	}
	if env.Gateway.Port > 0 {
		port = env.Gateway.Port
	}

	agent.InstallBundledSkills()

	if err := daemon.WritePIDFile(); err != nil {
		slog.Warn("failed to write PID file", "error", err)
	}
	defer daemon.RemovePIDFile()

	gw, err := gateway.New(env)
	if err != nil {
		return fmt.Errorf("create gateway: %w", err)
	}

	// Remove credential-bearing env vars from the process environment
	// now that boot config has been read. Closes the /proc/<pid>/environ
	// path that a shell-having LLM could otherwise use to recover the
	// daemon's storage DSN and object-store keys. See
	// config.ScrubBootSecrets for the trade-off note.
	config.ScrubBootSecrets()

	authResolver, err := auth.NewResolver(gw.Store())
	if err != nil {
		return fmt.Errorf("create auth resolver: %w", err)
	}
	authResolver.SetGatewayOverrides(enterpriseauth.GatewayConfigOverrides{
		SecretKey: strings.TrimSpace(env.EnterpriseAuth.GatewaySecretKey),
	})

	gwCfg := &config.GatewayCfg{
		Port:     port,
		Bind:     env.Gateway.Bind,
		BasePath: env.Gateway.BasePath,
		HTTP: config.GatewayHTTP{
			Endpoints: config.GatewayHTTPEndpoints{
				ChatCompletions: config.GatewayEndpoint{Enabled: true},
				Agents:          config.GatewayEndpoint{Enabled: true},
			},
		},
	}

	turnLifecycleRegistry := turnlifecycle.NewRegistry()
	turnLifecycle, err := buildTurnLifecycleCoordinator(env, gw.Store(), turnLifecycleRegistry)
	if err != nil {
		return fmt.Errorf("create turn lifecycle coordinator: %w", err)
	}

	shutdownState := shutdown.NewState()
	webSrv := setup.NewServer(port)
	webSrv.SetBasePath(env.Gateway.BasePath)
	webSrv.SetTaskQueue(gw.TaskQueue())
	webSrv.SetGatewayConfig(gwCfg)
	webSrv.SetUserResolver(&apiResolver{gw: gw})
	webSrv.SetStore(gw.Store())
	webSrv.SetWorkspace(gw.Workspace())
	webSrv.SetUsageMeter(gw.Usage())
	webSrv.SetAuth(authResolver)
	webSrv.SetWebChannel(gw.WebChannel())
	webSrv.SetShutdownState(shutdownState)
	webSrv.SetTurnLifecycleCoordinator(turnLifecycle)
	if pm := gw.PluginManager(); pm != nil {
		webSrv.SetPluginController(&pluginController{mgr: pm})
	}
	if !env.APM.HTTPTraceEnabled {
		if apmLogger != nil {
			slog.Info("ht-apm http tracing disabled by env",
				"var", "FASTCLAW_APM_HTTP_TRACE_ENABLED")
		}
	} else {
		traceSkipPaths := apmtrace.SkipPathsWithBasePath(env.Gateway.BasePath, []string{
			"/health",
			"/healthz",
			"/livez",
			"/metrics",
			"/readyz",
			"/api/chat/stream",
			"/api/chat/subscribe",
			"/v1/chat/completions",
			"/ws",
		})
		traceMiddleware, traceErr := apmtrace.NewHTTPMiddleware("fastclaw-http", traceSkipPaths)
		if traceErr != nil {
			slog.Warn("ht-apm http tracing disabled", "error", traceErr)
		} else {
			webSrv.UseHTTPMiddleware(traceMiddleware)
			slog.Info("ht-apm http tracing enabled")
		}
	}
	// Share the chat-event hub so bus-fired web turns (cron / goal
	// continuation / heartbeat / sub-agent) stream through the same
	// SSE pipeline a user-typed turn uses. Must be wired before
	// gw.Run() starts the bus consumer.
	gw.SetChatEvents(webSrv.ChatEventHub())
	gw.SetTurnLifecycleRegistry(turnLifecycleRegistry)

	apiSrv := api.NewServer(&apiResolver{gw: gw}, authResolver, gwCfg)
	webSrv.SetAPIServer(apiSrv)

	bindMode := gwCfg.Bind
	if bindMode == "" {
		bindMode = "loopback"
	}
	basePath := setup.NormalizeBasePath(env.Gateway.BasePath)
	slog.Info("gateway starting", "port", port, "bind", bindMode, "basePath", basePath)

	// Wire signal handling manually (rather than signal.NotifyContext)
	// so a second Ctrl-C after graceful shutdown starts can force-exit
	// the process. Without this escape hatch, a plugin subprocess that
	// hangs during shutdown would leave the user stuck in an
	// unresponsive terminal — see docs/plugin/plugin-review.md §3.7.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		shutdownState.StartDrain()
		slog.Info("shutdown signal received, entering drain mode (press Ctrl-C again to force exit)")
		cancel()
		<-sigCh
		slog.Warn("second shutdown signal received, forcing exit")
		os.Exit(130)
	}()
	if err := turnLifecycle.Start(ctx); err != nil {
		return fmt.Errorf("start turn lifecycle coordinator: %w", err)
	}
	startPProfServer(ctx, env.PProf)
	go func() {
		if err := webSrv.Run(ctx); err != nil {
			slog.Error("web server error", "error", err)
		}
	}()

	url := fmt.Sprintf("http://localhost:%d%s", port, basePath)
	slog.Info("web UI available", "url", url)
	// Auto-open the browser when this looks like a fresh install.
	if n, _ := countUsersSafe(gw); n == 0 {
		go openBrowser(url)
	}

	return gw.Run(ctx)
}

func buildTurnLifecycleCoordinator(env *config.EnvConfig, st store.Store, reg turnlifecycle.Registry) (*turnlifecycle.Coordinator, error) {
	if env == nil || !env.TurnLifecycle.Enabled || !env.PubSub.Enabled {
		return turnlifecycle.NewCoordinator(nil, nil, reg), nil
	}
	channel := env.PubSub.Channel
	switch env.PubSub.Backend {
	case "", "pg":
		if dbs, ok := st.(interface{ DB() *sql.DB }); ok {
			if dialecter, ok := st.(interface{ Dialect() string }); ok && dialecter.Dialect() != "postgres" {
				return nil, fmt.Errorf("turnlifecycle pg backend requires postgres store, got %q", dialecter.Dialect())
			}
			dsn := env.PubSub.PGDSN
			if dsn == "" {
				if dsner, ok := st.(interface{ DSN() string }); ok {
					dsn = dsner.DSN()
				}
			}
			if dsn == "" {
				return nil, fmt.Errorf("turnlifecycle pg backend requires FASTCLAW_PUBSUB_PG_DSN or store DSN")
			}
			return turnlifecycle.NewCoordinator(pubsub.NewPGBroadcaster(dbs.DB(), channel), pubsub.NewPGListener(dsn, channel), reg), nil
		}
		return nil, fmt.Errorf("turnlifecycle pg backend requires sql store")
	case "redis":
		client, err := buildRedisClient(env.Redis.URL)
		if err != nil {
			return nil, err
		}
		return turnlifecycle.NewCoordinator(pubsub.NewRedisPublisher(client, channel), pubsub.NewRedisSubscriber(client, channel), reg), nil
	default:
		return nil, fmt.Errorf("unsupported pubsub backend %q", env.PubSub.Backend)
	}
}

func buildRedisClient(raw string) (redisx.Client, error) {
	cfg, err := redisx.ParseRedisURL(raw)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	client, err := redisx.NewUniversalClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("build redis client: %w", err)
	}
	if err := client.Ping(context.Background()).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return client, nil
}

func parseLogLevel(raw string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, true
	case "debug":
		return slog.LevelDebug, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

func initializeAPMLogger(env *config.EnvConfig, level slog.Level) (apmlog.Logger, func(), error) {
	if !env.APM.LoggerEnabled {
		return nil, func() {}, nil
	}
	return apmlog.NewLoggerFromEnv(level)
}

func countUsersSafe(gw *gateway.Gateway) (int, error) {
	st := gw.Store()
	if st == nil {
		return 0, nil
	}
	return st.CountUsers(context.Background())
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	cmd.Run()
}
