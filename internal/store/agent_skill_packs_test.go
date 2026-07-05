package store

import (
	"context"
	"testing"
)

// TestAgentSkillPacksReplaceAndListPreservesOrder verifies the relation
// table round-trips an ordered extra-pack selection, drops "global" and
// blanks, and that a re-replace fully overwrites the prior selection.
func TestAgentSkillPacksReplaceAndListPreservesOrder(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	if err := db.ReplaceAgentSkillPacks(ctx, "agt1", []string{"research", "global", "", "legal"}); err != nil {
		t.Fatalf("ReplaceAgentSkillPacks: %v", err)
	}
	got, err := db.ListAgentSkillPacks(ctx, "agt1")
	if err != nil {
		t.Fatalf("ListAgentSkillPacks: %v", err)
	}
	// "global" and "" dropped; order preserved.
	if len(got) != 2 || got[0] != "research" || got[1] != "legal" {
		t.Fatalf("got %v, want [research legal]", got)
	}

	// Re-replace overwrites entirely.
	if err := db.ReplaceAgentSkillPacks(ctx, "agt1", []string{"legal"}); err != nil {
		t.Fatalf("ReplaceAgentSkillPacks (2): %v", err)
	}
	got, _ = db.ListAgentSkillPacks(ctx, "agt1")
	if len(got) != 1 || got[0] != "legal" {
		t.Fatalf("after re-replace got %v, want [legal]", got)
	}

	// Empty selection clears every row.
	if err := db.ReplaceAgentSkillPacks(ctx, "agt1", nil); err != nil {
		t.Fatalf("ReplaceAgentSkillPacks (clear): %v", err)
	}
	got, _ = db.ListAgentSkillPacks(ctx, "agt1")
	if len(got) != 0 {
		t.Fatalf("after clear got %v, want empty", got)
	}
}

// TestAgentsUsingSkillPack returns only agents whose selection names the
// pack, and reflects removal after a re-replace drops it.
func TestAgentsUsingSkillPack(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	if err := db.ReplaceAgentSkillPacks(ctx, "agt_a", []string{"research", "legal"}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceAgentSkillPacks(ctx, "agt_b", []string{"research"}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceAgentSkillPacks(ctx, "agt_c", []string{"legal"}); err != nil {
		t.Fatal(err)
	}

	using, err := db.AgentsUsingSkillPack(ctx, "research")
	if err != nil {
		t.Fatalf("AgentsUsingSkillPack: %v", err)
	}
	if len(using) != 2 || using[0] != "agt_a" || using[1] != "agt_b" {
		t.Fatalf("got %v, want [agt_a agt_b]", using)
	}

	// Dropping research from agt_b removes it from the result set.
	if err := db.ReplaceAgentSkillPacks(ctx, "agt_b", []string{"legal"}); err != nil {
		t.Fatal(err)
	}
	using, _ = db.AgentsUsingSkillPack(ctx, "research")
	if len(using) != 1 || using[0] != "agt_a" {
		t.Fatalf("after drop got %v, want [agt_a]", using)
	}
}

// TestDeleteAgentCascadesSkillPacks confirms deleting an agent clears its
// relation rows.
func TestDeleteAgentCascadesSkillPacks(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	if err := db.SaveAgent(ctx, &AgentRecord{ID: "agt_del", UserID: "u1", Name: "Del"}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	if err := db.ReplaceAgentSkillPacks(ctx, "agt_del", []string{"research"}); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteAgent(ctx, "agt_del"); err != nil {
		t.Fatalf("DeleteAgent: %v", err)
	}
	got, _ := db.ListAgentSkillPacks(ctx, "agt_del")
	if len(got) != 0 {
		t.Fatalf("skill packs survived agent delete: %v", got)
	}
}

// TestMigrateSkillPacksToRelationTable seeds a legacy agent-scope
// skills.packs config row and verifies the migration moves its non-global
// ids into the relation table (in order) and deletes the config row, while
// leaving system/user-scope registry rows untouched.
func TestMigrateSkillPacksToRelationTable(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	// Legacy per-agent selection row (agent-scope) with global mixed in.
	if err := db.SaveConfig(ctx, &ConfigRecord{
		Kind:    KindSetting,
		AgentID: "agt_legacy",
		Name:    "skills.packs",
		Enabled: true,
		Data:    map[string]interface{}{"packs": []interface{}{"global", "research", "legal"}},
	}); err != nil {
		t.Fatalf("seed legacy agent row: %v", err)
	}
	// Registry metadata row (system-scope, no agent_id) — must survive.
	if err := db.SaveConfig(ctx, &ConfigRecord{
		Kind:    KindSetting,
		Name:    "skills.packs",
		Enabled: true,
		Data:    map[string]interface{}{"research": map[string]interface{}{"title": "Research"}},
	}); err != nil {
		t.Fatalf("seed registry row: %v", err)
	}

	if err := db.migrateSkillPacksToRelationTable(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Relation table now holds the non-global ids in order.
	got, _ := db.ListAgentSkillPacks(ctx, "agt_legacy")
	if len(got) != 2 || got[0] != "research" || got[1] != "legal" {
		t.Fatalf("migrated selection = %v, want [research legal]", got)
	}
	// The agent-scope config row is gone.
	if rec, _ := db.GetConfigByName(ctx, KindSetting, "", "agt_legacy", "skills.packs"); rec != nil {
		t.Fatal("legacy agent-scope skills.packs row should be deleted")
	}
	// The registry (system-scope) row is untouched.
	if rec, _ := db.GetConfigByName(ctx, KindSetting, "", "", "skills.packs"); rec == nil {
		t.Fatal("registry skills.packs row must survive migration")
	}

	// Idempotent: a second run is a no-op and doesn't duplicate rows.
	if err := db.migrateSkillPacksToRelationTable(ctx); err != nil {
		t.Fatalf("migrate (2nd run): %v", err)
	}
	got, _ = db.ListAgentSkillPacks(ctx, "agt_legacy")
	if len(got) != 2 {
		t.Fatalf("2nd migrate changed relation rows: %v", got)
	}
}
