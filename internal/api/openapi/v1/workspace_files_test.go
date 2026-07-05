package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

type v1MemoryWorkspaceStore struct {
	objects map[string]workspace.ObjectInfo
	data    map[string][]byte
}

func (m *v1MemoryWorkspaceStore) Put(context.Context, string, string, string, string, io.Reader, int64, string) error {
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
