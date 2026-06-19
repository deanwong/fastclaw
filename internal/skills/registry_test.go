package skills

import "testing"

func TestRegistryModeDefaultsToSkillHub(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "")
	if got := RegistryMode(); got != RegistrySkillHub {
		t.Fatalf("RegistryMode() = %q, want %q", got, RegistrySkillHub)
	}
}

func TestRegistryModeInternet(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "internet")
	if got := RegistryMode(); got != RegistryInternet {
		t.Fatalf("RegistryMode() = %q, want %q", got, RegistryInternet)
	}
}

func TestRegistryModeUnknownFallsBackToSkillHub(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "legacy")
	if got := RegistryMode(); got != RegistrySkillHub {
		t.Fatalf("RegistryMode() = %q, want %q", got, RegistrySkillHub)
	}
}
