package gateway

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestReadSystemSandboxCfgUsesBootstrapEnv(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_ENABLED", "true")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENABLED", "true")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_ENDPOINT", "http://process.example/unittoken")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_PERMISSION_SET_ID", "process-permission")
	t.Setenv("FASTCLAW_SANDBOX_UNIT_TOKEN_SCENARIO_KEY", "")

	env := &config.EnvConfig{
		Sandbox: config.EnvSandbox{
			Enabled:              true,
			UnitTokenEnabled:     true,
			UnitTokenEndpoint:    "http://cached.example/unittoken",
			UnitTokenPermission:  "cached-permission",
			UnitTokenScenarioKey: "cached-scenario",
		},
	}

	got := readSystemSandboxCfg(nil, env)
	if !got.UnitToken.Enabled {
		t.Fatal("unit token should be enabled")
	}
	if got.UnitToken.Endpoint != "http://cached.example/unittoken" {
		t.Fatalf("endpoint = %q", got.UnitToken.Endpoint)
	}
	if got.UnitToken.PermissionSetID != "cached-permission" {
		t.Fatalf("permissionSetId = %q", got.UnitToken.PermissionSetID)
	}
	if got.UnitToken.ScenarioKey != "cached-scenario" {
		t.Fatalf("scenarioKey = %q", got.UnitToken.ScenarioKey)
	}
}
