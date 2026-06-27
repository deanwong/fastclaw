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

func TestDockerRuntimeGCFinalSyncsAndRemovesRuntime(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, rt, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	runtimePath := filepath.Join(runtimeRoot, "generated.txt")
	if err := os.WriteFile(runtimePath, []byte("generated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.noteSandboxWrite("agt", "", "sess", "generated.txt", int64(len("generated"))); err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(mgr.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	if ok := mgr.gcStateFile(ctx, mgr.resolver.runtimeStatePath(view), map[string]bool{}, dockerRuntimeGCConfig{
		IdleTTL:      time.Hour,
		MaxPerRun:    10,
		activeMounts: inactiveDockerMounts,
	}, &result); !ok {
		t.Fatalf("expected runtime to be collected: %+v", result)
	}

	if _, err := os.Stat(runtimeRoot); !os.IsNotExist(err) {
		t.Fatalf("runtime root should be removed, stat err=%v", err)
	}
	if _, err := os.Stat(mgr.resolver.runtimeStatePath(view)); !os.IsNotExist(err) {
		t.Fatalf("runtime state should be removed, stat err=%v", err)
	}
	rc, err := rt.Store.Get(ctx, "agt", "", "sess", "generated.txt")
	if err != nil {
		t.Fatalf("generated file should be synced to catalog: %v", err)
	}
	rc.Close()
}

func TestDockerRuntimeGCDryRunDoesNotRemoveRuntime(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, rt, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	runtimePath := filepath.Join(runtimeRoot, "dry-run-generated.txt")
	if err := os.WriteFile(runtimePath, []byte("generated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.noteSandboxWrite("agt", "", "sess", "dry-run-generated.txt", int64(len("generated"))); err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(mgr.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	if ok := mgr.gcStateFile(ctx, mgr.resolver.runtimeStatePath(view), map[string]bool{}, dockerRuntimeGCConfig{
		DryRun:       true,
		IdleTTL:      time.Hour,
		activeMounts: inactiveDockerMounts,
	}, &result); ok {
		t.Fatalf("dry-run should not remove runtime")
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		t.Fatalf("runtime root should remain in dry-run: %v", err)
	}
	if _, err := os.Stat(mgr.resolver.runtimeStatePath(view)); err != nil {
		t.Fatalf("runtime state should remain in dry-run: %v", err)
	}
	if rc, err := rt.Store.Get(ctx, "agt", "", "sess", "dry-run-generated.txt"); err == nil {
		rc.Close()
		t.Fatalf("dry-run should not sync generated file to catalog")
	}
}

func TestDockerRuntimeGCSkipsActiveMount(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, _, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(mgr.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	active := map[string]bool{cleanPath(runtimeRoot): true}
	if ok := mgr.gcStateFile(ctx, mgr.resolver.runtimeStatePath(view), active, dockerRuntimeGCConfig{
		IdleTTL: time.Hour,
		activeMounts: func(context.Context) (map[string]bool, error) {
			return active, nil
		},
	}, &result); ok {
		t.Fatalf("active mount should not be collected")
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		t.Fatalf("runtime root should remain for active mount: %v", err)
	}
}

func TestDockerRuntimeGCRescansActiveMountAfterLock(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, _, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(mgr.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
	}); err != nil {
		t.Fatal(err)
	}

	calls := 0
	result := dockerRuntimeGCResult{}
	if ok := mgr.gcStateFile(ctx, mgr.resolver.runtimeStatePath(view), map[string]bool{}, dockerRuntimeGCConfig{
		IdleTTL: time.Hour,
		activeMounts: func(context.Context) (map[string]bool, error) {
			calls++
			return map[string]bool{cleanPath(runtimeRoot): true}, nil
		},
	}, &result); ok {
		t.Fatalf("runtime should not be collected when active mount appears during rescan")
	}
	if calls != 1 {
		t.Fatalf("expected active mount scanner to be called once inside gcStateFile, got %d", calls)
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		t.Fatalf("runtime root should remain after active rescan: %v", err)
	}
}

