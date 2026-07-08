package gateway

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestAssembleConfigDefaultsSystemSandboxAndTools(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_SCOPE_POLICY", "")
	t.Setenv("FASTCLAW_TOOLS_PROVIDERS_SCOPE_POLICY", "")
	t.Setenv("FASTCLAW_TOOLS_CATEGORIES_SCOPE_POLICY", "")
	db, ctx := seedRuntimeScopeConfig(t)

	cfg, err := assembleConfig(ctx, db, "u-1", "agt-1")
	if err != nil {
		t.Fatalf("assemble config: %v", err)
	}
	if !cfg.Sandbox.Enabled || cfg.Sandbox.Backend != "docker" {
		t.Fatalf("sandbox = %+v, want system docker enabled", cfg.Sandbox)
	}
	gotProvider := cfg.ToolProviders["tenantsSearch"]
	if gotProvider.APIKey != "system" || gotProvider.Endpoint != "https://system.example" {
		t.Fatalf("tenantsSearch = %+v, want system provider", gotProvider)
	}
	if _, ok := cfg.ToolProviders["userOnly"]; ok {
		t.Fatal("user-scope tool provider should be ignored by default")
	}
	if got := cfg.Tools["web_search"].Primary; got != "tenantsSearch/default" {
		t.Fatalf("web_search primary = %q, want system primary", got)
	}
}

func TestAssembleConfigScopedToolsPolicyMergesUserScope(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_SCOPE_POLICY", "")
	t.Setenv("FASTCLAW_TOOLS_PROVIDERS_SCOPE_POLICY", string(settingScopeScopedMerge))
	t.Setenv("FASTCLAW_TOOLS_CATEGORIES_SCOPE_POLICY", string(settingScopeScopedMerge))
	db, ctx := seedRuntimeScopeConfig(t)

	cfg, err := assembleConfig(ctx, db, "u-1", "agt-1")
	if err != nil {
		t.Fatalf("assemble config: %v", err)
	}
	gotProvider := cfg.ToolProviders["tenantsSearch"]
	if gotProvider.APIKey != "user" || gotProvider.Endpoint != "https://user.example" {
		t.Fatalf("tenantsSearch = %+v, want user-scoped provider", gotProvider)
	}
	if _, ok := cfg.ToolProviders["userOnly"]; !ok {
		t.Fatal("user-scope tool provider should remain merged")
	}
	if got := cfg.Tools["web_search"].Primary; got != "userOnly/default" {
		t.Fatalf("web_search primary = %q, want user-scoped primary", got)
	}
}

func TestAssembleConfigScopedSandboxPolicyMergesUserAndAgentScope(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_SCOPE_POLICY", string(settingScopeScopedMerge))
	t.Setenv("FASTCLAW_TOOLS_PROVIDERS_SCOPE_POLICY", "")
	t.Setenv("FASTCLAW_TOOLS_CATEGORIES_SCOPE_POLICY", "")
	db, ctx := seedRuntimeScopeConfig(t)

	cfg, err := assembleConfig(ctx, db, "u-1", "agt-1")
	if err != nil {
		t.Fatalf("assemble config: %v", err)
	}
	if cfg.Sandbox.Enabled || cfg.Sandbox.Backend != "boxlite" {
		t.Fatalf("sandbox = %+v, want agent-scoped boxlite disabled", cfg.Sandbox)
	}
}

func seedRuntimeScopeConfig(t *testing.T) (*store.DBStore, context.Context) {
	t.Helper()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx := context.Background()

	save := func(userID, agentID, namespace string, data map[string]interface{}) {
		t.Helper()
		if err := scope.SaveSetting(ctx, db, userID, agentID, namespace, data); err != nil {
			t.Fatalf("save %s: %v", namespace, err)
		}
	}
	save("", "", NSSandbox, map[string]interface{}{"enabled": true, "backend": "docker"})
	save("u-1", "", NSSandbox, map[string]interface{}{"enabled": false, "backend": "e2b"})
	save("", "agt-1", NSSandbox, map[string]interface{}{"enabled": false, "backend": "boxlite"})
	save("", "", NSToolProviders, map[string]interface{}{
		"tenantsSearch": map[string]interface{}{"apiKey": "system", "endpoint": "https://system.example"},
	})
	save("u-1", "", NSToolProviders, map[string]interface{}{
		"tenantsSearch": map[string]interface{}{"apiKey": "user", "endpoint": "https://user.example"},
		"userOnly":      map[string]interface{}{"apiKey": "user-only"},
	})
	save("", "", NSToolCategories, map[string]interface{}{
		"web_search": map[string]interface{}{"primary": "tenantsSearch/default"},
	})
	save("u-1", "", NSToolCategories, map[string]interface{}{
		"web_search": map[string]interface{}{"primary": "userOnly/default"},
	})
	return db, ctx
}
