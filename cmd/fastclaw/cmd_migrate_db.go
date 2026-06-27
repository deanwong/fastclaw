package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func migrateDBCmd() *cobra.Command {
	var verbose bool
	cmd := &cobra.Command{
		Use:   "migrate-db",
		Short: "Run database schema migrations and exit",
		Long: `Run FastClaw database schema migrations using the same .env and
FASTCLAW_STORAGE_* environment variables as the gateway.

This command intentionally ignores FASTCLAW_STORAGE_AUTO_MIGRATE: it always
runs migrations once, then exits. Use it in production deployments where the
gateway starts with FASTCLAW_STORAGE_AUTO_MIGRATE=false.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if verbose {
				slog.SetLogLoggerLevel(slog.LevelDebug)
			}
			env := config.LoadEnv()
			sqliteDir, err := config.SQLiteDir()
			if err != nil {
				return err
			}
			return runDBMigration(cmd.Context(), env, sqliteDir)
		},
	}
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Verbose (debug) logging")
	return cmd
}

func runDBMigration(ctx context.Context, env *config.EnvConfig, sqliteDir string) error {
	cfg := migrationStorageConfig(env)
	st, err := store.New(cfg, sqliteDir)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()
	db, ok := st.(*store.DBStore)
	if !ok {
		return fmt.Errorf("expected *store.DBStore backend, got %T", st)
	}
	fmt.Printf("Running database migrations (type=%s)\n", cfg.Type)
	if err := db.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	fmt.Println("Database migration complete")
	return nil
}

func migrationStorageConfig(env *config.EnvConfig) *store.StorageConfig {
	cfg := &store.StorageConfig{
		Type:        store.StorageSQLite,
		AutoMigrate: false,
	}
	if env == nil {
		return cfg
	}
	if env.Storage.Type != "" {
		cfg.Type = store.StorageType(env.Storage.Type)
	}
	cfg.DSN = env.Storage.DSN
	return cfg
}
