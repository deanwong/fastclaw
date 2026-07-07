package setup

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/api"
	"github.com/fastclaw-ai/fastclaw/internal/api/openapi"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/shutdown"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/taskqueue"
	"github.com/fastclaw-ai/fastclaw/internal/turnlifecycle"
	"github.com/fastclaw-ai/fastclaw/internal/usage"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/webchatadmission"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// AgentHandle is the surface the web UI uses to talk to a running agent.
type AgentHandle interface {
	Name() string
	HandleWebChat(ctx context.Context, sessionId, projectIdHint, userID, text string, imageURLs []string, params map[string]any) string
	HandleWebChatStream(ctx context.Context, sessionId, projectIdHint, userID, text string, imageURLs []string, params map[string]any, events chan<- agent.ChatEvent) string
	// SteerWeb buffers a message into an in-flight turn for the session;
	// returns false when no turn is running (caller falls back to a
	// normal send).
	SteerWeb(sessionId, projectIDHint, text string) bool
	WebChatHistory(sessionId string) []map[string]any
	// WebChatContextBudget returns the current context-window budget for a
	// session so a page reload can seed the context meter (the live
	// context_status SSE event is not persisted).
	WebChatContextBudget(sessionId string) agent.ContextBudget
	WebChatSessions() []session.WebSession
	DeleteWebChatSession(sessionId string) error
	RenameWebChatSession(sessionId, title string) error
	// MoveWebChatSession reassigns the chat to a different project (or
	// detaches when projectID==""). Migrates workspace files between
	// the old and new scope dirs and releases any active sandbox so
	// the next turn cold-starts at the new bind-mount path.
	MoveWebChatSession(ctx context.Context, sessionId, projectID string) error
	ReloadWorkspaceFiles()
	// WriteSessionAttachments materializes user-uploaded bytes (data
	// URLs / HTTPS URLs) into the agent's session workspace so skills can
	// read them via /workspace/<filename>. Returns the relative filenames
	// in input order; catalog/blob persistence failures are returned.
	WriteSessionAttachments(ctx context.Context, sessionID, projectID string, atts []agent.Attachment) ([]string, error)
	// RegisteredTools returns the live tool registry projection — what
	// this agent currently has loaded (built-ins + MCP + plugin tools).
	// Used by the Tools tab to render the allowlist checkbox picker.
	RegisteredTools() []tools.ToolInfo
}

// AgentProvider is implemented by gateway.UserSpace's agent manager — used
// by handlers that legitimately need to enumerate the *current caller's*
// agents (resolved through the user resolver, not from a global pool).
type AgentProvider interface {
	AllAgents() []AgentHandle
	AgentByID(id string) AgentHandle
	ReloadAgents() error
}

// Server hosts the web UI + admin API. Multi-user is unconditional —
// every request must resolve to a real users.id via the auth.Resolver.
type Server struct {
	port           int
	bind           string
	basePath       string
	gatewayCfg     *config.GatewayCfg
	userResolver   api.UserResolver
	taskQueue      *taskqueue.Queue
	apiServer      *api.Server
	authResolver   *auth.Resolver
	accounts       *users.Accounts
	apikeys        *users.APIKeys
	dataStore      store.Store
	workspaceStore workspace.Store
	workspaceUsage store.WorkspaceFSUsageStore
	webChan        *channels.WebChannel
	// chatEvents fans live agent chat events out to subscribed SSE
	// clients across browser tabs. Lazy-init on first use so older
	// callers that didn't wire it explicitly still work.
	chatEvents    *agent.EventHub
	turnLifecycle *turnlifecycle.Coordinator
	chatAdmission *webchatadmission.Local
	usage         usage.Meter
	startedAt     time.Time
	workspace     *workspace.WorkspaceRuntime
	shutdown      *shutdown.State
	middleware    []func(http.Handler) http.Handler
	plugins       PluginController
}

// PluginController is the surface the admin plugin handlers need from
// the gateway's plugin manager. Kept as an interface so this package
// does not import internal/plugin directly.
type PluginController interface {
	// PluginsInfo returns a snapshot of every discovered plugin.
	PluginsInfo() []PluginInfo
	// UpdatePluginConfig restarts a single plugin under the new
	// enabled/config values. Called from handleUpdatePlugin so config
	// edits take effect without a full gateway restart.
	UpdatePluginConfig(ctx context.Context, id string, enabled bool, config map[string]interface{}) error
}

