package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

func TestInstallSkillDefaultsToUserScope(t *testing.T) {
	restore := stubSkillInstaller(t)
	defer restore()

	root := t.TempDir()
	agentSkills := filepath.Join(root, "agent", "skills")
	userRoot := filepath.Join(root, "users", "u-1")
	ws := newMemoryWorkspaceStore()
	r := NewRegistry(filepath.Join(root, "agent"), filepath.Join(root, "workspace"))
	r.SetOwnerUserID("u-1")
	r.SetUserSkillsRoot(userRoot)
	r.SetWorkspaceStore(ws, "agent-1")
	RegisterSkillInstallWithWorkcodeResolver(r, agentSkills, nil, testWorkcodeResolver)

	ctx := WithTurnState(context.Background(), &TurnState{
		ChatterUserID: "u-1",
		failures:      &turnFailureState{},
	})
	out, err := callToolWithContext(t, r, ctx, "install_skill", `{"name":"demo"}`)
	if err != nil {
		t.Fatalf("install_skill: %v", err)
	}
	if !strings.Contains(out, "Scope: user") {
		t.Fatalf("output missing user scope: %s", out)
	}
	if _, err := os.Stat(filepath.Join(userRoot, "skills", "demo", "SKILL.md")); err != nil {
		t.Fatalf("user skill not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(agentSkills, "demo", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("agent skill should not be installed, stat err=%v", err)
	}
	assertSkillBundleObjects(t, ws, skills.UserSkillOwner("u-1"), "demo")
}

func TestInstallSkillAgentScopeRequiresAdmin(t *testing.T) {
	restore := stubSkillInstaller(t)
	defer restore()

	root := t.TempDir()
	agentSkills := filepath.Join(root, "agent", "skills")
	r := NewRegistry(filepath.Join(root, "agent"), filepath.Join(root, "workspace"))
	r.SetOwnerUserID("u-1")
	r.SetWorkspaceStore(newMemoryWorkspaceStore(), "agent-1")
	RegisterSkillInstallWithWorkcodeResolver(r, agentSkills, nil, testWorkcodeResolver)

	ctx := WithTurnState(context.Background(), &TurnState{
		ChatterUserID: "u-1",
		CallerIsAdmin: false,
		failures:      &turnFailureState{},
	})
	if _, err := callToolWithContext(t, r, ctx, "install_skill", `{"name":"demo","scope":"agent"}`); err == nil {
		t.Fatal("install_skill(scope=agent) succeeded for non-admin chatter")
	}
}

func TestInstallSkillAgentScopeInstallsForAdmin(t *testing.T) {
	restore := stubSkillInstaller(t)
	defer restore()

	root := t.TempDir()
	agentSkills := filepath.Join(root, "agent", "skills")
	ws := newMemoryWorkspaceStore()
	r := NewRegistry(filepath.Join(root, "agent"), filepath.Join(root, "workspace"))
	r.SetOwnerUserID("u-1")
	r.SetWorkspaceStore(ws, "agent-1")
	RegisterSkillInstallWithWorkcodeResolver(r, agentSkills, nil, testWorkcodeResolver)

	ctx := WithTurnState(context.Background(), &TurnState{
		ChatterUserID: "u-1",
		CallerIsAdmin: true,
		failures:      &turnFailureState{},
	})
	out, err := callToolWithContext(t, r, ctx, "install_skill", `{"name":"demo","scope":"agent"}`)
	if err != nil {
		t.Fatalf("install_skill: %v", err)
	}
	if !strings.Contains(out, "Scope: agent") {
		t.Fatalf("output missing agent scope: %s", out)
	}
	if _, err := os.Stat(filepath.Join(agentSkills, "demo", "SKILL.md")); err != nil {
		t.Fatalf("agent skill not installed: %v", err)
	}
	assertSkillBundleObjects(t, ws, "agent-1", "demo")
}

func TestPublishSkillPublishesConversationDraft(t *testing.T) {
	root := t.TempDir()
	userRoot := filepath.Join(root, "users", "u-1")
	agentSkills := filepath.Join(root, "agent", "skills")
	ws := newMemoryWorkspaceStore()
	r := NewRegistry(filepath.Join(root, "agent"), filepath.Join(root, "workspace"))
	r.SetOwnerUserID("u-1")
	r.SetUserSkillsRoot(userRoot)
	r.SetWorkspaceStore(ws, "agent-1")
	RegisterSkillInstallWithWorkcodeResolver(r, agentSkills, nil, testWorkcodeResolver)
	registerFile(r)

	ctx := WithTurnState(context.Background(), &TurnState{
		ChatterUserID: "u-1",
		failures:      &turnFailureState{},
	})
	if _, err := callToolWithContext(t, r, ctx, "write_file", `{"path":"skills/demo/SKILL.md","content":"# demo\nupdated"}`); err != nil {
		t.Fatalf("write_file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(userRoot, "skills", "demo", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("draft write should not create published skill, stat err=%v", err)
	}
	draftKey := ws.key(skills.UserSkillOwner("u-1"), "", "", "skill-drafts/demo/files/SKILL.md")
	if _, ok := ws.objects[draftKey]; !ok {
		t.Fatalf("draft file not persisted, keys=%v", skillInstallObjectKeys(ws.objects))
	}
	out, err := callToolWithContext(t, r, ctx, "publish_skill", `{"name":"demo"}`)
	if err != nil {
		t.Fatalf("publish_skill: %v", err)
	}
	if !strings.Contains(out, `Published skill "demo"`) {
		t.Fatalf("unexpected publish output: %s", out)
	}
	if data, err := os.ReadFile(filepath.Join(userRoot, "skills", "demo", "SKILL.md")); err != nil {
		t.Fatalf("published skill missing: %v", err)
	} else if !strings.Contains(string(data), "updated") {
		t.Fatalf("published skill content mismatch: %s", string(data))
	}
	assertSkillBundleObjects(t, ws, skills.UserSkillOwner("u-1"), "demo")
}

func stubSkillInstaller(t *testing.T) func() {
	t.Helper()
	origSkillHub := installFromSkillHub
	installer := func(name, targetDir string) (*skills.Result, error) {
		dir := filepath.Join(targetDir, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n"), 0o644); err != nil {
			return nil, err
		}
		return &skills.Result{
			Source:       "test",
			Name:         name,
			InstalledAt:  dir,
			FilesWritten: 1,
		}, nil
	}
	installFromSkillHub = func(ctx context.Context, name, version, workcode, targetDir string) (*skills.Result, error) {
		return installer(name, targetDir)
	}
	return func() {
		installFromSkillHub = origSkillHub
	}
}

func testWorkcodeResolver(context.Context, string) (string, error) {
	return "workcode-1", nil
}

func skillInstallObjectKeys(m map[string]memoryWorkspaceObject) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func assertSkillBundleObjects(t *testing.T, ws *memoryWorkspaceStore, owner, skillName string) {
	t.Helper()
	for _, path := range []string{
		"skill-bundles/" + skillName + "/bundle.tar.gz",
		"skill-bundles/" + skillName + "/manifest.json",
	} {
		key := ws.key(owner, "", "", path)
		if _, ok := ws.objects[key]; !ok {
			t.Fatalf("skill bundle object %s missing, keys=%v", path, skillInstallObjectKeys(ws.objects))
		}
	}
}
