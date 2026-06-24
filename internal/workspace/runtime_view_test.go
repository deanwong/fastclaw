package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestCatalogBackedStoreRuntimeViewReturnsMaterializedView(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	rt, err := NewRuntime(db, NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(rt.Close)

	if _, err := rt.Files.Upload(ctx, ScopeRef{Kind: ScopeKindProjectSession, AgentID: "agt", ProjectID: "proj", SessionID: "sess"}, "note.txt", []byte("v1"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	view := ViewRef{Kind: ViewKindProjectTree, AgentID: "agt", ProjectID: "proj", SessionID: "sess"}
	rv, err := rt.Backend.RuntimeView(ctx, view)
	if err != nil {
		t.Fatalf("RuntimeView: %v", err)
	}
	if rv.Mode != RuntimeViewMaterialized {
		t.Fatalf("RuntimeView mode = %q want %q", rv.Mode, RuntimeViewMaterialized)
	}
	if rv.Workdir != "sess" {
		t.Fatalf("RuntimeView workdir = %q want sess", rv.Workdir)
	}
	if rv.Revision <= 0 {
		t.Fatalf("RuntimeView revision = %d want positive", rv.Revision)
	}
	if _, err := os.Stat(filepath.Join(rv.Root, "sess", "note.txt")); err != nil {
		t.Fatalf("materialized project session file missing: %v", err)
	}
}

func TestNewRuntimeFromConfigPhase1StoreSelection(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)

	rt, err := NewRuntimeFromConfig(ctx, db, config.WorkspaceStoreCfg{Type: "catalog"}, config.ObjectStoreCfg{}, root)
	if err != nil {
		t.Fatalf("NewRuntimeFromConfig(catalog): %v", err)
	}
	if rt.Backend == nil || rt.Backend.BackendName() != "catalog" {
		t.Fatalf("unexpected backend: %#v", rt.Backend)
	}
	rt.Close()

	_, err = NewRuntimeFromConfig(ctx, db, config.WorkspaceStoreCfg{Type: "directfs"}, config.ObjectStoreCfg{}, root)
	if err == nil || !strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("NewRuntimeFromConfig(directfs) error = %v, want not implemented", err)
	}
}

func openRuntimeTestDB(t *testing.T, dir string) *store.DBStore {
	t.Helper()
	db, err := store.NewDBStore("sqlite", "file:"+filepath.Join(dir, "runtime.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	return db
}
