package sandbox

import (
	"os"
	"testing"
)

func TestResolveDockerRunUserDefaultsToProcess(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_UID", "")
	t.Setenv("FASTCLAW_SANDBOX_GID", "")

	user, err := resolveDockerRunUser()
	if err != nil {
		t.Fatalf("resolveDockerRunUser: %v", err)
	}
	if user.uid != os.Getuid() || user.gid != os.Getgid() {
		t.Fatalf("run user = %d:%d, want process %d:%d", user.uid, user.gid, os.Getuid(), os.Getgid())
	}
	if user.source != "process" {
		t.Fatalf("source = %q, want process", user.source)
	}
}

func TestResolveDockerRunUserEnvOverride(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_UID", "1234")
	t.Setenv("FASTCLAW_SANDBOX_GID", "5678")

	user, err := resolveDockerRunUser()
	if err != nil {
		t.Fatalf("resolveDockerRunUser: %v", err)
	}
	if user.uid != 1234 || user.gid != 5678 {
		t.Fatalf("run user = %d:%d, want 1234:5678", user.uid, user.gid)
	}
	if user.source != "env" {
		t.Fatalf("source = %q, want env", user.source)
	}
}

func TestResolveDockerRunUserRejectsInvalidEnv(t *testing.T) {
	t.Setenv("FASTCLAW_SANDBOX_UID", "not-a-number")
	t.Setenv("FASTCLAW_SANDBOX_GID", "")

	if _, err := resolveDockerRunUser(); err == nil {
		t.Fatal("expected invalid uid error")
	}
}

func TestResolveDockerHome(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		t.Setenv("FASTCLAW_SANDBOX_HOME", "")
		if got := resolveDockerHome(); got != defaultSandboxHome {
			t.Fatalf("home = %q, want %q", got, defaultSandboxHome)
		}
	})
	t.Run("ignores process HOME env", func(t *testing.T) {
		t.Setenv("FASTCLAW_SANDBOX_HOME", "")
		t.Setenv("HOME", "/root")
		if got := resolveDockerHome(); got != defaultSandboxHome {
			t.Fatalf("home = %q, want %q", got, defaultSandboxHome)
		}
	})
	t.Run("process env override wins", func(t *testing.T) {
		t.Setenv("FASTCLAW_SANDBOX_HOME", "/sandbox/home")
		if got := resolveDockerHome(); got != "/sandbox/home" {
			t.Fatalf("home = %q, want /sandbox/home", got)
		}
	})
}

func TestDockerSandboxSetLabelsSkipsEmptyValues(t *testing.T) {
	sb := NewDockerSandbox("image", "/tmp/workspace", nil)
	sb.SetLabels(map[string]string{
		"fastclaw.agent_id":   "agent-1",
		"fastclaw.session_id": "",
		"":                    "ignored",
	})

	if got := sb.labels["fastclaw.agent_id"]; got != "agent-1" {
		t.Fatalf("agent label = %q, want agent-1", got)
	}
	if _, ok := sb.labels["fastclaw.session_id"]; ok {
		t.Fatal("empty session label should be skipped")
	}
	if _, ok := sb.labels[""]; ok {
		t.Fatal("empty label key should be skipped")
	}
}

func TestDockerSandboxPolicyLimitsDefaults(t *testing.T) {
	cpu, memory := dockerSandboxPolicyLimits(nil)
	if cpu != defaultDockerSandboxCPU {
		t.Fatalf("cpu = %q, want %q", cpu, defaultDockerSandboxCPU)
	}
	if memory != defaultDockerSandboxMemory {
		t.Fatalf("memory = %q, want %q", memory, defaultDockerSandboxMemory)
	}
}

func TestDockerSandboxPolicyLimitsTrimAndFallback(t *testing.T) {
	cpu, memory := dockerSandboxPolicyLimits(&Policy{MaxCPU: " 2 ", MaxMemory: ""})
	if cpu != "2" {
		t.Fatalf("cpu = %q, want 2", cpu)
	}
	if memory != defaultDockerSandboxMemory {
		t.Fatalf("memory = %q, want %q", memory, defaultDockerSandboxMemory)
	}
}
