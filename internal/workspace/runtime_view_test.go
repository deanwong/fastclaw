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

	directRoot := filepath.Join(root, "directfs")
	directRT, err := NewRuntimeFromConfig(ctx, db, config.WorkspaceStoreCfg{Type: "directfs", Root: directRoot}, config.ObjectStoreCfg{}, root)
	if err != nil {
		t.Fatalf("NewRuntimeFromConfig(directfs): %v", err)
	}
	if directRT.Backend == nil || directRT.Backend.BackendName() != "directfs" {
		t.Fatalf("unexpected directfs backend: %#v", directRT.Backend)
	}
	if directRT.Files != nil || directRT.Materializer != nil {
		t.Fatalf("directfs should not construct catalog runtime components: files=%#v materializer=%#v", directRT.Files, directRT.Materializer)
	}
	directRT.Close()

	defaultDirectRT, err := NewRuntimeFromConfig(ctx, db, config.WorkspaceStoreCfg{}, config.ObjectStoreCfg{}, root)
	if err != nil {
		t.Fatalf("NewRuntimeFromConfig(default directfs): %v", err)
	}
	if defaultDirectRT.Backend == nil || defaultDirectRT.Backend.BackendName() != "directfs" {
		t.Fatalf("default backend = %#v, want directfs", defaultDirectRT.Backend)
	}
	if _, err := os.Stat(filepath.Join(root, "workspace-store")); err != nil {
		t.Fatalf("default directfs root not created: %v", err)
	}
	defaultDirectRT.Close()
}

func TestDirectFSRuntimeViewReturnsDirectView(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	ws, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	if err := ws.Put(ctx, "agt", "proj", "chat-existing", "note.txt", strings.NewReader("v1"), 2, "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	view := ViewRef{Kind: ViewKindProjectTree, AgentID: "agt", ProjectID: "proj", SessionID: "chat-existing"}
	rv, err := ws.RuntimeView(ctx, view)
	if err != nil {
		t.Fatalf("RuntimeView: %v", err)
	}
	if rv.Mode != RuntimeViewDirect {
		t.Fatalf("RuntimeView mode = %q want %q", rv.Mode, RuntimeViewDirect)
	}
	if rv.Workdir != "chat-existing" {
		t.Fatalf("RuntimeView workdir = %q want chat-existing", rv.Workdir)
	}
	if _, err := os.Stat(filepath.Join(rv.Root, "chat-existing", "note.txt")); err != nil {
		t.Fatalf("direct project session file missing: %v", err)
	}
	if rv.Revision == 0 {
		t.Fatalf("RuntimeView revision = 0, want opaque non-zero token")
	}
}

func TestDirectFSRuntimeViewUsesEncodedWorkdir(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	ws, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	sessionID := "chat/中文"
	if err := ws.Put(ctx, "agt", "proj", sessionID, "note.txt", strings.NewReader("v1"), 2, "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	view := ViewRef{Kind: ViewKindProjectTree, AgentID: "agt", ProjectID: "proj", SessionID: sessionID}
	rv, err := ws.RuntimeView(ctx, view)
	if err != nil {
		t.Fatalf("RuntimeView: %v", err)
	}
	wantWorkdir := directFSEncodeSegment(sessionID)
	if rv.Workdir != wantWorkdir {
		t.Fatalf("RuntimeView workdir = %q want encoded %q", rv.Workdir, wantWorkdir)
	}
	if _, err := os.Stat(filepath.Join(rv.Root, wantWorkdir, "note.txt")); err != nil {
		t.Fatalf("direct encoded project session file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rv.Root, sessionID, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("raw session path stat err = %v, want not exist", err)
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
