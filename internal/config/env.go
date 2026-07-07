package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// EnvConfig is the bootstrap configuration: storage DSN, gateway port,
// sandbox backend. Read at process start from FASTCLAW_* environment
// variables — there is no config file. Everything user-facing
// (providers, channels, agents) lives in the database.
//
// Set these as `FASTCLAW_<UPPER_SNAKE_CASE>` (or the explicit name in
// the `env:` tag below) at the process / container level. systemd unit,
// docker-compose, k8s deployment env are the canonical places.
type EnvConfig struct {
	Gateway        EnvGateway
	Channels       EnvChannels
	EnterpriseAuth EnvEnterpriseAuth
	PubSub         EnvPubSub
	Redis          EnvRedis
	TurnLifecycle  EnvTurnLifecycle
	TurnStop       EnvTurnStop
	Storage        EnvStorage
	WorkspaceStore EnvWorkspaceStore
	SessionArchive EnvSessionArchive
	Sandbox        EnvSandbox
	LLM            EnvLLM
	Log            EnvLog
	Observability  EnvObservability
	APM            EnvAPM
	PProf          EnvPProf
}

type EnvGateway struct {
	Port            int    // FASTCLAW_PORT       — default 18953
	Bind            string // FASTCLAW_BIND       — "loopback" (default) or "all"
	BasePath        string // FASTCLAW_BASE_PATH  — "/" (default) or e.g. "/crew"
	DrainTimeoutSec int    // FASTCLAW_GATEWAY_DRAIN_TIMEOUT_SEC — default 25
}

type EnvChannels struct {
	WeComWSURL string // FASTCLAW_WECOM_WS_URL — default wss://openws.work.weixin.qq.com
}

type EnvEnterpriseAuth struct {
	GatewaySecretKey string // FASTCLAW_ENTERPRISE_GATEWAY_SECRET_KEY
	HRSyncStrategy   string // FASTCLAW_ENTERPRISE_HR_SYNC_STRATEGY — hr_sync_v1 (default) or hr_sync_v2
}

type EnvStorage struct {
	Type        string // FASTCLAW_STORAGE_TYPE  — "sqlite" (default) or "postgres"
	DSN         string // FASTCLAW_STORAGE_DSN   — empty = sqlite at $FASTCLAW_HOME/fastclaw.db
	AutoMigrate bool   // FASTCLAW_STORAGE_AUTO_MIGRATE — default true
}

type EnvSessionArchive struct {
	Enabled             bool  // FASTCLAW_SESSION_ARCHIVE_ENABLED — default false
	AutoScan            bool  // FASTCLAW_SESSION_ARCHIVE_AUTOSCAN_ENABLED — default false
	AutoRestoreOnAccess *bool // FASTCLAW_SESSION_ARCHIVE_AUTO_RESTORE_ON_ACCESS — default true
	IdleDays            int   // FASTCLAW_SESSION_ARCHIVE_IDLE_DAYS — default 7
}

type EnvSandbox struct {
	Enabled              bool   // FASTCLAW_SANDBOX_ENABLED
	Backend              string // FASTCLAW_SANDBOX_BACKEND  — "docker", "e2b", or "boxlite"
	Image                string // FASTCLAW_SANDBOX_IMAGE
	E2BKey               string // E2B_API_KEY
	MaxCPU               string // FASTCLAW_SANDBOX_MAX_CPU — docker backend only, e.g. "0.5"
	MaxMemory            string // FASTCLAW_SANDBOX_MAX_MEMORY — docker backend only, e.g. "256m"
	BoxliteURL           string // FASTCLAW_SANDBOX_BOXLITE_URL — full base URL e.g. https://api.boxlite.ai/v1
	BoxliteClientID      string // FASTCLAW_SANDBOX_BOXLITE_CLIENT_ID — default "default"
	BoxliteKey           string // BOXLITE_API_KEY — apikey sent as Authorization: Bearer
	BoxlitePrefix        string // FASTCLAW_SANDBOX_BOXLITE_PREFIX — workspace prefix, default "default"
	UnitTokenEnabled     bool   // FASTCLAW_SANDBOX_UNIT_TOKEN_ENABLED
	UnitTokenEndpoint    string // FASTCLAW_SANDBOX_UNIT_TOKEN_ENDPOINT
	UnitTokenPermission  string // FASTCLAW_SANDBOX_UNIT_TOKEN_PERMISSION_SET_ID
	UnitTokenScenarioKey string // FASTCLAW_SANDBOX_UNIT_TOKEN_SCENARIO_KEY
	UnitTokenEnvKey      string // FASTCLAW_SANDBOX_UNIT_TOKEN_ENV_KEY
	TokenTimeoutSec      int    // FASTCLAW_SANDBOX_TOKEN_TIMEOUT_SEC
	HTSkillTokenEnabled  bool   // FASTCLAW_SANDBOX_HTSKILL_TOKEN_ENABLED
	HTSkillTokenClientID string // FASTCLAW_SANDBOX_HTSKILL_CLIENT_ID
}

