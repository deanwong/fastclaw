package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

// writeSkill drops a minimal SKILL.md under dir/<name>/.
func writeSkill(t *testing.T, dir, name, desc string) {
	t.Helper()
	skillDir := filepath.Join(dir, name)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + desc + "\n---\nbody"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEffectivePackIDsAlwaysPrependsGlobal(t *testing.T) {
	// No extra selection → global only. Global is a non-optional base
	// layer that loads unconditionally.
	baseLoader := &SkillsLoader{}
	if got := baseLoader.effectivePackIDs(); len(got) != 1 || got[0] != "global" {
		t.Fatalf("empty extra packs should yield [global], got %v", got)
	}

	// Extra packs are appended after global, preserving order (later wins).
	loader := (&SkillsLoader{}).WithExtraPacks([]string{"data-science", "legal-cn"})
	got := loader.effectivePackIDs()
	if len(got) != 3 || got[0] != "global" || got[1] != "data-science" || got[2] != "legal-cn" {
		t.Fatalf("extra packs not appended after global, got %v", got)
	}

	// A stray "global" in the extras is dropped so it never appears twice.
	dupLoader := (&SkillsLoader{}).WithExtraPacks([]string{"global", "data-science"})
	dup := dupLoader.effectivePackIDs()
	if len(dup) != 2 || dup[0] != "global" || dup[1] != "data-science" {
		t.Fatalf("stray global in extras should be de-duped, got %v", dup)
	}
}

func TestPackSkillOwnerReservedGlobal(t *testing.T) {
	if got := skills.PackSkillOwner("global"); got != skills.GlobalSkillOwner {
		t.Fatalf("global pack owner = %q, want %q", got, skills.GlobalSkillOwner)
	}
	if got := skills.PackSkillOwner("data-science"); got != "_pack_data-science" {
		t.Fatalf("pack owner = %q, want _pack_data-science", got)
	}
	if got := skills.PackSkillOwner(""); got != "" {
		t.Fatalf("empty id should yield empty owner, got %q", got)
	}
}

func TestPackSkillsDirReservedGlobal(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	globalDir, err := config.PackSkillsDir("global")
	if err != nil {
		t.Fatal(err)
	}
	skillsDir, err := config.SkillsDir()
	if err != nil {
		t.Fatal(err)
	}
	if globalDir != skillsDir {
		t.Fatalf("global pack dir = %q, want SkillsDir %q (zero-migration reuse)", globalDir, skillsDir)
	}
	other, err := config.PackSkillsDir("data-science")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(filepath.ToSlash(other), "/packs/data-science/skills") {
		t.Fatalf("non-global pack dir = %q, want .../packs/data-science/skills", other)
	}
}

// No extra selection must load the global skill set exactly as before
// packs existed — the zero-regression guarantee for existing agents.
func TestLoadSkillsNilPacksLoadsGlobal(t *testing.T) {
	fchome := t.TempDir()
	t.Setenv("FASTCLAW_HOME", fchome)
	writeSkill(t, filepath.Join(fchome, "skills"), "global-skill", "from global")

	loader := NewSkillsLoaderWithGlobal(t.TempDir(), t.TempDir(), "", config.SkillsConfig{}, config.SkillsCfg{})
	names := skillNames(loader.LoadSkills())
	if !names["global-skill"] {
		t.Fatalf("no extra packs should still load the global skill, got %v", names)
	}
}

// Later packs override same-named skills from earlier packs (decision #2).
func TestLoadSkillsLaterPackWinsSameName(t *testing.T) {
	fchome := t.TempDir()
	t.Setenv("FASTCLAW_HOME", fchome)
	// global (first) and data-science (second) both define "shared".
	writeSkill(t, filepath.Join(fchome, "skills"), "shared", "from global")
	writeSkill(t, filepath.Join(fchome, "packs", "data-science", "skills"), "shared", "from data-science")
	writeSkill(t, filepath.Join(fchome, "packs", "data-science", "skills"), "ds-only", "ds exclusive")

	// global loads as the base layer; data-science is the extra pack that
	// overrides its same-named skill.
	loader := NewSkillsLoaderWithGlobal(t.TempDir(), t.TempDir(), "", config.SkillsConfig{}, config.SkillsCfg{}).
		WithExtraPacks([]string{"data-science"})
	loaded := loader.LoadSkills()

	var shared *Skill
	for i := range loaded {
		if loaded[i].Name == "shared" {
			shared = &loaded[i]
		}
	}
	if shared == nil {
		t.Fatalf("shared skill missing, got %v", skillNames(loaded))
	}
	if shared.Layer != "pack:data-science" {
		t.Fatalf("later pack should win: shared.Layer = %q, want pack:data-science", shared.Layer)
	}
	if shared.Description != "from data-science" {
		t.Fatalf("later pack content should win: %q", shared.Description)
	}
	if !skillNames(loaded)["ds-only"] {
		t.Fatalf("ds-only from second pack should load, got %v", skillNames(loaded))
	}
}

// Global is a non-optional base layer: even with an explicit empty extra
// selection, the global skill set still loads. This is the core guarantee
// that the frontend cannot disable global.
func TestGlobalAlwaysLoaded(t *testing.T) {
	fchome := t.TempDir()
	t.Setenv("FASTCLAW_HOME", fchome)
	writeSkill(t, filepath.Join(fchome, "skills"), "global-skill", "from global")

	loader := NewSkillsLoaderWithGlobal(t.TempDir(), t.TempDir(), "", config.SkillsConfig{}, config.SkillsCfg{}).
		WithExtraPacks([]string{})
	if !skillNames(loader.LoadSkills())["global-skill"] {
		t.Fatal("global skills must load even with an empty extra pack selection")
	}
}

func skillNames(sk []Skill) map[string]bool {
	out := make(map[string]bool, len(sk))
	for _, s := range sk {
		out[s.Name] = true
	}
	return out
}
