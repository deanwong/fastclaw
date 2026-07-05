package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestWorkspaceFilesListsOneLayer(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedSubjectAgent(t, db)
	if err := db.SaveSession(ctx, "u-subject", "agt-msg", "sess-msg", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	ws := &v1MemoryWorkspaceStore{objects: map[string]workspace.ObjectInfo{
		"agt-msg\x00\x00sess-msg\x00root.txt":      {Path: "root.txt", Size: 4},
		"agt-msg\x00\x00sess-msg\x00dir/child.txt": {Path: "dir/child.txt", Size: 5},
		"agt-msg\x00\x00sess-msg\x00dir/nested/a":  {Path: "dir/nested/a", Size: 1},
	}}
	srv := New(db, ws, Options{})

	req := requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-msg/workspace/files?session_id=sess-msg", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleListWorkspaceFiles)(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Items []workspaceFileResponse `json:"items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Items) != 2 || body.Items[0].Type != "directory" || body.Items[0].Path != "dir" ||
		body.Items[1].Type != "file" || body.Items[1].Path != "root.txt" {
		t.Fatalf("root items = %+v", body.Items)
	}

	req = requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-msg/workspace/files?session_id=sess-msg&parent=dir", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr = httptest.NewRecorder()
	srv.withSubject(srv.handleListWorkspaceFiles)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("child status = %d, body = %s", rr.Code, rr.Body.String())
	}
	body.Items = nil
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode child body: %v", err)
	}
	if len(body.Items) != 2 || body.Items[0].Path != "dir/nested" || body.Items[1].Path != "dir/child.txt" {
		t.Fatalf("child items = %+v", body.Items)
	}
}

func TestWorkspaceFileContentAndDownload(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedSubjectAgent(t, db)
	if err := db.SaveSession(ctx, "u-subject", "agt-msg", "sess-msg", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	ws := &v1MemoryWorkspaceStore{
		objects: map[string]workspace.ObjectInfo{
			"agt-msg\x00\x00sess-msg\x00docs/readme.md": {Path: "docs/readme.md", Size: 8, ContentType: "text/markdown"},
			"agt-msg\x00\x00sess-msg\x00image.png":      {Path: "image.png", Size: 4, ContentType: "image/png"},
		},
		data: map[string][]byte{
			"agt-msg\x00\x00sess-msg\x00docs/readme.md": []byte("# hello\n"),
			"agt-msg\x00\x00sess-msg\x00image.png":      []byte{0x89, 'P', 'N', 'G'},
		},
	}
	srv := New(db, ws, Options{})

	req := requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-msg/workspace/files/content?session_id=sess-msg&path=docs/readme.md", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleGetWorkspaceFileContent)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("content status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode content body: %v", err)
	}
	if body.Path != "docs/readme.md" || body.Content != "# hello\n" {
		t.Fatalf("content body = %+v", body)
	}

	req = requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-msg/workspace/files/content?session_id=sess-msg&path=image.png", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr = httptest.NewRecorder()
	srv.withSubject(srv.handleGetWorkspaceFileContent)(rr, req)
	if rr.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("binary preview status = %d, body = %s", rr.Code, rr.Body.String())
	}

	req = requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-msg/workspace/files/download?session_id=sess-msg&path=image.png", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr = httptest.NewRecorder()
	srv.withSubject(srv.handleDownloadWorkspaceFile)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("download status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Content-Disposition"); !strings.Contains(got, "attachment") || !strings.Contains(got, "image.png") {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if !bytes.Equal(rr.Body.Bytes(), []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("download body = %v", rr.Body.Bytes())
	}
}

