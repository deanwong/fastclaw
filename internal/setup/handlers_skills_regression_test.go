package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestDeleteUserSkillRejectsEscapedPathTraversal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s := NewServer(0)
	uid := "u_delete_guard"
	userRoot := filepath.Join(home, "users", uid)
	if err := os.MkdirAll(filepath.Join(userRoot, "skills", "demo"), 0o755); err != nil {
		t.Fatalf("mkdir user root: %v", err)
	}
	if err := os.WriteFile(filepath.Join(userRoot, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/skills/user/%2e%2e%2f%2e%2e", nil)
	req.SetPathValue("name", "../..")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     uid,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()
	s.handleDeleteUserSkill(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusBadRequest, rr.Body.String())
	}
	if _, err := os.Stat(filepath.Join(userRoot, "keep.txt")); err != nil {
		t.Fatalf("sentinel removed after rejected delete: %v", err)
	}
}

func TestDeleteAgentSkillRejectsEscapedPathTraversal(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s, st, accts := newSkillInstallAuthServer(t, ctx)
	owner := createSkillInstallTestUser(t, ctx, accts, "agent-skill-owner", users.RoleUser)
	agentID := "agt_delete_guard"
	if err := st.SaveAgent(ctx, &store.AgentRecord{
		ID:     agentID,
		UserID: owner.ID,
		Name:   "Delete Guard Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	agentRoot := filepath.Join(home, "agents", agentID, "agent")
	if err := os.MkdirAll(filepath.Join(agentRoot, "skills", "demo"), 0o755); err != nil {
		t.Fatalf("mkdir agent skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(agentRoot, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/agents/agt_delete_guard/skills/%2e%2e%2f%2e%2e", nil)
	req.SetPathValue("id", agentID)
	req.SetPathValue("name", "../..")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     owner.ID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()
	s.handleDeleteAgentSkill(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d body=%s", rr.Code, http.StatusBadRequest, rr.Body.String())
	}
	if _, err := os.Stat(filepath.Join(agentRoot, "keep.txt")); err != nil {
		t.Fatalf("sentinel removed after rejected delete: %v", err)
	}
}

func TestListAgentSkillsHydratesUserAndGlobalScopes(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s, st, accts := newSkillInstallAuthServer(t, ctx)
	owner := createSkillInstallTestUser(t, ctx, accts, "skill-owner", users.RoleUser)
	if err := st.SaveAgent(ctx, &store.AgentRecord{
		ID:     "agt_hydrate",
		UserID: owner.ID,
		Name:   "Hydrate Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	ws := newSetupMemoryWorkspaceStore()
	s.SetWorkspaceStore(ws)
	publishSetupSkillBundle(t, ctx, ws, skills.UserSkillOwner(owner.ID), "user-remote")
	publishSetupSkillBundle(t, ctx, ws, skills.GlobalSkillOwner, "global-remote")

	req := httptest.NewRequest(http.MethodGet, "/api/agents/agt_hydrate/skills", nil)
	req.SetPathValue("id", "agt_hydrate")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     owner.ID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()
	s.handleListAgentSkills(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var listed []map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	got := map[string]string{}
	for _, entry := range listed {
		name, _ := entry["name"].(string)
		scope, _ := entry["scope"].(string)
		got[name] = scope
	}
	if got["user-remote"] != "user" {
		t.Fatalf("user skill scope = %q, listed=%v", got["user-remote"], listed)
	}
	if got["global-remote"] != "global" {
		t.Fatalf("global skill scope = %q, listed=%v", got["global-remote"], listed)
	}
}

func TestListAgentSkillsFiltersDisabledSkillEntries(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s, st, accts := newSkillInstallAuthServer(t, ctx)
	owner := createSkillInstallTestUser(t, ctx, accts, "skill-filter-owner", users.RoleUser)
	agentID := "agt_skill_filter"
	if err := st.SaveAgent(ctx, &store.AgentRecord{
		ID:     agentID,
		UserID: owner.ID,
		Name:   "Skill Filter Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	writeSetupSkill(t, filepath.Join(home, "skills"), "hidden-global", "test")
	writeSetupSkill(t, filepath.Join(home, "skills"), "reenabled-global", "test")
	agentHome, err := config.AgentHomeDir(agentID)
	if err != nil {
		t.Fatalf("AgentHomeDir: %v", err)
	}
	writeSetupSkill(t, filepath.Join(agentHome, "skills"), "hidden-agent", "test")

	if err := scope.SaveSetting(ctx, st, owner.ID, "", "skills.entries", map[string]interface{}{
		"hidden-global":    map[string]interface{}{"enabled": false},
		"reenabled-global": map[string]interface{}{"enabled": false},
		"hidden-agent":     map[string]interface{}{"enabled": true},
	}); err != nil {
		t.Fatalf("SaveSetting global skills.entries: %v", err)
	}
	if err := saveAgentSkillEntries(ctx, st, agentID, map[string]config.SkillEntryCfg{
		"reenabled-global": {Enabled: true},
		"hidden-agent":     {Enabled: false},
	}); err != nil {
		t.Fatalf("saveAgentSkillEntries: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/agents/agt_skill_filter/skills", nil)
	req.SetPathValue("id", agentID)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     owner.ID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()
	s.handleListAgentSkills(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var listed []map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	names := map[string]bool{}
	for _, entry := range listed {
		name, _ := entry["name"].(string)
		names[name] = true
	}
	if names["hidden-global"] {
		t.Fatalf("hidden-global should be filtered, listed=%v", listed)
	}
	if !names["reenabled-global"] {
		t.Fatalf("reenabled-global should be visible after agent override, listed=%v", listed)
	}
	if names["hidden-agent"] {
		t.Fatalf("hidden-agent should be filtered by agent override, listed=%v", listed)
	}
}

func publishSetupSkillBundle(t *testing.T, ctx context.Context, ws workspace.Store, owner, name string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	if _, err := skills.PublishSkillBundle(ctx, ws, owner, name, root, skills.BundleSource{Type: "test"}); err != nil {
		t.Fatalf("PublishSkillBundle(%s): %v", name, err)
	}
}

type setupMemoryWorkspaceStore struct {
	objects map[string][]byte
}

func newSetupMemoryWorkspaceStore() *setupMemoryWorkspaceStore {
	return &setupMemoryWorkspaceStore{objects: map[string][]byte{}}
}

func (s *setupMemoryWorkspaceStore) key(agentID, projectID, sessionID, path string) string {
	return agentID + "\x00" + projectID + "\x00" + sessionID + "\x00" + path
}

func (s *setupMemoryWorkspaceStore) Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.objects[s.key(agentID, projectID, sessionID, path)] = data
	return nil
}

func (s *setupMemoryWorkspaceStore) Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error) {
	data, ok := s.objects[s.key(agentID, projectID, sessionID, path)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *setupMemoryWorkspaceStore) Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*workspace.ObjectInfo, error) {
	data, ok := s.objects[s.key(agentID, projectID, sessionID, path)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return &workspace.ObjectInfo{Path: path, Size: int64(len(data)), ModTime: time.Now().UTC()}, nil
}

func (s *setupMemoryWorkspaceStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	prefix := s.key(agentID, projectID, sessionID, "")
	out := []workspace.ObjectInfo{}
	for key, data := range s.objects {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		out = append(out, workspace.ObjectInfo{
			Path: strings.TrimPrefix(key, prefix),
			Size: int64(len(data)),
		})
	}
	return out, nil
}

func (s *setupMemoryWorkspaceStore) Delete(ctx context.Context, agentID, projectID, sessionID, path string) error {
	delete(s.objects, s.key(agentID, projectID, sessionID, path))
	return nil
}

func (s *setupMemoryWorkspaceStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (s *setupMemoryWorkspaceStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}
