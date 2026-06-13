package enterpriseauth

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

func TestPlainHeaderResolver(t *testing.T) {
	resolver, err := NewPlainHeaderResolver(DefaultWorkcodeHeader)
	if err != nil {
		t.Fatalf("NewPlainHeaderResolver: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	if got, matched, err := resolver.Resolve(req); err != nil || matched || got != "" {
		t.Fatalf("miss: got workcode=%q matched=%v err=%v", got, matched, err)
	}
	req.Header.Set(DefaultWorkcodeHeader, " W001 ")
	got, matched, err := resolver.Resolve(req)
	if err != nil || !matched || got != "W001" {
		t.Fatalf("hit: got workcode=%q matched=%v err=%v", got, matched, err)
	}
}

func TestResolverChainHardFailsOnMatchedError(t *testing.T) {
	primary, err := NewPlainHeaderResolver(DefaultWorkcodeHeader)
	if err != nil {
		t.Fatalf("NewPlainHeaderResolver: %v", err)
	}
	fallback, err := NewPlainHeaderResolver(DefaultFallbackHeader)
	if err != nil {
		t.Fatalf("NewPlainHeaderResolver fallback: %v", err)
	}
	chain := NewResolverChain(primary, fallback)
	req := httptest.NewRequest("GET", "/", nil)
	req.Header[DefaultWorkcodeHeader] = []string{"A", "B"}
	req.Header.Set(DefaultFallbackHeader, "W002")
	got, matched, err := chain.Resolve(req)
	if !matched || err == nil || got != "" {
		t.Fatalf("expected hard fail, got workcode=%q matched=%v err=%v", got, matched, err)
	}
}

func TestUserResolver(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Now().UTC()
	user := &store.UserRecord{
		ID:           "u_gateway",
		Username:     "gw-user",
		Email:        "gw@example.com",
		PasswordHash: "",
		DisplayName:  "Gateway User",
		Role:         users.RoleUser,
		Status:       users.StatusActive,
		AuthSource:   users.AuthSourceCorpGateway,
		AgentQuota:   -1,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := db.CreateUser(context.Background(), user); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.UpsertExternalIdentity(context.Background(), &store.ExternalIdentityRecord{
		Provider:     ProviderCorpGateway,
		ExternalID:   "W123",
		UserID:       user.ID,
		Status:       "active",
		LastSyncedAt: now,
	}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}
	resolver, err := NewUserResolver(db)
	if err != nil {
		t.Fatalf("NewUserResolver: %v", err)
	}
	acct, err := resolver.Resolve(context.Background(), "W123")
	if err != nil {
		t.Fatalf("Resolve success: %v", err)
	}
	if acct.ID != user.ID || acct.AuthSource != users.AuthSourceCorpGateway {
		t.Fatalf("unexpected account: %+v", acct)
	}
	if _, err := resolver.Resolve(context.Background(), "missing"); err != ErrUserNotFound {
		t.Fatalf("missing user: got %v want %v", err, ErrUserNotFound)
	}
	user.Status = users.StatusDisabled
	if err := db.UpdateUser(context.Background(), user); err != nil {
		t.Fatalf("UpdateUser disabled: %v", err)
	}
	if _, err := resolver.Resolve(context.Background(), "W123"); err != ErrUserDisabled {
		t.Fatalf("disabled user: got %v want %v", err, ErrUserDisabled)
	}
}

func TestSyncServiceUpsertUser(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	svc, err := NewSyncService(db)
	if err != nil {
		t.Fatalf("NewSyncService: %v", err)
	}
	now := time.Now().UTC()
	acct, err := svc.UpsertUser(context.Background(), SyncInput{
		Workcode:     "W200",
		Username:     "worker200",
		Email:        "worker200@example.com",
		DisplayName:  "Worker 200",
		Status:       users.StatusActive,
		ProfileJSON:  `{"dept":"eng"}`,
		LastSyncedAt: now,
	})
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if acct.AuthSource != users.AuthSourceCorpGateway {
		t.Fatalf("auth source = %q, want %q", acct.AuthSource, users.AuthSourceCorpGateway)
	}
	acct2, err := svc.UpsertUser(context.Background(), SyncInput{
		Workcode:     "W200",
		Username:     "worker200",
		Email:        "worker200@example.com",
		DisplayName:  "Worker 200 Updated",
		Status:       users.StatusDisabled,
		LastSyncedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if acct2.ID != acct.ID {
		t.Fatalf("upsert should keep same user, got %q want %q", acct2.ID, acct.ID)
	}
	if acct2.Status != users.StatusDisabled {
		t.Fatalf("status = %q, want %q", acct2.Status, users.StatusDisabled)
	}
	if acct2.DisplayName != "Worker 200 Updated" {
		t.Fatalf("displayName = %q", acct2.DisplayName)
	}
}