func TestWorkspaceFileUpload(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedSubjectAgent(t, db)
	if err := db.SaveSession(ctx, "u-subject", "agt-msg", "sess-msg", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	ws := &v1MemoryWorkspaceStore{}
	srv := New(db, ws, Options{})

	req := uploadWorkspaceFileRequest(t, "/v1/agents/agt-msg/workspace/files/upload?scope=session&session_id=sess-msg&path=docs/report.txt", "ignored.txt", "hello")
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleUploadWorkspaceFile)(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode upload body: %v", err)
	}
	if body.Path != "docs/report.txt" || body.Size != 5 {
		t.Fatalf("upload body = %+v", body)
	}
	rc, err := ws.Get(ctx, "agt-msg", "", "sess-msg", "docs/report.txt")
	if err != nil {
		t.Fatalf("Get uploaded file: %v", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("Read uploaded file: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("uploaded data = %q", string(data))
	}
}

func TestWorkspaceFileUploadUsesFilenameWhenPathMissing(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedSubjectAgent(t, db)
	if err := db.SaveSession(ctx, "u-subject", "agt-msg", "sess-msg", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	ws := &v1MemoryWorkspaceStore{}
	srv := New(db, ws, Options{})

	req := uploadWorkspaceFileRequest(t, "/v1/agents/agt-msg/workspace/files/upload?session_id=sess-msg", "../photo.png", "png")
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleUploadWorkspaceFile)(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if _, err := ws.Stat(ctx, "agt-msg", "", "sess-msg", "photo.png"); err != nil {
		t.Fatalf("Stat uploaded file: %v", err)
	}
}

func TestWorkspaceFileUploadRejectsTraversalPath(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedSubjectAgent(t, db)
	if err := db.SaveSession(ctx, "u-subject", "agt-msg", "sess-msg", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	srv := New(db, &v1MemoryWorkspaceStore{}, Options{})

	req := uploadWorkspaceFileRequest(t, "/v1/agents/agt-msg/workspace/files/upload?session_id=sess-msg&path=../secret.txt", "file.txt", "secret")
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleUploadWorkspaceFile)(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("upload status = %d, want 400; body = %s", rr.Code, rr.Body.String())
	}
}

type v1MemoryWorkspaceStore struct {
	objects map[string]workspace.ObjectInfo
	data    map[string][]byte
}

func uploadWorkspaceFileRequest(t *testing.T, target, filename, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, target, &body)
	req = req.WithContext(auth.WithIdentity(req.Context(), adminIdentity()))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func (m *v1MemoryWorkspaceStore) Put(_ context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	if m.objects == nil {
		m.objects = make(map[string]workspace.ObjectInfo)
	}
	if m.data == nil {
		m.data = make(map[string][]byte)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	key := m.key(agentID, projectID, sessionID, p)
	m.objects[key] = workspace.ObjectInfo{Path: p, Size: int64(len(data)), ContentType: contentType, ModTime: time.Now()}
	m.data[key] = data
	return nil
}

func (m *v1MemoryWorkspaceStore) Get(_ context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	key := m.key(agentID, projectID, sessionID, p)
	data, ok := m.data[key]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (m *v1MemoryWorkspaceStore) Stat(_ context.Context, agentID, projectID, sessionID, p string) (*workspace.ObjectInfo, error) {
	key := m.key(agentID, projectID, sessionID, p)
	info, ok := m.objects[key]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return &info, nil
}

func (m *v1MemoryWorkspaceStore) List(_ context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	prefix := agentID + "\x00" + projectID + "\x00" + sessionID + "\x00"
	var out []workspace.ObjectInfo
	for key, info := range m.objects {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		out = append(out, info)
	}
	return out, nil
}

func (m *v1MemoryWorkspaceStore) Delete(context.Context, string, string, string, string) error {
	return nil
}

func (m *v1MemoryWorkspaceStore) Move(context.Context, string, string, string, string, string) error {
	return nil
}

func (m *v1MemoryWorkspaceStore) SignedURL(context.Context, string, string, string, string, time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}

func (m *v1MemoryWorkspaceStore) key(agentID, projectID, sessionID, p string) string {
	return agentID + "\x00" + projectID + "\x00" + sessionID + "\x00" + p
}
