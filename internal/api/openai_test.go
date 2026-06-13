package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
)

type fakeUserResolver struct {
	space       *UserSpaceView
	ensureAgent func(ctx context.Context, userID, agentID string) error
	calls       []ensureCall
}

type ensureCall struct {
	userID  string
	agentID string
}

func (f *fakeUserResolver) UserSpaceFor(userID string) (*UserSpaceView, error) { return f.space, nil }
func (f *fakeUserResolver) LocalAgentManager() *agent.Manager                   { return nil }
func (f *fakeUserResolver) IsCloudMode() bool                                   { return true }
func (f *fakeUserResolver) EnsureAgent(ctx context.Context, userID, agentID string) error {
	f.calls = append(f.calls, ensureCall{userID: userID, agentID: agentID})
	if f.ensureAgent != nil {
		return f.ensureAgent(ctx, userID, agentID)
	}
	return nil
}

func TestResolveAgentForRequestLazyAttachesExplicitAgent(t *testing.T) {
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	space := &UserSpaceView{UserID: "app-user", Agents: mgr}
	resolver := &fakeUserResolver{
		space: space,
		ensureAgent: func(ctx context.Context, userID, agentID string) error {
			return space.Agents.AddAgent(rc, nil, nil)
		},
	}
	srv := &Server{resolver: resolver}
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	ident := auth.Identity{
		UserID:       "app-user",
		AuthMethod:   "apikey",
		APIKeyType:   "agent",
		APIKeyAgents: []string{"agent-a"},
	}
	ag := srv.resolveAgentForRequest(req, space, ident, "agent-a")
	if ag == nil {
		t.Fatal("resolveAgentForRequest returned nil")
	}
	if ag.Name() != "agent-a" {
		t.Fatalf("agent = %q, want agent-a", ag.Name())
	}
	if len(resolver.calls) != 1 {
		t.Fatalf("EnsureAgent calls = %d, want 1", len(resolver.calls))
	}
	if got := resolver.calls[0]; got.userID != "app-user" || got.agentID != "agent-a" {
		t.Fatalf("EnsureAgent call = %+v", got)
	}
}

func TestResolveAgentForRequestLazyAttachesDefaultAPIKeyAgent(t *testing.T) {
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	space := &UserSpaceView{UserID: "app-user", Agents: mgr}
	resolver := &fakeUserResolver{
		space: space,
		ensureAgent: func(ctx context.Context, userID, agentID string) error {
			return space.Agents.AddAgent(rc, nil, nil)
		},
	}
	srv := &Server{resolver: resolver}
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	ident := auth.Identity{
		UserID:       "app-user",
		AuthMethod:   "apikey",
		APIKeyType:   "agent",
		APIKeyAgents: []string{"agent-a"},
	}
	ag := srv.resolveAgentForRequest(req, space, ident, "")
	if ag == nil {
		t.Fatal("resolveAgentForRequest returned nil")
	}
	if ag.Name() != "agent-a" {
		t.Fatalf("agent = %q, want agent-a", ag.Name())
	}
	if len(resolver.calls) != 1 {
		t.Fatalf("EnsureAgent calls = %d, want 1", len(resolver.calls))
	}
	if got := resolver.calls[0]; got.userID != "app-user" || got.agentID != "agent-a" {
		t.Fatalf("EnsureAgent call = %+v", got)
	}
}

func testResolvedAgent(t *testing.T, id string) config.ResolvedAgent {
	t.Helper()
	return config.ResolvedAgent{
		ID:          id,
		DisplayName: id,
		UserID:      "owner-user",
		Home:        t.TempDir(),
		Workspace:   t.TempDir(),
		Model:       "test/model",
	}
}
