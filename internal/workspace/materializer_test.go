package workspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestMaterializer_RehydratesFromSnapshotWhenLocalTreeMissing(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	blobRoot := filepath.Join(root, "blobs")
	matRoot := filepath.Join(root, "materialized")
	blobStore := NewLocalBlobStore(blobRoot)
	st := openTestCatalogStore(t, root)
	files := NewFileService(st, blobStore)
	view := ViewRef{Kind: ViewKindSession, AgentID: "agt", SessionID: "sess"}

	if _, err := files.Upload(ctx, scopeForIDs("agt", "", "sess"), "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	mat := NewMaterializer(matRoot, files)
	dir, rev, err := mat.Materialize(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if rev < 0 {
		t.Fatalf("expected non-negative revision, got %d", rev)
	}
	if _, err := os.Stat(filepath.Join(dir, "note.txt")); err != nil {
		t.Fatalf("expected materialized file: %v", err)
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(blobRoot, "agt")); err != nil {
		t.Fatal(err)
	}

	dir2, rev2, err := mat.Materialize(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if rev2 != rev {
		t.Fatalf("expected same revision from snapshot, got %d want %d", rev2, rev)
	}
	data, err := os.ReadFile(filepath.Join(dir2, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte("v1")) {
		t.Fatalf("unexpected materialized contents: %q", string(data))
	}
}

func TestMaterializer_RebuildsIncompleteLocalTree(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	blobStore := NewLocalBlobStore(filepath.Join(root, "blobs"))
	st := openTestCatalogStore(t, root)
	files := NewFileService(st, blobStore)
	view := ViewRef{Kind: ViewKindSession, AgentID: "agt", SessionID: "sess"}
	if _, err := files.Upload(ctx, scopeForIDs("agt", "", "sess"), "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	mat := NewMaterializer(filepath.Join(root, "materialized"), files)
	revision, err := mat.currentRevision(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	incompleteRoot := materializedRoot(mat.root, view, revision)
	if err := os.MkdirAll(incompleteRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	dir, _, err := mat.Materialize(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "v1" {
		t.Fatalf("unexpected materialized content %q", string(data))
	}
	if !mat.materializedReady(dir) {
		t.Fatalf("expected materialized ready marker")
	}
}

func TestRuntime_AsyncSnapshotWorkerBuildsSnapshot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.NewDBStore("sqlite", "file:"+filepath.Join(root, "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(st, NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if err := rt.Store.Put(ctx, "agt", "proj", "sess", "sess/note.txt", bytes.NewReader([]byte("hello")), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	view := ViewRef{Kind: ViewKindProjectTree, AgentID: "agt", ProjectID: "proj", SessionID: "sess"}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := rt.Files.catalog.latestSnapshot(ctx, view)
		if err == nil && snap != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected async snapshot rebuild for %+v", view)
}

func TestMaterializer_PrunesOldSnapshots(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	blobStore := NewLocalBlobStore(filepath.Join(root, "blobs"))
	files := NewFileService(st, blobStore)
	mat := NewMaterializer(filepath.Join(root, "materialized"), files)
	view := ViewRef{Kind: ViewKindSession, AgentID: "agt", SessionID: "sess"}
	for i := int64(1); i <= int64(retainSnapshotsPerView+2); i++ {
		key := snapshotStorageKey(view, i)
		if _, err := blobStore.PutBlob(ctx, key, bytes.NewReader([]byte{byte('a' + i)}), 1, "application/gzip"); err != nil {
			t.Fatal(err)
		}
		if err := st.upsertSnapshot(ctx, view, i, key, 1); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(materializedRoot(mat.root, view, i), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := mat.pruneOldArtifacts(ctx, view, retainSnapshotsPerView); err != nil {
		t.Fatal(err)
	}

	snaps, err := st.listSnapshots(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != retainSnapshotsPerView {
		t.Fatalf("expected %d snapshots after prune, got %d", retainSnapshotsPerView, len(snaps))
	}
	for _, snap := range snaps {
		if _, err := blobStore.StatBlob(ctx, snap.StorageKey); err != nil {
			t.Fatalf("expected retained snapshot blob %q: %v", snap.StorageKey, err)
		}
	}
	for _, oldRevision := range []int64{1, 2} {
		if _, err := blobStore.StatBlob(ctx, snapshotStorageKey(view, oldRevision)); err == nil {
			t.Fatalf("expected old snapshot blob for revision %d to be pruned", oldRevision)
		}
		if _, err := os.Stat(materializedRoot(mat.root, view, oldRevision)); !os.IsNotExist(err) {
			t.Fatalf("expected old materialized root for revision %d to be pruned", oldRevision)
		}
	}
}

func openTestCatalogStore(t *testing.T, dir string) *CatalogStore {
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
	cat, err := NewCatalogStore(st)
	if err != nil {
		t.Fatalf("open catalog: %v", err)
	}
	return cat
}
