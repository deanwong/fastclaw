package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestLifecycleSyncSnapshotSkipsCatalogTombstone(t *testing.T) {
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

	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "ghost.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}

	file, err := files.ResolveByLogicalPath(ctx, view, "ghost.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := files.DeleteFile(ctx, file.ID); err != nil {
		t.Fatal(err)
	}
	if err := mgr.reconcileIfStale(ctx, view); err != nil {
		t.Fatal(err)
	}

	runtimePath := filepath.Join(runtimeRoot, "ghost.txt")
	if _, err := os.Stat(runtimePath); !os.IsNotExist(err) {
		t.Fatalf("expected runtime file removed, stat err=%v", err)
	}

	snapshotter := &snapshottingExecutor{
		files: map[string][]byte{
			"ghost.txt": []byte("v1"),
		},
	}
	lp := NewLifecyclePool(newFakePool(), 0, 0)
	lp.workspace = rt.Store
	lp.runtime = mgr

	lp.syncSnapshot(ctx, sandboxScope{agentID: "agt", sessionID: "sess"}, snapshotter, "post-exec", true)

	if _, err := rt.Store.Stat(ctx, "agt", "", "sess", "ghost.txt"); err == nil {
		t.Fatalf("tombstoned file was re-uploaded into catalog")
	}
}
