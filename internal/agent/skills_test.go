package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestBuildSkillsSummaryUsesProgressiveDisclosureByDefault(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	home := t.TempDir()
	skillDir := filepath.Join(home, "skills", "chart-maker")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `---
name: chart-maker
description: Build charts from tabular data.
---

SECRET_INLINE_BODY_SHOULD_NOT_APPEAR
Run scripts/render.py with JSON input.`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	loader := NewSkillsLoaderWithGlobal(home, t.TempDir(), "", config.SkillsConfig{}, config.SkillsCfg{})
	summary := loader.BuildSkillsSummary(loader.LoadSkills())

	if !strings.Contains(summary, "chart-maker") {
		t.Fatalf("summary missing skill name:\n%s", summary)
	}
	if !strings.Contains(summary, "Build charts from tabular data") {
		t.Fatalf("summary missing skill description:\n%s", summary)
	}
	if strings.Contains(summary, "SECRET_INLINE_BODY_SHOULD_NOT_APPEAR") {
		t.Fatalf("summary leaked SKILL.md body:\n%s", summary)
	}
	if !strings.Contains(summary, "load_skill") {
		t.Fatalf("summary should tell the model to call load_skill:\n%s", summary)
	}
}

func TestLoadSkillsDoesNotKeepBodyContentByDefault(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	home := t.TempDir()
	skillDir := filepath.Join(home, "skills", "chart-maker")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `---
name: chart-maker
description: Build charts from tabular data.
---

BODY_SHOULD_STAY_ON_DISK_UNTIL_LOAD_SKILL`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	loader := NewSkillsLoaderWithGlobal(home, t.TempDir(), "", config.SkillsConfig{}, config.SkillsCfg{})
	skills := loader.LoadSkills()

	if len(skills) != 1 {
		t.Fatalf("skills len = %d, want 1", len(skills))
	}
	if skills[0].Content != "" {
		t.Fatalf("LoadSkills should not keep default skill body in memory, got:\n%s", skills[0].Content)
	}
}

func TestBuildSkillsSummaryKeepsAlwaysLoadSkillsInline(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	home := t.TempDir()
	skillDir := filepath.Join(home, "skills", "always-inline")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `---
name: always-inline
description: Needs full instructions immediately.
---

ALWAYS_LOAD_BODY_SHOULD_APPEAR`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	loader := NewSkillsLoaderWithGlobal(
		home,
		t.TempDir(),
		"",
		config.SkillsConfig{AlwaysLoad: []string{"always-inline"}},
		config.SkillsCfg{},
	)
	summary := loader.BuildSkillsSummary(loader.LoadSkills())

	if !strings.Contains(summary, "ALWAYS_LOAD_BODY_SHOULD_APPEAR") {
		t.Fatalf("summary should inline explicitly always-loaded skill:\n%s", summary)
	}
}

func TestGlobalSkillEntryDisabledHidesSkillAndDirective(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	home := t.TempDir()
	skillDir := filepath.Join(home, "skills", "camoufox-cli")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `---
name: camoufox-cli
description: Browser automation.
---

body`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	loader := NewSkillsLoaderWithGlobal(
		home,
		t.TempDir(),
		"",
		config.SkillsConfig{},
		config.SkillsCfg{
			Entries: map[string]config.SkillEntryCfg{
				"camoufox-cli": {Enabled: false},
			},
		},
	)
	summary := loader.BuildSkillsSummary(loader.LoadSkills())

	if strings.Contains(summary, "camoufox-cli") {
		t.Fatalf("summary should not mention disabled camoufox-cli:\n%s", summary)
	}
	if !loader.DisabledSkills()["camoufox-cli"] {
		t.Fatal("DisabledSkills should include camoufox-cli")
	}
}

func TestDisabledSkillsForAgentUsesAgentEntryOverride(t *testing.T) {
	globalCfg := config.SkillsCfg{
		Entries: map[string]config.SkillEntryCfg{
			"global-disabled": {Enabled: false},
			"agent-enabled":   {Enabled: false},
			"agent-disabled":  {Enabled: true},
		},
		AgentEntries: map[string]map[string]config.SkillEntryCfg{
			"agent-a": {
				"agent-enabled":  {Enabled: true},
				"agent-disabled": {Enabled: false},
				"forced-off":     {Enabled: true},
			},
		},
	}

	disabled := DisabledSkillsForAgent("agent-a", config.SkillsConfig{Disabled: []string{"forced-off"}}, globalCfg)
	if !disabled["global-disabled"] {
		t.Fatal("global-disabled should remain disabled")
	}
	if disabled["agent-enabled"] {
		t.Fatal("agent-enabled should be re-enabled by agent override")
	}
	if !disabled["agent-disabled"] {
		t.Fatal("agent-disabled should be disabled by agent override")
	}
	if !disabled["forced-off"] {
		t.Fatal("forced-off should remain disabled")
	}
}

func TestDisabledMetaSkillsHideDirectiveSteps(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	home := t.TempDir()
	for _, name := range []string{"find-skills", "skill-creator"} {
		skillDir := filepath.Join(home, "skills", name)
		if err := os.MkdirAll(skillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: " + name + "\n---\nbody"
		if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	loader := NewSkillsLoaderWithGlobal(
		home,
		t.TempDir(),
		"",
		config.SkillsConfig{},
		config.SkillsCfg{
			Entries: map[string]config.SkillEntryCfg{
				"find-skills":   {Enabled: false},
				"skill-creator": {Enabled: false},
			},
		},
	)
	summary := loader.BuildSkillsSummary(loader.LoadSkills())

	if strings.Contains(summary, "find-skills") {
		t.Fatalf("summary should not mention disabled find-skills:\n%s", summary)
	}
	if strings.Contains(summary, "skill-creator") {
		t.Fatalf("summary should not mention disabled skill-creator:\n%s", summary)
	}
	if strings.Contains(summary, "Skipping step 1") {
		t.Fatalf("summary should not keep find-skills skip rule:\n%s", summary)
	}
}
