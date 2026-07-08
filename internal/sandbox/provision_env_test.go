package sandbox

import (
	"context"
	"os"
	"strings"
	"testing"
)

func clearHostProvisionEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"AGENTOS_ENV",
		"AGENTOS_SERVICE",
		"AGENTOS_GATEWAY",
		"TALENTS_HUB_SERVER",
		"HTSKILL_WORKDIR",
	} {
		t.Setenv(key, "")
	}
	for _, item := range os.Environ() {
		key, _, ok := strings.Cut(item, "=")
		if ok && strings.HasPrefix(key, hostSandboxEnvPrefix) {
			t.Setenv(key, "")
		}
	}
}

func TestProvisionEnvFromContextDoesNotInjectBareHostEnv(t *testing.T) {
	clearHostProvisionEnv(t)
	t.Setenv("AGENTOS_ENV", "uat")
	t.Setenv("AGENTOS_SERVICE", "highcode")
	t.Setenv("AGENTOS_GATEWAY", "http://gateway.internal")
	t.Setenv("TALENTS_HUB_SERVER", "http://talentshub.internal")
	t.Setenv("HTSKILL_WORKDIR", "/tmp/htskill-workdir")

	if got := ProvisionEnvFromContext(context.Background()); got != nil {
		t.Fatalf("bare host env should not be injected: %#v", got)
	}
}

func TestProvisionEnvFromContextInjectsPrefixedSandboxEnv(t *testing.T) {
	clearHostProvisionEnv(t)
	t.Setenv("FASTCLAW_SANDBOX_ENV_PIP_INDEX_URL", "http://repo.example/pypi/simple/")
	t.Setenv("FASTCLAW_SANDBOX_ENV_PIP_TRUSTED_HOST", "repo.example")
	t.Setenv("FASTCLAW_SANDBOX_ENV_UV_INDEX_URL", "http://repo.example/pypi/simple/")
	t.Setenv("FASTCLAW_SANDBOX_ENV_NPM_CONFIG_REGISTRY", "http://npm.example/")
	t.Setenv("FASTCLAW_SANDBOX_ENV_EMPTY_VALUE", "")
	t.Setenv("FASTCLAW_SANDBOX_ENV_", "ignored")

	got := ProvisionEnvFromContext(context.Background())
	want := map[string]string{
		"PIP_INDEX_URL":       "http://repo.example/pypi/simple/",
		"PIP_TRUSTED_HOST":    "repo.example",
		"UV_INDEX_URL":        "http://repo.example/pypi/simple/",
		"NPM_CONFIG_REGISTRY": "http://npm.example/",
	}
	for key, val := range want {
		if got[key] != val {
			t.Fatalf("%s = %q, want %q; env=%#v", key, got[key], val, got)
		}
	}
	if _, ok := got["EMPTY_VALUE"]; ok {
		t.Fatalf("empty prefixed env should be skipped: %#v", got)
	}
}

func TestProvisionEnvFromContextInjectsPrefixedEnvWhenBareEnvAlsoExists(t *testing.T) {
	clearHostProvisionEnv(t)
	t.Setenv("AGENTOS_ENV", "uat")
	t.Setenv("FASTCLAW_SANDBOX_ENV_AGENTOS_ENV", "dev")

	got := ProvisionEnvFromContext(context.Background())
	if got["AGENTOS_ENV"] != "dev" {
		t.Fatalf("AGENTOS_ENV = %q, want dev", got["AGENTOS_ENV"])
	}
}

func TestProvisionEnvFromContextSkipsEmptyHostEnv(t *testing.T) {
	clearHostProvisionEnv(t)

	if got := ProvisionEnvFromContext(context.Background()); got != nil {
		t.Fatalf("provision env = %#v, want nil", got)
	}
}

func TestWithProvisionEnvMergesAndOverrides(t *testing.T) {
	clearHostProvisionEnv(t)
	t.Setenv("FASTCLAW_SANDBOX_ENV_AGENTOS_ENV", "uat")

	ctx := WithProvisionEnv(context.Background(), map[string]string{
		"AGENTOS_ENV":        "dev",
		"AGENTOS_UNIT_TOKEN": "jwt-token",
	})
	ctx = WithProvisionEnv(ctx, map[string]string{
		"AGENTOS_SERVICE": "highcode",
		"EMPTY":           "",
	})

	got := ProvisionEnvFromContext(ctx)
	if got["AGENTOS_ENV"] != "dev" {
		t.Fatalf("AGENTOS_ENV = %q, want dev", got["AGENTOS_ENV"])
	}
	if got["AGENTOS_SERVICE"] != "highcode" {
		t.Fatalf("AGENTOS_SERVICE = %q, want highcode", got["AGENTOS_SERVICE"])
	}
	if got["AGENTOS_UNIT_TOKEN"] != "jwt-token" {
		t.Fatalf("AGENTOS_UNIT_TOKEN = %q, want jwt-token", got["AGENTOS_UNIT_TOKEN"])
	}
	if _, ok := got["EMPTY"]; ok {
		t.Fatalf("empty env should be skipped: %#v", got)
	}
}

func TestProvisionEnvFromContextResolvesLazyEnv(t *testing.T) {
	clearHostProvisionEnv(t)
	var calls int
	ctx := WithProvisionEnvResolver(context.Background(), func(context.Context) map[string]string {
		calls++
		return map[string]string{
			"AGENTOS_UNIT_TOKEN": "jwt-token",
		}
	})

	if calls != 0 {
		t.Fatalf("resolver called eagerly: %d", calls)
	}

	got := ProvisionEnvFromContext(ctx)
	if calls != 1 {
		t.Fatalf("resolver calls = %d, want 1", calls)
	}
	if got["AGENTOS_UNIT_TOKEN"] != "jwt-token" {
		t.Fatalf("AGENTOS_UNIT_TOKEN = %q, want jwt-token", got["AGENTOS_UNIT_TOKEN"])
	}
}