func TestDockerRuntimeGCSkipsStatePathMismatch(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, _, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	statePath := mgr.resolver.runtimeStatePath(view)
	mismatchPath := filepath.Join(filepath.Dir(statePath), "mismatch.json")
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mismatchPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(mismatchPath, func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	if ok := mgr.gcStateFile(ctx, mismatchPath, map[string]bool{}, dockerRuntimeGCConfig{
		IdleTTL:      time.Hour,
		activeMounts: inactiveDockerMounts,
	}, &result); ok {
		t.Fatalf("mismatched state path should not be collected")
	}
	if result.Errors == 0 {
		t.Fatalf("mismatched state path should be counted as an error")
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		t.Fatalf("runtime root should remain after mismatched state path: %v", err)
	}
}

func TestDockerRuntimeGCRemovesOrphanState(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, _, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	statePath := mgr.resolver.runtimeStatePath(view)
	if err := os.RemoveAll(runtimeRoot); err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(statePath, func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	if ok := mgr.gcStateFile(ctx, statePath, map[string]bool{}, dockerRuntimeGCConfig{
		IdleTTL:      time.Hour,
		activeMounts: inactiveDockerMounts,
	}, &result); !ok {
		t.Fatalf("orphan state should be collected: %+v", result)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("orphan state should be removed, stat err=%v", err)
	}
}

func TestDockerRuntimeGCSyncsSameSizeSandboxRewrite(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, rt, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	runtimePath := filepath.Join(runtimeRoot, "input.txt")
	if err := os.WriteFile(runtimePath, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.noteSandboxWrite("agt", "", "sess", "input.txt", int64(len("other"))); err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(mgr.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
		if fileState, ok := state.Files["input.txt"]; ok {
			fileState.Size = int64(len("input"))
			fileState.ModTimeUnix = 1
			fileState.Source = dockerRuntimeFileSourceSandbox
			state.Files["input.txt"] = fileState
		}
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	if ok := mgr.gcStateFile(ctx, mgr.resolver.runtimeStatePath(view), map[string]bool{}, dockerRuntimeGCConfig{
		IdleTTL:      time.Hour,
		activeMounts: inactiveDockerMounts,
	}, &result); !ok {
		t.Fatalf("expected runtime to be collected: %+v", result)
	}
	rc, err := rt.Store.Get(ctx, "agt", "", "sess", "input.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "other" {
		t.Fatalf("expected same-size sandbox rewrite to sync, got %q", string(data))
	}
}

func TestDockerRuntimeGCConfigDefaultsToDryRun(t *testing.T) {
	t.Setenv(envFastclawRuntimeGCDryRun, "")

	cfg := runtimeGCConfigFromEnv()
	if !cfg.DryRun {
		t.Fatalf("runtime GC should default to dry-run")
	}
}

func TestDockerRuntimeGCWorkerDisabledForDirectFS(t *testing.T) {
	root := t.TempDir()
	t.Setenv(envFastclawRuntimeGCEnabled, "true")
	direct, err := workspace.NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	rt := &workspace.WorkspaceRuntime{Backend: direct, Store: direct}
	mgr := newDockerRuntimeManager(root, rt)

	if worker := newDockerRuntimeGCWorker(mgr); worker != nil {
		t.Fatalf("directfs runtime must not create workspace-runtime GC worker")
	}
}

func newTestDockerRuntimeForGC(t *testing.T, root string) (*dockerRuntimeManager, *workspace.WorkspaceRuntime, workspace.ViewRef) {
	t.Helper()
	st := openSandboxTestCatalogStore(t, root)
	blobStore := workspace.NewLocalBlobStore(filepath.Join(root, "blobs"))
	files := workspace.NewFileService(st, blobStore)
	mat := workspace.NewMaterializer(filepath.Join(root, "materialized"), files)
	files.SetSnapshotWorker(nil)
	rt := &workspace.WorkspaceRuntime{
		Files:        files,
		Backend:      workspace.NewCatalogBackedStore(files, mat),
		Store:        workspace.NewCatalogBackedStore(files, mat),
		Materializer: mat,
	}
	if _, err := files.Upload(context.Background(), workspace.ScopeRef{Kind: workspace.ScopeKindSession, AgentID: "agt", SessionID: "sess"}, "input.txt", []byte("input"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	view := workspace.ViewRef{Kind: workspace.ViewKindSession, AgentID: "agt", SessionID: "sess"}
	return newDockerRuntimeManager(root, rt), rt, view
}

func inactiveDockerMounts(context.Context) (map[string]bool, error) {
	return map[string]bool{}, nil
}
