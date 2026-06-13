package auth

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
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
	headerResolver, err := enterpriseauth.NewPlainHeaderResolver(enterpriseauth.DefaultWorkcodeHeader)
	if err != nil {
		db.Close()
		t.Fatalf("NewPlainHeaderResolver: %v", err)
	}
	resolver.SetGatewayChain(enterpriseauth.NewResolverChain(headerResolver))
	return db, resolver
}
