package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLoadDotEnvFileLoadsUnsetVarsOnly(t *testing.T) {
	t.Setenv("FASTCLAW_STORAGE_TYPE", "postgres")
	unsetEnvForTest(t, "FASTCLAW_PORT")
	unsetEnvForTest(t, "FASTCLAW_BASE_PATH")
	unsetEnvForTest(t, "FASTCLAW_LOG_LEVEL")
	unsetEnvForTest(t, "FASTCLAW_STORAGE_DSN")

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := []byte("" +
		"FASTCLAW_STORAGE_TYPE=sqlite\n" +
		"FASTCLAW_PORT=19001\n" +
		"FASTCLAW_BASE_PATH=\"/crew\"\n" +
		"FASTCLAW_LOG_LEVEL=debug # comment\n" +
		"FASTCLAW_STORAGE_DSN='postgres://demo:demo@127.0.0.1:5432/fastclaw?sslmode=disable'\n")
	if err := os.WriteFile(envPath, content, 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	t.Setenv("FASTCLAW_ENV_FILE", envPath)

	if err := loadDotEnvFile(); err != nil {
		t.Fatalf("loadDotEnvFile: %v", err)
	}

	if got := os.Getenv("FASTCLAW_STORAGE_TYPE"); got != "postgres" {
		t.Fatalf("FASTCLAW_STORAGE_TYPE overwritten: got %q", got)
	}
	if got := os.Getenv("FASTCLAW_PORT"); got != "19001" {
		t.Fatalf("FASTCLAW_PORT = %q, want 19001", got)
	}
	if got := os.Getenv("FASTCLAW_BASE_PATH"); got != "/crew" {
		t.Fatalf("FASTCLAW_BASE_PATH = %q, want /crew", got)
	}
	if got := os.Getenv("FASTCLAW_LOG_LEVEL"); got != "debug" {
		t.Fatalf("FASTCLAW_LOG_LEVEL = %q, want debug", got)
	}
	wantDSN := "postgres://demo:demo@127.0.0.1:5432/fastclaw?sslmode=disable"
	if got := os.Getenv("FASTCLAW_STORAGE_DSN"); got != wantDSN {
		t.Fatalf("FASTCLAW_STORAGE_DSN = %q, want %q", got, wantDSN)
	}
}

func unsetEnvForTest(t *testing.T, key string) {
	t.Helper()
	if old, ok := os.LookupEnv(key); ok {
		t.Cleanup(func() { _ = os.Setenv(key, old) })
	} else {
		t.Cleanup(func() { _ = os.Unsetenv(key) })
	}
	_ = os.Unsetenv(key)
}

func TestLoadEnvAppliesSandboxUnitToken(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_BACKEND", "docker")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENABLED", "true")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENDPOINT", "http://10.102.105.64:8002/unittoken")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_PERMISSION_SET_ID", "153")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_SCENARIO_KEY", "sk-123abc")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENV_KEY", "AGENTOS_UNIT_TOKEN")
	t.Setenv("FASTCLAW_SANDBOX_TOKEN_TIMEOUT_SEC", "20")

	cfg := &Config{}
	LoadEnv().ApplyToConfig(cfg)

	if !cfg.Sandbox.Enabled {
		t.Fatal("sandbox should be enabled by backend env")
	}
	if !cfg.Sandbox.UnitToken.Enabled {
		t.Fatal("unit token should be enabled")
	}
	if got := cfg.Sandbox.UnitToken.Endpoint; got != "http://10.102.105.64:8002/unittoken" {
		t.Fatalf("endpoint = %q", got)
	}
	if got := cfg.Sandbox.UnitToken.PermissionSetID; got != "153" {
		t.Fatalf("permissionSetId = %q", got)
	}
	if got := cfg.Sandbox.UnitToken.ScenarioKey; got != "sk-123abc" {
		t.Fatalf("scenarioKey = %q", got)
	}
	if got := cfg.Sandbox.UnitToken.EnvKey; got != "AGENTOS_UNIT_TOKEN" {
		t.Fatalf("envKey = %q", got)
	}
	if got := cfg.Sandbox.UnitToken.TimeoutSec; got != 20 {
		t.Fatalf("timeoutSec = %d", got)
	}
	if got := cfg.Sandbox.HTSkillToken.TimeoutSec; got != 20 {
		t.Fatalf("htskill timeoutSec = %d", got)
	}
}

