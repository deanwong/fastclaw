package main

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func enterpriseAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "enterpriseauth",
		Short: "Enterprise gateway directory sync operations",
	}
	cmd.AddCommand(enterpriseAuthSyncCmd())
	return cmd
}

func enterpriseAuthSyncCmd() *cobra.Command {
	var sourceType string
	var sourceDSN string
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Sync gateway-managed users from source directory tables into local users",
		Long: `Sync enterprise directory users into FastClaw.

By default this command reuses FastClaw's own configured database as both the
source and target, so a running sqlite or postgres deployment can sync from the
OVW_INTERFACEDEPT / EVW_INTERFACEEMP tables already imported there.

If your directory tables live in a separate database, pass --source-dsn (and
optionally --source-type) to read from that external source instead.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			targetStore, err := openStoreFromEnv()
			if err != nil {
				return err
			}
			defer targetStore.Close()

			targetDB, ok := targetStore.(*store.DBStore)
			if !ok {
				return fmt.Errorf("enterprise auth sync requires sql-backed store, got %T", targetStore)
			}
			sourceDB, err := openEnterpriseSourceDB(sourceType, sourceDSN)
			if err != nil {
				return err
			}
			defer sourceDB.Close()

			svc, err := enterpriseauth.NewSyncService(targetDB)
			if err != nil {
				return err
			}
			summary, err := svc.SyncFromSource(context.Background(), sourceDB.DB(), time.Now().UTC())
			if err != nil {
				return err
			}
			fmt.Printf("synced enterprise directory users: total=%d created=%d updated=%d disabled=%d\n",
				summary.Total, summary.Created, summary.Updated, summary.Disabled)
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceType, "source-type", string(store.StorageSQLite), "external source db type when --source-dsn is set: sqlite or postgres")
	cmd.Flags().StringVar(&sourceDSN, "source-dsn", "", "external source directory db DSN (optional; defaults to FastClaw's own configured database)")
	return cmd
}

func openEnterpriseSourceDB(sourceType, sourceDSN string) (*store.DBStore, error) {
	if sourceDSN != "" {
		db, err := store.NewDBStore(sourceType, sourceDSN)
		if err != nil {
			return nil, fmt.Errorf("open source db: %w", err)
		}
		return db, nil
	}
	env := config.LoadEnv()
	homeDir, err := config.HomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve fastclaw home: %w", err)
	}
	st, err := store.New(&store.StorageConfig{
		Type:        store.StorageType(env.Storage.Type),
		DSN:         env.Storage.DSN,
		AutoMigrate: false,
	}, homeDir)
	if err != nil {
		return nil, fmt.Errorf("open default source db: %w", err)
	}
	db, ok := st.(*store.DBStore)
	if !ok {
		st.Close()
		return nil, fmt.Errorf("enterprise auth sync requires sql-backed source store, got %T", st)
	}
	return db, nil
}
