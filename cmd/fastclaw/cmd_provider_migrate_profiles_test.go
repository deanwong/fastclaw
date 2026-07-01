package main

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestBuildProviderProfileMigrationPlan(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.SaveConfig(ctx, &store.ConfigRecord{
		Kind: store.KindProvider,
		Name: "TalentsView",
		Data: map[string]interface{}{"apiKey": "system-key"},
	}); err != nil {
		t.Fatalf("save system provider: %v", err)
	}
	if err := db.SaveConfig(ctx, &store.ConfigRecord{
		Kind:   store.KindProvider,
		UserID: "u1",
		Name:   "TalentsView",
		Data:   map[string]interface{}{"apiKey": "user-key"},
	}); err != nil {
		t.Fatalf("save user provider: %v", err)
	}
	if err := db.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		AgentID: "a1",
		Name:    "agents.defaults",
		Data:    map[string]interface{}{"model": "TalentsView/ark-code-latest"},
	}); err != nil {
		t.Fatalf("save agent defaults: %v", err)
	}
	if err := db.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		AgentID: "a2",
		Name:    "agents.defaults",
		Data:    map[string]interface{}{"model": "ark-code-latest"},
	}); err != nil {
		t.Fatalf("save bare defaults: %v", err)
	}

	plan, err := buildProviderProfileMigrationPlan(ctx, db)
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	if len(plan.providers) != 2 {
		t.Fatalf("providers to migrate = %d, want 2", len(plan.providers))
	}
	for _, p := range plan.providers {
		if p.profileID != "talentsview_legacy_talentsview" {
			t.Fatalf("profileID = %q, want talentsview_legacy_talentsview", p.profileID)
		}
	}
	if len(plan.modelUpdates) != 1 {
		t.Fatalf("model updates = %d, want 1", len(plan.modelUpdates))
	}
	if got := plan.modelUpdates[0].to; got != "talentsview_legacy_talentsview/ark-code-latest" {
		t.Fatalf("model rewrite = %q", got)
	}
	if len(plan.skippedBare) != 1 {
		t.Fatalf("skipped bare = %d, want 1", len(plan.skippedBare))
	}
}

func TestBuildProviderProfileMigrationPlanAvoidsSlugCollisions(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, name := range []string{"foo-bar", "foo_bar"} {
		if err := db.SaveConfig(ctx, &store.ConfigRecord{
			Kind: store.KindProvider,
			Name: name,
			Data: map[string]interface{}{"apiKey": name + "-key"},
		}); err != nil {
			t.Fatalf("save provider %s: %v", name, err)
		}
	}

	plan, err := buildProviderProfileMigrationPlan(ctx, db)
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	if len(plan.providers) != 2 {
		t.Fatalf("providers to migrate = %d, want 2", len(plan.providers))
	}
	seen := map[string]bool{}
	for _, p := range plan.providers {
		if seen[p.profileID] {
			t.Fatalf("duplicate profileID %q in migration plan", p.profileID)
		}
		seen[p.profileID] = true
	}
}

func TestProviderMigrateProfilesCmdUsesExecuteFlag(t *testing.T) {
	cmd := providerMigrateProfilesCmd()
	if cmd == nil {
		t.Fatal("command is nil")
	}
	flag := cmd.Flags().Lookup("execute")
	if flag == nil {
		t.Fatal("expected --execute flag")
	}
	if cmd.Flags().Lookup("apply") != nil {
		t.Fatal("did not expect legacy --apply flag")
	}
	if want := "execute"; flag.Name != want {
		t.Fatalf("flag name = %q, want %q", flag.Name, want)
	}
}
