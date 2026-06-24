package sandbox

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type fakeMaterializedWorkspace struct {
	root string
}

func (f *fakeMaterializedWorkspace) Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error {
	return nil
}
func (f *fakeMaterializedWorkspace) Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error) {
	return nil, workspace.ErrNotFound
}
func (f *fakeMaterializedWorkspace) Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*workspace.ObjectInfo, error) {
	return nil, workspace.ErrNotFound
}
func (f *fakeMaterializedWorkspace) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	return nil, nil
}
func (f *fakeMaterializedWorkspace) Delete(ctx context.Context, agentID, projectID, sessionID, path string) error {
	return nil
}
func (f *fakeMaterializedWorkspace) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}
func (f *fakeMaterializedWorkspace) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}
func (f *fakeMaterializedWorkspace) MaterializeScope(ctx context.Context, agentID, projectID, sessionID string) (string, int64, error) {
	return f.root, 1, nil
}

type fakeRuntimeWorkspace struct {
	fakeMaterializedWorkspace
	runtimeRoot string
	workdir     string
}

func (f *fakeRuntimeWorkspace) RuntimeView(ctx context.Context, view workspace.ViewRef) (workspace.RuntimeView, error) {
	return workspace.RuntimeView{
		View:     view,
		Root:     f.runtimeRoot,
		Workdir:  f.workdir,
		Revision: 2,
		Mode:     workspace.RuntimeViewMaterialized,
	}, nil
}

func (f *fakeRuntimeWorkspace) CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (workspace.ViewRevision, error) {
	return workspace.ViewRevision{Revision: 2}, nil
}

func (f *fakeRuntimeWorkspace) BackendName() string {
	return "fake"
}

func (f *fakeRuntimeWorkspace) Close() error {
	return nil
}

type captureBundler struct {
	paths []string
}

func (c *captureBundler) addLocalDir(localRoot, sandboxPrefix string) (int, error) {
	err := filepath.Walk(localRoot, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(localRoot, path)
		if err != nil {
			return err
		}
		c.paths = append(c.paths, filepath.ToSlash(filepath.Join(sandboxPrefix, rel)))
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(c.paths), nil
}

func TestAddMaterializedWorkspaceToBundle_ProjectChatIncludesSessionSubdir(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "shared.txt"), []byte("shared"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "chat-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "chat-1", "note.txt"), []byte("private"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &captureBundler{}
	ws := &fakeMaterializedWorkspace{root: root}
	n, err := addMaterializedWorkspaceToBundle(context.Background(), b, ws, "agt", "proj", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("expected 2 files, got %d", n)
	}
	want := map[string]bool{
		"workspace/shared.txt":      true,
		"workspace/chat-1/note.txt": true,
	}
	for _, p := range b.paths {
		delete(want, p)
	}
	if len(want) != 0 {
		t.Fatalf("missing bundled paths: %+v", want)
	}
}

func TestAddMaterializedWorkspaceToBundle_UsesRuntimeViewWhenAvailable(t *testing.T) {
	materializedRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(materializedRoot, "old.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	runtimeRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(runtimeRoot, "chat-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "chat-1", "note.txt"), []byte("runtime"), 0o644); err != nil {
		t.Fatal(err)
	}

	b := &captureBundler{}
	ws := &fakeRuntimeWorkspace{
		fakeMaterializedWorkspace: fakeMaterializedWorkspace{root: materializedRoot},
		runtimeRoot:               runtimeRoot,
		workdir:                   "chat-1",
	}
	n, err := addMaterializedWorkspaceToBundle(context.Background(), b, ws, "agt", "proj", "chat-1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected 1 file, got %d", n)
	}
	if len(b.paths) != 1 || b.paths[0] != "workspace/chat-1/note.txt" {
		t.Fatalf("unexpected bundled paths: %#v", b.paths)
	}
}
