package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func providerMigrateProfilesCmd() *cobra.Command {
	var execute bool
	cmd := &cobra.Command{
		Use:   "migrate-profiles",
		Short: "Migrate provider configs to vendor/profile format",
		RunE: func(cmd *cobra.Command, args []string) error {
			env := config.LoadEnv()
			sqliteDir, err := config.SQLiteDir()
			if err != nil {
				return err
			}
			st, err := store.New(migrationStorageConfig(env), sqliteDir)
			if err != nil {
				return fmt.Errorf("open store: %w", err)
			}
			defer st.Close()
			return runProviderProfileMigration(cmd.Context(), st, execute)
		},
	}
	cmd.Flags().BoolVar(&execute, "execute", false, "Execute changes; default is dry-run")
	return cmd
}

type providerProfileMigrationPlan struct {
	mapping      map[string]string
	providers    []providerRowMigration
	modelUpdates []modelRefMigration
	skippedBare  []string
	alreadyNew   int
}

type providerRowMigration struct {
	id          string
	scope       string
	oldName     string
	profileID   string
	vendorID    string
	displayName string
	data        map[string]interface{}
}

type modelRefMigration struct {
	id    string
	from  string
	to    string
	data  map[string]interface{}
	scope string
}

func runProviderProfileMigration(ctx context.Context, st store.Store, execute bool) error {
	plan, err := buildProviderProfileMigrationPlan(ctx, st)
	if err != nil {
		return err
	}
	printProviderProfileMigrationPlan(plan, execute)
	if !execute {
		fmt.Println("\nDry-run only. Re-run with --execute to write changes.")
		return nil
	}
	ds, ok := st.(*store.DBStore)
	if !ok {
		return fmt.Errorf("expected *store.DBStore backend, got %T", st)
	}
	tx, err := ds.DB().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, m := range plan.providers {
		if err := updateConfigNameDataTx(ctx, tx, ds, m.id, m.profileID, m.data); err != nil {
			return fmt.Errorf("update provider %s: %w", m.id, err)
		}
	}
	for _, m := range plan.modelUpdates {
		if err := updateConfigDataTx(ctx, tx, ds, m.id, m.data); err != nil {
			return fmt.Errorf("update setting %s: %w", m.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration transaction: %w", err)
	}
	fmt.Println("\nProvider profile migration applied.")
	return nil
}

func updateConfigNameDataTx(ctx context.Context, tx *sql.Tx, ds *store.DBStore, id, name string, data map[string]interface{}) error {
	dataBytes, _ := json.Marshal(data)
	if ds.Dialect() == "postgres" {
		_, err := tx.ExecContext(ctx, `UPDATE configs SET name=$1, data=$2, updated_at=CURRENT_TIMESTAMP WHERE id=$3`, name, string(dataBytes), id)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE configs SET name=?, data=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`, name, string(dataBytes), id)
	return err
}

func updateConfigDataTx(ctx context.Context, tx *sql.Tx, ds *store.DBStore, id string, data map[string]interface{}) error {
	dataBytes, _ := json.Marshal(data)
	if ds.Dialect() == "postgres" {
		_, err := tx.ExecContext(ctx, `UPDATE configs SET data=$1, updated_at=CURRENT_TIMESTAMP WHERE id=$2`, string(dataBytes), id)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE configs SET data=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`, string(dataBytes), id)
	return err
}

func buildProviderProfileMigrationPlan(ctx context.Context, st store.Store) (*providerProfileMigrationPlan, error) {
	providerRows, err := st.QueryAllConfigs(ctx, store.KindProvider)
	if err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	plan := &providerProfileMigrationPlan{mapping: map[string]string{}}
	existingNames := map[string]string{}
	for _, row := range providerRows {
		existingNames[row.Name] = row.ID
	}
	assignedProfileIDs := map[string]string{}
	for _, row := range providerRows {
		pc := config.ProviderConfig{}
		blob, _ := json.Marshal(row.Data)
		_ = json.Unmarshal(blob, &pc)
		if pc.VendorID != "" || pc.ProfileID != "" || pc.DisplayName != "" {
			if err := config.ValidateProviderConfig(row.Name, pc); err != nil {
				return nil, fmt.Errorf("provider %s is partially migrated: %w", row.ID, err)
			}
			plan.alreadyNew++
			continue
		}
		vendorID := config.InferProviderVendorID(row.Name)
		key := row.Name + "\x00" + vendorID
		profileID, ok := plan.mapping[key]
		if !ok {
			profileID = config.LegacyProfileID(vendorID, row.Name)
			if ownerID, exists := existingNames[profileID]; exists && ownerID != row.ID {
				profileID = profileID + "_" + shortStableSuffix(key)
			}
			if ownerKey, exists := assignedProfileIDs[profileID]; exists && ownerKey != key {
				profileID = profileID + "_" + shortStableSuffix(key)
			}
			plan.mapping[key] = profileID
			assignedProfileIDs[profileID] = key
		}
		data := copyMap(row.Data)
		data["vendorId"] = vendorID
		data["profileId"] = profileID
		data["displayName"] = row.Name
		plan.providers = append(plan.providers, providerRowMigration{
			id:          row.ID,
			scope:       row.LegacyScope() + "/" + row.LegacyScopeID(),
			oldName:     row.Name,
			profileID:   profileID,
			vendorID:    vendorID,
			displayName: row.Name,
			data:        data,
		})
	}
	if err := collectProviderModelRefMigrations(ctx, st, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

func collectProviderModelRefMigrations(ctx context.Context, st store.Store, plan *providerProfileMigrationPlan) error {
	settings, err := st.QueryAllConfigs(ctx, store.KindSetting)
	if err != nil {
		return fmt.Errorf("list settings: %w", err)
	}
	for _, row := range settings {
		if row.Name != "agents.defaults" {
			continue
		}
		raw, _ := row.Data["model"].(string)
		if raw == "" {
			continue
		}
		idx := strings.IndexByte(raw, '/')
		if idx <= 0 {
			plan.skippedBare = append(plan.skippedBare, fmt.Sprintf("%s %s", row.ID, raw))
			continue
		}
		oldProvider := raw[:idx]
		modelID := raw[idx+1:]
		var target string
		for key, profileID := range plan.mapping {
			parts := strings.Split(key, "\x00")
			if len(parts) == 2 && parts[0] == oldProvider {
				target = profileID
				break
			}
		}
		if target == "" {
			continue
		}
		data := copyMap(row.Data)
		next := target + "/" + modelID
		data["model"] = next
		plan.modelUpdates = append(plan.modelUpdates, modelRefMigration{
			id:    row.ID,
			from:  raw,
			to:    next,
			data:  data,
			scope: row.LegacyScope() + "/" + row.LegacyScopeID(),
		})
	}
	return nil
}

func printProviderProfileMigrationPlan(plan *providerProfileMigrationPlan, execute bool) {
	mode := "DRY-RUN"
	if execute {
		mode = "APPLY"
	}
	fmt.Printf("Provider profile migration plan (%s)\n", mode)
	fmt.Printf("Providers to migrate: %d, already new: %d\n", len(plan.providers), plan.alreadyNew)
	for _, m := range plan.providers {
		fmt.Printf("  provider %-24s scope=%-18s vendor=%-12s -> %s\n", m.oldName, m.scope, m.vendorID, m.profileID)
	}
	fmt.Printf("Model refs to rewrite: %d\n", len(plan.modelUpdates))
	for _, m := range plan.modelUpdates {
		fmt.Printf("  setting %s scope=%s %s -> %s\n", m.id, m.scope, m.from, m.to)
	}
	fmt.Printf("Bare model refs skipped: %d\n", len(plan.skippedBare))
	for _, s := range plan.skippedBare {
		fmt.Printf("  bare %s\n", s)
	}
}

func copyMap(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in)+3)
	for k, v := range in {
		out[k] = v
	}
	return out
}

func shortStableSuffix(s string) string {
	// FNV-like tiny stable hash; sufficient only for readable migration suffixes.
	var h uint32 = 2166136261
	for _, b := range []byte(s) {
		h ^= uint32(b)
		h *= 16777619
	}
	return fmt.Sprintf("%04x", h&0xffff)
}
