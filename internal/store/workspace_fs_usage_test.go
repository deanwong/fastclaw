package store

import (
	"context"
	"testing"
	"time"
)

func TestWorkspaceFSUsageRollupsAndQuota(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	records := []WorkspaceFSSessionUsage{
		{UserID: "u-1", AgentID: "agt-1", SessionID: "s-1", State: WorkspaceFSUsageHot, HotSizeBytes: 80, FileCount: 2, DirCount: 1, ScannedAt: now, LastSeenAt: now},
		{UserID: "u-1", AgentID: "agt-2", SessionID: "s-2", State: WorkspaceFSUsageHot, HotSizeBytes: 20, FileCount: 1, DirCount: 0, ScannedAt: now, LastSeenAt: now},
		{UserID: "u-2", AgentID: "agt-1", SessionID: "s-3", State: WorkspaceFSUsageHot, HotSizeBytes: 150, FileCount: 3, DirCount: 2, ScannedAt: now, LastSeenAt: now},
	}
	for i := range records {
		if err := db.UpsertWorkspaceFSSessionUsage(ctx, &records[i]); err != nil {
			t.Fatalf("upsert usage %d: %v", i, err)
		}
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{UserID: "u-1", HardLimitBytes: 100, UpdatedBy: "admin"}); err != nil {
		t.Fatalf("set quota u-1: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{UserID: "u-2", HardLimitBytes: 100, UpdatedBy: "admin"}); err != nil {
		t.Fatalf("set quota u-2: %v", err)
	}

	totals, err := db.GetWorkspaceFSUsageTotals(ctx)
	if err != nil {
		t.Fatalf("totals: %v", err)
	}
	if totals.HotSizeBytes != 250 || totals.FileCount != 6 || totals.SessionCount != 3 {
		t.Fatalf("totals = %+v, want hot=250 files=6 sessions=3", totals)
	}

	users, err := db.ListWorkspaceFSUserUsage(ctx, PagingOptions{Limit: 10})
	if err != nil {
		t.Fatalf("users: %v", err)
	}
	if len(users) != 2 || users[0].Key != "u-2" || users[0].QuotaStatus != WorkspaceFSQuotaOver {
		t.Fatalf("user ranking head = %+v", users)
	}
	if users[1].Key != "u-1" || users[1].QuotaStatus != WorkspaceFSQuotaOver {
		t.Fatalf("user ranking tail = %+v", users[1])
	}

	agents, err := db.ListWorkspaceFSAgentUsage(ctx, PagingOptions{Limit: 10})
	if err != nil {
		t.Fatalf("agents: %v", err)
	}
	if len(agents) != 2 || agents[0].Key != "agt-1" || agents[0].HotSizeBytes != 230 {
		t.Fatalf("agent ranking = %+v, want agt-1 hot=230 first", agents)
	}

	sessions, err := db.ListWorkspaceFSSessionUsage(ctx, WorkspaceFSSessionUsageQuery{UserID: "u-1", Limit: 10})
	if err != nil {
		t.Fatalf("sessions: %v", err)
	}
	if len(sessions) != 2 || sessions[0].SessionID != "s-1" || sessions[0].QuotaStatus != WorkspaceFSQuotaWarning {
		t.Fatalf("u-1 sessions = %+v", sessions)
	}
}

func TestWorkspaceFSUserQuotaHardLimitEvaluation(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	if err := db.UpsertWorkspaceFSSessionUsage(ctx, &WorkspaceFSSessionUsage{
		UserID:       "u-hard",
		AgentID:      "agt",
		SessionID:    "s-1",
		State:        WorkspaceFSUsageHot,
		HotSizeBytes: 120,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("upsert usage: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{
		UserID:          "u-hard",
		HardLimitBytes:  100,
		EnforcementMode: WorkspaceFSQuotaModeBlock,
		UpdatedBy:       "admin",
	}); err != nil {
		t.Fatalf("set quota: %v", err)
	}
	quota, err := db.GetWorkspaceFSUserQuota(ctx, "u-hard")
	if err != nil {
		t.Fatalf("get quota: %v", err)
	}
	if quota.State != WorkspaceFSQuotaStateBlocked || quota.LastEvaluatedBytes != 120 || quota.BlockedAt == nil {
		t.Fatalf("quota = %+v, want blocked at 120 bytes", quota)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{
		UserID:          "u-hard",
		HardLimitBytes:  200,
		EnforcementMode: WorkspaceFSQuotaModeBlock,
		UpdatedBy:       "admin",
	}); err != nil {
		t.Fatalf("raise quota: %v", err)
	}
	quota, err = db.GetWorkspaceFSUserQuota(ctx, "u-hard")
	if err != nil {
		t.Fatalf("get raised quota: %v", err)
	}
	if quota.State != WorkspaceFSQuotaStateOK || quota.BlockedAt != nil {
		t.Fatalf("raised quota = %+v, want ok and unblocked", quota)
	}
}

func TestWorkspaceFSUserQuotaOffModeDoesNotFlagOverHard(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	if err := db.UpsertWorkspaceFSSessionUsage(ctx, &WorkspaceFSSessionUsage{
		UserID:       "u-off",
		AgentID:      "agt",
		SessionID:    "s-1",
		State:        WorkspaceFSUsageHot,
		HotSizeBytes: 120,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("upsert usage: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{
		UserID:          "u-off",
		HardLimitBytes:  100,
		EnforcementMode: WorkspaceFSQuotaModeOff,
		UpdatedBy:       "admin",
	}); err != nil {
		t.Fatalf("set quota: %v", err)
	}
	quota, err := db.GetWorkspaceFSUserQuota(ctx, "u-off")
	if err != nil {
		t.Fatalf("get quota: %v", err)
	}
	if quota.State != WorkspaceFSQuotaStateOK || quota.BlockedAt != nil || quota.BlockedReason != "" {
		t.Fatalf("quota = %+v, want ok when enforcement is off", quota)
	}
}

func TestWorkspaceFSUserQuotaMissingDefaultsUnlimited(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	quota, err := db.GetWorkspaceFSUserQuota(context.Background(), "missing-user")
	if err != nil {
		t.Fatalf("GetWorkspaceFSUserQuota missing: %v", err)
	}
	if quota.UserID != "missing-user" || quota.HasOverride || quota.EnforcementMode != WorkspaceFSQuotaModeOff || quota.State != WorkspaceFSQuotaStateOK {
		t.Fatalf("quota = %+v, want unlimited default", quota)
	}
}

func TestWorkspaceFSUserQuotaGlobalPolicyAppliesWithoutOverride(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	if err := db.SaveConfig(ctx, &ConfigRecord{
		Kind:    KindSetting,
		Name:    WorkspaceQuotaSettingsName,
		Enabled: true,
		Data: map[string]any{
			"hardLimitBytes":  int64(100),
			"enforcementMode": WorkspaceFSQuotaModeBlock,
		},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := db.UpsertWorkspaceFSSessionUsage(ctx, &WorkspaceFSSessionUsage{
		UserID:       "u-global",
		AgentID:      "agt",
		SessionID:    "s-1",
		State:        WorkspaceFSUsageHot,
		HotSizeBytes: 120,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("upsert usage: %v", err)
	}
	quota, err := db.EvaluateWorkspaceFSUserQuota(ctx, "u-global")
	if err != nil {
		t.Fatalf("evaluate quota: %v", err)
	}
	if quota.State != WorkspaceFSQuotaStateBlocked || quota.HasOverride {
		t.Fatalf("quota = %+v, want blocked inherited policy without override", quota)
	}
}

func TestWorkspaceFSUserQuotaExplicitOffOverrideWinsOverGlobal(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	if err := db.SaveConfig(ctx, &ConfigRecord{
		Kind:    KindSetting,
		Name:    WorkspaceQuotaSettingsName,
		Enabled: true,
		Data: map[string]any{
			"hardLimitBytes":  int64(100),
			"enforcementMode": WorkspaceFSQuotaModeBlock,
		},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := db.UpsertWorkspaceFSSessionUsage(ctx, &WorkspaceFSSessionUsage{
		UserID:       "u-override-off",
		AgentID:      "agt",
		SessionID:    "s-1",
		State:        WorkspaceFSUsageHot,
		HotSizeBytes: 120,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("upsert usage: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{
		UserID:          "u-override-off",
		HardLimitBytes:  0,
		EnforcementMode: WorkspaceFSQuotaModeOff,
		HasOverride:     true,
		UpdatedBy:       "admin",
	}); err != nil {
		t.Fatalf("set override off: %v", err)
	}
	quota, err := db.EvaluateWorkspaceFSUserQuota(ctx, "u-override-off")
	if err != nil {
		t.Fatalf("evaluate quota: %v", err)
	}
	if !quota.HasOverride || quota.State != WorkspaceFSQuotaStateOK {
		t.Fatalf("quota = %+v, want explicit off override to remain ok", quota)
	}
}

func TestWorkspaceFSUserQuotaCanClearOverride(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{
		UserID:          "u-clear",
		HardLimitBytes:  128,
		EnforcementMode: WorkspaceFSQuotaModeBlock,
		UpdatedBy:       "admin",
	}); err != nil {
		t.Fatalf("set override: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &WorkspaceFSUserQuota{
		UserID:          "u-clear",
		HardLimitBytes:  0,
		EnforcementMode: WorkspaceFSQuotaModeOff,
		HasOverride:     false,
		UpdatedBy:       "admin",
	}); err != nil {
		t.Fatalf("clear override: %v", err)
	}
	quota, err := db.GetWorkspaceFSUserQuota(ctx, "u-clear")
	if err != nil {
		t.Fatalf("get quota: %v", err)
	}
	if quota.HasOverride || quota.HardLimitBytes != 0 || quota.EnforcementMode != WorkspaceFSQuotaModeOff {
		t.Fatalf("quota = %+v, want cleared override", quota)
	}
}

func TestWorkspaceFSUsageCandidatesIncludeArchivedSessionsForZeroing(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()
	old := time.Now().UTC().Add(-2 * time.Hour)

	if err := db.SaveSession(ctx, "u-1", "agt", "s-archived", &SessionRecord{}); err != nil {
		t.Fatalf("save session: %v", err)
	}
	if _, err := db.DB().ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE user_id = ? AND agent_id = ? AND session_key = ?`,
		old, "u-1", "agt", "s-archived"); err != nil {
		t.Fatalf("backdate session: %v", err)
	}
	if err := db.SaveSessionArchive(ctx, &SessionArchiveRecord{
		UserID:        "u-1",
		AgentID:       "agt",
		SessionID:     "s-archived",
		ArchiveStatus: SessionArchiveStatusArchived,
		LastActiveAt:  old,
	}); err != nil {
		t.Fatalf("save archive: %v", err)
	}
	candidates, err := db.ListWorkspaceFSUsageCandidates(ctx, time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}
	if len(candidates) != 1 || candidates[0].SessionID != "s-archived" {
		t.Fatalf("candidates = %+v, want archived session included", candidates)
	}
}

func TestSystemLeaseTakeoverAfterExpiry(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	ok, err := db.AcquireSystemLease(ctx, "directfs_usage_scan", "holder-a", -time.Second)
	if err != nil || !ok {
		t.Fatalf("holder-a acquire expired lease ok=%v err=%v", ok, err)
	}
	ok, err = db.AcquireSystemLease(ctx, "directfs_usage_scan", "holder-b", time.Minute)
	if err != nil || !ok {
		t.Fatalf("holder-b takeover ok=%v err=%v", ok, err)
	}
	ok, err = db.RenewSystemLease(ctx, "directfs_usage_scan", "holder-a", time.Minute)
	if err != nil {
		t.Fatalf("holder-a renew: %v", err)
	}
	if ok {
		t.Fatal("holder-a renewed after takeover")
	}
}
