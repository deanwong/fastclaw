package main

import (
	"context"
	"fmt"
	"io"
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
	var targetType string
	var targetDSN string
	var continueOnRowError bool
	cmd := &cobra.Command{
		Use:          "sync",
		Short:        "Sync gateway-managed users from source directory tables into local users",
		SilenceUsage: true,
		Long: `Sync enterprise directory users into FastClaw.

By default this command reuses FastClaw's own configured database as both the
source and target, so a running sqlite or postgres deployment can sync from the
OVW_INTERFACEDEPT / EVW_INTERFACEEMP tables already imported there.

Pass --target-dsn (and optionally --target-type) to write into a target database
without relying on FASTCLAW_STORAGE_* environment variables.

If your directory tables live in a separate database, pass --source-dsn (and
optionally --source-type) to read from that external source instead.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			env := config.LoadEnv()
			targetDB, err := openEnterpriseTargetDB(targetType, targetDSN)
			if err != nil {
				return err
			}
			defer targetDB.Close()

			sourceDB, closeSource, err := openEnterpriseSourceDB(sourceType, sourceDSN, targetDB)
			if err != nil {
				return err
			}
			if closeSource {
				defer sourceDB.Close()
			}

			svc, err := enterpriseauth.NewSyncServiceWithStrategy(targetDB, env.EnterpriseAuth.HRSyncStrategy)
			if err != nil {
				return err
			}
			summary, err := svc.SyncFromSourceWithOptions(context.Background(), sourceDB.DB(), time.Now().UTC(), enterpriseauth.DirectorySyncOptions{
				ContinueOnRowError: continueOnRowError,
			})
			if err != nil {
				return enterpriseAuthSyncError(summary, err)
			}
			printEnterpriseAuthSyncSummary(cmd.OutOrStdout(), "synced enterprise directory users:", summary)
			if len(summary.Errors) > 0 {
				printEnterpriseAuthSyncRowErrors(cmd.ErrOrStderr(), summary.Errors)
				return enterpriseAuthSyncError(summary, fmt.Errorf("%d enterprise directory rows failed", len(summary.Errors)))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceType, "source-type", string(store.StorageSQLite), "external source db type when --source-dsn is set: sqlite or postgres")
	cmd.Flags().StringVar(&sourceDSN, "source-dsn", "", "external source directory db DSN (optional; defaults to FastClaw's own configured database)")
	cmd.Flags().StringVar(&targetType, "target-type", string(store.StorageSQLite), "target db type when --target-dsn is set: sqlite or postgres")
	cmd.Flags().StringVar(&targetDSN, "target-dsn", "", "target FastClaw db DSN (optional; defaults to FASTCLAW_STORAGE_* env)")
	cmd.Flags().BoolVar(&continueOnRowError, "continue-on-row-error", false, "skip row-level user upsert errors and continue syncing remaining rows")
	return cmd
}

func enterpriseAuthSyncError(summary enterpriseauth.DirectorySyncSummary, err error) error {
	return fmt.Errorf("enterprise directory sync failed: total=%d created=%d updated=%d disabled=%d skipped=%d failed=%d: %w",
		summary.Total, summary.Created, summary.Updated, summary.Disabled, summary.Skipped, summary.Failed, err)
}

func printEnterpriseAuthSyncSummary(w io.Writer, prefix string, summary enterpriseauth.DirectorySyncSummary) {
	fmt.Fprintf(w, "%s total=%d created=%d updated=%d disabled=%d skipped=%d failed=%d\n",
		prefix, summary.Total, summary.Created, summary.Updated, summary.Disabled, summary.Skipped, summary.Failed)
}

func printEnterpriseAuthSyncRowErrors(w io.Writer, rowErrors []enterpriseauth.DirectorySyncRowError) {
	for _, rowErr := range rowErrors {
		fmt.Fprintf(w, "skipped enterprise directory row: %v\n", rowErr)
	}
}

func openEnterpriseTargetDB(targetType, targetDSN string) (*store.DBStore, error) {
	if targetDSN != "" {
		db, err := store.NewDBStore(targetType, targetDSN)
		if err != nil {
			return nil, fmt.Errorf("open target db: %w", err)
		}
		if err := db.Migrate(context.Background()); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate target db: %w", err)
		}
		return db, nil
	}
	targetStore, err := openStoreFromEnv()
	if err != nil {
		return nil, err
	}
	targetDB, ok := targetStore.(*store.DBStore)
	if !ok {
		targetStore.Close()
		return nil, fmt.Errorf("enterprise auth sync requires sql-backed target store, got %T", targetStore)
	}
	return targetDB, nil
}

func openEnterpriseSourceDB(sourceType, sourceDSN string, defaultDB *store.DBStore) (*store.DBStore, bool, error) {
	if sourceDSN != "" {
		db, err := store.NewDBStore(sourceType, sourceDSN)
		if err != nil {
			return nil, false, fmt.Errorf("open source db: %w", err)
		}
		return db, true, nil
	}
	if defaultDB != nil {
		return defaultDB, false, nil
	}
	env := config.LoadEnv()
	homeDir, err := config.HomeDir()
	if err != nil {
		return nil, false, fmt.Errorf("resolve fastclaw home: %w", err)
	}
	st, err := store.New(&store.StorageConfig{
		Type:        store.StorageType(env.Storage.Type),
		DSN:         env.Storage.DSN,
		AutoMigrate: false,
	}, homeDir)
	if err != nil {
		return nil, false, fmt.Errorf("open default source db: %w", err)
	}
	db, ok := st.(*store.DBStore)
	if !ok {
		st.Close()
		return nil, false, fmt.Errorf("enterprise auth sync requires sql-backed source store, got %T", st)
	}
	return db, true, nil
}
