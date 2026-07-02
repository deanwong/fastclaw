package workspace

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestDirectFSStoreDoesNotUseWorkspaceCatalogTables(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	rt, err := NewRuntimeFromConfig(ctx, db, config.WorkspaceStoreCfg{
		Type: "directfs",
		Root: filepath.Join(root, "directfs"),
	}, config.ObjectStoreCfg{}, root)
	if err != nil {
		t.Fatalf("NewRuntimeFromConfig(directfs): %v", err)
	}
	t.Cleanup(rt.Close)

	if err := rt.Store.Put(ctx, "agt", "p-1", "api-key-session", "notes/中文.txt", strings.NewReader("direct"), 6, "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := readStoreObject(t, ctx, rt.Store, "agt", "p-1", "api-key-session", "notes/中文.txt"); got != "direct" {
		t.Fatalf("directfs get = %q, want direct", got)
	}
	for _, table := range []string{
		"workspace_files",
		"workspace_blobs",
		"workspace_scope_heads",
		"workspace_scope_events",
		"workspace_snapshots",
	} {
		var count int
		if err := db.DB().QueryRowContext(ctx, "select count(*) from "+table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("%s row count = %d, want 0 for directfs", table, count)
		}
	}
}

func TestDirectFSStoreLocalScopeDirReturnsAuthoritativeRoot(t *testing.T) {
	root := t.TempDir()
	ws, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}

	got, ok := ws.LocalScopeDir("agt", "", "")
	if !ok {
		t.Fatal("LocalScopeDir returned ok=false")
	}
	want := filepath.Join(root, "directfs", "agents", "agt")
	if got != want {
		t.Fatalf("LocalScopeDir = %q, want %q", got, want)
	}
}

func TestDirectFSSegmentEncodingKeepsUnsafeIDsIsolated(t *testing.T) {
	ctx := context.Background()
	ws, err := NewDirectFSStore(filepath.Join(t.TempDir(), "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	if err := ws.Put(ctx, "agent/one", "", "session/one", "a.txt", strings.NewReader("one"), 3, "text/plain"); err != nil {
		t.Fatalf("Put unsafe owner/session one: %v", err)
	}
	if err := ws.Put(ctx, "agent", "one", "session", "a.txt", strings.NewReader("two"), 3, "text/plain"); err != nil {
		t.Fatalf("Put unsafe owner/session two: %v", err)
	}
	if got := readStoreObject(t, ctx, ws, "agent/one", "", "session/one", "a.txt"); got != "one" {
		t.Fatalf("unsafe encoded object one = %q", got)
	}
	if got := readStoreObject(t, ctx, ws, "agent", "one", "session", "a.txt"); got != "two" {
		t.Fatalf("unsafe encoded object two = %q", got)
	}
}

func TestDirectFSRejectsMissingParentUnderSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink behavior differs on windows")
	}
	ctx := context.Background()
	root := t.TempDir()
	ws, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	scopeRoot, err := ws.scopeRoot("agt", "", "s-1")
	if err != nil {
		t.Fatalf("scopeRoot: %v", err)
	}
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	if err := os.MkdirAll(scopeRoot, 0o755); err != nil {
		t.Fatalf("mkdir scope: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(scopeRoot, "link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	err = ws.Put(ctx, "agt", "", "s-1", "link/new/file.txt", strings.NewReader("escape"), int64(len("escape")), "text/plain")
	if err == nil {
		t.Fatalf("Put through symlink parent succeeded, want escape error")
	}
	if _, statErr := os.Stat(filepath.Join(outside, "new", "file.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("outside file stat err = %v, want not exist", statErr)
	}
}
