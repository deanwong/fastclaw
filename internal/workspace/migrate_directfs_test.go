package workspace

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateCatalogToStoreCopiesActiveFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	source, err := NewRuntime(db, NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(source.Close)

	uploadCatalogFile(t, ctx, source.Files, ScopeRef{Kind: ScopeKindSession, AgentID: "agt", SessionID: "loose-session"}, "loose.txt", "loose")
	uploadCatalogFile(t, ctx, source.Files, ScopeRef{Kind: ScopeKindProjectRoot, AgentID: "agt", ProjectID: "proj"}, "shared.txt", "root")
	uploadCatalogFile(t, ctx, source.Files, ScopeRef{Kind: ScopeKindProjectSession, AgentID: "agt", ProjectID: "proj", SessionID: "api-key-session"}, "note.txt", "session")
	uploadCatalogFile(t, ctx, source.Files, ScopeRef{Kind: ScopeKindProjectSession, AgentID: "agt", ProjectID: "proj", SessionID: "api-key-session"}, "shared.txt", "session-wins")
	uploadCatalogFile(t, ctx, source.Files, ScopeRef{Kind: ScopeKindAgentRoot, AgentID: "_global"}, "skill-bundles/demo/manifest.json", "skill")

	target, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	dry, err := MigrateCatalogToStore(ctx, source.Files, target, CatalogToStoreMigrationOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry run migrate: %v", err)
	}
	if dry.Scanned != 5 || dry.Copied != 0 || dry.Skipped != 5 {
		t.Fatalf("dry report = %+v, want scanned 5 copied 0 skipped 5", dry)
	}
	if _, err := target.Get(ctx, "agt", "", "loose-session", "loose.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dry run target get err = %v, want ErrNotFound", err)
	}

	report, err := MigrateCatalogToStore(ctx, source.Files, target, CatalogToStoreMigrationOptions{})
	if err != nil {
		t.Fatalf("execute migrate: %v", err)
	}
	if report.Scanned != 5 || report.Copied != 5 || report.Skipped != 0 {
		t.Fatalf("execute report = %+v, want scanned 5 copied 5 skipped 0", report)
	}
	if got := readStoreObject(t, ctx, target, "agt", "", "loose-session", "loose.txt"); got != "loose" {
		t.Fatalf("loose target = %q", got)
	}
	if got := readStoreObject(t, ctx, target, "agt", "proj", "api-key-session", "note.txt"); got != "session" {
		t.Fatalf("project session target = %q", got)
	}
	if got := readStoreObject(t, ctx, target, "agt", "proj", "", "shared.txt"); got != "root" {
		t.Fatalf("project root target = %q", got)
	}
	if got := readStoreObject(t, ctx, target, "agt", "proj", "api-key-session", "shared.txt"); got != "session-wins" {
		t.Fatalf("project session overlay target = %q", got)
	}
	if got := readStoreObject(t, ctx, target, "agt", "proj", "api-key-session", "api-key-session/shared.txt"); got != "session-wins" {
		t.Fatalf("project session exact target = %q", got)
	}
	if got := readStoreObject(t, ctx, target, "_global", "", "", "skill-bundles/demo/manifest.json"); got != "skill" {
		t.Fatalf("global skill target = %q", got)
	}

	rerun, err := MigrateCatalogToStore(ctx, source.Files, target, CatalogToStoreMigrationOptions{})
	if err != nil {
		t.Fatalf("rerun migrate: %v", err)
	}
	if rerun.Copied != 0 || rerun.Skipped != 5 {
		t.Fatalf("rerun report = %+v, want copied 0 skipped 5", rerun)
	}
}

func TestMigrateCatalogToStoreConflictRequiresOverwrite(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	source, err := NewRuntime(db, NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	t.Cleanup(source.Close)
	uploadCatalogFile(t, ctx, source.Files, ScopeRef{Kind: ScopeKindSession, AgentID: "agt", SessionID: "s-1"}, "note.txt", "source")

	target, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	if err := target.Put(ctx, "agt", "", "s-1", "note.txt", strings.NewReader("target"), 6, "text/plain"); err != nil {
		t.Fatalf("seed target: %v", err)
	}
	report, err := MigrateCatalogToStore(ctx, source.Files, target, CatalogToStoreMigrationOptions{})
	if err == nil {
		t.Fatal("migrate should fail on conflicting target")
	}
	if report.Conflicts != 1 || report.Copied != 0 {
		t.Fatalf("conflict report = %+v, want one conflict and no copies", report)
	}
	if got := readStoreObject(t, ctx, target, "agt", "", "s-1", "note.txt"); got != "target" {
		t.Fatalf("target changed without overwrite: %q", got)
	}
	report, err = MigrateCatalogToStore(ctx, source.Files, target, CatalogToStoreMigrationOptions{Overwrite: true})
	if err != nil {
		t.Fatalf("overwrite migrate: %v", err)
	}
	if report.Copied != 1 || report.Conflicts != 0 {
		t.Fatalf("overwrite report = %+v, want copied 1", report)
	}
	if got := readStoreObject(t, ctx, target, "agt", "", "s-1", "note.txt"); got != "source" {
		t.Fatalf("target after overwrite = %q", got)
	}
}

func uploadCatalogFile(t *testing.T, ctx context.Context, files *FileService, scope ScopeRef, path, body string) {
	t.Helper()
	if _, err := files.Upload(ctx, scope, path, []byte(body), "text/plain"); err != nil {
		t.Fatalf("Upload(%s): %v", path, err)
	}
}
