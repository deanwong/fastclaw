package gateway

import (
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func storageConfigFromEnv(env *config.EnvConfig) *store.StorageConfig {
	cfg := &store.StorageConfig{
		Type:        store.StorageSQLite,
		AutoMigrate: true,
	}
	if env == nil {
		return cfg
	}
	if env.Storage.Type != "" {
		cfg.Type = store.StorageType(env.Storage.Type)
	}
	cfg.DSN = env.Storage.DSN
	cfg.AutoMigrate = env.Storage.AutoMigrate
	return cfg
}
