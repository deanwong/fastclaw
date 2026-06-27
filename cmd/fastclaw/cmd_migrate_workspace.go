package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func migrateWorkspaceStoreCmd() *cobra.Command {
	var root string
	var execute bool
	var overwrite bool
	var verbose bool
	cmd := &cobra.Command{
		Use:   "migrate-workspace-store",
		Short: "Copy catalog workspace files into a DirectFS workspace store",
		Long: `Copies active catalog workspace files into a DirectFS workspace store.

The source is always the current SQL catalog plus configured object store.
The target root comes from --root or FASTCLAW_WORKSPACE_STORE_ROOT.

By default this is a dry run. Pass --execute to write files. Existing target
files are compared by SHA-256; matching files are skipped, different files
stop the migration unless --overwrite is also passed.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if verbose {
				slog.SetLogLoggerLevel(slog.LevelDebug)
			}
			env := config.LoadEnv()
			homeDir, err := config.HomeDir()
			if err != nil {
				return err
			}
			if strings.TrimSpace(root) == "" {
				root = env.WorkspaceStore.Root
			}
			return runWorkspaceStoreMigration(cmd.Context(), env, homeDir, workspaceMigrationOptions{
				Root:      root,
				Execute:   execute,
				Overwrite: overwrite,
			})
		},
	}
	cmd.Flags().StringVar(&root, "root", "", "DirectFS root (default: FASTCLAW_WORKSPACE_STORE_ROOT)")
	cmd.Flags().BoolVar(&execute, "execute", false, "write files to DirectFS; default is dry run")
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "overwrite existing target files with different content")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Verbose (debug) logging")
	return cmd
}

type workspaceMigrationOptions struct {
	Root      string
	Execute   bool
	Overwrite bool
}

func runWorkspaceStoreMigration(
	ctx context.Context,
	env *config.EnvConfig,
	homeDir string,
	opts workspaceMigrationOptions,
) error {
	root := strings.TrimSpace(opts.Root)
	if root == "" {
		return fmt.Errorf("directfs root is required: pass --root or set FASTCLAW_WORKSPACE_STORE_ROOT")
	}
	st, err := store.New(migrationStorageConfig(env), homeDir)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()
	catalog, err := workspace.NewCatalogStore(st)
	if err != nil {
		return err
	}
	blobStore, err := workspace.NewConfiguredBlobStore(migrationObjectStoreCfg(ctx, st, env), filepath.Join(homeDir, "blobs"))
	if err != nil {
		return fmt.Errorf("open catalog blob store: %w", err)
	}
	files := workspace.NewFileService(catalog, blobStore)

	dryRun := !opts.Execute
	var target workspace.Store
	if !dryRun {
		directTarget, err := workspace.NewDirectFSStore(root)
		if err != nil {
			return fmt.Errorf("open directfs target: %w", err)
		}
		defer directTarget.Close()
		target = directTarget
	}
	report, err := workspace.MigrateCatalogToStore(ctx, files, target, workspace.CatalogToStoreMigrationOptions{
		DryRun:    dryRun,
		Overwrite: opts.Overwrite,
	})
	if err != nil {
		printWorkspaceMigrationReport(report, dryRun)
		return err
	}
	printWorkspaceMigrationReport(report, dryRun)
	if dryRun {
		fmt.Println("Dry run only. Re-run with --execute to copy files.")
	}
	return nil
}

func migrationObjectStoreCfg(ctx context.Context, st store.Store, env *config.EnvConfig) config.ObjectStoreCfg {
	cfg := &config.Config{}
	if st != nil {
		_ = scope.SettingInto(ctx, st, "objectstore", "", "", &cfg.ObjectStore)
	}
	if env == nil {
		env = config.LoadEnv()
	}
	env.ApplyToConfig(cfg)
	return cfg.ObjectStore
}

func printWorkspaceMigrationReport(report workspace.CatalogToStoreMigrationReport, dryRun bool) {
	mode := "execute"
	if dryRun {
		mode = "dry-run"
	}
	fmt.Printf("Workspace migration %s: scanned=%d copied=%d skipped=%d conflicts=%d failed=%d bytes=%d\n",
		mode, report.Scanned, report.Copied, report.Skipped, report.Conflicts, report.Failed, report.Bytes)
}