func TestLoadEnvAppliesSandboxResourceLimits(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_BACKEND", "docker")
	t.Setenv("FASTCLAW_SANDBOX_MAX_CPU", "1.5")
	t.Setenv("FASTCLAW_SANDBOX_MAX_MEMORY", "512m")

	cfg := &Config{}
	LoadEnv().ApplyToConfig(cfg)

	if got := cfg.Sandbox.MaxCPU; got != "1.5" {
		t.Fatalf("maxCPU = %q", got)
	}
	if got := cfg.Sandbox.MaxMemory; got != "512m" {
		t.Fatalf("maxMemory = %q", got)
	}
}

func TestLoadEnvAppliesSandboxHTSkillToken(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_BACKEND", "docker")
	t.Setenv("FASTCLAW_SANDBOX_HTSKILL_TOKEN_ENABLED", "true")
	t.Setenv("FASTCLAW_SANDBOX_HTSKILL_CLIENT_ID", "CLI")

	cfg := &Config{}
	LoadEnv().ApplyToConfig(cfg)

	if !cfg.Sandbox.Enabled {
		t.Fatal("sandbox should be enabled by backend env")
	}
	if !cfg.Sandbox.HTSkillToken.Enabled {
		t.Fatal("htskill token should be enabled")
	}
	if got := cfg.Sandbox.HTSkillToken.ClientID; got != "CLI" {
		t.Fatalf("clientId = %q", got)
	}
}

func TestLoadEnvDoesNotEnableSandboxHTSkillTokenWithClientIDOnly(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_BACKEND", "docker")
	t.Setenv("FASTCLAW_SANDBOX_HTSKILL_CLIENT_ID", "CLI")

	cfg := &Config{}
	LoadEnv().ApplyToConfig(cfg)

	if cfg.Sandbox.HTSkillToken.Enabled {
		t.Fatal("htskill token should not be enabled by clientId alone")
	}
	if got := cfg.Sandbox.HTSkillToken.ClientID; got != "CLI" {
		t.Fatalf("clientId = %q", got)
	}
}

func TestLoadEnvReadsWeComWSURL(t *testing.T) {
	t.Setenv("FASTCLAW_WECOM_WS_URL", "wss://wecom.internal.example.com")

	cfg := LoadEnv()

	if got := cfg.Channels.WeComWSURL; got != "wss://wecom.internal.example.com" {
		t.Fatalf("WeComWSURL = %q", got)
	}
}

func TestLoadEnvReadsGatewayDrainTimeout(t *testing.T) {
	t.Setenv("FASTCLAW_GATEWAY_DRAIN_TIMEOUT_SEC", "45")

	cfg := LoadEnv()

	if got := cfg.Gateway.DrainTimeoutSec; got != 45 {
		t.Fatalf("DrainTimeoutSec = %d, want 45", got)
	}
}

func TestLoadEnvReadsEnterpriseHRSyncStrategy(t *testing.T) {
	t.Setenv("FASTCLAW_ENTERPRISE_HR_SYNC_STRATEGY", "hr_sync_v2")

	cfg := LoadEnv()

	if got := cfg.EnterpriseAuth.HRSyncStrategy; got != "hr_sync_v2" {
		t.Fatalf("HRSyncStrategy = %q", got)
	}
}

