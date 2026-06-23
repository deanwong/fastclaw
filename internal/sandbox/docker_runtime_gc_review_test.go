package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestDockerRuntimeGCAbortsWhenActiveMountScanFails(t *testing.T) {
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

	result := mgr.GC(ctx, dockerRuntimeGCConfig{
		IdleTTL: time.Hour,
		activeMounts: func(context.Context) (map[string]bool, error) {
			return nil, errors.New("docker unavailable")
		},
	})

	if result.Errors != 1 {
		t.Fatalf("expected one active mount scan error, got %+v", result)
	}
	if result.Scanned != 0 || result.Removed != 0 {
		t.Fatalf("scan failure should abort before state collection, got %+v", result)
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		t.Fatalf("runtime root should remain after scan failure: %v", err)
	}
}

func TestDockerRuntimeGCSkipsRuntimeUsedBeforeLock(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, _, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	statePath := mgr.resolver.runtimeStatePath(view)
	if err := updateDockerRuntimeState(statePath, func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	unlock := mgr.lock(view)
	done := make(chan bool, 1)
	go func() {
		done <- mgr.gcStateFile(ctx, statePath, map[string]bool{}, dockerRuntimeGCConfig{
			IdleTTL:      time.Hour,
			activeMounts: inactiveDockerMounts,
		}, &result)
	}()
	time.Sleep(50 * time.Millisecond)
	if err := updateDockerRuntimeState(statePath, func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now()
	}); err != nil {
		unlock()
		t.Fatal(err)
	}
	unlock()

	select {
	case ok := <-done:
		if ok {
			t.Fatalf("runtime used before locked reload should not be collected")
		}
	case <-time.After(time.Second):
		t.Fatalf("gcStateFile did not return")
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		t.Fatalf("runtime root should remain after state reload sees fresh use: %v", err)
	}
}

func TestDockerRuntimeGCFinalSyncDeletesTombstones(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(envFastclawWorkspaceRuntimeRoot, filepath.Join(root, "runtime"))

	mgr, rt, view := newTestDockerRuntimeForGC(t, root)
	runtimeRoot, _, err := mgr.prepareRuntime(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	runtimePath := filepath.Join(runtimeRoot, "input.txt")
	info, err := os.Stat(runtimePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(runtimePath); err != nil {
		t.Fatal(err)
	}
	if err := updateDockerRuntimeState(mgr.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		state.LastUsedAt = time.Now().Add(-48 * time.Hour)
		state.Files["input.txt"] = dockerRuntimeFileState{
			DeletedFromCatalog:   true,
			DeletedAtRevision:    state.LastCatalogRevision + 1,
			TombstoneSize:        info.Size(),
			TombstoneModTimeUnix: info.ModTime().Unix(),
		}
	}); err != nil {
		t.Fatal(err)
	}

	result := dockerRuntimeGCResult{}
	if ok := mgr.gcStateFile(ctx, mgr.resolver.runtimeStatePath(view), map[string]bool{}, dockerRuntimeGCConfig{
		IdleTTL:      time.Hour,
		activeMounts: inactiveDockerMounts,
	}, &result); !ok {
		t.Fatalf("expected runtime with tombstone to be collected: %+v", result)
	}

	if _, err := rt.Store.Get(ctx, "agt", "", "sess", "input.txt"); !errors.Is(err, workspace2.ErrNotFound) {
		t.Fatalf("tombstoned catalog file should be deleted, got err=%v", err)
	}
}
