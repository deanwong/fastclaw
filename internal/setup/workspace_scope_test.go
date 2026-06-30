package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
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

	t.Run("existing session uses session key", func(t *testing.T) {
		req := workspaceScopeRequest(existing, ownerID)
		view, err := s.workspaceViewForRequest(req, agentID)
		if err != nil {
			t.Fatalf("workspaceViewForRequest: %v", err)
		}
		if view.Kind != workspace.ViewKindSession || view.SessionID != existing {
			t.Fatalf("view = %+v, want session %q", view, existing)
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

func TestHandleAgentFileListUsesSessionKeyScope(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		session = "s-existing"
		chatID  = "chat-existing"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	if err := st.SaveSession(ctx, ownerID, agentID, session, &store.SessionRecord{
		Channel:  "web",
		ChatID:   chatID,
		Messages: []store.SessionMessage{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(t.TempDir(), "blobs")), filepath.Join(t.TempDir(), "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	s.SetWorkspace(rt)

	if _, err := rt.Files.Upload(ctx, workspace.ScopeRef{Kind: workspace.ScopeKindSession, AgentID: agentID, SessionID: session}, "session-key.txt", []byte("new"), "text/plain"); err != nil {
		t.Fatalf("upload session-key file: %v", err)
	}
	if _, err := rt.Files.Upload(ctx, workspace.ScopeRef{Kind: workspace.ScopeKindSession, AgentID: agentID, SessionID: chatID}, "chat-id.txt", []byte("old"), "text/plain"); err != nil {
		t.Fatalf("upload chat-id file: %v", err)
	}

	req := workspaceScopeRequest(session, ownerID)
	req.SetPathValue("id", agentID)
	rr := httptest.NewRecorder()

	s.handleAgentFileList(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Files []struct {
			ID          string `json:"id"`
			LogicalPath string `json:"logicalPath"`
		} `json:"files"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Files) != 1 || resp.Files[0].LogicalPath != "session-key.txt" {
		t.Fatalf("files = %+v, want only session-key.txt", resp.Files)
	}
	if resp.Files[0].ID == "" || resp.Files[0].ID == resp.Files[0].LogicalPath {
		t.Fatalf("file id = %q, want catalog file id", resp.Files[0].ID)
	}
}

func TestHandleAgentFileListPreservesNonPrefixedProjectSessionScope(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		project = "p-1"
		session = "api-key-session"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(t.TempDir(), "blobs")), filepath.Join(t.TempDir(), "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	s.SetWorkspace(rt)
	if _, err := rt.Files.Upload(ctx, workspace.ScopeRef{Kind: workspace.ScopeKindProjectSession, AgentID: agentID, ProjectID: project, SessionID: session}, "api.txt", []byte("api"), "text/plain"); err != nil {
		t.Fatalf("upload project session file: %v", err)
	}

	req := workspaceScopeRequest("", ownerID)
	req.SetPathValue("id", agentID)
	rr := httptest.NewRecorder()
	s.handleAgentFileList(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Files []struct {
			Path        string `json:"path"`
			LogicalPath string `json:"logicalPath"`
			ScopeKind   string `json:"scopeKind"`
		} `json:"files"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Files) != 1 {
		t.Fatalf("files = %+v, want one file", resp.Files)
	}
	got := resp.Files[0]
	if got.Path != "projects/p-1/api-key-session/api.txt" || got.LogicalPath != "api.txt" || got.ScopeKind != string(workspace.ScopeKindProjectSession) {
		t.Fatalf("file = %+v, want project-session aggregate path with api.txt logical path", got)
	}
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

func TestHandleAgentFileReadsDoubleEscapedChineseLogicalPath(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		session = "s-existing"
		chatID  = "chat-existing"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	if err := st.SaveSession(ctx, ownerID, agentID, session, &store.SessionRecord{
		Channel:  "web",
		ChatID:   chatID,
		Messages: []store.SessionMessage{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(t.TempDir(), "blobs")), filepath.Join(t.TempDir(), "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	s.SetWorkspace(rt)

	filename := "2026世界杯战况汇总.html"
	if _, err := rt.Files.Upload(ctx, workspace.ScopeRef{Kind: workspace.ScopeKindSession, AgentID: agentID, SessionID: session}, filename, []byte("<html>ok</html>"), "text/html"); err != nil {
		t.Fatalf("upload chinese file: %v", err)
	}

	escapedOnce := url.PathEscape(filename)
	escapedTwice := url.PathEscape(escapedOnce)
	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/files/"+escapedTwice+"?download=1&sessionId="+session, nil)
	ident := auth.Identity{UserID: ownerID, Role: users.RoleUser, AuthMethod: "session"}
	req = req.WithContext(auth.WithIdentity(req.Context(), ident))
	req.SetPathValue("id", agentID)
	req.SetPathValue("path", escapedOnce)
	rr := httptest.NewRecorder()

	s.handleAgentFile(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if got := rr.Body.String(); got != "<html>ok</html>" {
		t.Fatalf("body = %q", got)
	}
	if got := rr.Header().Get("Content-Disposition"); !strings.Contains(got, "2026%E4%B8%96%E7%95%8C%E6%9D%AF") {
		t.Fatalf("Content-Disposition = %q", got)
	}
	csp := rr.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox allow-scripts") || !strings.Contains(csp, "connect-src 'none'") || !strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("Content-Security-Policy = %q", csp)
	}
}

func TestHandleAgentFileServesUniqueSessionFileWithoutQueryScope(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		session = "s-store"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(t.TempDir(), "blobs")), filepath.Join(t.TempDir(), "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	s.SetWorkspace(rt)
	if err := rt.Store.Put(ctx, agentID, "", session, "Huatai_Securities_Introduction.txt", strings.NewReader("ok"), 2, "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/files/Huatai_Securities_Introduction.txt", nil)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{UserID: ownerID, Role: users.RoleUser, AuthMethod: "session"}))
	req.SetPathValue("id", agentID)
	req.SetPathValue("path", "Huatai_Securities_Introduction.txt")
	rr := httptest.NewRecorder()

	s.handleAgentFile(rr, req)

	if rr.Code != http.StatusOK || rr.Body.String() != "ok" {
		t.Fatalf("status/body = %d/%q, want 200/ok", rr.Code, rr.Body.String())
	}
}

func TestHandleAgentFileDoesNotGuessAmbiguousSessionFileWithoutQueryScope(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(t.TempDir(), "blobs")), filepath.Join(t.TempDir(), "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	s.SetWorkspace(rt)
	if err := rt.Store.Put(ctx, agentID, "", "s-one", "same.txt", strings.NewReader("one"), 3, "text/plain"); err != nil {
		t.Fatalf("Put one: %v", err)
	}
	if err := rt.Store.Put(ctx, agentID, "", "s-two", "same.txt", strings.NewReader("two"), 3, "text/plain"); err != nil {
		t.Fatalf("Put two: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/files/same.txt", nil)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{UserID: ownerID, Role: users.RoleUser, AuthMethod: "session"}))
	req.SetPathValue("id", agentID)
	req.SetPathValue("path", "same.txt")
	rr := httptest.NewRecorder()

	s.handleAgentFile(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s, want 404", rr.Code, rr.Body.String())
	}
}

func TestHandleAgentFileUploadAllowsReadableChatterSession(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID   = "u-owner"
		chatterID = "u-chatter"
		agentID   = "agt-owner"
		sessionID = "s-new"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	rec, err := st.GetAgent(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	rec.Visibility = store.AgentVisibilityPublic
	if err := st.SaveAgent(ctx, rec); err != nil {
		t.Fatalf("SaveAgent public: %v", err)
	}
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(t.TempDir(), "blobs")), filepath.Join(t.TempDir(), "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	s.SetWorkspace(rt)

	req := multipartUploadRequest(t, "/api/agents/"+agentID+"/files?sessionId="+sessionID, "report.txt", []byte("hello"))
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     chatterID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	req.SetPathValue("id", agentID)
	rr := httptest.NewRecorder()

	s.handleAgentFileUpload(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var uploadResp struct {
		Files []struct {
			ID          string `json:"id"`
			LogicalPath string `json:"logicalPath"`
		} `json:"files"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &uploadResp); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if len(uploadResp.Files) != 1 || uploadResp.Files[0].LogicalPath != "report.txt" {
		t.Fatalf("upload files = %+v, want report.txt", uploadResp.Files)
	}
	if uploadResp.Files[0].ID == "" || uploadResp.Files[0].ID == uploadResp.Files[0].LogicalPath {
		t.Fatalf("upload file id = %q, want catalog file id", uploadResp.Files[0].ID)
	}
	rc, err := rt.Store.Get(ctx, agentID, "", sessionID, "report.txt")
	if err != nil {
		t.Fatalf("uploaded file not in session scope: %v", err)
	}
	defer rc.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(rc); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "hello" {
		t.Fatalf("uploaded content = %q", buf.String())
	}
}

func TestHandleAgentFileUploadRejectsReadableChatterWithoutSession(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID   = "u-owner"
		chatterID = "u-chatter"
		agentID   = "agt-owner"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	rec, err := st.GetAgent(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	rec.Visibility = store.AgentVisibilityPublic
	if err := st.SaveAgent(ctx, rec); err != nil {
		t.Fatalf("SaveAgent public: %v", err)
	}
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(t.TempDir(), "blobs")), filepath.Join(t.TempDir(), "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)
	s.SetWorkspace(rt)

	req := multipartUploadRequest(t, "/api/agents/"+agentID+"/files", "report.txt", []byte("hello"))
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     chatterID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	req.SetPathValue("id", agentID)
	rr := httptest.NewRecorder()

	s.handleAgentFileUpload(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body = %s", rr.Code, rr.Body.String())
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

func multipartUploadRequest(t *testing.T, target, filename string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write multipart: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, target, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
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