type EnvLLM struct {
	MaaSVendorID                 string // FASTCLAW_MAAS_VENDOR_ID — vendor id for the built-in company MaaS provider
	MaaSVendorLabel              string // FASTCLAW_MAAS_VENDOR_LABEL — dashboard label for the built-in company MaaS provider
	MaaSAPIBase                  string // FASTCLAW_MAAS_API_BASE — apiBase for the built-in company MaaS provider
	MaaSAPIType                  string // FASTCLAW_MAAS_API_TYPE — apiType for the built-in company MaaS provider
	ProviderVendors              string // FASTCLAW_PROVIDER_VENDORS — comma-separated vendor allowlist for new provider profiles; empty allows all
	SkillRegistry                string // FASTCLAW_SKILL_REGISTRY — "skillhub" (company) or "internet" (skills.sh + ClawHub)
	SkillHubBaseURL              string // FASTCLAW_SKILLHUB_BASE_URL — base URL for the company SkillHub registry
	SkillHubPermissionRequestURL string // FASTCLAW_SKILLHUB_PERMISSION_REQUEST_URL — permission request page base URL for SkillHub viewer skills
}

type EnvLog struct {
	Level string // FASTCLAW_LOG_LEVEL — "debug" / "info" / "warn" / "error"
}

// EnvObservability holds Langfuse / OTel observability bootstrap settings.
// Read from FASTCLAW_OBSERVABILITY_* and FASTCLAW_LANGFUSE_* env vars.
type EnvObservability struct {
	Enabled           bool    // FASTCLAW_OBSERVABILITY_ENABLED
	Exporter          string  // FASTCLAW_OBSERVABILITY_EXPORTER — "langfuse_otlp_http" | "otlp_http"
	OTLPEndpoint      string  // FASTCLAW_OBSERVABILITY_OTLP_ENDPOINT
	Environment       string  // FASTCLAW_OBSERVABILITY_ENVIRONMENT
	ServiceName       string  // FASTCLAW_OBSERVABILITY_SERVICE_NAME
	SampleRatio       float64 // FASTCLAW_OBSERVABILITY_SAMPLE_RATIO — default 1.0
	LangfuseBaseURL   string  // FASTCLAW_LANGFUSE_BASE_URL
	LangfusePublicKey string  // FASTCLAW_LANGFUSE_PUBLIC_KEY (or LANGFUSE_PUBLIC_KEY)
	LangfuseSecretKey string  // FASTCLAW_LANGFUSE_SECRET_KEY (or LANGFUSE_SECRET_KEY)
}

var loadDotEnvOnce sync.Once

