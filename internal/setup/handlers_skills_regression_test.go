package setup

import (
	"archive/zip"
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

func TestListInstalledSkillsEnvelopeShowsUserGlobalScopesAndTargets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s := NewServer(0)
	uid := "u_installed"

	writeSetupSkill(t, filepath.Join(home, "users", uid, "skills"), "user-installed", "test")
	writeSetupSkill(t, filepath.Join(home, "skills"), "global-installed", "test")

	req := httptest.NewRequest(http.MethodGet, "/api/skills/installed", nil)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     uid,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()
	s.handleListInstalledSkills(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var resp installedSkillsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !sameStrings(resp.Targets, []string{"user"}) {
		t.Fatalf("targets = %v, want [user]", resp.Targets)
	}
	if !resp.Permissions.CanInstallUser || resp.Permissions.CanInstallGlobal || resp.Permissions.CanInstallAgent {
		t.Fatalf("permissions = %+v, want user-only install permissions", resp.Permissions)
	}
	if !sameStrings(resp.InstalledScopes["user-installed"], []string{"user"}) {
		t.Fatalf("user-installed scopes = %v", resp.InstalledScopes["user-installed"])
	}
	if !sameStrings(resp.InstalledScopes["global-installed"], []string{"global"}) {
		t.Fatalf("global-installed scopes = %v", resp.InstalledScopes["global-installed"])
	}
	gotScopes := map[string]string{}
	for _, skill := range resp.Skills {
		gotScopes[skill.Name] = skill.Scope
	}
	if gotScopes["user-installed"] != "user" || gotScopes["global-installed"] != "global" {
		t.Fatalf("skill scopes = %v, skills=%+v", gotScopes, resp.Skills)
	}

	adminReq := httptest.NewRequest(http.MethodGet, "/api/skills/installed", nil)
	adminReq = adminReq.WithContext(auth.WithIdentity(adminReq.Context(), auth.Identity{
		UserID:     uid,
		Role:       users.RoleSuperAdmin,
		AuthMethod: "session",
	}))
	adminRR := httptest.NewRecorder()
	s.handleListInstalledSkills(adminRR, adminReq)
	if adminRR.Code != http.StatusOK {
		t.Fatalf("admin status = %d, body=%s", adminRR.Code, adminRR.Body.String())
	}
	var adminResp installedSkillsResponse
	if err := json.Unmarshal(adminRR.Body.Bytes(), &adminResp); err != nil {
		t.Fatalf("decode admin response: %v", err)
	}
	if !sameStrings(adminResp.Targets, []string{"user", "global"}) {
		t.Fatalf("admin targets = %v, want [user global]", adminResp.Targets)
	}
	if !adminResp.Permissions.CanInstallUser || !adminResp.Permissions.CanInstallGlobal || adminResp.Permissions.CanInstallAgent {
		t.Fatalf("admin permissions = %+v, want user/global install permissions", adminResp.Permissions)
	}
}

func TestDownloadInstalledUserSkillReturnsZip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s := NewServer(0)
	uid := "u_download_skill"
	skillName := "downloadable"
	skillDir := filepath.Join(home, "users", uid, "skills", skillName)
	if err := os.MkdirAll(filepath.Join(skillDir, "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Downloadable\n"), 0o644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "scripts", "run.sh"), []byte("echo ok\n"), 0o644); err != nil {
		t.Fatalf("write script: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/skills/download/user/"+skillName, nil)
	req.SetPathValue("scope", "user")
	req.SetPathValue("name", skillName)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     uid,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()
	s.handleDownloadInstalledSkill(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Content-Type"); got != "application/zip" {
		t.Fatalf("Content-Type = %q, want application/zip", got)
	}
	if got := rr.Header().Get("Content-Disposition"); !strings.Contains(got, `filename="downloadable.zip"`) {
		t.Fatalf("Content-Disposition = %q", got)
	}
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"downloadable/SKILL.md", "downloadable/scripts/run.sh"} {
		if !names[want] {
			t.Fatalf("zip missing %s; names=%v", want, names)
		}
	}
}

