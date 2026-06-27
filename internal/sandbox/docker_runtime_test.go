package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestDockerRuntimeResolverUsesConfiguredRootWithoutNodeID(t *testing.T) {
	t.Setenv(envFastclawWorkspaceRuntimeRoot, "/var/lib/fastclaw/runtime")
	r := newDockerRuntimeResolver("/ignored")
	view := workspace2.ViewRef{
		Kind:      workspace2.ViewKindProjectTree,
		AgentID:   "agt",
		ProjectID: "proj",
		SessionID: "sess",
	}

	got := filepath.ToSlash(r.runtimeRoot(view))
	want := "/var/lib/fastclaw/runtime/docker/project_tree_view/agt/proj/sess"
	if got != want {
		t.Fatalf("runtime root = %q want %q", got, want)
	}
	if filepath.Base(r.runtimeStatePath(view)) != runtimeScopeKey(view) {
		t.Fatalf("unexpected runtime state path %q", r.runtimeStatePath(view))
	}
	if filepath.Ext(r.runtimeStatePath(view)) != ".json" {
		t.Fatalf("runtime state path should use .json suffix: %q", r.runtimeStatePath(view))
	}
	if filepath.Ext(r.runtimeLockPath(view)) != ".lock" {
		t.Fatalf("runtime lock path should use .lock suffix: %q", r.runtimeLockPath(view))
	}
}

func TestDockerRuntimeResolverDefaultsToRuntimeRoot(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	t.Setenv("FASTCLAW_RUNTIME_ROOT", runtimeRoot)
	r := newDockerRuntimeResolver("/legacy-home")
	view := workspace2.ViewRef{Kind: workspace2.ViewKindAgentTree, AgentID: "agt"}

	got := filepath.ToSlash(r.runtimeRoot(view))
	want := filepath.ToSlash(filepath.Join(runtimeRoot, "workspace-runtime", "docker", "agent_tree_view", "agt"))
	if got != want {
		t.Fatalf("runtime root = %q want %q", got, want)
	}
}