// LoadEnv reads the bootstrap configuration from FASTCLAW_* environment
// variables. There is no config file: deployment-time settings are part
// of the deployment manifest (systemd / docker-compose / k8s env).
//
// Before reading env vars, LoadEnv also attempts to import a dotenv file
// into the process environment. By default it reads ".env" from the current
// working directory; set FASTCLAW_ENV_FILE to point at a different file.
// Existing process env vars keep precedence and are never overwritten.
func LoadEnv() *EnvConfig {
	ensureDotEnvLoaded()

	cfg := &EnvConfig{
		// Defaults — used when the env var isn't set. AutoMigrate=true
		// makes a fresh sqlite install boot without manual schema steps.
		EnterpriseAuth: EnvEnterpriseAuth{HRSyncStrategy: "hr_sync_v1"},
		Storage:        EnvStorage{AutoMigrate: true},
		SessionArchive: EnvSessionArchive{IdleDays: 7},
	}

	if v := os.Getenv("FASTCLAW_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil {
			cfg.Gateway.Port = p
		}
	}
	if v := os.Getenv("FASTCLAW_BIND"); v != "" {
		cfg.Gateway.Bind = v
	}
	if v := os.Getenv("FASTCLAW_BASE_PATH"); v != "" {
		cfg.Gateway.BasePath = v
	}
	if v := os.Getenv("FASTCLAW_GATEWAY_DRAIN_TIMEOUT_SEC"); v != "" {
		if sec, err := strconv.Atoi(v); err == nil {
			cfg.Gateway.DrainTimeoutSec = sec
		}
	}
	if v := os.Getenv("FASTCLAW_WECOM_WS_URL"); v != "" {
		cfg.Channels.WeComWSURL = v
	}
	if v := os.Getenv("FASTCLAW_ENTERPRISE_GATEWAY_SECRET_KEY"); v != "" {
		cfg.EnterpriseAuth.GatewaySecretKey = v
	}
	if v := os.Getenv("FASTCLAW_ENTERPRISE_HR_SYNC_STRATEGY"); v != "" {
		cfg.EnterpriseAuth.HRSyncStrategy = v
	}
	loadPubSubEnv(cfg)

	if v := os.Getenv("FASTCLAW_STORAGE_TYPE"); v != "" {
		cfg.Storage.Type = v
	}
	if v := os.Getenv("FASTCLAW_STORAGE_DSN"); v != "" {
		cfg.Storage.DSN = v
	}
	if v := os.Getenv("FASTCLAW_STORAGE_AUTO_MIGRATE"); v != "" {
		cfg.Storage.AutoMigrate = v == "true" || v == "1"
	}

	if v := os.Getenv("FASTCLAW_WORKSPACE_STORE_TYPE"); v != "" {
		cfg.WorkspaceStore.Type = v
	}
	if v := os.Getenv("FASTCLAW_WORKSPACE_STORE_ROOT"); v != "" {
		cfg.WorkspaceStore.Root = v
	}
	if v := os.Getenv("FASTCLAW_SESSION_ARCHIVE_ENABLED"); v != "" {
		cfg.SessionArchive.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_SESSION_ARCHIVE_AUTOSCAN_ENABLED"); v != "" {
		cfg.SessionArchive.AutoScan = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_SESSION_ARCHIVE_AUTO_RESTORE_ON_ACCESS"); v != "" {
		enabled := v == "true" || v == "1"
		cfg.SessionArchive.AutoRestoreOnAccess = &enabled
	}
	if v := os.Getenv("FASTCLAW_SESSION_ARCHIVE_IDLE_DAYS"); v != "" {
		if days, err := strconv.Atoi(v); err == nil {
			cfg.SessionArchive.IdleDays = days
		}
	}

	if v := os.Getenv("FASTCLAW_SANDBOX_ENABLED"); v != "" {
		cfg.Sandbox.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_BACKEND"); v != "" {
		cfg.Sandbox.Backend = v
		// Setting a backend implies the operator wants sandbox on; this
		// mirrors the previous LoadEnv behavior.
		cfg.Sandbox.Enabled = true
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_IMAGE"); v != "" {
		cfg.Sandbox.Image = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_MAX_CPU"); v != "" {
		cfg.Sandbox.MaxCPU = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_MAX_MEMORY"); v != "" {
		cfg.Sandbox.MaxMemory = v
	}
	if v := os.Getenv("E2B_API_KEY"); v != "" {
		cfg.Sandbox.E2BKey = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_BOXLITE_URL"); v != "" {
		cfg.Sandbox.BoxliteURL = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_BOXLITE_CLIENT_ID"); v != "" {
		cfg.Sandbox.BoxliteClientID = v
	}
	if v := os.Getenv("BOXLITE_API_KEY"); v != "" {
		cfg.Sandbox.BoxliteKey = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_BOXLITE_PREFIX"); v != "" {
		cfg.Sandbox.BoxlitePrefix = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENABLED"); v != "" {
		cfg.Sandbox.UnitTokenEnabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENDPOINT"); v != "" {
		cfg.Sandbox.UnitTokenEndpoint = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_UNIT_TOKEN_PERMISSION_SET_ID"); v != "" {
		cfg.Sandbox.UnitTokenPermission = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_UNIT_TOKEN_SCENARIO_KEY"); v != "" {
		cfg.Sandbox.UnitTokenScenarioKey = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENV_KEY"); v != "" {
		cfg.Sandbox.UnitTokenEnvKey = v
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_TOKEN_TIMEOUT_SEC"); v != "" {
		if sec, err := strconv.Atoi(v); err == nil {
			cfg.Sandbox.TokenTimeoutSec = sec
		}
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_HTSKILL_TOKEN_ENABLED"); v != "" {
		cfg.Sandbox.HTSkillTokenEnabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_SANDBOX_HTSKILL_CLIENT_ID"); v != "" {
		cfg.Sandbox.HTSkillTokenClientID = v
	}

	if v := os.Getenv("FASTCLAW_MAAS_API_BASE"); v != "" {
		cfg.LLM.MaaSAPIBase = v
	}
	if v := os.Getenv("FASTCLAW_MAAS_API_TYPE"); v != "" {
		cfg.LLM.MaaSAPIType = v
	}
	if v := os.Getenv("FASTCLAW_MAAS_VENDOR_ID"); v != "" {
		cfg.LLM.MaaSVendorID = v
	}
	if v := os.Getenv("FASTCLAW_MAAS_VENDOR_LABEL"); v != "" {
		cfg.LLM.MaaSVendorLabel = v
	}
	if v := os.Getenv("FASTCLAW_PROVIDER_VENDORS"); v != "" {
		cfg.LLM.ProviderVendors = v
	}
	if v := os.Getenv("FASTCLAW_SKILL_REGISTRY"); v != "" {
		cfg.LLM.SkillRegistry = v
	}
	if v := os.Getenv("FASTCLAW_SKILLHUB_BASE_URL"); v != "" {
		cfg.LLM.SkillHubBaseURL = v
	}
	if v := os.Getenv("FASTCLAW_SKILLHUB_PERMISSION_REQUEST_URL"); v != "" {
		cfg.LLM.SkillHubPermissionRequestURL = v
	}

	if v := os.Getenv("FASTCLAW_LOG_LEVEL"); v != "" {
		cfg.Log.Level = v
	}

	loadAPMEnv(cfg)
	loadPProfEnv(cfg)

	// Observability / Langfuse
	if v := os.Getenv("FASTCLAW_OBSERVABILITY_ENABLED"); v != "" {
		cfg.Observability.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_OBSERVABILITY_EXPORTER"); v != "" {
		cfg.Observability.Exporter = v
		// Setting an exporter implies the operator wants tracing on.
		cfg.Observability.Enabled = true
	}
	if v := os.Getenv("FASTCLAW_OBSERVABILITY_OTLP_ENDPOINT"); v != "" {
		cfg.Observability.OTLPEndpoint = v
	}
	if v := os.Getenv("FASTCLAW_OBSERVABILITY_ENVIRONMENT"); v != "" {
		cfg.Observability.Environment = v
	}
	if v := os.Getenv("FASTCLAW_OBSERVABILITY_SERVICE_NAME"); v != "" {
		cfg.Observability.ServiceName = v
	}
	if v := os.Getenv("FASTCLAW_OBSERVABILITY_SAMPLE_RATIO"); v != "" {
		if r, err := strconv.ParseFloat(v, 64); err == nil {
			cfg.Observability.SampleRatio = r
		}
	}
	// Langfuse-specific vars (both long-form FASTCLAW_ and short LANGFUSE_ aliases).
	if v := os.Getenv("FASTCLAW_LANGFUSE_BASE_URL"); v != "" {
		cfg.Observability.LangfuseBaseURL = v
		cfg.Observability.Enabled = true
	} else if v := os.Getenv("LANGFUSE_BASE_URL"); v != "" {
		cfg.Observability.LangfuseBaseURL = v
		cfg.Observability.Enabled = true
	}
	if v := os.Getenv("FASTCLAW_LANGFUSE_PUBLIC_KEY"); v != "" {
		cfg.Observability.LangfusePublicKey = v
	} else if v := os.Getenv("LANGFUSE_PUBLIC_KEY"); v != "" {
		cfg.Observability.LangfusePublicKey = v
	}
	if v := os.Getenv("FASTCLAW_LANGFUSE_SECRET_KEY"); v != "" {
		cfg.Observability.LangfuseSecretKey = v
	} else if v := os.Getenv("LANGFUSE_SECRET_KEY"); v != "" {
		cfg.Observability.LangfuseSecretKey = v
	}
	// Auto-select the Langfuse exporter when credentials are set and no
	// exporter was explicitly specified.
	if cfg.Observability.LangfuseBaseURL != "" && cfg.Observability.Exporter == "" {
		cfg.Observability.Exporter = "langfuse_otlp_http"
	}

	return cfg
}

