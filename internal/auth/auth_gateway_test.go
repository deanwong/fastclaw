package auth

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

func TestResolveGatewaySuccess(t *testing.T) {
	db, resolver := newGatewayTestResolver(t)
	defer db.Close()
	now := time.Now().UTC()
	user := &store.UserRecord{
		ID:          "u_gw",
		Username:    "gw",
		Email:       "gw@example.com",
		DisplayName: "GW",
		Role:        users.RoleUser,
		Status:      users.StatusActive,
		AuthSource:  users.AuthSourceCorpGateway,
		AgentQuota:  -1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := db.CreateUser(context.Background(), user); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.UpsertExternalIdentity(context.Background(), &store.ExternalIdentityRecord{
		Provider:     enterpriseauth.ProviderCorpGateway,
		ExternalID:   "W001",
		UserID:       user.ID,
		Status:       "active",
		LastSyncedAt: now,
	}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	if err := scope.SaveSetting(context.Background(), db, "", "", enterpriseauth.GatewayConfigNamespace, map[string]interface{}{
		"headerName":     "X-Test-Encrypted",
		"fallbackHeader": enterpriseauth.DefaultWorkcodeHeader,
	}); err != nil {
		t.Fatalf("SaveSetting: %v", err)
	}
	req.Header.Set(enterpriseauth.DefaultWorkcodeHeader, "W001")
	ident, err := resolver.resolve(req)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if ident.AuthMethod != "gateway" || ident.UserID != user.ID {
		t.Fatalf("unexpected identity: %+v", ident)
	}
}

func TestResolveGatewayUserNotFound(t *testing.T) {
	db, resolver := newGatewayTestResolver(t)
	defer db.Close()
	if err := scope.SaveSetting(context.Background(), db, "", "", enterpriseauth.GatewayConfigNamespace, map[string]interface{}{
		"headerName":     "X-Test-Encrypted",
		"fallbackHeader": enterpriseauth.DefaultWorkcodeHeader,
	}); err != nil {
		t.Fatalf("SaveSetting: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(enterpriseauth.DefaultWorkcodeHeader, "W404")
	_, err := resolver.resolve(req)
	if err != ErrUserNotFound {
		t.Fatalf("got %v want %v", err, ErrUserNotFound)
	}
}

func TestResolveGatewayDecodeFailureDoesNotFallback(t *testing.T) {
	db, resolver := newGatewayTestResolver(t)
	defer db.Close()
	if err := scope.SaveSetting(context.Background(), db, "", "", enterpriseauth.GatewayConfigNamespace, map[string]interface{}{
		"headerName":     "X-Test-Encrypted",
		"fallbackHeader": enterpriseauth.DefaultWorkcodeHeader,
	}); err != nil {
		t.Fatalf("SaveSetting: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header[enterpriseauth.DefaultWorkcodeHeader] = []string{"A", "B"}
	req.Header.Set("Authorization", "Bearer token-that-should-not-be-used")
	_, err := resolver.resolve(req)
	if err != ErrUnauthorized {
		t.Fatalf("got %v want %v", err, ErrUnauthorized)
	}
}

func newGatewayTestResolver(t *testing.T) (*store.DBStore, *Resolver) {
	t.Helper()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		db.Close()
		t.Fatalf("Migrate: %v", err)
	}
	resolver, err := NewResolver(db)
	if err != nil {
		db.Close()
		t.Fatalf("NewResolver: %v", err)
	}
	return db, resolver
}

func TestResolveGatewayConfigHotReload(t *testing.T) {
	db, resolver := newGatewayTestResolver(t)
	defer db.Close()
	now := time.Now().UTC()
	user := &store.UserRecord{
		ID:          "u_gw_hot",
		Username:    "gw-hot",
		Email:       "gw-hot@example.com",
		DisplayName: "GW Hot",
		Role:        users.RoleUser,
		Status:      users.StatusActive,
		AuthSource:  users.AuthSourceCorpGateway,
		AgentQuota:  -1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := db.CreateUser(context.Background(), user); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.UpsertExternalIdentity(context.Background(), &store.ExternalIdentityRecord{
		Provider:     enterpriseauth.ProviderCorpGateway,
		ExternalID:   "020047",
		UserID:       user.ID,
		Status:       "active",
		LastSyncedAt: now,
	}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}
	if err := scope.SaveSetting(context.Background(), db, "", "", enterpriseauth.GatewayConfigNamespace, map[string]interface{}{
		"secretKey":      "gnyNx0Aywr3I4PmHxiWrZMoLRNPJO1z2",
		"headerName":     enterpriseauth.DefaultWorkcodeHeader,
		"fallbackHeader": enterpriseauth.DefaultFallbackHeader,
	}); err != nil {
		t.Fatalf("SaveSetting encrypted: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(enterpriseauth.DefaultWorkcodeHeader, "OCo5guQOQqpDeLCJvzUo8SE6mSX1WzLRoDBJ1Esre4KbDw==")
	ident, err := resolver.resolve(req)
	if err != nil {
		t.Fatalf("resolve encrypted: %v", err)
	}
	if ident.UserID != user.ID {
		t.Fatalf("encrypted resolve user=%q want %q", ident.UserID, user.ID)
	}

	raw, _ := json.Marshal(map[string]any{
		"fallbackHeader": "X-Plain-Workcode",
	})
	var setting map[string]any
	_ = json.Unmarshal(raw, &setting)
	if err := scope.SaveSetting(context.Background(), db, "", "", enterpriseauth.GatewayConfigNamespace, setting); err != nil {
		t.Fatalf("SaveSetting plain: %v", err)
	}
	req2 := httptest.NewRequest("GET", "/", nil)
	req2.Header.Set("X-Plain-Workcode", "020047")
	if _, err = resolver.resolve(req2); err != ErrUnauthorized {
		t.Fatalf("expected cached config before invalidation, got %v", err)
	}
	resolver.InvalidateGatewayConfig()
	ident, err = resolver.resolve(req2)
	if err != nil {
		t.Fatalf("resolve plain after invalidation: %v", err)
	}
	if ident.UserID != user.ID {
		t.Fatalf("plain resolve user=%q want %q", ident.UserID, user.ID)
	}
}