func TestListAgentInstalledSkillsEnvelopeShowsScopesAndChatterTargets(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s, st, accts := newSkillInstallAuthServer(t, ctx)
	owner := createSkillInstallTestUser(t, ctx, accts, "installed-owner", users.RoleUser)
	chatter := createSkillInstallTestUser(t, ctx, accts, "installed-chatter", users.RoleUser)
	agentID := "agt_installed_envelope"
	if err := st.SaveAgent(ctx, &store.AgentRecord{
		ID:         agentID,
		UserID:     owner.ID,
		Name:       "Installed Envelope Agent",
		Visibility: store.AgentVisibilityRestricted,
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	if err := st.ReplaceAgentACL(ctx, agentID, []store.AgentACLRecord{
		{
			AgentID:         agentID,
			PrincipalType:   store.AgentACLPrincipalUser,
			PrincipalID:     chatter.ID,
			Permission:      store.AgentACLPermissionChat,
			CreatedByUserID: owner.ID,
		},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL: %v", err)
	}

	agentHome, err := config.AgentHomeDir(agentID)
	if err != nil {
		t.Fatalf("AgentHomeDir: %v", err)
	}
	writeSetupSkill(t, filepath.Join(agentHome, "skills"), "multi-layer", "test")
	writeSetupSkill(t, filepath.Join(home, "users", owner.ID, "skills"), "multi-layer", "test")
	writeSetupSkill(t, filepath.Join(home, "skills"), "multi-layer", "test")
	writeSetupSkill(t, filepath.Join(home, "users", chatter.ID, "skills"), "chatter-user-skill", "test")

	ownerReq := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/skills/installed", nil)
	ownerReq.SetPathValue("id", agentID)
	ownerReq = ownerReq.WithContext(auth.WithIdentity(ownerReq.Context(), auth.Identity{
		UserID:     owner.ID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	ownerRR := httptest.NewRecorder()
	s.handleListAgentInstalledSkills(ownerRR, ownerReq)
	if ownerRR.Code != http.StatusOK {
		t.Fatalf("owner status = %d, body=%s", ownerRR.Code, ownerRR.Body.String())
	}
	var ownerResp installedSkillsResponse
	if err := json.Unmarshal(ownerRR.Body.Bytes(), &ownerResp); err != nil {
		t.Fatalf("decode owner response: %v", err)
	}
	if !sameStrings(ownerResp.Targets, []string{"agent", "user"}) {
		t.Fatalf("owner targets = %v, want [agent user]", ownerResp.Targets)
	}
	if !sameStrings(ownerResp.InstalledScopes["multi-layer"], []string{"agent", "user", "global"}) {
		t.Fatalf("multi-layer scopes = %v", ownerResp.InstalledScopes["multi-layer"])
	}
	if scopeForInstalledSkill(ownerResp.Skills, "multi-layer") != "agent" {
		t.Fatalf("multi-layer effective scope = %q, skills=%+v", scopeForInstalledSkill(ownerResp.Skills, "multi-layer"), ownerResp.Skills)
	}

	chatterReq := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/skills/installed", nil)
	chatterReq.SetPathValue("id", agentID)
	chatterReq = chatterReq.WithContext(auth.WithIdentity(chatterReq.Context(), auth.Identity{
		UserID:     chatter.ID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	chatterRR := httptest.NewRecorder()
	s.handleListAgentInstalledSkills(chatterRR, chatterReq)
	if chatterRR.Code != http.StatusOK {
		t.Fatalf("chatter status = %d, body=%s", chatterRR.Code, chatterRR.Body.String())
	}
	var chatterResp installedSkillsResponse
	if err := json.Unmarshal(chatterRR.Body.Bytes(), &chatterResp); err != nil {
		t.Fatalf("decode chatter response: %v", err)
	}
	if !sameStrings(chatterResp.Targets, []string{"user"}) {
		t.Fatalf("chatter targets = %v, want [user]", chatterResp.Targets)
	}
	if chatterResp.Permissions.CanInstallAgent || !chatterResp.Permissions.CanInstallUser || chatterResp.Permissions.CanInstallGlobal {
		t.Fatalf("chatter permissions = %+v, want user-only install permissions", chatterResp.Permissions)
	}
	if !sameStrings(chatterResp.InstalledScopes["multi-layer"], []string{"agent", "global"}) {
		t.Fatalf("chatter multi-layer scopes = %v", chatterResp.InstalledScopes["multi-layer"])
	}
	if !sameStrings(chatterResp.InstalledScopes["chatter-user-skill"], []string{"user"}) {
		t.Fatalf("chatter-user-skill scopes = %v", chatterResp.InstalledScopes["chatter-user-skill"])
	}
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func scopeForInstalledSkill(skills []installedSkillInfo, name string) string {
	for _, skill := range skills {
		if skill.Name == name {
			return skill.Scope
		}
	}
	return ""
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