func TestLoadEnvReadsPubSubAndRedisConfig(t *testing.T) {
	t.Setenv("FASTCLAW_PUBSUB_ENABLED", "true")
	t.Setenv("FASTCLAW_PUBSUB_BACKEND", "redis")
	t.Setenv("FASTCLAW_PUBSUB_CHANNEL", "fastclaw.custom")
	t.Setenv("FASTCLAW_REDIS_URL", "redis://127.0.0.1:6379/0?mode=standalone")
	t.Setenv("FASTCLAW_TURN_LIFECYCLE_ENABLED", "true")

	cfg := LoadEnv()

	if !cfg.TurnLifecycle.Enabled {
		t.Fatal("turn lifecycle should be enabled")
	}
	if !cfg.PubSub.Enabled {
		t.Fatal("pubsub should be enabled")
	}
	if cfg.PubSub.Backend != "redis" || cfg.PubSub.Channel != "fastclaw.custom" {
		t.Fatalf("pubsub config mismatch: backend=%q channel=%q", cfg.PubSub.Backend, cfg.PubSub.Channel)
	}
	if got := cfg.Redis.URL; got != "redis://127.0.0.1:6379/0?mode=standalone" {
		t.Fatalf("redis url = %q", got)
	}
}

func TestLoadEnvReadsLegacyTurnStopPubSubFallbacks(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_ENABLED")
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_BACKEND")
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_CHANNEL")
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_PG_DSN")
	unsetEnvForTest(t, "FASTCLAW_REDIS_URL")
	unsetEnvForTest(t, "FASTCLAW_TURN_LIFECYCLE_ENABLED")
	t.Setenv("FASTCLAW_TURNSTOP_BACKEND", "redis")
	t.Setenv("FASTCLAW_TURNSTOP_CHANNEL", "fastclaw.legacy")
	t.Setenv("FASTCLAW_TURNSTOP_REDIS_URL", "redis://127.0.0.1:6379/0?mode=standalone")

	cfg := LoadEnv()

	if !cfg.TurnLifecycle.Enabled || !cfg.TurnStop.Enabled || !cfg.PubSub.Enabled {
		t.Fatalf("legacy turnstop backend should enable lifecycle and pubsub: lifecycle=%v turnstop=%v pubsub=%v", cfg.TurnLifecycle.Enabled, cfg.TurnStop.Enabled, cfg.PubSub.Enabled)
	}
	if cfg.PubSub.Backend != "redis" || cfg.PubSub.Channel != "fastclaw.legacy" {
		t.Fatalf("legacy pubsub mismatch: backend=%q channel=%q", cfg.PubSub.Backend, cfg.PubSub.Channel)
	}
	if got := cfg.Redis.URL; got != "redis://127.0.0.1:6379/0?mode=standalone" {
		t.Fatalf("legacy redis url = %q", got)
	}
}

func TestLoadEnvTurnStopEnabledEnablesDefaultPubSub(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_ENABLED")
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_BACKEND")
	unsetEnvForTest(t, "FASTCLAW_TURN_LIFECYCLE_ENABLED")
	t.Setenv("FASTCLAW_TURNSTOP_ENABLED", "true")

	cfg := LoadEnv()

	if !cfg.TurnLifecycle.Enabled || !cfg.TurnStop.Enabled || !cfg.PubSub.Enabled {
		t.Fatalf("turnstop enabled should enable default lifecycle pubsub: lifecycle=%v turnstop=%v pubsub=%v", cfg.TurnLifecycle.Enabled, cfg.TurnStop.Enabled, cfg.PubSub.Enabled)
	}
	if cfg.PubSub.Backend != "" {
		t.Fatalf("default pubsub backend = %q, want empty so startup falls back to pg", cfg.PubSub.Backend)
	}
}

func TestLoadEnvTurnLifecycleEnabledEnablesDefaultPubSub(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_ENABLED")
	unsetEnvForTest(t, "FASTCLAW_PUBSUB_BACKEND")
	t.Setenv("FASTCLAW_TURN_LIFECYCLE_ENABLED", "true")

	cfg := LoadEnv()

	if !cfg.TurnLifecycle.Enabled || !cfg.PubSub.Enabled {
		t.Fatalf("turn lifecycle enabled should enable default pubsub: lifecycle=%v pubsub=%v", cfg.TurnLifecycle.Enabled, cfg.PubSub.Enabled)
	}
	if cfg.TurnStop.Enabled {
		t.Fatal("new turn lifecycle env should not require legacy TurnStop flag")
	}
	if cfg.PubSub.Backend != "" {
		t.Fatalf("default pubsub backend = %q, want empty so startup falls back to pg", cfg.PubSub.Backend)
	}
}

