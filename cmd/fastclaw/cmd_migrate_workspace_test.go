package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestRunWorkspaceStoreMigrationCopiesCatalogToDirectFS(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	dbPath := filepath.Join(home, "fastclaw.db")
	db, err := store.NewDBStore("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	source, err := workspace.NewRuntime(db, workspace.NewLocalBlobStore(filepath.Join(home, "blobs")), filepath.Join(home, "materialized"))
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	if _, err := source.Files.Upload(ctx, workspace.ScopeRef{
		Kind:      workspace.ScopeKindProjectSession,
		AgentID:   "agt",
		ProjectID: "proj",
		SessionID: "api-key-session",
	}, "report.txt", []byte("hello"), "text/plain"); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	source.Close()

	directRoot := filepath.Join(home, "workspace")
	env := &config.EnvConfig{
		Storage: config.EnvStorage{
			Type:        "sqlite",
			DSN:         "file:" + dbPath,
			AutoMigrate: false,
		},
	}
	if err := runWorkspaceStoreMigration(ctx, env, home, workspaceMigrationOptions{
		Root:    directRoot,
		Execute: true,
	}); err != nil {
		t.Fatalf("runWorkspaceStoreMigration: %v", err)
	}
	target, err := workspace.NewDirectFSStore(directRoot)
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	got := readCmdStoreObject(t, ctx, target, "agt", "proj", "api-key-session", "report.txt")
	if got != "hello" {
		t.Fatalf("directfs file = %q, want hello", got)
	}
}

func TestRunWorkspaceStoreMigrationRequiresRoot(t *testing.T) {
	err := runWorkspaceStoreMigration(context.Background(), &config.EnvConfig{}, t.TempDir(), workspaceMigrationOptions{})
	if err == nil {
		t.Fatal("runWorkspaceStoreMigration should require directfs root")
	}
}

func TestRunWorkspaceStoreMigrationDryRunDoesNotCreateDirectFSRoot(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	dbPath := filepath.Join(home, "fastclaw.db")
	db, err := store.NewDBStore("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	directRoot := filepath.Join(home, "workspace")
	env := &config.EnvConfig{
		Storage: config.EnvStorage{
			Type:        "sqlite",
			DSN:         "file:" + dbPath,
			AutoMigrate: false,
		},
	}
	if err := runWorkspaceStoreMigration(ctx, env, home, workspaceMigrationOptions{
		Root: directRoot,
	}); err != nil {
		t.Fatalf("dry run workspace migration: %v", err)
	}
	if _, err := os.Stat(directRoot); !os.IsNotExist(err) {
		t.Fatalf("dry run created directfs root or returned unexpected stat err: %v", err)
	}
}

func readCmdStoreObject(t *testing.T, ctx context.Context, ws workspace.Store, agentID, projectID, sessionID, path string) string {
	t.Helper()
	rc, err := ws.Get(ctx, agentID, projectID, sessionID, path)
	if err != nil {
		t.Fatalf("Get(%s): %v", path, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll(%s): %v", path, err)
	}
	return string(data)
}