// PluginInfo is the plain-data view of one plugin, populated from the
// manager's manifest + live process state.
type PluginInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name,omitempty"`
	Type         string   `json:"type,omitempty"`
	Version      string   `json:"version,omitempty"`
	Description  string   `json:"description,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Enabled      bool     `json:"enabled"`
	Running      bool     `json:"running"`
}

// NewServer creates a setup wizard server on the given port.
func NewServer(port int) *Server {
	return &Server{
		port:          port,
		bind:          "loopback",
		startedAt:     time.Now(),
		chatAdmission: webchatadmission.NewLocal(config.WebChatAdmissionCfg{}),
	}
}

func NormalizeBasePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || p == "/" {
		return ""
	}
	p = "/" + strings.Trim(p, "/")
	return p
}

func (s *Server) SetBasePath(basePath string) {
	s.basePath = NormalizeBasePath(basePath)
}

// SetGatewayConfig sets the gateway configuration for bind address and HTTP endpoints.
func (s *Server) SetGatewayConfig(cfg *config.GatewayCfg) {
	s.gatewayCfg = cfg
	if cfg.Bind != "" {
		s.bind = cfg.Bind
	}
	if cfg.Port > 0 {
		s.port = cfg.Port
	}
	if cfg.BasePath != "" {
		s.SetBasePath(cfg.BasePath)
	}
}

// SetTaskQueue sets the task queue for the tasks API endpoint.
func (s *Server) SetTaskQueue(tq *taskqueue.Queue) {
	s.taskQueue = tq
}

// SetAPIServer sets the OpenAI-compatible API server for /v1/* and /ws routes.
func (s *Server) SetAPIServer(apiSrv *api.Server) {
	s.apiServer = apiSrv
	if apiSrv != nil {
		apiSrv.SetOpenAPIServer(s.newOpenAPIServer())
		apiSrv.SetStore(s.dataStore)
	}
}

// SetUserResolver sets the per-user agent routing resolver.
func (s *Server) SetUserResolver(resolver api.UserResolver) {
	s.userResolver = resolver
}

// SetStore sets the storage backend.
func (s *Server) SetStore(st store.Store) {
	s.dataStore = st
	if s.apiServer != nil {
		s.apiServer.SetOpenAPIServer(s.newOpenAPIServer())
		s.apiServer.SetStore(st)
	}
	if st != nil {
		s.accounts, _ = users.NewAccounts(st)
		s.apikeys, _ = users.NewAPIKeys(st)
		if usageStore, ok := st.(store.WorkspaceFSUsageStore); ok {
			s.workspaceUsage = usageStore
		}
		s.chatAdmission = webchatadmission.NewLocal(readSystemWebChatAdmissionCfg(st))
	}
}

func (s *Server) SetWebChatAdmission(admission *webchatadmission.Local) {
	s.chatAdmission = admission
}

// SetWorkspaceStore installs the catalog-backed workspace store used by
// runtime file and skill hydration paths.
func (s *Server) SetWorkspaceStore(ws workspace.Store) {
	s.workspaceStore = ws
	if s.apiServer != nil {
		s.apiServer.SetOpenAPIServer(s.newOpenAPIServer())
	}
}

// SetWorkspace installs the chat workspace runtime and its catalog-backed
// Store facade.
func (s *Server) SetWorkspace(ws *workspace.WorkspaceRuntime) {
	s.workspace = ws
	if ws != nil {
		s.workspaceStore = ws.Store
		if s.apiServer != nil {
			s.apiServer.SetOpenAPIServer(s.newOpenAPIServer())
		}
	}
}

func (s *Server) newOpenAPIServer() *openapi.Server {
	return openapi.NewServer(openapi.Deps{
		Store:              s.dataStore,
		WorkspaceStore:     s.workspaceStore,
		AllowSubjectUserID: allowOpenAPISubjectUserID(),
	})
}

func allowOpenAPISubjectUserID() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("FASTCLAW_OPENAPI_ALLOW_SUBJECT_USER_ID")))
	return v == "1" || v == "true" || v == "yes"
}

// SetUsageMeter installs the per-tenant resource counter.
func (s *Server) SetUsageMeter(m usage.Meter) {
	s.usage = m
}

func (s *Server) SetWorkspaceUsageStore(st store.WorkspaceFSUsageStore) {
	s.workspaceUsage = st
}

// SetAuth installs the auth resolver. Required.
func (s *Server) SetAuth(resolver *auth.Resolver) {
	s.authResolver = resolver
}

// SetWebChannel installs the in-process fan-out used by the SSE
// subscription endpoint. When set, /api/chat/subscribe holds an SSE
// stream open per (agent, session) pair and forwards every outbound
// message routed to channel="web" — this is what surfaces cron-fired
// agent replies live in the dashboard chat panel.
func (s *Server) SetWebChannel(wc *channels.WebChannel) {
	s.webChan = wc
}

func (s *Server) SetShutdownState(st *shutdown.State) {
	s.shutdown = st
}

func (s *Server) SetTurnLifecycleCoordinator(svc *turnlifecycle.Coordinator) {
	s.turnLifecycle = svc
}

// SetPluginController wires the plugin manager adapter. Optional — when
// nil, /api/plugins endpoints fall back to filesystem-only scanning so
// static admin UIs still render without a running plugin manager.
func (s *Server) SetPluginController(pc PluginController) {
	s.plugins = pc
}

func (s *Server) UseHTTPMiddleware(middleware func(http.Handler) http.Handler) {
	if middleware != nil {
		s.middleware = append(s.middleware, middleware)
	}
}

// chatEventHub returns the lazy-initialized hub. Centralized so every
// chat handler reaches the same instance — without this, the streaming
// handler's hub publish would never reach the subscribe handler.
func (s *Server) chatEventHub() *agent.EventHub {
	if s.chatEvents == nil {
		s.chatEvents = agent.NewEventHub()
	}
	return s.chatEvents
}

// ChatEventHub exposes the hub so the gateway can attach a stream
// pipeline onto bus-fired web turns (cron / goal continuation /
// heartbeat / sub-agent), giving them the same SSE streaming a
// user-typed turn gets. Wraps chatEventHub's lazy-init.
func (s *Server) ChatEventHub() *agent.EventHub { return s.chatEventHub() }

// authMiddleware wraps the auth.Resolver's Middleware. Required for every
// authenticated route.
func (s *Server) authMiddleware(next http.HandlerFunc) http.HandlerFunc {
	if s.authResolver == nil {
		return func(w http.ResponseWriter, r *http.Request) {
			jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "auth not configured"})
		}
	}
	return s.authResolver.Middleware(next)
}

// optionalAuth is the bootstrap-friendly variant for endpoints reachable
// before login (status, login, onboard).
func (s *Server) optionalAuth(next http.HandlerFunc) http.HandlerFunc {
	if s.authResolver == nil {
		return next
	}
	return s.authResolver.Optional(next)
}

// requireSuperAdmin gates handlers behind platform-admin authority:
// either a super_admin session or a type=admin apikey. Despite the name,
// this accepts both — the apikey path is the only way a programmatic
// admin client can hit /api/admin/* without a browser cookie. Use
// auth.RequireSuperAdmin directly for the rare cases that need the
// session-only flavor.
func (s *Server) requireSuperAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.authMiddleware(auth.RequirePlatformAdmin(next))
}

// Run starts the HTTP server and blocks until the context is canceled.
func (s *Server) Run(ctx context.Context) error {
	mux := http.NewServeMux()

	// Health probes (unauthenticated).
	healthz := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}
	readyz := func(w http.ResponseWriter, _ *http.Request) {
		if s.isDraining() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("draining"))
			return
		}
		healthz(w, nil)
	}
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /livez", healthz)
	mux.HandleFunc("GET /readyz", readyz)

	auth := s.authMiddleware
	opt := s.optionalAuth
	admin := s.requireSuperAdmin

	// Bootstrap / login.
	mux.HandleFunc("GET /api/status", opt(s.handleStatus))
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", auth(s.handleLogout))
	mux.HandleFunc("GET /api/me", auth(s.handleMe))
	mux.HandleFunc("GET /api/me/workspace-usage", auth(s.handleGetMyWorkspaceUsage))
	mux.HandleFunc("POST /api/me/workspace-usage/sessions/archive", auth(s.handleArchiveMyWorkspaceUsageSession))
	mux.HandleFunc("PUT /api/me", auth(s.handleUpdateMe))
	mux.HandleFunc("POST /api/me/password", auth(s.handleChangeMyPassword))
	mux.HandleFunc("POST /api/test-provider", opt(s.handleTestProvider))
	mux.HandleFunc("POST /api/onboard", s.handleOnboard)
	mux.HandleFunc("POST /api/register", s.handleRegister)
	mux.HandleFunc("GET /api/admin/registration", admin(s.handleGetRegistration))
	mux.HandleFunc("PUT /api/admin/registration", admin(s.handleSetRegistration))
	mux.HandleFunc("GET /api/admin/chats", admin(s.handleAdminChats))
	mux.HandleFunc("GET /api/admin/workspace-usage", admin(s.handleGetWorkspaceUsage))
	mux.HandleFunc("GET /api/admin/workspace-usage/users", admin(s.handleListWorkspaceUsageUsers))
	mux.HandleFunc("GET /api/admin/workspace-usage/quota-users", admin(s.handleListWorkspaceUsageQuotaUsers))
	mux.HandleFunc("GET /api/admin/workspace-usage/settings", admin(s.handleGetWorkspaceUsageSettings))
	mux.HandleFunc("PUT /api/admin/workspace-usage/settings", admin(s.handlePutWorkspaceUsageSettings))
	mux.HandleFunc("GET /api/admin/workspace-usage/users/{userId}/sessions", admin(s.handleListWorkspaceUsageUserSessions))
	mux.HandleFunc("PUT /api/admin/workspace-usage/users/{userId}/quota", admin(s.handlePutWorkspaceUsageUserQuota))
	mux.HandleFunc("POST /api/admin/workspace-usage/users/{userId}/sessions/archive", admin(s.handleArchiveWorkspaceUsageUserSession))
	mux.HandleFunc("GET /api/admin/workspace-usage/agents/{agentId}/sessions", admin(s.handleListWorkspaceUsageAgentSessions))
	mux.HandleFunc("GET /api/admin/web-chat/admission", admin(s.handleGetWebChatAdmission))
	mux.HandleFunc("PUT /api/admin/web-chat/admission", admin(s.handlePutWebChatAdmission))
	mux.HandleFunc("PATCH /api/admin/web-chat/admission", admin(s.handlePatchWebChatAdmission))
	mux.HandleFunc("GET /api/admin/agents/platform-assistant", admin(s.handleGetPlatformAssistant))
	mux.HandleFunc("POST /api/admin/agents/platform-assistant/ensure", admin(s.handleEnsurePlatformAssistant))
	mux.HandleFunc("PATCH /api/admin/agents/platform-assistant", admin(s.handlePatchPlatformAssistant))

	// Per-user config (system_settings + scoped providers/channels).
	mux.HandleFunc("GET /api/config", auth(s.handleGetConfig))
	mux.HandleFunc("POST /api/config", auth(s.handleUpdateConfig))

	// Chat
	mux.HandleFunc("POST /api/chat", auth(s.handleChat))
	mux.HandleFunc("POST /api/chat/stream", auth(s.handleChatStream))
	mux.HandleFunc("POST /api/chat/stop", auth(s.handleChatStop))
	mux.HandleFunc("POST /api/chat/steer", auth(s.handleChatSteer))
	mux.HandleFunc("GET /api/chat/history", auth(s.handleChatHistory))
	mux.HandleFunc("GET /api/chat/todo", auth(s.handleChatTodo))
	mux.HandleFunc("GET /api/chat/sessions", auth(s.handleChatSessions))
	mux.HandleFunc("PUT /api/chat/sessions/{key}", auth(s.handleRenameSession))
	mux.HandleFunc("DELETE /api/chat/sessions/{key}", auth(s.handleDeleteSession))
	mux.HandleFunc("PATCH /api/chat/sessions/{key}/project", auth(s.handleMoveSessionProject))
	// Long-lived SSE subscription so cron-fired (and other async)
	// messages reach the open chat panel without a manual refresh.
	mux.HandleFunc("GET /api/chat/subscribe", auth(s.handleChatSubscribe))

	// Agents
	mux.HandleFunc("GET /api/agents", auth(s.handleListAgents))
	mux.HandleFunc("POST /api/agents", auth(s.handleCreateAgent))
	mux.HandleFunc("GET /api/agents/shared/public", auth(s.handleListPublicSharedAgents))
	mux.HandleFunc("GET /api/agents/shared/restricted", auth(s.handleListRestrictedSharedAgents))
	mux.HandleFunc("GET /api/agents/{id}", auth(s.handleGetAgent))
	mux.HandleFunc("PUT /api/agents/{id}", auth(s.handleUpdateAgent))
	mux.HandleFunc("GET /api/agents/{id}/acl", auth(s.handleGetAgentACL))
	mux.HandleFunc("PUT /api/agents/{id}/acl", auth(s.handlePutAgentACL))
	mux.HandleFunc("GET /api/agents/{id}/config", auth(s.handleGetAgentConfig))
	mux.HandleFunc("GET /api/agents/{id}/tools/registered", auth(s.handleListAgentRegisteredTools))
	mux.HandleFunc("DELETE /api/agents/{id}", auth(s.handleDeleteAgent))

	// Groups
	mux.HandleFunc("GET /api/groups", auth(s.handleListGroups))
	mux.HandleFunc("GET /api/groups/options", auth(s.handleSearchGroupOptions))
	mux.HandleFunc("POST /api/groups", auth(s.handleCreateGroup))
	mux.HandleFunc("GET /api/groups/{id}", auth(s.handleGetGroup))
	mux.HandleFunc("PUT /api/groups/{id}", auth(s.handleUpdateGroup))
	mux.HandleFunc("DELETE /api/groups/{id}", auth(s.handleDeleteGroup))

	mux.HandleFunc("GET /api/agents/{id}/files", auth(s.handleAgentFileList))
	mux.HandleFunc("GET /api/agents/{id}/files/head", auth(s.handleAgentFileHead))
	mux.HandleFunc("GET /api/agents/{id}/files/delta", auth(s.handleAgentFileDelta))
	mux.HandleFunc("GET /api/agents/{id}/files.zip", auth(s.handleAgentFilesZip))
	mux.HandleFunc("GET /api/agents/{id}/files/{path...}", auth(s.handleAgentFile))
	mux.HandleFunc("PATCH /api/agents/{id}/files/{path...}", auth(s.handleAgentFilePatch))
	mux.HandleFunc("DELETE /api/agents/{id}/files/{path...}", auth(s.handleAgentFileDelete))
	mux.HandleFunc("POST /api/agents/{id}/files", auth(s.handleAgentFileUpload))
	// Self-hosted-only: opens the workspace dir in the operator's
	// native file browser (Finder/Explorer/xdg-open). Hosted
	// deployments 403 inside the handler — chatters there don't
	// own the daemon's filesystem.
	mux.HandleFunc("POST /api/agents/{id}/workspace/reveal", auth(s.handleAgentWorkspaceReveal))

	mux.HandleFunc("GET /api/agents/{id}/system-files/{name}", auth(s.handleGetAgentSystemFile))
	mux.HandleFunc("PUT /api/agents/{id}/system-files/{name}", auth(s.handlePutAgentSystemFile))
	mux.HandleFunc("DELETE /api/agents/{id}/system-files/{name}", auth(s.handleDeleteAgentSystemFile))

	// Per-agent projects: named workspace folders that group chats and
	// share files across all sessions inside them. POST .../sessions
	// is the "New chat in project" path — pre-creates the session row
	// stamped with project_id so the very first turn already routes
	// workspace IO to projects/<pid>/.
	mux.HandleFunc("GET /api/agents/{id}/projects", auth(s.handleListProjects))
	mux.HandleFunc("POST /api/agents/{id}/projects", auth(s.handleCreateProject))
	mux.HandleFunc("PATCH /api/agents/{id}/projects/{pid}", auth(s.handleUpdateProject))
	mux.HandleFunc("DELETE /api/agents/{id}/projects/{pid}", auth(s.handleDeleteProject))

	// Per-agent channels (IM bot bindings)
	mux.HandleFunc("GET /api/agents/{id}/channels", auth(s.handleListAgentChannels))
	mux.HandleFunc("POST /api/agents/{id}/channels/telegram", auth(s.handleConnectAgentTelegram))
	mux.HandleFunc("POST /api/agents/{id}/channels/discord", auth(s.handleConnectAgentDiscord))
	mux.HandleFunc("POST /api/agents/{id}/channels/slack", auth(s.handleConnectAgentSlack))
	mux.HandleFunc("POST /api/agents/{id}/channels/wechat/login", auth(s.handleStartAgentWeChatLogin))
	mux.HandleFunc("GET /api/agents/{id}/channels/wechat/login/status", auth(s.handleAgentWeChatLoginStatus))
	mux.HandleFunc("POST /api/agents/{id}/channels/wecom", auth(s.handleConnectAgentWeCom))
	mux.HandleFunc("POST /api/agents/{id}/channels/line", auth(s.handleConnectAgentLINE))
	mux.HandleFunc("POST /api/agents/{id}/channels/feishu", auth(s.handleConnectAgentFeishu))
	mux.HandleFunc("DELETE /api/agents/{id}/channels/{type}/{accountId}", auth(s.handleDisconnectAgentChannel))

	// Feishu (飞书) event webhook. UNAUTHENTICATED — Feishu posts here
	// without a fastclaw bearer token. Per-event security comes from
	// the verification_token validated inside the adapter against the
	// payload's header.token. The {appId} path segment scopes the
	// receive to one registered channel.
	mux.HandleFunc("POST /api/feishu/webhook/{appId}", s.handleFeishuWebhook)

	// LINE Messaging API event webhook. UNAUTHENTICATED at the fastclaw
	// layer — per-event security is HMAC-SHA256(channel_secret, body)
	// validated by the adapter against the `x-line-signature` header.
	// The {accountId} path segment is the bot's userId, scoping the
	// receive to one registered channel.
	mux.HandleFunc("POST /api/line/webhook/{accountId}", s.handleLINEWebhook)

	// Skills
	mux.HandleFunc("GET /api/skills", auth(s.handleListSkills))
	mux.HandleFunc("GET /api/skills/user", auth(s.handleListUserSkills))
	mux.HandleFunc("GET /api/skills/installed", auth(s.handleListInstalledSkills))
	mux.HandleFunc("GET /api/skills/search", auth(s.handleSearchSkills))
	mux.HandleFunc("GET /api/skills/permission/apply", auth(s.handleSkillPermissionApply))
	mux.HandleFunc("GET /api/skills/detail", auth(s.handleSkillDetail))
	mux.HandleFunc("GET /api/skills/download/{scope}/{name}", auth(s.handleDownloadInstalledSkill))
	mux.HandleFunc("POST /api/skills/install", auth(s.handleInstallSkill))
	mux.HandleFunc("POST /api/skills/upload", auth(s.handleUploadSkill))
	mux.HandleFunc("DELETE /api/skills/user/{name}", auth(s.handleDeleteUserSkill))
	mux.HandleFunc("DELETE /api/skills/{name}", admin(s.handleDeleteSkill))
	mux.HandleFunc("GET /api/agents/{id}/skills", auth(s.handleListAgentSkills))
	mux.HandleFunc("GET /api/agents/{id}/skills/installed", auth(s.handleListAgentInstalledSkills))
	mux.HandleFunc("GET /api/agents/{id}/skills/{name}/download", auth(s.handleDownloadAgentInstalledSkill))
	mux.HandleFunc("DELETE /api/agents/{id}/skills/{name}", auth(s.handleDeleteAgentSkill))

	// Skill packs. Listing is readable by any authenticated user (agent
	// owners need it to select packs); create/edit/delete + pack-skill
	// mutation are platform-admin gated inside the handlers.
	mux.HandleFunc("GET /api/skillpacks", auth(s.handleListSkillPacks))
	mux.HandleFunc("POST /api/skillpacks", auth(s.handleCreateSkillPack))
	mux.HandleFunc("PUT /api/skillpacks/{id}", auth(s.handleUpdateSkillPack))
	mux.HandleFunc("DELETE /api/skillpacks/{id}", auth(s.handleDeleteSkillPack))
	mux.HandleFunc("GET /api/skillpacks/{id}/skills", auth(s.handleListSkillPackSkills))
	mux.HandleFunc("GET /api/skillpacks/{id}/skills/{name}/download", auth(s.handleDownloadSkillPackSkill))
	mux.HandleFunc("DELETE /api/skillpacks/{id}/skills/{name}", auth(s.handleDeleteSkillPackSkill))
	mux.HandleFunc("GET /api/skillpacks/{id}/agents", auth(s.handleListSkillPackAgents))
	mux.HandleFunc("GET /api/agents/{id}/skillpacks", auth(s.handleGetAgentSkillPacks))
	mux.HandleFunc("PUT /api/agents/{id}/skillpacks", auth(s.handleSetAgentSkillPacks))

	// Plugins (super_admin only).
	mux.HandleFunc("GET /api/plugins", admin(s.handleListPlugins))
	mux.HandleFunc("PUT /api/plugins/{id}", admin(s.handleUpdatePlugin))
	// Hook plugin discovery — read-only metadata for the per-agent
	// Plugins toggle on the Context page. Agent owners (not just
	// admins) need this to know what plugins they can enable.
	mux.HandleFunc("GET /api/plugins/hook", auth(s.handleListHookPlugins))

	// Tools (super_admin only).
	mux.HandleFunc("GET /api/tools", admin(s.handleGetTools))
	mux.HandleFunc("PUT /api/tools", admin(s.handleSaveTools))

	// Channels (read-only list of registered channel adapters at runtime)
	mux.HandleFunc("GET /api/channels", auth(s.handleListChannels))

	// Scoped CRUD: providers + channels at system / user / agent scope.
	mux.HandleFunc("GET /api/providers", auth(s.handleListProviders))
	mux.HandleFunc("POST /api/providers", auth(s.handleCreateProvider))
	mux.HandleFunc("PUT /api/providers/{id}", auth(s.handleUpdateProvider))
	mux.HandleFunc("DELETE /api/providers/{id}", auth(s.handleDeleteProvider))
	mux.HandleFunc("POST /api/providers/{id}/test", auth(s.handleTestStoredProvider))
	mux.HandleFunc("GET /api/scoped-channels", auth(s.handleListScopedChannels))
	mux.HandleFunc("POST /api/scoped-channels", auth(s.handleCreateScopedChannel))
	mux.HandleFunc("PUT /api/scoped-channels/{id}", auth(s.handleUpdateScopedChannel))
	mux.HandleFunc("DELETE /api/scoped-channels/{id}", auth(s.handleDeleteScopedChannel))

	// Cron jobs (per-user, config-defined catalog)
	mux.HandleFunc("GET /api/cron", auth(s.handleListCronJobs))
	mux.HandleFunc("POST /api/cron", auth(s.handleCreateCronJob))
	mux.HandleFunc("PUT /api/cron/{id}", auth(s.handleUpdateCronJob))
	mux.HandleFunc("DELETE /api/cron/{id}", auth(s.handleDeleteCronJob))

	// Per-agent cron jobs (DB-backed, includes anything the agent
	// scheduled itself via create_cron_job at runtime).
	mux.HandleFunc("GET /api/agents/{id}/cron", auth(s.handleListAgentCronJobs))
	mux.HandleFunc("POST /api/agents/{id}/cron", auth(s.handleCreateAgentCronJob))
	mux.HandleFunc("DELETE /api/agents/{id}/cron/{jobId}", auth(s.handleDeleteAgentCronJob))
	mux.HandleFunc("PUT /api/agents/{id}/cron/{jobId}", auth(s.handleToggleAgentCronJob))

	// Tasks
	mux.HandleFunc("GET /api/tasks", admin(s.handleListTasks))

	// Apikeys (per-user, with agent multi-select).
	mux.HandleFunc("GET /api/apikeys", auth(s.handleListAPIKeys))
	mux.HandleFunc("POST /api/apikeys", auth(s.handleCreateAPIKey))
	mux.HandleFunc("DELETE /api/apikeys/{id}", auth(s.handleDeleteAPIKey))
	mux.HandleFunc("POST /api/apikeys/{id}/rotate", auth(s.handleRotateAPIKey))
	mux.HandleFunc("PUT /api/apikeys/{id}/agents", auth(s.handleSetAPIKeyAgents))

	// Users — flat resource paths. Top-level CRUD is admin-only;
	// nested {id}/apikeys + {id}/agents accept admin-or-self
	// (gated in-handler via requireUserOrAdmin).
	mux.HandleFunc("GET /api/users/search", auth(s.handleSearchUsers))
	mux.HandleFunc("GET /api/users", admin(s.handleListUsers))
	mux.HandleFunc("POST /api/users", admin(s.handleCreateUser))
	mux.HandleFunc("PUT /api/users/{id}", admin(s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/users/{id}", admin(s.handleDeleteUser))
	mux.HandleFunc("POST /api/users/{id}/password", admin(s.handleResetUserPassword))
	mux.HandleFunc("POST /api/users/{id}/apikeys", auth(s.handleCreateUserAPIKey))
	mux.HandleFunc("GET /api/users/{id}/agents", auth(s.handleListUserAgents))
	mux.HandleFunc("POST /api/users/{id}/agents", auth(s.handleCreateUserAgent))
	// Cross-tenant agent list moved into /api/agents?all=true (admin-only
	// when the param is set). /api/usage replaces /api/admin/usage.
	mux.HandleFunc("GET /api/usage", admin(s.handleGetUsage))
	// Per-agent usage: owner-gated (or super_admin) inside the handler
	// itself via requireAgentOwner, so we use the plain auth wrapper here.
	mux.HandleFunc("GET /api/agents/{id}/usage", auth(s.handleGetAgentUsage))

	// OpenAI-compatible API and WebSocket gateway.
	if s.apiServer != nil {
		s.apiServer.RegisterRoutes(mux)
	}

	// Static UI files.
	if webRoot, err := fs.Sub(webFS, "web"); err == nil {
		mux.Handle("/", spaHandler{fs: webRoot})
	} else {
		slog.Info("web UI not embedded, running in API-only mode")
	}

	var addr string
	if s.bind == "all" {
		addr = fmt.Sprintf("0.0.0.0:%d", s.port)
	} else {
		addr = fmt.Sprintf("127.0.0.1:%d", s.port)
	}
	handler := http.Handler(mux)
	if s.basePath != "" {
		outer := http.NewServeMux()
		outer.Handle(s.basePath+"/", http.StripPrefix(s.basePath, handler))
		outer.HandleFunc(s.basePath, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, s.basePath+"/", http.StatusMovedPermanently)
		})
		handler = outer
	}
	for i := len(s.middleware) - 1; i >= 0; i-- {
		handler = s.middleware[i](handler)
	}
	srv := &http.Server{Addr: addr, Handler: s.rejectNewWorkWhenDraining(handler)}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("setup: listen %s: %w", addr, err)
	}
	slog.Info("web UI running", "url", fmt.Sprintf("http://localhost:%d%s", s.port, s.basePath))
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// spaHandler serves the embedded Next.js UI with SPA-style fallback.
type spaHandler struct {
	fs fs.FS
}

func (h spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path != "/" && strings.HasSuffix(path, "/") {
		path = strings.TrimSuffix(path, "/")
	}
	fsPath := strings.TrimPrefix(path, "/")
	if fsPath == "" {
		fsPath = "."
	}
	if f, err := h.fs.Open(fsPath); err == nil {
		stat, statErr := f.Stat()
		f.Close()
		if statErr == nil && !stat.IsDir() {
			http.ServeFileFS(w, r, h.fs, fsPath)
			return
		}
	}
	var indexPath string
	if fsPath == "." {
		indexPath = "index.html"
	} else {
		indexPath = fsPath + "/index.html"
	}
	if f, err := h.fs.Open(indexPath); err == nil {
		f.Close()
		http.ServeFileFS(w, r, h.fs, indexPath)
		return
	}
	if strings.HasPrefix(fsPath, "agents/") {
		parts := strings.SplitN(fsPath, "/", 3)
		if len(parts) >= 3 && parts[1] != "default" {
			directFallback := "agents/default/" + parts[2]
			if f, err := h.fs.Open(directFallback); err == nil {
				stat, statErr := f.Stat()
				f.Close()
				if statErr == nil && !stat.IsDir() {
					http.ServeFileFS(w, r, h.fs, directFallback)
					return
				}
			}
			dirFallback := "agents/default/" + parts[2] + "/index.html"
			if f, err := h.fs.Open(dirFallback); err == nil {
				f.Close()
				http.ServeFileFS(w, r, h.fs, dirFallback)
				return
			}
			// Nested dynamic segment fallback: routes like
			// agents/[id]/chat/[session] and agents/[id]/project/[pid]
			// emit a single placeholder ("_") at build time. Substitute
			// "_" for any segment that sits immediately under a known
			// dynamic-parent (chat, project), regardless of what
			// follows. This covers BOTH the page HTML
			//   /chat/<sid>/                            → /chat/_/index.html
			// AND the per-route RSC payloads Next 16 fetches during
			// client-side navigation:
			//   /chat/<sid>/index.txt                   → /chat/_/index.txt
			//   /chat/<sid>/__next.agents.$d$id.chat.$d$session.__PAGE__.txt
			//   …
			// Without this, App Router's RSC fetch on a sidebar click
			// gets a 404 (or the root index.html), gives up on soft
			// navigation, and falls back to window.location — which
			// flickers the page and tears down any in-flight stream.
			// Add new dynamic routes to dynamicParents below as they
			// get introduced.
			dynamicParents := map[string]bool{"chat": true, "project": true}
			sub := strings.Split(parts[2], "/")
			substituted := false
			for i := 0; i < len(sub)-1; i++ {
				if dynamicParents[sub[i]] && sub[i+1] != "_" {
					sub[i+1] = "_"
					substituted = true
				}
			}
			if substituted {
				placeholder := "agents/default/" + strings.Join(sub, "/")
				if f, err := h.fs.Open(placeholder); err == nil {
					stat, statErr := f.Stat()
					f.Close()
					if statErr == nil && !stat.IsDir() {
						http.ServeFileFS(w, r, h.fs, placeholder)
						return
					}
				}
				placeholderIndex := placeholder + "/index.html"
				if f, err := h.fs.Open(placeholderIndex); err == nil {
					f.Close()
					http.ServeFileFS(w, r, h.fs, placeholderIndex)
					return
				}
			}
		}
	}
	htmlPath := fsPath + ".html"
	if f, err := h.fs.Open(htmlPath); err == nil {
		f.Close()
		http.ServeFileFS(w, r, h.fs, htmlPath)
		return
	}
	http.ServeFileFS(w, r, h.fs, "index.html")
}
