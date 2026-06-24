package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestDockerRuntimeKeepsRuntimeOnlyPathsLocal(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	st := openSandboxTestCatalogStore(t, root)
	blobStore := workspace2.NewLocalBlobStore(filepath.Join(root, "blobs"))
	files := workspace2.NewFileService(st, blobStore)
	mat := workspace2.NewMaterializer(filepath.Join(root, "materialized"), files)
	files.SetSnapshotWorker(nil)
	rt := &workspace2.WorkspaceRuntime{
		Files:        files,
		Backend:      workspace2.NewCatalogBackedStore(files, mat),
		Store:        workspace2.NewCatalogBackedStore(files, mat),
		Materializer: mat,
	}
	scope := workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}
	if _, err := files.Upload(ctx, scope, "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Upload(ctx, scope, ".venv/pyvenv.cfg", []byte("home = /usr/bin"), ""); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runtimeRoot, ".venv")); !os.IsNotExist(err) {
		t.Fatalf("catalog runtime-only path was copied into runtime, stat err=%v", err)
	}
	if err := os.MkdirAll(filepath.Join(runtimeRoot, ".venv", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, ".venv", "bin", "activate"), []byte("activate"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/bin/python", filepath.Join(runtimeRoot, ".venv", "bin", "python")); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Upload(ctx, scope, "updated.txt", []byte("v2"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.reconcileIfStale(ctx, view); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runtimeRoot, ".venv", "bin", "activate")); err != nil {
		t.Fatalf("local runtime-only virtualenv was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtimeRoot, "updated.txt")); err != nil {
		t.Fatalf("catalog update was not reconciled: %v", err)
	}
	state, _, err := loadDockerRuntimeState(mgr.resolver.runtimeStatePath(view))
	if err != nil {
		t.Fatal(err)
	}
	for path := range state.Files {
		if workspace2.IsRuntimeOnlyPath(path) {
			t.Fatalf("runtime-only path %q was written to docker runtime state", path)
		}
	}
	filesSeen, err := collectRegularFiles(runtimeRoot)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := filesSeen[".venv/bin/activate"]; ok {
		t.Fatalf("runtime-only file was included in regular-file catalog view")
	}
}
