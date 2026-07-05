package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

func TestAuthorizeSkillInstallTargetRequiresAdminForGlobalInstalls(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	s := NewServer(0)

	tests := []struct {
		name       string
		ident      auth.Identity
		wantOK     bool
		wantStatus int
	}{
		{
			name: "regular user session rejected",
			ident: auth.Identity{
				UserID:     "u_user",
				Role:       users.RoleUser,
				AuthMethod: "session",
			},
			wantOK:     false,
			wantStatus: http.StatusForbidden,
		},
		{
			name: "super admin session allowed",
			ident: auth.Identity{
				UserID:     "u_admin",
				Role:       users.RoleSuperAdmin,
				AuthMethod: "session",
			},
			wantOK: true,
		},
		{
			name: "admin api key allowed",
			ident: auth.Identity{
				UserID:     "u_user",
				Role:       users.RoleUser,
				AuthMethod: "apikey",
				APIKeyType: users.APIKeyTypeAdmin,
			},
			wantOK: true,
		},
		{
			name: "actAs super admin rejected as read only",
			ident: auth.Identity{
				UserID:      "u_admin",
				Role:        users.RoleSuperAdmin,
				AuthMethod:  "session",
				ActAsUserID: "u_other",
			},
			wantOK:     false,
			wantStatus: http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			target, ok := s.resolveSkillInstallTarget(rr, skillInstallRequest(tt.ident), "global", "", "")
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if ok && target.scope != skillInstallScopeGlobal {
				t.Fatalf("scope = %q, want global", target.scope)
			}
			if !tt.wantOK && rr.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rr.Code, tt.wantStatus)
			}
		})
	}
}

func TestAuthorizeSkillInstallTargetKeepsAgentInstallsOwnerScoped(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, st, accts := newSkillInstallAuthServer(t, ctx)
	owner := createSkillInstallTestUser(t, ctx, accts, "owner", users.RoleUser)
	other := createSkillInstallTestUser(t, ctx, accts, "other", users.RoleUser)
	if err := st.SaveAgent(ctx, &store.AgentRecord{
		ID:     "agt_owner",
		UserID: owner.ID,
		Name:   "Owner Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	tests := []struct {
		name       string
		ident      auth.Identity
		wantOK     bool
		wantStatus int
	}{
		{
			name: "owner allowed",
			ident: auth.Identity{
				UserID:     owner.ID,
				Role:       users.RoleUser,
				AuthMethod: "session",
			},
			wantOK: true,
		},
		{
			name: "non owner rejected",
			ident: auth.Identity{
				UserID:     other.ID,
				Role:       users.RoleUser,
				AuthMethod: "session",
			},
			wantOK:     false,
			wantStatus: http.StatusForbidden,
		},
		{
			name: "read only owner rejected",
			ident: auth.Identity{
				UserID:      "u_admin",
				Role:        users.RoleSuperAdmin,
				AuthMethod:  "session",
				ActAsUserID: owner.ID,
			},
			wantOK:     false,
			wantStatus: http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			target, ok := s.resolveSkillInstallTarget(rr, skillInstallRequest(tt.ident), "agent", "agt_owner", "")
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if ok && (target.scope != skillInstallScopeAgent || target.agentID != "agt_owner") {
				t.Fatalf("target = %+v, want agent agt_owner", target)
			}
			if !tt.wantOK && rr.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rr.Code, tt.wantStatus)
			}
		})
	}
}

func TestResolveSkillInstallTargetAllowsCurrentUserScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s := NewServer(0)
	req := skillInstallRequest(auth.Identity{
		UserID:     "u_123",
		Role:       users.RoleUser,
		AuthMethod: "session",
	})
	rr := httptest.NewRecorder()

	target, ok := s.resolveSkillInstallTarget(rr, req, "user", "", "")
	if !ok {
		t.Fatalf("resolveSkillInstallTarget rejected user scope: status=%d body=%s", rr.Code, rr.Body.String())
	}
	if target.scope != skillInstallScopeUser {
		t.Fatalf("scope = %q, want user", target.scope)
	}
	if target.owner != skills.UserSkillOwner("u_123") {
		t.Fatalf("owner = %q, want %q", target.owner, skills.UserSkillOwner("u_123"))
	}
	wantDir := filepath.Join(home, "users", "u_123", "skills")
	if target.dir != wantDir {
		t.Fatalf("dir = %q, want %q", target.dir, wantDir)
	}
	if _, err := os.Stat(wantDir); err != nil {
		t.Fatalf("user skills dir missing: %v", err)
	}
}

