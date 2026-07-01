package workspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type quotaMemoryStore struct {
	data map[string][]byte
}

func (s *quotaMemoryStore) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	if s.data == nil {
		s.data = map[string][]byte{}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.data[p] = data
	return nil
}

func (s *quotaMemoryStore) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	data, ok := s.data[p]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *quotaMemoryStore) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*ObjectInfo, error) {
	data, ok := s.data[p]
	if !ok {
		return nil, ErrNotFound
	}
	return &ObjectInfo{Path: p, Size: int64(len(data))}, nil
}

func (s *quotaMemoryStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]ObjectInfo, error) {
	return nil, nil
}

func (s *quotaMemoryStore) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	delete(s.data, p)
	return nil
}

func (s *quotaMemoryStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (s *quotaMemoryStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, p string, ttl time.Duration) (string, error) {
	return "", ErrSignedURLUnsupported
}

func TestQuotaGuardedStoreRejectsPredictedOverHardLimit(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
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
		HotSizeBytes: 90,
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
	guarded := NewQuotaGuardedStore(&quotaMemoryStore{}, db)
	qctx := WithQuotaSubject(ctx, QuotaSubject{UserID: "u-1", AgentID: "agt", SessionID: "s-1"})
	err = guarded.Put(qctx, "agt", "", "s-1", "big.txt", bytes.NewReader([]byte("hello world")), 11, "text/plain")
	if err == nil {
		t.Fatal("Put succeeded, want quota error")
	}
	if !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("Put error = %v, want ErrQuotaExceeded", err)
	}
}

func TestQuotaGuardedStoreMonitorModeAllowsAndUpdatesState(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    store.WorkspaceQuotaSettingsName,
		Enabled: true,
		Data: map[string]any{
			"hardLimitBytes":  100,
			"enforcementMode": store.WorkspaceFSQuotaModeMonitor,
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
		HotSizeBytes: 90,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("upsert usage: %v", err)
	}
	if err := db.SetWorkspaceFSUserQuota(ctx, &store.WorkspaceFSUserQuota{
		UserID:          "u-1",
		HardLimitBytes:  100,
		EnforcementMode: store.WorkspaceFSQuotaModeMonitor,
	}); err != nil {
		t.Fatalf("set quota: %v", err)
	}
	mem := &quotaMemoryStore{}
	guarded := NewQuotaGuardedStore(mem, db)
	qctx := WithQuotaSubject(ctx, QuotaSubject{UserID: "u-1", AgentID: "agt", SessionID: "s-1"})
	if err := guarded.Put(qctx, "agt", "", "s-1", "big.txt", bytes.NewReader([]byte("hello world")), 11, "text/plain"); err != nil {
		t.Fatalf("Put monitor mode: %v", err)
	}
	if _, ok := mem.data["big.txt"]; !ok {
		t.Fatal("monitor mode did not write object")
	}
	quota, err := db.GetWorkspaceFSUserQuota(ctx, "u-1")
	if err != nil {
		t.Fatalf("get quota: %v", err)
	}
	if quota.State != store.WorkspaceFSQuotaStateOverHard {
		t.Fatalf("quota state = %q, want over_hard", quota.State)
	}
	if quota.LastEvaluatedBytes != 101 {
		t.Fatalf("last evaluated bytes = %d, want 101", quota.LastEvaluatedBytes)
	}
}
