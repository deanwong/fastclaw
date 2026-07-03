package workspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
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

func TestMaterializer_ConcurrentMaterializeUsesUniqueTempRoots(t *testing.T) {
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

	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := mat.Materialize(ctx, view)
			errCh <- err
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent materialize failed: %v", err)
		}
	}

	pattern := filepath.Join(filepath.Dir(materializedRoot(mat.root, view, 1)), "*.tmp.*")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("expected temp roots cleaned up, found %v", matches)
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
	catalog, err := NewCatalogStore(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Store.Put(ctx, "agt", "proj", "sess", "sess/note.txt", bytes.NewReader([]byte("hello")), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	view := ViewRef{Kind: ViewKindProjectTree, AgentID: "agt", ProjectID: "proj", SessionID: "sess"}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := catalog.latestSnapshot(ctx, view)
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
		if err := mat.markMaterializedReady(materializedRoot(mat.root, view, i)); err != nil {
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

func TestMaterializer_PruneSkipsNotReadyMaterializedRoot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	blobStore := NewLocalBlobStore(filepath.Join(root, "blobs"))
	files := NewFileService(st, blobStore)
	mat := NewMaterializer(filepath.Join(root, "materialized"), files)
	view := ViewRef{Kind: ViewKindSession, AgentID: "agt", SessionID: "sess"}

	for i := int64(1); i <= 2; i++ {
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
	if err := mat.markMaterializedReady(materializedRoot(mat.root, view, 2)); err != nil {
		t.Fatal(err)
	}

	if err := mat.pruneOldArtifacts(ctx, view, 1); err != nil {
		t.Fatal(err)
	}

	if _, err := blobStore.StatBlob(ctx, snapshotStorageKey(view, 1)); err != nil {
		t.Fatalf("not-ready snapshot blob should not be pruned: %v", err)
	}
	if _, err := os.Stat(materializedRoot(mat.root, view, 1)); err != nil {
		t.Fatalf("not-ready materialized root should remain: %v", err)
	}
}

func TestFileService_CurrentViewRevision_ProjectTreeSessionUsesProjectTreeHead(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	blobStore := NewLocalBlobStore(filepath.Join(root, "blobs"))
	files := NewFileService(st, blobStore)

	if _, err := files.Upload(ctx, scopeForIDs("agt", "proj", "sess"), "note.txt", []byte("one"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Upload(ctx, scopeForIDs("agt", "proj", ""), "shared.txt", []byte("two"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	rev, err := files.CurrentViewRevision(ctx, ViewRef{
		Kind:      ViewKindProjectTree,
		AgentID:   "agt",
		ProjectID: "proj",
		SessionID: "sess",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rev.Kind != ViewKindProjectTree {
		t.Fatalf("unexpected view kind %q", rev.Kind)
	}
}

func TestFileService_CurrentViewRevision_TracksDeleteOnlyAdvance(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	blobStore := NewLocalBlobStore(filepath.Join(root, "blobs"))
	files := NewFileService(st, blobStore)

	file, err := files.Upload(ctx, scopeForIDs("agt", "", "sess"), "note.txt", []byte("one"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := st.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM workspace_scope_heads WHERE scope_kind = ? AND agent_id = ? AND project_id = ? AND session_id = ?`,
		string(ScopeKindSession), "agt", "", "sess",
	).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("expected one session head row after upload, got %d", rows)
	}
	beforeDelete, err := files.CurrentViewRevision(ctx, ViewRef{
		Kind:      ViewKindSession,
		AgentID:   "agt",
		SessionID: "sess",
	})
	if err != nil {
		t.Fatal(err)
	}
	headBeforeDelete, err := files.Head(ctx, ScopeRef{
		Kind:      ScopeKindSession,
		AgentID:   "agt",
		SessionID: "sess",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := files.DeleteFile(ctx, file.ID); err != nil {
		t.Fatal(err)
	}
	afterDelete, err := files.CurrentViewRevision(ctx, ViewRef{
		Kind:      ViewKindSession,
		AgentID:   "agt",
		SessionID: "sess",
	})
	if err != nil {
		t.Fatal(err)
	}
	headAfterDelete, err := files.Head(ctx, ScopeRef{
		Kind:      ScopeKindSession,
		AgentID:   "agt",
		SessionID: "sess",
	})
	if err != nil {
		t.Fatal(err)
	}
	if afterDelete.Revision <= beforeDelete.Revision {
		t.Fatalf("delete should advance revision: before=%d after=%d head_before=%d head_after=%d", beforeDelete.Revision, afterDelete.Revision, headBeforeDelete.Revision, headAfterDelete.Revision)
	}
}

func TestCatalogStore_IncrementHeadUpdateArgsMatchDialectPlaceholders(t *testing.T) {
	scope := ScopeRef{Kind: ScopeKindSession, AgentID: "agt", ProjectID: "proj", SessionID: "sess"}
	now := time.Unix(1, 0).UTC()

	_, pgArgs := (&CatalogStore{dialect: "postgres"}).incrementHeadUpdate(scope, now)
	if len(pgArgs) != 5 {
		t.Fatalf("postgres args len = %d, want 5", len(pgArgs))
	}
	if pgArgs[0] != string(scope.Kind) || pgArgs[1] != scope.AgentID || pgArgs[2] != scope.ProjectID || pgArgs[3] != scope.SessionID || pgArgs[4] != now {
		t.Fatalf("postgres args order = %#v", pgArgs)
	}

	_, sqliteArgs := (&CatalogStore{dialect: "sqlite"}).incrementHeadUpdate(scope, now)
	if len(sqliteArgs) != 5 {
		t.Fatalf("sqlite args len = %d, want 5", len(sqliteArgs))
	}
	if sqliteArgs[0] != now || sqliteArgs[1] != string(scope.Kind) || sqliteArgs[2] != scope.AgentID || sqliteArgs[3] != scope.ProjectID || sqliteArgs[4] != scope.SessionID {
		t.Fatalf("sqlite args order = %#v", sqliteArgs)
	}
}

func TestMaterializer_PruneSkipsOnNonMasterNode(t *testing.T) {
	t.Setenv(envFastclawNodeID, "node-b")
	t.Setenv(envFastclawMasterNode, "node-a")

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
	}

	worker := newSnapshotWorker(mat)
	t.Cleanup(worker.Close)
	worker.Enqueue(view)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snaps, err := st.listSnapshots(ctx, view)
		if err == nil && len(snaps) == retainSnapshotsPerView+2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	snaps, err := st.listSnapshots(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != retainSnapshotsPerView+2 {
		t.Fatalf("expected snapshots to remain unpruned on non-master node, got %d", len(snaps))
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