func TestLoadEnvDefaultsEnterpriseHRSyncStrategy(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_ENTERPRISE_HR_SYNC_STRATEGY")

	cfg := LoadEnv()

	if got := cfg.EnterpriseAuth.HRSyncStrategy; got != "hr_sync_v1" {
		t.Fatalf("default HRSyncStrategy = %q", got)
	}
}

func TestLoadEnvAppliesWorkspaceStoreConfig(t *testing.T) {
	t.Setenv("FASTCLAW_WORKSPACE_STORE_TYPE", "directfs")
	t.Setenv("FASTCLAW_WORKSPACE_STORE_ROOT", "/mnt/directfs/fastclaw/workspace")

	cfg := &Config{}
	LoadEnv().ApplyToConfig(cfg)

	if got := cfg.WorkspaceStore.Type; got != "directfs" {
		t.Fatalf("workspace store type = %q", got)
	}
	if got := cfg.WorkspaceStore.Root; got != "/mnt/directfs/fastclaw/workspace" {
		t.Fatalf("workspace store root = %q", got)
	}
}

func TestLoadEnvAppliesSessionArchiveConfig(t *testing.T) {
	t.Setenv("FASTCLAW_SESSION_ARCHIVE_ENABLED", "true")
	t.Setenv("FASTCLAW_SESSION_ARCHIVE_AUTOSCAN_ENABLED", "true")
	t.Setenv("FASTCLAW_SESSION_ARCHIVE_AUTO_RESTORE_ON_ACCESS", "false")
	t.Setenv("FASTCLAW_SESSION_ARCHIVE_IDLE_DAYS", "3")

	autoRestore := true
	cfg := &Config{SessionArchive: SessionArchiveCfg{AutoRestoreOnAccess: &autoRestore}}
	LoadEnv().ApplyToConfig(cfg)

	if !cfg.SessionArchive.Enabled {
		t.Fatal("session archive enabled = false")
	}
	if !cfg.SessionArchive.AutoScan {
		t.Fatal("session archive autoScan = false")
	}
	if cfg.SessionArchive.AutoRestoreEnabled() {
		t.Fatal("session archive autoRestoreOnAccess = true")
	}
	if got := cfg.SessionArchive.IdleDays; got != 3 {
		t.Fatalf("session archive idleDays = %d", got)
	}
}

func TestPluginsDirReadsEnv(t *testing.T) {
	t.Setenv("FASTCLAW_PLUGINS_DIR", "/tmp/crew-custom/plugins")

	dir, err := PluginsDir()
	if err != nil {
		t.Fatalf("PluginsDir: %v", err)
	}
	if dir != "/tmp/crew-custom/plugins" {
		t.Fatalf("PluginsDir = %q", dir)
	}

	toolsDir, err := ToolsDir()
	if err != nil {
		t.Fatalf("ToolsDir: %v", err)
	}
	if toolsDir != "/tmp/crew-custom/tools" {
		t.Fatalf("ToolsDir = %q", toolsDir)
	}
}

