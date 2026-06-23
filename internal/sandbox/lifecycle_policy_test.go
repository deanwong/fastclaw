package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLifecycleSyncSnapshotDeletesRuntimeOnlyCatalogPathsWhenDeleteDisabled(t *testing.T) {
	ws := newFakeWorkspace()
	if err := ws.Put(context.Background(), "erin", "", "session-1", "node_modules/pkg/index.js", strings.NewReader("dependency"), 10, ""); err != nil {
		t.Fatal(err)
	}
	if err := ws.Put(context.Background(), "erin", "", "session-1", "visible.txt", strings.NewReader("visible"), 7, ""); err != nil {
		t.Fatal(err)
	}
	snapshotter := &snapshottingExecutor{
		files: map[string][]byte{
			"visible.txt": []byte("visible"),
		},
	}
	lp := NewLifecyclePool(newFakePool(), 0, 0)
	lp.SetWorkspace(ws)

	result := lp.syncSnapshot(context.Background(), sandboxScope{agentID: "erin", sessionID: "session-1"}, snapshotter, "post-exec", false)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if _, err := ws.Get(context.Background(), "erin", "", "session-1", "node_modules/pkg/index.js"); err == nil {
		t.Fatalf("runtime-only catalog path was not deleted")
	}
	if _, err := ws.Get(context.Background(), "erin", "", "session-1", "visible.txt"); err != nil {
		t.Fatalf("persisted file should remain: %v", err)
	}
	if result.Deleted != 1 {
		t.Fatalf("deleted = %d, want 1", result.Deleted)
	}
}

func TestLifecycleSyncSnapshotDeletesRuntimeOnlyCatalogPathsWhenSnapshotFails(t *testing.T) {
	ws := newFakeWorkspace()
	if err := ws.Put(context.Background(), "erin", "", "session-1", ".venv/pyvenv.cfg", strings.NewReader("home = /usr/bin"), 15, ""); err != nil {
		t.Fatal(err)
	}
	lp := NewLifecyclePool(newFakePool(), 0, 0)
	lp.SetWorkspace(ws)

	result := lp.syncSnapshot(context.Background(), sandboxScope{agentID: "erin", sessionID: "session-1"}, &failingSnapshotter{}, "post-exec", false)
	if result.Err == nil {
		t.Fatalf("expected snapshot error")
	}
	if _, err := ws.Get(context.Background(), "erin", "", "session-1", ".venv/pyvenv.cfg"); err == nil {
		t.Fatalf("runtime-only catalog path was not deleted before snapshot failure")
	}
	if result.Deleted != 1 {
		t.Fatalf("deleted = %d, want 1", result.Deleted)
	}
}

func TestLazyExecPostExecSyncUsesIndependentContext(t *testing.T) {
	ws := newFakeWorkspace()
	pool := &singleExecutorPool{
		ex: &contextCheckingSnapshotter{
			files: map[string][]byte{
				"visible.txt": []byte("visible"),
			},
		},
	}
	lp := NewLifecyclePool(pool, 0, 0)
	lp.SetWorkspace(ws)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ex, err := lp.Get(context.Background(), "erin", "", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ex.Exec(ctx, "python generate.py", time.Second); err != nil {
		t.Fatal(err)
	}

	rc, err := ws.Get(context.Background(), "erin", "", "session-1", "visible.txt")
	if err != nil {
		t.Fatalf("post-exec sync reused canceled tool context: %v", err)
	}
	rc.Close()
}

type failingSnapshotter struct {
	fakeExecutor
}

func (failingSnapshotter) SnapshotWorkspace(ctx context.Context) (map[string][]byte, error) {
	return nil, errors.New("snapshot failed")
}

type contextCheckingSnapshotter struct {
	fakeExecutor
	files map[string][]byte
}

func (s *contextCheckingSnapshotter) SnapshotWorkspace(ctx context.Context) (map[string][]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(s.files))
	for k, v := range s.files {
		out[k] = v
	}
	return out, nil
}

type singleExecutorPool struct {
	ex Executor
}

func (p *singleExecutorPool) Get(ctx context.Context, agentID, projectID, sessionID string) (Executor, error) {
	return p.ex, nil
}

func (p *singleExecutorPool) Release(agentID, projectID, sessionID string) error {
	return nil
}

func (p *singleExecutorPool) CloseAll() {}

func (p *singleExecutorPool) Backend() string {
	return "fake"
}