func TestDockerRuntimeManagerPrepareRuntimeCopiesToStableRoot(t *testing.T) {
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

	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, revision, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	_ = revision
	data, err := os.ReadFile(filepath.Join(runtimeRoot, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "v1" {
		t.Fatalf("runtime file content = %q", string(data))
	}
	state, _, err := loadDockerRuntimeState(mgr.resolver.runtimeStatePath(view))
	if err != nil {
		t.Fatal(err)
	}
	if state == nil {
		t.Fatalf("expected runtime state file")
	}
	if state.LastCatalogRevision != revision {
		t.Fatalf("state revision = %d want %d", state.LastCatalogRevision, revision)
	}
	if state.LastCatalogWatermark.IsZero() {
		t.Fatalf("expected runtime state watermark")
	}
}

func TestDockerRuntimeManagerCleanupRemovesRuntimeAndState(t *testing.T) {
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

	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	statePath := mgr.resolver.runtimeStatePath(view)
	if err := mgr.cleanupRuntime("agt", "", "sess"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(runtimeRoot); !os.IsNotExist(err) {
		t.Fatalf("expected runtime root removed, stat err=%v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("expected runtime state removed, stat err=%v", err)
	}
}

func TestDockerRuntimeManagerDirectViewSkipsRuntimeStateAndCleanup(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	directRoot := filepath.Join(root, "directfs")
	ws, err := workspace2.NewDirectFSStore(directRoot)
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	if err := ws.Put(ctx, "agt", "proj", "chat-existing", "note.txt", strings.NewReader("direct"), int64(len("direct")), "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	rt := &workspace2.WorkspaceRuntime{
		Store:   ws,
		Backend: ws,
	}
	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindProjectTree, AgentID: "agt", ProjectID: "proj", SessionID: "chat-existing"}

	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatalf("prepareRuntime: %v", err)
	}
	if runtimeRoot != filepath.Join(directRoot, "agents", "agt", "projects", "proj") {
		t.Fatalf("runtimeRoot = %q, want direct project root", runtimeRoot)
	}
	if _, err := os.Stat(filepath.Join(runtimeRoot, "chat-existing", "note.txt")); err != nil {
		t.Fatalf("direct runtime file missing: %v", err)
	}
	if err := mgr.markUsed("agt", "proj", "chat-existing", time.Now()); err != nil {
		t.Fatalf("markUsed: %v", err)
	}
	if _, err := os.Stat(mgr.resolver.runtimeStatePath(view)); !os.IsNotExist(err) {
		t.Fatalf("direct runtime state path err = %v, want not exist", err)
	}
	if err := mgr.cleanupRuntime("agt", "proj", "chat-existing"); err != nil {
		t.Fatalf("cleanupRuntime: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtimeRoot, "chat-existing", "note.txt")); err != nil {
		t.Fatalf("direct runtime cleanup removed authoritative file: %v", err)
	}
}

func TestDockerRuntimeManagerMovesDirectoryConflictAside(t *testing.T) {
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

	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot := mgr.resolver.runtimeRoot(view)
	if err := os.MkdirAll(filepath.Join(runtimeRoot, "note.txt"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, _, err := mgr.prepareRuntime(ctx, view); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(runtimeRoot, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "v1" {
		t.Fatalf("runtime file content = %q", string(data))
	}
	conflicts, err := filepath.Glob(filepath.Join(runtimeRoot, ".fastclaw-conflicts", "*-note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 {
		t.Fatalf("expected one conflict backup, got %v", conflicts)
	}
}

func TestDockerRuntimeManagerFailsOnCorruptRuntimeState(t *testing.T) {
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
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot := mgr.resolver.runtimeRoot(view)
	if err := os.MkdirAll(runtimeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "local.txt"), []byte("unsynced"), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := mgr.resolver.runtimeStatePath(view)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := mgr.prepareRuntime(ctx, view); err == nil {
		t.Fatalf("expected corrupt runtime state to fail")
	}
	if data, err := os.ReadFile(filepath.Join(runtimeRoot, "local.txt")); err != nil || string(data) != "unsynced" {
		t.Fatalf("unsynced runtime file changed after failed reconcile: data=%q err=%v", data, err)
	}
}

func TestDockerRuntimeManagerKeepsSandboxSourceOnCatalogConflict(t *testing.T) {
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
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("catalog-v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "note.txt"), []byte("sandbox-change"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.noteSandboxWrite("agt", "", "sess", "note.txt", int64(len("sandbox-change"))); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("catalog-v2"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.reconcileIfStale(ctx, view); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(runtimeRoot, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "sandbox-change" {
		t.Fatalf("sandbox-sourced file was overwritten: %q", string(data))
	}
}

func TestDockerRuntimeManagerCatalogSyncedFileCanReconcileFromCatalog(t *testing.T) {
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
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("catalog-v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "note.txt"), []byte("sandbox-synced"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.noteSandboxWrite("agt", "", "sess", "note.txt", int64(len("sandbox-synced"))); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("sandbox-synced"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.markCatalogSynced("agt", "", "sess", "note.txt", []byte("sandbox-synced")); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("catalog-v2"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.reconcileIfStale(ctx, view); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(runtimeRoot, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "catalog-v2" {
		t.Fatalf("catalog-synced file did not reconcile from catalog: %q", string(data))
	}
}

func TestDockerRuntimeManagerSandboxSourceNeedsCatalogUploadEvenWithSameSize(t *testing.T) {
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
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("input"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "note.txt"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.noteSandboxWrite("agt", "", "sess", "note.txt", int64(len("other"))); err != nil {
		t.Fatal(err)
	}

	needsUpload, err := mgr.runtimeFileNeedsCatalogUpload("agt", "", "sess", "note.txt", int64(len("other")))
	if err != nil {
		t.Fatal(err)
	}
	if !needsUpload {
		t.Fatalf("sandbox-sourced same-size rewrite should still upload to catalog")
	}
}

func TestDockerRuntimeManagerDoesNotMarkCatalogSyncedWhenRuntimeChanged(t *testing.T) {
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
	if _, err := files.Upload(ctx, workspace2.ScopeRef{Kind: workspace2.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "note.txt", []byte("input"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mgr := newDockerRuntimeManager(root, rt)
	view := workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "note.txt"), []byte("newer-runtime"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.markCatalogSynced("agt", "", "sess", "note.txt", []byte("older-synced")); err != nil {
		t.Fatal(err)
	}

	state, _, err := loadDockerRuntimeState(mgr.resolver.runtimeStatePath(view))
	if err != nil {
		t.Fatal(err)
	}
	fileState := state.Files["note.txt"]
	if fileState.Source != dockerRuntimeFileSourceSandbox {
		t.Fatalf("changed runtime file should remain sandbox-sourced, got %v", fileState.Source)
	}
}

func openSandboxTestCatalogStore(t *testing.T, dir string) *workspace2.CatalogStore {
	t.Helper()
	dsn := "file:" + filepath.Join(dir, "workspace.db")
	st, err := store.NewDBStore("sqlite", dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	cat, err := workspace2.NewCatalogStore(st)
	if err != nil {
		t.Fatalf("open catalog: %v", err)
	}
	return cat
}
