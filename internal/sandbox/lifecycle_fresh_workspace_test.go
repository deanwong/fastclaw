package sandbox

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestLifecycle_SyncSnapshotDoesNotDeleteFreshWorkspaceFile(t *testing.T) {
	ws := newFakeWorkspace()
	pool := newSnappingPool(map[string][]byte{
		"existing.txt": []byte("old"),
	})

	lp := NewLifecyclePool(pool, 0, 0)
	lp.SetWorkspace(ws)

	ex, _ := lp.Get(context.Background(), "erin", "", "session-1")
	if _, err := ex.Exec(context.Background(), "python generate.py", time.Second); err != nil {
		t.Fatal(err)
	}

	const filename = "test.md"
	if err := ws.Put(context.Background(), "erin", "", "session-1", filename, bytes.NewReader([]byte("hello")), 5, "text/markdown"); err != nil {
		t.Fatal(err)
	}
	if _, err := ex.Exec(context.Background(), "python another_step.py", time.Second); err != nil {
		t.Fatal(err)
	}

	rc, err := ws.Get(context.Background(), "erin", "", "session-1", filename)
	if err != nil {
		t.Fatalf("fresh workspace file was deleted by sandbox snapshot sync: %v", err)
	}
	rc.Close()
}
