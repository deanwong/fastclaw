package main

import (
	"context"
	"errors"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func openMigrateTestDB(t *testing.T) *store.DBStore {
	t.Helper()
	db, err := store.NewDBStore("sqlite", "file:migrate_channels_test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	return db
}

func TestMigrateChannelsFromConfigs(t *testing.T) {
	db := openMigrateTestDB(t)
	defer db.Close()

	ctx := context.Background()
	cfg := &store.ConfigRecord{
		ID:            "cfg_chan_1",
		Kind:          store.KindChannel,
		UserID:        "u_owner",
		AgentID:       "agt_demo",
		Name:          "telegram",
		Enabled:       true,
		CredentialKey: "legacy",
		Data: map[string]interface{}{
			"botToken": "top-token",
			"accounts": map[string]interface{}{
				"bot_a": map[string]interface{}{"botToken": "token-a"},
				"bot_b": map[string]interface{}{"botToken": "token-b"},
			},
		},
	}
	if err := db.SaveConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	report, err := migrateChannelsFromConfigs(ctx, db)
	if err != nil {
		t.Fatalf("migrateChannelsFromConfigs: %v", err)
	}
	if report.Imported != 2 || report.Skipped != 0 || report.Failed != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.DeletableConfigIDs) != 1 || report.DeletableConfigIDs[0] != cfg.ID {
		t.Fatalf("unexpected deletable ids: %+v", report.DeletableConfigIDs)
	}

	all, err := db.ListAllChannels(ctx)
	if err != nil {
		t.Fatalf("ListAllChannels: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(all))
	}

	report, err = migrateChannelsFromConfigs(ctx, db)
	if err != nil {
		t.Fatalf("rerun migrateChannelsFromConfigs: %v", err)
	}
	if report.Imported != 0 || report.Skipped != 2 || report.Failed != 0 {
		t.Fatalf("unexpected rerun report: %+v", report)
	}
}

func TestDeleteSourceConfigsRowsOnlyDeletesSpecifiedIDs(t *testing.T) {
	db := openMigrateTestDB(t)
	defer db.Close()

	ctx := context.Background()
	rows := []*store.ConfigRecord{
		{ID: "cfg1", Kind: store.KindChannel, Name: "telegram", CredentialKey: "bot1"},
		{ID: "cfg2", Kind: store.KindChannel, Name: "discord", CredentialKey: "bot2"},
	}
	for _, row := range rows {
		if err := db.SaveConfig(ctx, row); err != nil {
			t.Fatalf("SaveConfig(%s): %v", row.ID, err)
		}
	}

	n, err := deleteSourceConfigsRows(ctx, db, []string{"cfg1"})
	if err != nil {
		t.Fatalf("deleteSourceConfigsRows: %v", err)
	}
	if n != 1 {
		t.Fatalf("deleted count=%d want 1", n)
	}
	if _, err := db.GetConfig(ctx, "cfg1"); !storeErrNotFound(err) {
		t.Fatalf("cfg1 should be deleted, err=%v", err)
	}
	if _, err := db.GetConfig(ctx, "cfg2"); err != nil {
		t.Fatalf("cfg2 should remain, err=%v", err)
	}
}

func storeErrNotFound(err error) bool {
	return errors.Is(err, store.ErrNotFound)
}
