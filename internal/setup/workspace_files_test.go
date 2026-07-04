package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestLogicalPathAndScopeAreModeAware(t *testing.T) {
	const session = "s-abc"
	cases := []struct {
		name        string
		view        workspace.ViewRef
		path        string
		mode        string
		wantLogical string
		wantScope   workspace.ScopeKind
	}{
		{
			name:        "isolated project tree peels session prefix",
			view:        workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: "agt", ProjectID: "p1"},
			path:        session + "/note.txt",
			mode:        store.ProjectWorkspaceModeIsolatedSessions,
			wantLogical: "note.txt",
			wantScope:   workspace.ScopeKindProjectSession,
		},
		{
			name:        "shared project tree keeps session-like dir flat",
			view:        workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: "agt", ProjectID: "p1"},
			path:        session + "/note.txt",
			mode:        store.ProjectWorkspaceModeShared,
			wantLogical: session + "/note.txt",
			wantScope:   workspace.ScopeKindProjectRoot,
		},
		{
			name:        "agent tree isolated project splits session subdir",
			view:        workspace.ViewRef{Kind: workspace.ViewKindAgentTree, AgentID: "agt"},
			path:        "projects/p1/" + session + "/note.txt",
			mode:        store.ProjectWorkspaceModeIsolatedSessions,
			wantLogical: "note.txt",
			wantScope:   workspace.ScopeKindProjectSession,
		},
		{
			name:        "agent tree shared project stays project-root",
			view:        workspace.ViewRef{Kind: workspace.ViewKindAgentTree, AgentID: "agt"},
			path:        "projects/p1/" + session + "/note.txt",
			mode:        store.ProjectWorkspaceModeShared,
			wantLogical: session + "/note.txt",
			wantScope:   workspace.ScopeKindProjectRoot,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := logicalPathForWorkspaceObject(tc.view, tc.path, tc.mode); got != tc.wantLogical {
				t.Errorf("logicalPath = %q, want %q", got, tc.wantLogical)
			}
			if got := scopeKindForWorkspaceObject(tc.view, tc.path, tc.mode); got != string(tc.wantScope) {
				t.Errorf("scopeKind = %q, want %q", got, tc.wantScope)
			}
		})
	}
}

func TestAgentFileHandlersUseStoreWithoutFileService(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		session = "s-store"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	ws := newMemoryWorkspaceStore()
	s.SetWorkspace(&workspace.WorkspaceRuntime{Store: ws, Backend: memoryWorkspaceBackend{store: ws}})
	putMemoryWorkspaceObject(t, ctx, ws, agentID, "", session, "report.txt", "hello")

	req := workspaceScopeRequest(session, ownerID)
	req.SetPathValue("id", agentID)
	listRR := httptest.NewRecorder()
	s.handleAgentFileList(listRR, req)
	if listRR.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", listRR.Code, listRR.Body.String())
	}
	var listResp struct {
		Files []struct {
			ID          string `json:"id"`
			Path        string `json:"path"`
			LogicalPath string `json:"logicalPath"`
		} `json:"files"`
	}
	if err := json.Unmarshal(listRR.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Files) != 1 || listResp.Files[0].ID != "report.txt" || listResp.Files[0].LogicalPath != "report.txt" {
		t.Fatalf("files = %+v, want path-backed report.txt", listResp.Files)
	}

	openReq := workspaceScopeRequest(session, ownerID)
	openReq.SetPathValue("id", agentID)
	openReq.SetPathValue("path", "report.txt")
	openRR := httptest.NewRecorder()
	s.handleAgentFile(openRR, openReq)
	if openRR.Code != http.StatusOK || openRR.Body.String() != "hello" {
		t.Fatalf("open status/body = %d/%q, want 200/hello", openRR.Code, openRR.Body.String())
	}

	zipReq := workspaceScopeRequest(session, ownerID)
	zipReq.SetPathValue("id", agentID)
	zipRR := httptest.NewRecorder()
	s.handleAgentFilesZip(zipRR, zipReq)
	if zipRR.Code != http.StatusOK {
		t.Fatalf("zip status = %d, body = %s", zipRR.Code, zipRR.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(zipRR.Body.Bytes()), int64(zipRR.Body.Len()))
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "agt-owner-s-store/report.txt" {
		t.Fatalf("zip files = %+v", zr.File)
	}
}

