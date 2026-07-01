package tools

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestExecBackgroundRejectedInQuotaBlockMode(t *testing.T) {
	ctx := context.Background()
	db := newExecQuotaDB(t)
	if err := db.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    store.WorkspaceQuotaSettingsName,
		Enabled: true,
		Data: map[string]any{
			"hardLimitBytes":  100,
			"enforcementMode": store.WorkspaceFSQuotaModeBlock,
		},
	}); err != nil {
		t.Fatalf("enable quota settings: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &store.WorkspaceFSUserQuota{
		UserID:          "u-1",
		HardLimitBytes:  100,
		EnforcementMode: store.WorkspaceFSQuotaModeBlock,
	}); err != nil {
		t.Fatalf("set quota: %v", err)
	}
	r := NewRegistry("", "")
	t.Cleanup(r.Close)
	r.SetWorkspaceStore(newMemoryWorkspaceStore(), "agt")
	r.SetWorkspaceUsageStore(db)
	ctx = WithTurnState(ctx, &TurnState{
		ChatterUserID: "u-1",
		AgentID:       "agt",
		SessionID:     "s-1",
	})

	_, err := r.Execute(ctx, "exec", `{"command":"sleep 1","run_in_background":true}`)
	if err == nil {
		t.Fatal("background exec succeeded, want quota error")
	}
	if !errors.Is(err, workspace.ErrQuotaExceeded) {
		t.Fatalf("error = %v, want ErrQuotaExceeded", err)
	}
}

func TestHostExecRejectedWhenQuotaBlocked(t *testing.T) {
	ctx := context.Background()
	db := newExecQuotaDB(t)
	if err := db.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    store.WorkspaceQuotaSettingsName,
		Enabled: true,
		Data: map[string]any{
			"hardLimitBytes":  100,
			"enforcementMode": store.WorkspaceFSQuotaModeBlock,
		},
	}); err != nil {
		t.Fatalf("enable quota settings: %v", err)
	}
	now := time.Now().UTC()
	if err := db.UpsertWorkspaceFSSessionUsage(ctx, &store.WorkspaceFSSessionUsage{
		UserID:       "u-1",
		AgentID:      "agt",
		SessionID:    "s-1",
		State:        store.WorkspaceFSUsageHot,
		HotSizeBytes: 100,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("upsert usage: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &store.WorkspaceFSUserQuota{
		UserID:          "u-1",
		HardLimitBytes:  100,
		EnforcementMode: store.WorkspaceFSQuotaModeBlock,
	}); err != nil {
		t.Fatalf("set quota: %v", err)
	}
	r := NewRegistry("", "")
	t.Cleanup(r.Close)
	r.SetWorkspaceStore(newMemoryWorkspaceStore(), "agt")
	r.SetWorkspaceUsageStore(db)
	registerHostExec(r, nil, nil)
	ctx = WithTurnState(ctx, &TurnState{
		ChatterUserID: "u-1",
		AgentID:       "agt",
		SessionID:     "s-1",
	})

	_, err := r.Execute(ctx, HostExecToolName, `{"command":"printf should-not-run"}`)
	if err == nil {
		t.Fatal("host_exec succeeded, want quota error")
	}
	if !errors.Is(err, workspace.ErrQuotaExceeded) {
		t.Fatalf("error = %v, want ErrQuotaExceeded", err)
	}
}

func newExecQuotaDB(t *testing.T) *store.DBStore {
	t.Helper()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		db.Close()
		t.Fatalf("migrate db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