func TestNormalizeSkillInstallScopeKeepsLegacyDefaults(t *testing.T) {
	tests := []struct {
		name    string
		scope   string
		agentID string
		want    string
		wantErr bool
	}{
		{name: "agent id defaults to agent", agentID: "agt_1", want: skillInstallScopeAgent},
		{name: "empty defaults to global", want: skillInstallScopeGlobal},
		{name: "explicit user", scope: "user", agentID: "agt_1", want: skillInstallScopeUser},
		{name: "agent requires id", scope: "agent", wantErr: true},
		{name: "invalid rejected", scope: "team", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeSkillInstallScope(tt.scope, tt.agentID, "")
			if tt.wantErr {
				if err == nil {
					t.Fatal("normalizeSkillInstallScope succeeded, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeSkillInstallScope: %v", err)
			}
			if got != tt.want {
				t.Fatalf("scope = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestListAndDeleteUserSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s := NewServer(0)
	uid := "u_user_skills"
	skillDir := filepath.Join(home, "users", uid, "skills", "demo")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: demo\ndescription: user demo\n---\n"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	ident := auth.Identity{UserID: uid, Role: users.RoleUser, AuthMethod: "session"}

	listReq := skillInstallRequest(ident)
	listRR := httptest.NewRecorder()
	s.handleListUserSkills(listRR, listReq)
	if listRR.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", listRR.Code, listRR.Body.String())
	}
	var listed []map[string]any
	if err := json.Unmarshal(listRR.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed) != 1 || listed[0]["name"] != "demo" || listed[0]["scope"] != "user" {
		t.Fatalf("listed = %+v, want demo user skill", listed)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/skills/user/demo", nil)
	deleteReq.SetPathValue("name", "demo")
	deleteReq = deleteReq.WithContext(auth.WithIdentity(deleteReq.Context(), ident))
	deleteRR := httptest.NewRecorder()
	s.handleDeleteUserSkill(deleteRR, deleteReq)
	if deleteRR.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", deleteRR.Code, deleteRR.Body.String())
	}
	if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
		t.Fatalf("skill dir still exists after delete: %v", err)
	}
}

func TestPickSkillsShDetailPrefersExactResult(t *testing.T) {
	results := []skills.SkillsShResult{
		{ID: "owner/repo/other", SkillID: "other", Name: "Other", Source: "owner/repo", Installs: 50},
		{ID: "owner/repo/pdf", SkillID: "pdf", Name: "PDF Tools", Source: "owner/repo", Installs: 10},
	}
	got := pickSkillsShDetail(results, "owner/repo/pdf", "", "", "")
	if got == nil || got.SkillID != "pdf" {
		t.Fatalf("pick by id = %+v, want pdf", got)
	}
	got = pickSkillsShDetail(results, "", "pdf", "", "owner/repo")
	if got == nil || got.ID != "owner/repo/pdf" {
		t.Fatalf("pick by skillID/repo = %+v, want owner/repo/pdf", got)
	}
}

func TestSkillHubWorkcodeForUserUsesCorpGatewayExternalIdentity(t *testing.T) {
	ctx := context.Background()
	s, st, accts := newSkillInstallAuthServer(t, ctx)
	user := createSkillInstallTestUser(t, ctx, accts, "corp-user", users.RoleUser)
	if err := st.UpsertExternalIdentity(ctx, &store.ExternalIdentityRecord{
		Provider:     users.AuthSourceCorpGateway,
		ExternalID:   "W12345",
		UserID:       user.ID,
		Status:       users.StatusActive,
		LastSyncedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}

	got, err := s.skillHubWorkcodeForUser(ctx, user.ID)
	if err != nil {
		t.Fatalf("skillHubWorkcodeForUser: %v", err)
	}
	if got != "W12345" {
		t.Fatalf("workcode = %q, want W12345", got)
	}
}

func TestSkillHubWorkcodeForUserErrorsWhenMappingMissing(t *testing.T) {
	ctx := context.Background()
	s, _, accts := newSkillInstallAuthServer(t, ctx)
	user := createSkillInstallTestUser(t, ctx, accts, "missing-corp", users.RoleUser)

	if _, err := s.skillHubWorkcodeForUser(ctx, user.ID); err == nil {
		t.Fatal("skillHubWorkcodeForUser succeeded without corp_gateway mapping")
	}
}

func TestCommitStagedSkillOnlyPublishesAfterExplicitCommit(t *testing.T) {
	targetDir := t.TempDir()
	stageDir, cleanup, err := createSkillStageDir(targetDir)
	if err != nil {
		t.Fatalf("createSkillStageDir: %v", err)
	}
	defer cleanup()
	if err := os.MkdirAll(filepath.Join(stageDir, "demo"), 0o755); err != nil {
		t.Fatalf("mkdir staged skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "demo", "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatalf("write staged skill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetDir, "demo")); !os.IsNotExist(err) {
		t.Fatalf("final skill exists before commit: %v", err)
	}

	commit, err := commitStagedSkill(targetDir, "demo", stageDir)
	if err != nil {
		t.Fatalf("commitStagedSkill: %v", err)
	}
	if commit.FinalDir != filepath.Join(targetDir, "demo") {
		t.Fatalf("finalDir = %q, want %q", commit.FinalDir, filepath.Join(targetDir, "demo"))
	}
	if _, err := os.Stat(filepath.Join(commit.FinalDir, "SKILL.md")); err != nil {
		t.Fatalf("final SKILL.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageDir, "demo")); !os.IsNotExist(err) {
		t.Fatalf("staged skill still exists after commit: %v", err)
	}
}

func TestCommitStagedSkillCanRollbackToPreviousSkill(t *testing.T) {
	targetDir := t.TempDir()
	oldDir := filepath.Join(targetDir, "demo")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatalf("mkdir old skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "SKILL.md"), []byte("# old\n"), 0o644); err != nil {
		t.Fatalf("write old skill: %v", err)
	}
	stageDir, cleanup, err := createSkillStageDir(targetDir)
	if err != nil {
		t.Fatalf("createSkillStageDir: %v", err)
	}
	defer cleanup()
	if err := os.MkdirAll(filepath.Join(stageDir, "demo"), 0o755); err != nil {
		t.Fatalf("mkdir staged skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "demo", "SKILL.md"), []byte("# new\n"), 0o644); err != nil {
		t.Fatalf("write staged skill: %v", err)
	}

	commit, err := commitStagedSkill(targetDir, "demo", stageDir)
	if err != nil {
		t.Fatalf("commitStagedSkill: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(targetDir, "demo", "SKILL.md"))
	if err != nil {
		t.Fatalf("read committed skill: %v", err)
	}
	if string(data) != "# new\n" {
		t.Fatalf("committed content = %q, want new", data)
	}
	if err := commit.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	data, err = os.ReadFile(filepath.Join(targetDir, "demo", "SKILL.md"))
	if err != nil {
		t.Fatalf("read rolled back skill: %v", err)
	}
	if string(data) != "# old\n" {
		t.Fatalf("rolled back content = %q, want old", data)
	}
}

func TestCreateSkillStageDirUsesSiblingHiddenRoot(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "skills")
	stageDir, cleanup, err := createSkillStageDir(targetDir)
	if err != nil {
		t.Fatalf("createSkillStageDir: %v", err)
	}
	defer cleanup()
	wantParent := filepath.Join(filepath.Dir(targetDir), ".skill-stage")
	if filepath.Dir(stageDir) != wantParent {
		t.Fatalf("stage parent = %q, want %q", filepath.Dir(stageDir), wantParent)
	}
}

func TestRunInstallSkillHubModeRejectsLegacySources(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "skillhub")
	if _, err := runInstall(context.Background(), "skillssh", "demo", "", "", "W123", t.TempDir()); err == nil {
		t.Fatal("runInstall accepted internet source in skillhub mode")
	}
}

func TestRunInstallInternetModeUsesInternetInstallers(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "internet")
	calls, restore := stubSetupInternetInstallers(t)
	defer restore()

	result, err := runInstall(context.Background(), "auto", "demo", "", "", "", t.TempDir())
	if err != nil {
		t.Fatalf("runInstall internet auto: %v", err)
	}
	if result.Source != "internet-auto" {
		t.Fatalf("source = %q, want internet-auto", result.Source)
	}

	result, err = runInstall(context.Background(), "github", "demo", "", "owner/repo", "", t.TempDir())
	if err != nil {
		t.Fatalf("runInstall internet github: %v", err)
	}
	if result.Source != "github" {
		t.Fatalf("source = %q, want github", result.Source)
	}
	if calls.auto != 1 || calls.github != 1 || calls.skillsSh != 0 {
		t.Fatalf("calls = auto:%d github:%d skillsSh:%d", calls.auto, calls.github, calls.skillsSh)
	}
}

func TestRunInstallInternetModeRejectsExplicitSkillHubSource(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "internet")
	calls, restore := stubSetupInternetInstallers(t)
	defer restore()

	if _, err := runInstall(context.Background(), "skillhub", "demo", "", "", "", t.TempDir()); err == nil {
		t.Fatal("runInstall accepted explicit skillhub source in internet mode")
	}
	if calls.auto != 0 || calls.github != 0 || calls.search != 0 || calls.skillsSh != 0 {
		t.Fatalf("calls = auto:%d github:%d search:%d skillsSh:%d", calls.auto, calls.github, calls.search, calls.skillsSh)
	}
}

func TestRunInstallInternetModeUsesSelectedSkillsShResult(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "internet")
	calls, restore := stubSetupInternetInstallers(t)
	defer restore()

	result, err := runInstall(context.Background(), "auto", "owner-a/repo-a/weather", "weather", "owner-a/repo-a", "", t.TempDir())
	if err != nil {
		t.Fatalf("runInstall selected skills.sh: %v", err)
	}
	if result.Source != "skills.sh" {
		t.Fatalf("source = %q, want skills.sh", result.Source)
	}
	if result.Name != "weather" {
		t.Fatalf("name = %q, want weather", result.Name)
	}
	if calls.auto != 0 || calls.github != 0 || calls.search != 0 || calls.skillsSh != 1 {
		t.Fatalf("calls = auto:%d github:%d search:%d skillsSh:%d", calls.auto, calls.github, calls.search, calls.skillsSh)
	}
}

func TestHandleInstallSkillInstallsRegistryResultThroughStage(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "internet")
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, st, accts := newSkillInstallAuthServer(t, ctx)
	owner := createSkillInstallTestUser(t, ctx, accts, "owner-stage", users.RoleUser)
	if err := st.SaveAgent(ctx, &store.AgentRecord{
		ID:     "agt_stage",
		UserID: owner.ID,
		Name:   "Stage Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	_, restore := stubSetupInternetInstallers(t)
	defer restore()

	body := bytes.NewBufferString(`{"source":"auto","name":"owner/repo/pdf","skillId":"pdf","repo":"owner/repo","agent":"agt_stage"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/skills/install", body)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     owner.ID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()
	s.handleInstallSkill(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK          bool   `json:"ok"`
		Name        string `json:"name"`
		InstalledAt string `json:"installedAt"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.OK || resp.Name != "pdf" {
		t.Fatalf("response = %+v, want installed pdf", resp)
	}
	if _, err := os.Stat(filepath.Join(resp.InstalledAt, "SKILL.md")); err != nil {
		t.Fatalf("installed SKILL.md missing: %v", err)
	}
}

func skillInstallRequest(ident auth.Identity) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/skills/install", nil)
	return req.WithContext(auth.WithIdentity(req.Context(), ident))
}

type setupInternetInstallerCalls struct {
	auto     int
	github   int
	search   int
	skillsSh int
}

func stubSetupInternetInstallers(t *testing.T) (*setupInternetInstallerCalls, func()) {
	t.Helper()
	calls := &setupInternetInstallerCalls{}
	origAuto := installAutoSkill
	origGitHub := installFromGitHub
	origSearch := searchSkillsSh
	origSkillsSh := installFromSkillsSh
	installAutoSkill = func(name, targetDir string) (*skills.Result, error) {
		calls.auto++
		return writeSetupSkill(t, targetDir, name, "internet-auto"), nil
	}
	installFromGitHub = func(repo, skillPath, targetDir string) (*skills.Result, error) {
		calls.github++
		name := skillPath
		if name == "" {
			name = "repo"
		}
		return writeSetupSkill(t, targetDir, name, "github"), nil
	}
	searchSkillsSh = func(query string) ([]skills.SkillsShResult, error) {
		calls.search++
		return []skills.SkillsShResult{
			{ID: "owner-b/repo-b/" + query, SkillID: query, Source: "owner-b/repo-b", Installs: 100},
		}, nil
	}
	installFromSkillsSh = func(result skills.SkillsShResult, targetDir string) (*skills.Result, error) {
		calls.skillsSh++
		return writeSetupSkill(t, targetDir, result.SkillID, "skills.sh"), nil
	}
	return calls, func() {
		installAutoSkill = origAuto
		installFromGitHub = origGitHub
		searchSkillsSh = origSearch
		installFromSkillsSh = origSkillsSh
	}
}

func writeSetupSkill(t *testing.T, targetDir, name, source string) *skills.Result {
	t.Helper()
	dir := filepath.Join(targetDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &skills.Result{
		Source:       source,
		Name:         name,
		InstalledAt:  dir,
		FilesWritten: 1,
	}
}

func newSkillInstallAuthServer(t *testing.T, ctx context.Context) (*Server, store.Store, *users.Accounts) {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "fastclaw.db")
	st, err := store.NewDBStore("sqlite", "file:"+dbPath+"?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	t.Cleanup(func() {
		_ = st.Close()
	})
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	accts, err := users.NewAccounts(st)
	if err != nil {
		t.Fatalf("NewAccounts: %v", err)
	}
	s := NewServer(0)
	s.SetStore(st)
	return s, st, accts
}

func createSkillInstallTestUser(t *testing.T, ctx context.Context, accts *users.Accounts, username, role string) *users.Account {
	t.Helper()

	acct, err := accts.Create(ctx, users.CreateInput{
		Username: username,
		Email:    username + "@example.test",
		Password: "password",
		Role:     role,
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", username, err)
	}
	return acct
}