func TestAgentFilesZipCanFilterDisplayedDirectory(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		session = "s-store"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	ws := newMemoryWorkspaceStore()
	s.SetWorkspace(&workspace.WorkspaceRuntime{Store: ws, Backend: memoryWorkspaceBackend{store: ws}})
	putMemoryWorkspaceObject(t, ctx, ws, agentID, "", session, "docs/a.txt", "a")
	putMemoryWorkspaceObject(t, ctx, ws, agentID, "", session, "docs/nested/b.txt", "b")
	putMemoryWorkspaceObject(t, ctx, ws, agentID, "", session, "root.txt", "root")

	req := workspaceScopeRequest(session, ownerID)
	req.URL.RawQuery = req.URL.Query().Encode() + "&path=docs"
	req.SetPathValue("id", agentID)
	rr := httptest.NewRecorder()
	s.handleAgentFilesZip(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("zip status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Content-Disposition"); !strings.Contains(got, `filename="agt-owner-s-store-docs.zip"`) {
		t.Fatalf("Content-Disposition = %q, want docs archive name", got)
	}
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	names := make(map[string]bool)
	for _, f := range zr.File {
		names[f.Name] = true
	}
	want := []string{
		"agt-owner-s-store-docs/docs/a.txt",
		"agt-owner-s-store-docs/docs/nested/b.txt",
	}
	for _, name := range want {
		if !names[name] {
			t.Fatalf("zip missing %s; names=%v", name, names)
		}
	}
	if names["agt-owner-s-store-docs/root.txt"] {
		t.Fatalf("zip included root.txt; names=%v", names)
	}
}

func TestHandleAgentFileServesEscapedSlashPathThroughMux(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		session = "s-store"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	ws := newMemoryWorkspaceStore()
	s.SetWorkspace(&workspace.WorkspaceRuntime{Store: ws, Backend: memoryWorkspaceBackend{store: ws}})
	putMemoryWorkspaceObject(t, ctx, ws, agentID, "", session, "notes/a.txt", "hello")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/agents/{id}/files/{path...}", s.handleAgentFile)
	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/files/notes%2Fa.txt?sessionId="+session, nil)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     ownerID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	rr := httptest.NewRecorder()

	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK || rr.Body.String() != "hello" {
		t.Fatalf("status/body = %d/%q, want 200/hello", rr.Code, rr.Body.String())
	}
}

func TestHandleAgentFileReturnsBadRequestForInvalidScope(t *testing.T) {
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
	rec.Visibility = "public"
	if err := st.SaveAgent(ctx, rec); err != nil {
		t.Fatalf("SaveAgent public: %v", err)
	}
	ws := newMemoryWorkspaceStore()
	s.SetWorkspace(&workspace.WorkspaceRuntime{Store: ws, Backend: memoryWorkspaceBackend{store: ws}})

	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID+"/files/report.txt?sessionId=missing-session", nil)
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:     chatterID,
		Role:       users.RoleUser,
		AuthMethod: "session",
	}))
	req.SetPathValue("id", agentID)
	req.SetPathValue("path", "report.txt")
	rr := httptest.NewRecorder()

	s.handleAgentFile(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s, want 400", rr.Code, rr.Body.String())
	}
}

func TestAgentFilePatchRenamesThroughStoreWithoutFileService(t *testing.T) {
	ctx := context.Background()
	s, st := newWorkspaceScopeTestServer(t, ctx)

	const (
		ownerID = "u-owner"
		agentID = "agt-owner"
		session = "s-store"
	)
	saveWorkspaceScopeAgent(t, ctx, st, agentID, ownerID)
	ws := newMemoryWorkspaceStore()
	s.SetWorkspace(&workspace.WorkspaceRuntime{Store: ws, Backend: memoryWorkspaceBackend{store: ws}})
	putMemoryWorkspaceObject(t, ctx, ws, agentID, "", session, "report.txt", "hello")

	deltaReq := workspaceScopeRequest(session, ownerID)
	deltaReq.SetPathValue("id", agentID)
	deltaRR := httptest.NewRecorder()
	s.handleAgentFileDelta(deltaRR, deltaReq)
	if deltaRR.Code != http.StatusNotImplemented {
		t.Fatalf("delta status = %d, want 501", deltaRR.Code)
	}

	patchReq := httptest.NewRequest(http.MethodPatch, "/api/agents/"+agentID+"/files/report.txt", bytes.NewBufferString(`{"logicalPath":"renamed.txt","sessionId":"s-store"}`))
	patchReq = patchReq.WithContext(deltaReq.Context())
	patchReq.SetPathValue("id", agentID)
	patchReq.SetPathValue("path", "report.txt")
	patchRR := httptest.NewRecorder()
	s.handleAgentFilePatch(patchRR, patchReq)
	if patchRR.Code != http.StatusOK {
		t.Fatalf("patch status = %d, body = %s, want 200", patchRR.Code, patchRR.Body.String())
	}
	if _, err := ws.Get(ctx, agentID, "", session, "report.txt"); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("old path err = %v, want not found", err)
	}
	rc, err := ws.Get(ctx, agentID, "", session, "renamed.txt")
	if err != nil {
		t.Fatalf("new path get: %v", err)
	}
	defer rc.Close()
	body, _ := io.ReadAll(rc)
	if string(body) != "hello" {
		t.Fatalf("new path body = %q, want hello", string(body))
	}
}