func ensureDotEnvLoaded() {
	loadDotEnvOnce.Do(func() {
		_ = loadDotEnvFile()
	})
}

func loadDotEnvFile() error {
	path := strings.TrimSpace(os.Getenv("FASTCLAW_ENV_FILE"))
	if path == "" {
		path = ".env"
	}
	if !filepath.IsAbs(path) {
		path = filepath.Clean(path)
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		key, val, ok := parseDotEnvLine(line)
		if !ok || key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, val)
	}
	return scanner.Err()
}

func parseDotEnvLine(line string) (key, val string, ok bool) {
	idx := strings.IndexByte(line, '=')
	if idx <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:idx])
	if key == "" {
		return "", "", false
	}
	val = strings.TrimSpace(line[idx+1:])
	if len(val) >= 2 {
		if val[0] == '"' && val[len(val)-1] == '"' {
			return key, parseDoubleQuotedDotEnvValue(val[1 : len(val)-1]), true
		}
		if val[0] == '\'' && val[len(val)-1] == '\'' {
			return key, val[1 : len(val)-1], true
		}
	}
	if hash := strings.Index(val, " #"); hash >= 0 {
		val = strings.TrimSpace(val[:hash])
	}
	return key, val, true
}

func parseDoubleQuotedDotEnvValue(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	escaped := false
	for _, r := range raw {
		if escaped {
			switch r {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\', '"':
				b.WriteRune(r)
			default:
				b.WriteByte('\\')
				b.WriteRune(r)
			}
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		b.WriteRune(r)
	}
	if escaped {
		b.WriteByte('\\')
	}
	return b.String()
}

// applyObjectStoreEnv reads FASTCLAW_OBJECT_STORE_* env vars into cfg.
// FASTCLAW_OBJECT_STORE_LOCAL_ROOT is the local blob-store root, not the
// runtime-visible workspace materialization directory.
func applyObjectStoreEnv(cfg *Config) {
	read := func(key string) string { return os.Getenv("FASTCLAW_OBJECT_STORE_" + key) }
	if v := read("TYPE"); v != "" {
		cfg.ObjectStore.Type = v
	}
	if v := read("LOCAL_ROOT"); v != "" {
		cfg.ObjectStore.Local.Root = v
	}
	if v := read("REGION"); v != "" {
		cfg.ObjectStore.S3.Region = v
	}
	if v := read("BUCKET"); v != "" {
		cfg.ObjectStore.S3.Bucket = v
	}
	if v := read("PREFIX"); v != "" {
		cfg.ObjectStore.S3.Prefix = v
	}
	if v := read("ACCESSKEY"); v != "" {
		cfg.ObjectStore.S3.AccessKey = v
	}
	if v := read("SECRETKEY"); v != "" {
		cfg.ObjectStore.S3.SecretKey = v
	}
	if v := read("ACCOUNTID"); v != "" {
		cfg.ObjectStore.AccountID = v
	}
	if v := read("ENDPOINT"); v != "" {
		cfg.ObjectStore.S3.Endpoint = v
	}
	if v := read("USESSL"); v != "" {
		cfg.ObjectStore.S3.UseSSL = v == "true" || v == "1"
	}
	if v := read("ALIYUN_INTERNAL"); v != "" {
		cfg.ObjectStore.AliyunIntern = v == "true" || v == "1"
	}
}

// ScrubBootSecrets removes credential-bearing env vars from the
// process environment AFTER bootstrap config has been read. Call once
// from the daemon entry point after gateway construction.
//
// Why: every shell command the agent runs inherits the daemon's env
// by default. Even with subprocess-level scrubbing (see tools/env_scrub.go),
// a subprocess can read /proc/<daemon_pid>/environ as the same UID
// and recover anything still set on the parent. Unsetting at the
// parent closes that path.
//
// Trade-off: the runtime hot-reload paths in gateway.go
// (readObjectStoreCfg / readSystemSandboxCfg) re-call LoadEnv and
// would see empty values for these keys after scrub. That's
// intentional — env is treated as a one-time bootstrap override,
// not a live config source. Operators wanting to rotate credentials
// at runtime should edit the DB-stored config via admin UI.
func ScrubBootSecrets() {
	keys := []string{
		"FASTCLAW_STORAGE_DSN",
		"FASTCLAW_ENTERPRISE_GATEWAY_SECRET_KEY",
		"FASTCLAW_OBJECT_STORE_TYPE",
		"FASTCLAW_OBJECT_STORE_LOCAL_ROOT",
		"FASTCLAW_OBJECT_STORE_REGION",
		"FASTCLAW_OBJECT_STORE_BUCKET",
		"FASTCLAW_OBJECT_STORE_PREFIX",
		"FASTCLAW_OBJECT_STORE_ACCESSKEY",
		"FASTCLAW_OBJECT_STORE_SECRETKEY",
		"FASTCLAW_OBJECT_STORE_ACCOUNTID",
		"FASTCLAW_OBJECT_STORE_ENDPOINT",
		"FASTCLAW_OBJECT_STORE_USESSL",
		"FASTCLAW_OBJECT_STORE_ALIYUN_INTERNAL",
		"BOXLITE_API_KEY",
		"E2B_API_KEY",
		"FASTCLAW_SANDBOX_UNIT_TOKEN_SCENARIO_KEY",
	}
	for _, k := range keys {
		_ = os.Unsetenv(k)
	}
}

// ApplyToConfig overlays env-derived values onto a runtime Config. Used
// by gateway boot to layer FASTCLAW_OBJECT_STORE_* on top of the DB-
// stored object-store namespace.
func (e *EnvConfig) ApplyToConfig(cfg *Config) {
	if e.Gateway.Port > 0 {
		cfg.Gateway.Port = e.Gateway.Port
	}
	if e.Gateway.Bind != "" {
		cfg.Gateway.Bind = e.Gateway.Bind
	}
	if e.Gateway.BasePath != "" {
		cfg.Gateway.BasePath = e.Gateway.BasePath
	}
	if e.Storage.Type != "" {
		cfg.Storage.Type = e.Storage.Type
	}
	if e.Storage.DSN != "" {
		cfg.Storage.DSN = e.Storage.DSN
	}
	if e.Storage.AutoMigrate {
		cfg.Storage.AutoMigrate = true
	}
	if e.WorkspaceStore.Type != "" {
		cfg.WorkspaceStore.Type = e.WorkspaceStore.Type
	}
	if e.WorkspaceStore.Root != "" {
		cfg.WorkspaceStore.Root = e.WorkspaceStore.Root
	}
	if e.SessionArchive.Enabled {
		cfg.SessionArchive.Enabled = true
	}
	if e.SessionArchive.AutoScan {
		cfg.SessionArchive.AutoScan = true
	}
	if e.SessionArchive.AutoRestoreOnAccess != nil {
		cfg.SessionArchive.AutoRestoreOnAccess = e.SessionArchive.AutoRestoreOnAccess
	}
	if e.SessionArchive.IdleDays > 0 {
		cfg.SessionArchive.IdleDays = e.SessionArchive.IdleDays
	}
	if e.Sandbox.Enabled {
		cfg.Sandbox.Enabled = true
		if e.Sandbox.Backend != "" {
			cfg.Sandbox.Backend = e.Sandbox.Backend
		}
		if e.Sandbox.Image != "" {
			cfg.Sandbox.Image = e.Sandbox.Image
		}
		if e.Sandbox.MaxCPU != "" {
			cfg.Sandbox.MaxCPU = e.Sandbox.MaxCPU
		}
		if e.Sandbox.MaxMemory != "" {
			cfg.Sandbox.MaxMemory = e.Sandbox.MaxMemory
		}
		if e.Sandbox.E2BKey != "" {
			cfg.Sandbox.E2BKey = e.Sandbox.E2BKey
		}
		if e.Sandbox.BoxliteURL != "" {
			cfg.Sandbox.BoxliteURL = e.Sandbox.BoxliteURL
		}
		if e.Sandbox.BoxliteClientID != "" {
			cfg.Sandbox.BoxliteClientID = e.Sandbox.BoxliteClientID
		}
		if e.Sandbox.BoxliteKey != "" {
			cfg.Sandbox.BoxliteKey = e.Sandbox.BoxliteKey
		}
		if e.Sandbox.BoxlitePrefix != "" {
			cfg.Sandbox.BoxlitePrefix = e.Sandbox.BoxlitePrefix
		}
		if e.Sandbox.UnitTokenEnabled {
			cfg.Sandbox.UnitToken.Enabled = true
		}
		if e.Sandbox.UnitTokenEndpoint != "" {
			cfg.Sandbox.UnitToken.Endpoint = e.Sandbox.UnitTokenEndpoint
		}
		if e.Sandbox.UnitTokenPermission != "" {
			cfg.Sandbox.UnitToken.PermissionSetID = e.Sandbox.UnitTokenPermission
		}
		if e.Sandbox.UnitTokenScenarioKey != "" {
			cfg.Sandbox.UnitToken.ScenarioKey = e.Sandbox.UnitTokenScenarioKey
		}
		if e.Sandbox.UnitTokenEnvKey != "" {
			cfg.Sandbox.UnitToken.EnvKey = e.Sandbox.UnitTokenEnvKey
		}
		if e.Sandbox.TokenTimeoutSec > 0 {
			cfg.Sandbox.UnitToken.TimeoutSec = e.Sandbox.TokenTimeoutSec
			cfg.Sandbox.HTSkillToken.TimeoutSec = e.Sandbox.TokenTimeoutSec
		}
		if e.Sandbox.HTSkillTokenEnabled {
			cfg.Sandbox.HTSkillToken.Enabled = true
		}
		if e.Sandbox.HTSkillTokenClientID != "" {
			cfg.Sandbox.HTSkillToken.ClientID = e.Sandbox.HTSkillTokenClientID
		}
	}
	applyObjectStoreEnv(cfg)
	e.applyObservabilityEnv(cfg)
}

// applyObservabilityEnv overlays Observability env values onto cfg.
func (e *EnvConfig) applyObservabilityEnv(cfg *Config) {
	obs := &e.Observability
	if obs.Enabled {
		cfg.Observability.Enabled = true
	}
	if obs.Exporter != "" {
		cfg.Observability.Exporter = obs.Exporter
	}
	if obs.OTLPEndpoint != "" {
		cfg.Observability.OTLPEndpoint = obs.OTLPEndpoint
	}
	if obs.Environment != "" {
		cfg.Observability.Environment = obs.Environment
	}
	if obs.ServiceName != "" {
		cfg.Observability.ServiceName = obs.ServiceName
	}
	if obs.SampleRatio > 0 {
		cfg.Observability.SampleRatio = obs.SampleRatio
	}
	if obs.LangfuseBaseURL != "" {
		cfg.Observability.LangfuseBaseURL = obs.LangfuseBaseURL
	}
	if obs.LangfusePublicKey != "" {
		cfg.Observability.LangfusePublicKey = obs.LangfusePublicKey
	}
	if obs.LangfuseSecretKey != "" {
		cfg.Observability.LangfuseSecretKey = obs.LangfuseSecretKey
	}
	if cfg.Observability.LangfuseBaseURL != "" && cfg.Observability.Exporter == "" {
		cfg.Observability.Exporter = "langfuse_otlp_http"
	}
}
