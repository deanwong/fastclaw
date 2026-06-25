package sandbox

import (
	"context"
	"testing"
)

func clearHostProvisionEnv(t *testing.T) {
	t.Helper()
	for _, key := range hostProvisionEnvKeys {
		t.Setenv(key, "")
	}
}

func TestProvisionEnvFromContextInjectsHostEnv(t *testing.T) {
	clearHostProvisionEnv(t)
	t.Setenv("AGENTOS_ENV", "uat")
	t.Setenv("AGENTOS_SERVICE", "highcode")
	t.Setenv("AGENTOS_GATEWAY", "http://gateway.internal")
	t.Setenv("TALENTS_HUB_SERVER", "http://talentshub.internal")
	t.Setenv("HTSKILL_WORKDIR", "/tmp/htskill-workdir")

	got := ProvisionEnvFromContext(context.Background())
	for _, key := range hostProvisionEnvKeys {
		if got[key] == "" {
			t.Fatalf("%s not injected: %#v", key, got)
		}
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
	t.Setenv("AGENTOS_ENV", "uat")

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