func TestSplitRootDirsApplyDefaults(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_PLUGINS_DIR")
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	workspaceRoot := filepath.Join(t.TempDir(), "workspace")
	t.Setenv("FASTCLAW_RUNTIME_ROOT", runtimeRoot)
	t.Setenv("FASTCLAW_WORKSPACE_ROOT", workspaceRoot)

	pluginsDir, err := PluginsDir()
	if err != nil {
		t.Fatalf("PluginsDir: %v", err)
	}
	if want := filepath.Join(runtimeRoot, "plugins"); pluginsDir != want {
		t.Fatalf("PluginsDir = %q, want %q", pluginsDir, want)
	}

	agentDir, err := AgentHomeDir("agt_test")
	if err != nil {
		t.Fatalf("AgentHomeDir: %v", err)
	}
	if want := filepath.Join(workspaceRoot, "agents", "agt_test", "agent"); agentDir != want {
		t.Fatalf("AgentHomeDir = %q, want %q", agentDir, want)
	}

	workspaceDir, err := AgentMaterializedWorkspaceDir("agt_test")
	if err != nil {
		t.Fatalf("AgentMaterializedWorkspaceDir: %v", err)
	}
	if want := filepath.Join(workspaceRoot, "workspace-materialized", "agents", "agt_test"); workspaceDir != want {
		t.Fatalf("AgentMaterializedWorkspaceDir = %q, want %q", workspaceDir, want)
	}
}

func TestRuntimeLogsDirFollowsRuntimeRoot(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	t.Setenv("FASTCLAW_RUNTIME_ROOT", runtimeRoot)

	got, err := RuntimeLogsDir()
	if err != nil {
		t.Fatalf("RuntimeLogsDir: %v", err)
	}
	want := filepath.Join(runtimeRoot, "logs")
	if got != want {
		t.Fatalf("RuntimeLogsDir = %q, want %q", got, want)
	}
}

func TestSQLiteDirStaysUnderHomeWithSplitRoots(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("FASTCLAW_HOME", home)
	t.Setenv("FASTCLAW_RUNTIME_ROOT", filepath.Join(t.TempDir(), "runtime"))

	sqliteDir, err := SQLiteDir()
	if err != nil {
		t.Fatalf("SQLiteDir: %v", err)
	}
	if sqliteDir != home {
		t.Fatalf("SQLiteDir = %q, want %q", sqliteDir, home)
	}
}

func TestHomeDirLoadsDotEnv(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_HOME")
	resetDotEnvOnceForTest(t)

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	wantHome := filepath.Join(dir, "home-from-env")
	if err := os.WriteFile(envPath, []byte("FASTCLAW_HOME="+wantHome+"\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Setenv("FASTCLAW_ENV_FILE", envPath)

	got, err := HomeDir()
	if err != nil {
		t.Fatalf("HomeDir: %v", err)
	}
	if got != wantHome {
		t.Fatalf("HomeDir = %q, want %q", got, wantHome)
	}
}

func resetDotEnvOnceForTest(t *testing.T) {
	t.Helper()
	loadDotEnvOnce = sync.Once{}
	t.Cleanup(func() {
		loadDotEnvOnce = sync.Once{}
	})
}

func TestParseDotEnvLine(t *testing.T) {
	tests := []struct {
		line string
		key  string
		val  string
		ok   bool
	}{
		{line: "FASTCLAW_PORT=18953", key: "FASTCLAW_PORT", val: "18953", ok: true},
		{line: "FASTCLAW_BASE_PATH=\"/crew\"", key: "FASTCLAW_BASE_PATH", val: "/crew", ok: true},
		{line: "FASTCLAW_LOG_LEVEL=debug # comment", key: "FASTCLAW_LOG_LEVEL", val: "debug", ok: true},
		{line: "FASTCLAW_STORAGE_DSN='postgres://u:p@127.0.0.1/db?sslmode=disable'", key: "FASTCLAW_STORAGE_DSN", val: "postgres://u:p@127.0.0.1/db?sslmode=disable", ok: true},
		{line: "export FASTCLAW_BIND=all", key: "export FASTCLAW_BIND", val: "all", ok: true},
		{line: "FASTCLAW_NOTE=\"a\\nb\"", key: "FASTCLAW_NOTE", val: "a\nb", ok: true},
		{line: "FASTCLAW_PORT", ok: false},
	}

	for _, tt := range tests {
		key, val, ok := parseDotEnvLine(tt.line)
		if key != tt.key || val != tt.val || ok != tt.ok {
			t.Fatalf("parseDotEnvLine(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.line, key, val, ok, tt.key, tt.val, tt.ok)
		}
	}
}
