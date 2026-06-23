package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestMigrationStorageConfigIgnoresAutoMigrate(t *testing.T) {
	cfg := migrationStorageConfig(&config.EnvConfig{
		Storage: config.EnvStorage{
			Type:        "postgres",
			DSN:         "postgres://user:pass@example/db",
			AutoMigrate: true,
		},
	})
	if cfg.Type != store.StoragePostgres {
		t.Fatalf("type=%q want postgres", cfg.Type)
	}
	if cfg.DSN != "postgres://user:pass@example/db" {
		t.Fatalf("dsn=%q", cfg.DSN)
	}
	if cfg.AutoMigrate {
		t.Fatalf("migration command must not inherit AutoMigrate=true")
	}
}

func TestRunDBMigrationRunsWithAutoMigrateFalse(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "fastclaw.db")
	env := &config.EnvConfig{
		Storage: config.EnvStorage{
			Type:        "sqlite",
			DSN:         "file:" + dbPath,
			AutoMigrate: false,
		},
	}
	if err := runDBMigration(context.Background(), env, home); err != nil {
		t.Fatalf("runDBMigration: %v", err)
	}

	db, err := store.NewDBStore("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	defer db.Close()
	if _, err := db.CountUsers(context.Background()); err != nil {
		t.Fatalf("migrated schema should support users table: %v", err)
	}
}
