package setup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestWorkspaceScopeFromAggregatePath(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		projectID   string
		sessionID   string
		logicalPath string
	}{
		{
			name:        "session",
			path:        "sessions/s-1/todo.md",
			sessionID:   "s-1",
			logicalPath: "todo.md",
		},
		{
			name:        "project session",
			path:        "projects/p-1/s-1/testing-02.md",
			projectID:   "p-1",
			sessionID:   "s-1",
			logicalPath: "testing-02.md",
		},
		{
			name:        "project root",
			path:        "projects/p-1/shared.md",
			projectID:   "p-1",
			logicalPath: "shared.md",
		},
		{
			name:        "agent root",
			path:        "notes/root.md",
			logicalPath: "notes/root.md",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectID, sessionID, logicalPath := workspaceScopeFromAggregatePath(tt.path)
			if projectID != tt.projectID || sessionID != tt.sessionID || logicalPath != tt.logicalPath {
				t.Fatalf("scope = (%q, %q, %q), want (%q, %q, %q)",
					projectID, sessionID, logicalPath, tt.projectID, tt.sessionID, tt.logicalPath)
			}
		})
	}
}

func TestWorkspaceViewForRequestAllowsOwnerDraftSession(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID  = "u-owner"
		otherID  = "u-other"
		agentID  = "agt-owner"
		token    = "s-draft"
		existing = "s-existing"
		chatID   = "chat-existing"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	if err := st.SaveSession(ctx, ownerID, agentID, existing, &store.SessionRecord{
		Channel:  "web",
		ChatID:   chatID,
		Messages: []store.SessionMessage{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	t.Run("existing session uses persisted chat id", func(t *testing.T) {
		req := workspaceScopeRequest(existing, ownerID)
		view, err := s.workspaceViewForRequest(req, agentID)
		if err != nil {
			t.Fatalf("workspaceViewForRequest: %v", err)
		}
		if view.Kind != workspace.ViewKindSession || view.SessionID != chatID {
			t.Fatalf("view = %+v, want session %q", view, chatID)
		}
	})

	t.Run("owner draft session uses raw token", func(t *testing.T) {
		req := workspaceScopeRequest(token, ownerID)
		view, err := s.workspaceViewForRequest(req, agentID)
		if err != nil {
			t.Fatalf("workspaceViewForRequest: %v", err)
		}
		if view.Kind != workspace.ViewKindSession || view.SessionID != token {
			t.Fatalf("view = %+v, want draft session %q", view, token)
		}
	})

	t.Run("non owner cannot use raw token fallback", func(t *testing.T) {
		req := workspaceScopeRequest(token, otherID)
		if _, err := s.workspaceViewForRequest(req, agentID); err == nil {
			t.Fatal("workspaceViewForRequest succeeded for non-owner draft session")
		}
	})
}

func TestHandleAgentFileReadsUserScopeSkillFile(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("FASTCLAW_HOME", home)
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID   = "u-owner"
		agentID   = "agt-owner"
		skillName = "daily-quote"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	root := filepath.Join(home, "users", ownerID, "skills")
	if _, err := skills.WriteSkillDraftFile(ctx, nil, "", skillName, root, "SKILL.md", []byte("# daily quote\n")); err != nil {
		t.Fatalf("WriteSkillDraftFile: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/files/skills%2F"+skillName+"%2FSKILL.md", nil)
	ident := auth.Identity{UserID: ownerID, Role: users.RoleUser, AuthMethod: "session"}
	req = req.WithContext(auth.WithIdentity(req.Context(), ident))
	req.SetPathValue("id", agentID)
	req.SetPathValue("path", "skills/"+skillName+"/SKILL.md")
	rr := httptest.NewRecorder()

	s.handleAgentFile(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if got := rr.Body.String(); got != "# daily quote\n" {
		t.Fatalf("body = %q", got)
	}
}

func newWorkspaceScopeTestServer(t *testing.T, ctx context.Context) (*Server, store.Store) {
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
	s := NewServer(0)
	s.SetStore(st)
	return s, st
}

func saveWorkspaceScopeAgent(t *testing.T, ctx context.Context, st store.Store, agentID, ownerID string) {
	t.Helper()

	if err := st.SaveAgent(ctx, &store.AgentRecord{
		ID:     agentID,
		UserID: ownerID,
		Name:   "Owner Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
}

func workspaceScopeRequest(sessionID, userID string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/agents/agt-owner/files?sessionId="+sessionID, nil)
	ident := auth.Identity{
		UserID:     userID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}
	return req.WithContext(auth.WithIdentity(req.Context(), ident))
}
