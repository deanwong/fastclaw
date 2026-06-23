package gateway

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestStorageConfigFromEnvDefaultsNilToMigratingSQLite(t *testing.T) {
	cfg := storageConfigFromEnv(nil)

	if cfg.Type != store.StorageSQLite {
		t.Fatalf("type=%q want sqlite", cfg.Type)
	}
	if !cfg.AutoMigrate {
		t.Fatal("nil env should keep fresh-install auto migration")
	}
}

func TestStorageConfigFromEnvHonorsAutoMigrateFalseWithDefaultSQLite(t *testing.T) {
	cfg := storageConfigFromEnv(&config.EnvConfig{
		Storage: config.EnvStorage{
			DSN:         "file:/tmp/fastclaw.db",
			AutoMigrate: false,
		},
	})

	if cfg.Type != store.StorageSQLite {
		t.Fatalf("type=%q want sqlite", cfg.Type)
	}
	if cfg.DSN != "file:/tmp/fastclaw.db" {
		t.Fatalf("dsn=%q", cfg.DSN)
	}
	if cfg.AutoMigrate {
		t.Fatal("AutoMigrate should remain false")
	}
}
