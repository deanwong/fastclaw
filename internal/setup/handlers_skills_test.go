package setup

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestListSkillsRequiresAuth(t *testing.T) {
	ctx := context.Background()
	s, resolver, adminUser, regularUser := newAuthTestServer(t, ctx)
	t.Setenv("FASTCLAW_HOME", t.TempDir())

	handler := s.authMiddleware(s.handleListSkills)

	t.Run("unauthenticated request is rejected", func(t *testing.T) {
		rr := httptest.NewRecorder()
		handler(rr, httptest.NewRequest(http.MethodGet, "/api/skills", nil))
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusUnauthorized)
		}
	})

	t.Run("regular user is allowed", func(t *testing.T) {
		rr := httptest.NewRecorder()
		handler(rr, authTestRequest(t, ctx, resolver, http.MethodGet, "/api/skills", regularUser.ID))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
		}
		if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
			t.Fatalf("body = %q, want []", got)
		}
	})

	t.Run("super admin is allowed", func(t *testing.T) {
		rr := httptest.NewRecorder()
		handler(rr, authTestRequest(t, ctx, resolver, http.MethodGet, "/api/skills", adminUser.ID))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
		}
		if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
			t.Fatalf("body = %q, want []", got)
		}
	})
}

func TestDeleteSkillRemoteFailureKeepsLocalSkill(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s := NewServer(0)
	s.SetWorkspaceStore(&deleteFailingWorkspaceStore{err: errors.New("remote delete failed")})
	skillDir := filepath.Join(home, "skills", "demo")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/skills/demo", nil)
	req.SetPathValue("name", "demo")
	rr := httptest.NewRecorder()
	s.handleDeleteSkill(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusInternalServerError)
	}
	if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); err != nil {
		t.Fatalf("local skill removed despite remote delete failure: %v", err)
	}
}

func TestDeleteSkillRemovesLocalDraft(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s := NewServer(0)
	s.SetWorkspaceStore(&deleteFailingWorkspaceStore{})
	skillDir := filepath.Join(home, "skills", "demo")
	draftDir := filepath.Join(home, ".skill-drafts", "demo", "files")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	if err := os.MkdirAll(draftDir, 0o755); err != nil {
		t.Fatalf("mkdir draft: %v", err)
	}
	if err := os.WriteFile(filepath.Join(draftDir, "SKILL.md"), []byte("# draft\n"), 0o644); err != nil {
		t.Fatalf("write draft: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/skills/demo", nil)
	req.SetPathValue("name", "demo")
	rr := httptest.NewRecorder()
	s.handleDeleteSkill(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rr.Code, http.StatusOK, rr.Body.String())
	}
	if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
		t.Fatalf("skill dir exists after delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".skill-drafts", "demo")); !os.IsNotExist(err) {
		t.Fatalf("draft dir exists after delete: %v", err)
	}
}

func TestScanSkillsDirSkipsHiddenDirs(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"visible", ".fastclaw-skill-stage-123"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	got := scanSkillsDir(root)
	if len(got) != 1 {
		t.Fatalf("skills = %#v, want only visible skill", got)
	}
	if name, _ := got[0]["name"].(string); name != "visible" {
		t.Fatalf("skill name = %q, want visible", name)
	}
}

type deleteFailingWorkspaceStore struct {
	err error
}

func (s *deleteFailingWorkspaceStore) Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error {
	return nil
}

func (s *deleteFailingWorkspaceStore) Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error) {
	return nil, workspace.ErrNotFound
}

func (s *deleteFailingWorkspaceStore) Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*workspace.ObjectInfo, error) {
	return nil, workspace.ErrNotFound
}

func (s *deleteFailingWorkspaceStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	return nil, nil
}

func (s *deleteFailingWorkspaceStore) Delete(ctx context.Context, agentID, projectID, sessionID, path string) error {
	return s.err
}

func (s *deleteFailingWorkspaceStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (s *deleteFailingWorkspaceStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}

func newAuthTestServer(t *testing.T, ctx context.Context) (*Server, *auth.Resolver, *users.Account, *users.Account) {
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
	adminUser := createAuthTestUser(t, ctx, accts, "admin", users.RoleSuperAdmin)
	regularUser := createAuthTestUser(t, ctx, accts, "user", users.RoleUser)
	resolver, err := auth.NewResolver(st)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}

	s := NewServer(0)
	s.SetStore(st)
	s.SetAuth(resolver)
	return s, resolver, adminUser, regularUser
}

func createAuthTestUser(t *testing.T, ctx context.Context, accts *users.Accounts, username, role string) *users.Account {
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

func authTestRequest(t *testing.T, ctx context.Context, resolver *auth.Resolver, method, path, userID string) *http.Request {
	t.Helper()

	cookie, err := resolver.IssueSession(ctx, userID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(cookie)
	return req
}
