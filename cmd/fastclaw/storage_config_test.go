package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestCLIStorageConfigHonorsAutoMigrateFalseWithDefaultSQLite(t *testing.T) {
	cfg := cliStorageConfig(&config.EnvConfig{
		Storage: config.EnvStorage{
			AutoMigrate: false,
		},
	})

	if cfg.Type != store.StorageSQLite {
		t.Fatalf("type=%q want sqlite", cfg.Type)
	}
	if cfg.AutoMigrate {
		t.Fatal("AutoMigrate should remain false")
	}
}

func TestConfigGetDoesNotAutoMigrateWhenDisabled(t *testing.T) {
	home := t.TempDir()
	dbPath := home + "/fastclaw.db"
	t.Setenv("FASTCLAW_HOME", home)
	t.Setenv("FASTCLAW_ENV_FILE", home+"/missing.env")
	t.Setenv("FASTCLAW_STORAGE_TYPE", "sqlite")
	t.Setenv("FASTCLAW_STORAGE_DSN", "file:"+dbPath)
	t.Setenv("FASTCLAW_STORAGE_AUTO_MIGRATE", "false")

	cmd := configGetCmd()
	cmd.SilenceUsage = true
	cmd.SetErr(io.Discard)
	cmd.SetArgs(nil)
	err := cmd.Execute()
	if err == nil {
		t.Fatal("config get should fail on an unmigrated database")
	}
	if !strings.Contains(err.Error(), "configs") {
		t.Fatalf("error %q should mention missing configs table", err)
	}

	db, openErr := store.NewDBStore("sqlite", "file:"+dbPath)
	if openErr != nil {
		t.Fatalf("open db: %v", openErr)
	}
	defer db.Close()
	exists, existsErr := sqliteTableExists(db, "users")
	if existsErr != nil {
		t.Fatalf("check users table: %v", existsErr)
	}
	if exists {
		t.Fatal("users table exists; config command ran migrations despite AutoMigrate=false")
	}
}

func TestSkillListDoesNotCreateDatabaseWhenAutoMigrateDisabled(t *testing.T) {
	home := t.TempDir()
	dbPath := home + "/fastclaw.db"
	t.Setenv("FASTCLAW_HOME", home)
	t.Setenv("FASTCLAW_ENV_FILE", home+"/missing.env")
	t.Setenv("FASTCLAW_STORAGE_TYPE", "sqlite")
	t.Setenv("FASTCLAW_STORAGE_DSN", "file:"+dbPath)
	t.Setenv("FASTCLAW_STORAGE_AUTO_MIGRATE", "false")

	cmd := skillListCmd()
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("skill list: %v", err)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("db file stat err=%v; skill list should not open storage", err)
	}
}

func sqliteTableExists(db *store.DBStore, name string) (bool, error) {
	var count int
	err := db.DB().QueryRowContext(
		context.Background(),
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?",
		name,
	).Scan(&count)
	return count > 0, err
}
