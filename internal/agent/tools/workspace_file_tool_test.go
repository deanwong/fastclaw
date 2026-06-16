package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestFileToolsReadAfterWriteUsesSameWorkspaceScope(t *testing.T) {
	ctx := context.Background()
	store := newMemoryWorkspaceStore()
	reg := NewRegistry(t.TempDir(), t.TempDir())
	reg.SetWorkspaceStore(store, "agent-1")
	turn := reg.NewTurnState()
	turn.SessionID = "session-1"
	ctx = WithTurnState(ctx, turn)

	writeArgs, err := json.Marshal(map[string]string{
		"path":    "testing-02.md",
		"content": "hello from catalog",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.GetFunc("write_file")(ctx, writeArgs); err != nil {
		t.Fatal(err)
	}

	readArgs, err := json.Marshal(map[string]string{"path": "testing-02.md"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := reg.GetFunc("read_file")(ctx, readArgs)
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello from catalog" {
		t.Fatalf("read_file = %q", got)
	}
}

func TestWriteFileWorkspaceAbsolutePathUsesWorkspaceStore(t *testing.T) {
	ctx := context.Background()
	store := newMemoryWorkspaceStore()
	reg := NewRegistry(t.TempDir(), t.TempDir())
	reg.SetWorkspaceStore(store, "agent-1")
	turn := reg.NewTurnState()
	turn.SessionID = "session-1"
	ctx = WithTurnState(ctx, turn)

	writeArgs, err := json.Marshal(map[string]string{
		"path":    "/workspace/hello.rs",
		"content": "fn main() {}",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.GetFunc("write_file")(ctx, writeArgs); err != nil {
		t.Fatal(err)
	}

	if _, ok := store.objects[store.key("agent-1", "", "session-1", "hello.rs")]; !ok {
		t.Fatalf("expected /workspace path to be stored as workspace-relative hello.rs")
	}
	if _, ok := store.objects[store.key("agent-1", "", "session-1", "/workspace/hello.rs")]; ok {
		t.Fatalf("absolute /workspace path leaked into workspace store key")
	}
}

func TestFileToolsReadAfterWriteUsesCatalogBackedWorkspaceScope(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := store.NewDBStore("sqlite", "file:"+filepath.Join(root, "workspace.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rt, err := workspace.NewRuntime(db, workspace.NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	reg := NewRegistry(t.TempDir(), t.TempDir())
	reg.SetWorkspaceStore(rt.Store, "agent-1")
	turn := reg.NewTurnState()
	turn.SessionID = "session-1"
	ctx = WithTurnState(ctx, turn)

	writeArgs, err := json.Marshal(map[string]string{
		"path":    "testing-02.md",
		"content": "hello from catalog",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.GetFunc("write_file")(ctx, writeArgs); err != nil {
		t.Fatal(err)
	}

	readArgs, err := json.Marshal(map[string]string{"path": "testing-02.md"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := reg.GetFunc("read_file")(ctx, readArgs)
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello from catalog" {
		t.Fatalf("read_file = %q", got)
	}
}

func TestWriteFileWorkspaceAbsolutePathAppearsInCatalogList(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := store.NewDBStore("sqlite", "file:"+filepath.Join(root, "workspace.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rt, err := workspace.NewRuntime(db, workspace.NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	reg := NewRegistry(t.TempDir(), t.TempDir())
	reg.SetWorkspaceStore(rt.Store, "agent-1")
	turn := reg.NewTurnState()
	turn.SessionID = "session-1"
	ctx = WithTurnState(ctx, turn)

	writeArgs, err := json.Marshal(map[string]string{
		"path":    "/workspace/hello.rs",
		"content": "fn main() {}",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.GetFunc("write_file")(ctx, writeArgs); err != nil {
		t.Fatal(err)
	}

	objs, err := rt.Store.List(ctx, "agent-1", "", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range objs {
		if obj.Path == "hello.rs" {
			return
		}
	}
	t.Fatalf("hello.rs not found in workspace catalog list: %#v", objs)
}

func TestWorkspaceSyncDoesNotDeleteCatalogFilesMissingFromMaterializedCache(t *testing.T) {
	ctx := context.Background()
	store := newMemoryWorkspaceStore()
	reg := NewRegistry(t.TempDir(), t.TempDir())
	reg.SetWorkspaceStore(store, "agent-1")
	if err := store.Put(ctx, "agent-1", "", "session-1", "testing-02.md", strings.NewReader("hello"), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}

	workDir := t.TempDir()
	reg.syncWorkingDirToWorkspaceStore(ctx, workDir, "", "session-1")

	if store.deleteCalls != 0 {
		t.Fatalf("sync deleted %d files from catalog", store.deleteCalls)
	}
	rc, err := store.Get(ctx, "agent-1", "", "session-1", "testing-02.md")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("unexpected content %q", string(data))
	}
}

func TestWorkspaceSyncUpsertsMaterializedFiles(t *testing.T) {
	ctx := context.Background()
	store := newMemoryWorkspaceStore()
	reg := NewRegistry(t.TempDir(), t.TempDir())
	reg.SetWorkspaceStore(store, "agent-1")
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "generated.md"), []byte("generated"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg.syncWorkingDirToWorkspaceStore(ctx, workDir, "", "session-1")

	rc, err := store.Get(ctx, "agent-1", "", "session-1", "generated.md")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "generated" {
		t.Fatalf("unexpected content %q", string(data))
	}
}

func TestWorkspaceSyncSkipsMaterializedInternalFiles(t *testing.T) {
	ctx := context.Background()
	store := newMemoryWorkspaceStore()
	reg := NewRegistry(t.TempDir(), t.TempDir())
	reg.SetWorkspaceStore(store, "agent-1")
	workDir := t.TempDir()
	// Simulate a stale marker from the older in-tree ready-file layout.
	if err := os.WriteFile(filepath.Join(workDir, ".fastclaw-materialized-ready"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg.syncWorkingDirToWorkspaceStore(ctx, workDir, "", "session-1")

	if _, err := store.Get(ctx, "agent-1", "", "session-1", ".fastclaw-materialized-ready"); err == nil {
		t.Fatalf("internal materialized marker was synced into workspace store")
	}
}

type memoryWorkspaceObject struct {
	path        string
	content     []byte
	contentType string
	modTime     time.Time
}

type memoryWorkspaceStore struct {
	objects     map[string]memoryWorkspaceObject
	deleteCalls int
}

func newMemoryWorkspaceStore() *memoryWorkspaceStore {
	return &memoryWorkspaceStore{objects: make(map[string]memoryWorkspaceObject)}
}

func (s *memoryWorkspaceStore) key(agentID, projectID, sessionID, path string) string {
	return agentID + "\x00" + projectID + "\x00" + sessionID + "\x00" + path
}

func (s *memoryWorkspaceStore) Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.objects[s.key(agentID, projectID, sessionID, path)] = memoryWorkspaceObject{
		path:        path,
		content:     data,
		contentType: contentType,
		modTime:     time.Now().UTC(),
	}
	return nil
}

func (s *memoryWorkspaceStore) Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error) {
	obj, ok := s.objects[s.key(agentID, projectID, sessionID, path)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(obj.content)), nil
}

func (s *memoryWorkspaceStore) Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*workspace.ObjectInfo, error) {
	obj, ok := s.objects[s.key(agentID, projectID, sessionID, path)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return &workspace.ObjectInfo{
		Path:        obj.path,
		Size:        int64(len(obj.content)),
		ContentType: obj.contentType,
		ModTime:     obj.modTime,
	}, nil
}

func (s *memoryWorkspaceStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	prefix := agentID + "\x00" + projectID + "\x00" + sessionID + "\x00"
	out := make([]workspace.ObjectInfo, 0)
	for key, obj := range s.objects {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		out = append(out, workspace.ObjectInfo{
			Path:        obj.path,
			Size:        int64(len(obj.content)),
			ContentType: obj.contentType,
			ModTime:     obj.modTime,
		})
	}
	return out, nil
}

func (s *memoryWorkspaceStore) Delete(ctx context.Context, agentID, projectID, sessionID, path string) error {
	s.deleteCalls++
	delete(s.objects, s.key(agentID, projectID, sessionID, path))
	return nil
}

func (s *memoryWorkspaceStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (s *memoryWorkspaceStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}