type memoryWorkspaceStore struct {
	objects map[string][]byte
}

func newMemoryWorkspaceStore() *memoryWorkspaceStore {
	return &memoryWorkspaceStore{objects: make(map[string][]byte)}
}

func (m *memoryWorkspaceStore) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.objects[m.key(agentID, projectID, sessionID, p)] = data
	return nil
}

func (m *memoryWorkspaceStore) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	data, ok := m.objects[m.key(agentID, projectID, sessionID, p)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (m *memoryWorkspaceStore) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*workspace.ObjectInfo, error) {
	data, ok := m.objects[m.key(agentID, projectID, sessionID, p)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return &workspace.ObjectInfo{Path: p, Size: int64(len(data))}, nil
}

func (m *memoryWorkspaceStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	var out []workspace.ObjectInfo
	prefix := agentID + "\x00" + projectID + "\x00" + sessionID + "\x00"
	for key, data := range m.objects {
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

func (m *memoryWorkspaceStore) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	key := m.key(agentID, projectID, sessionID, p)
	if _, ok := m.objects[key]; !ok {
		return workspace.ErrNotFound
	}
	delete(m.objects, key)
	return nil
}

func (m *memoryWorkspaceStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (m *memoryWorkspaceStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, p string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}

func (m *memoryWorkspaceStore) key(agentID, projectID, sessionID, p string) string {
	return agentID + "\x00" + projectID + "\x00" + sessionID + "\x00" + p
}

type memoryWorkspaceBackend struct {
	store *memoryWorkspaceStore
}

func (m memoryWorkspaceBackend) RuntimeView(ctx context.Context, view workspace.ViewRef) (workspace.RuntimeView, error) {
	return workspace.RuntimeView{View: view, Mode: workspace.RuntimeViewDirect}, nil
}

func (m memoryWorkspaceBackend) CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (workspace.ViewRevision, error) {
	return workspace.ViewRevision{Revision: 1}, nil
}

func (m memoryWorkspaceBackend) BackendName() string {
	return "memory"
}

func (m memoryWorkspaceBackend) Close() error {
	return nil
}

func (m memoryWorkspaceBackend) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	return m.store.Put(ctx, agentID, projectID, sessionID, p, r, size, contentType)
}

func (m memoryWorkspaceBackend) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	return m.store.Get(ctx, agentID, projectID, sessionID, p)
}

func (m memoryWorkspaceBackend) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*workspace.ObjectInfo, error) {
	return m.store.Stat(ctx, agentID, projectID, sessionID, p)
}

func (m memoryWorkspaceBackend) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	return m.store.List(ctx, agentID, projectID, sessionID)
}

func (m memoryWorkspaceBackend) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	return m.store.Delete(ctx, agentID, projectID, sessionID, p)
}

func (m memoryWorkspaceBackend) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return m.store.Move(ctx, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID)
}

func (m memoryWorkspaceBackend) SignedURL(ctx context.Context, agentID, projectID, sessionID, p string, ttl time.Duration) (string, error) {
	return m.store.SignedURL(ctx, agentID, projectID, sessionID, p, ttl)
}

func putMemoryWorkspaceObject(t *testing.T, ctx context.Context, ws workspace.Store, agentID, projectID, sessionID, p, body string) {
	t.Helper()
	if err := ws.Put(ctx, agentID, projectID, sessionID, p, strings.NewReader(body), int64(len(body)), "text/plain"); err != nil {
		t.Fatalf("Put memory workspace object: %v", err)
	}
}
