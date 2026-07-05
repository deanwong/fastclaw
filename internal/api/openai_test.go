package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

type fakeUserResolver struct {
	space        *UserSpaceView
	spaces       map[string]*UserSpaceView
	ensureAgent  func(ctx context.Context, userID, agentID string) error
	calls        []ensureCall
	userSpaceIDs []string
}

type ensureCall struct {
	userID  string
	agentID string
}

func (f *fakeUserResolver) UserSpaceFor(userID string) (*UserSpaceView, error) {
	f.userSpaceIDs = append(f.userSpaceIDs, userID)
	if f.spaces != nil {
		return f.spaces[userID], nil
	}
	return f.space, nil
}
func (f *fakeUserResolver) LocalAgentManager() *agent.Manager { return nil }
func (f *fakeUserResolver) IsCloudMode() bool                 { return true }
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
	ag := srv.resolveAgentForRequest(req, space, ident, ident.EffectiveUserID(), "agent-a")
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
	ag := srv.resolveAgentForRequest(req, space, ident, ident.EffectiveUserID(), "")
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

func TestResolveAgentForRequestAttachesToSubjectUser(t *testing.T) {
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("subject-user"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	space := &UserSpaceView{UserID: "subject-user", Agents: mgr}
	resolver := &fakeUserResolver{
		space: space,
		ensureAgent: func(ctx context.Context, userID, agentID string) error {
			if userID != "subject-user" {
				t.Fatalf("EnsureAgent userID = %q, want subject-user", userID)
			}
			return space.Agents.AddAgent(rc, nil, nil)
		},
	}
	srv := &Server{resolver: resolver}
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	ident := auth.Identity{
		UserID:       "apikey-owner",
		AuthMethod:   "apikey",
		APIKeyType:   "agent",
		APIKeyAgents: []string{"agent-a"},
	}

	ag := srv.resolveAgentForRequest(req, space, ident, "subject-user", "agent-a")
	if ag == nil {
		t.Fatal("resolveAgentForRequest returned nil")
	}
	if len(resolver.calls) != 1 || resolver.calls[0].userID != "subject-user" {
		t.Fatalf("EnsureAgent calls = %+v, want subject-user", resolver.calls)
	}
}

func TestChatCompletionsRequiresAPIKeyIdentity(t *testing.T) {
	for _, method := range []string{"session", "gateway"} {
		t.Run(method, func(t *testing.T) {
			srv := &Server{}
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
				"messages": [{"role": "user", "content": "hi"}]
			}`))
			req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
				UserID:     "u-test",
				Role:       "user",
				AuthMethod: method,
			}))
			rr := httptest.NewRecorder()

			srv.HandleChatCompletions(rr, req)

			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body=%s", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestChatCompletionsUsesSubjectUserSpace(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	if err := db.CreateUser(ctx, &store.UserRecord{
		ID: "subject-user", Username: "subject", Email: "subject@example.com", Role: users.RoleAppUser, Status: users.StatusActive,
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("subject-user"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	resolver := &fakeUserResolver{spaces: map[string]*UserSpaceView{
		"subject-user": {UserID: "subject-user", Agents: mgr},
		"apikey-owner": {UserID: "apikey-owner", Agents: mgr},
	}}
	srv := &Server{resolver: resolver}
	srv.SetStore(db)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
		"messages": [{"role": "user", "content": "hi"}]
	}`))
	req.Header.Set("x-subject-user-id", "subject-user")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:       "apikey-owner",
		AuthMethod:   "apikey",
		APIKeyID:     "key-1",
		APIKeyType:   users.APIKeyTypeAgent,
		APIKeyAgents: []string{"agent-a"},
	}))
	t.Setenv("FASTCLAW_OPENAPI_ALLOW_SUBJECT_USER_ID", "true")

	rr := httptest.NewRecorder()
	srv.HandleChatCompletions(rr, req)

	if len(resolver.userSpaceIDs) == 0 || resolver.userSpaceIDs[0] != "subject-user" {
		t.Fatalf("UserSpaceFor calls = %+v, want subject-user first", resolver.userSpaceIDs)
	}
}

func TestChatCompletionsUsesNeutralHeaders(t *testing.T) {
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if err := mgr.AddAgent(rc, staticChatProvider{}, nil); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	resolver := &fakeUserResolver{space: &UserSpaceView{UserID: "app-user", Agents: mgr}}
	srv := &Server{resolver: resolver}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
		"messages": [{"role": "user", "content": "hi"}],
		"stream": false
	}`))
	req.Header.Set(agentIDHeader, "agent-a")
	req.Header.Set(sessionKeyHeader, "session-neutral")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:       "app-user",
		AuthMethod:   "apikey",
		APIKeyID:     "key-1",
		APIKeyType:   users.APIKeyTypeAgent,
		APIKeyAgents: []string{"agent-a"},
	}))

	rr := httptest.NewRecorder()
	srv.HandleChatCompletions(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
}

func TestChatCompletionsRejectsChatTimeAttachmentTransport(t *testing.T) {
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if err := mgr.AddAgent(rc, staticChatProvider{}, nil); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	resolver := &fakeUserResolver{space: &UserSpaceView{UserID: "app-user", Agents: mgr}}
	srv := &Server{resolver: resolver}

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
		"messages": [{"role": "user", "content": "请分析这个文件和图片"}],
		"images": ["data:image/png;base64,aW1hZ2U="]
	}`))
	req.Header.Set(agentIDHeader, "agent-a")
	req.Header.Set(sessionKeyHeader, "session-workspace")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:       "app-user",
		AuthMethod:   "apikey",
		APIKeyID:     "key-1",
		APIKeyType:   users.APIKeyTypeAgent,
		APIKeyAgents: []string{"agent-a"},
	}))

	rr := httptest.NewRecorder()
	srv.HandleChatCompletions(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "workspace/files/upload") {
		t.Fatalf("body = %s, want upload guidance", rr.Body.String())
	}
}

func TestChatCompletionsAcceptsWorkspaceAttachmentPaths(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	if err := db.SaveSession(ctx, "app-user", "agent-a", "project-session", &store.SessionRecord{
		ProjectID: "project-1",
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if err := mgr.AddAgent(rc, staticChatProvider{}, nil); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	resolver := &fakeUserResolver{space: &UserSpaceView{UserID: "app-user", Agents: mgr}}
	srv := &Server{resolver: resolver}
	srv.SetStore(db)
	body := `{
		"messages": [{"role": "user", "content": "请结合附件处理"}],
		"attachments": [{"path": "uploads/report.pdf"}]
	}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set(agentIDHeader, "agent-a")
	req.Header.Set(sessionKeyHeader, "project-session")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:       "app-user",
		AuthMethod:   "apikey",
		APIKeyID:     "key-1",
		APIKeyType:   users.APIKeyTypeAgent,
		APIKeyAgents: []string{"agent-a"},
	}))

	rr := httptest.NewRecorder()
	srv.HandleChatCompletions(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
}

func TestResolveChatSessionProjectUsesStoredProject(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	if err := db.SaveSession(ctx, "app-user", "agent-a", "project-session", &store.SessionRecord{
		ProjectID: "project-1",
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	srv := &Server{}
	srv.SetStore(db)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if got := srv.resolveChatSessionProject(req, "agent-a", "project-session", "app-user"); got != "project-1" {
		t.Fatalf("projectID = %q, want project-1", got)
	}
}

type delayedCloseStreamProvider struct {
	release     chan struct{}
	doneSent    chan struct{}
	ctxCanceled chan struct{}
}

type staticChatProvider struct{}

func (staticChatProvider) Chat(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.Response, error) {
	return &provider.Response{Content: "ok"}, nil
}

func (staticChatProvider) ChatStream(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.StreamReader, error) {
	ch := make(chan provider.StreamChunk, 1)
	go func() {
		ch <- provider.StreamChunk{Content: "ok", Done: true}
		close(ch)
	}()
	return provider.NewStreamReader(ch), nil
}

func closedTestChannel() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func (p *delayedCloseStreamProvider) Chat(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.Response, error) {
	return &provider.Response{Content: "fallback content"}, nil
}

func (p *delayedCloseStreamProvider) ChatStream(ctx context.Context, _ []provider.Message, _ []provider.Tool, _ string, _ int, _ float64) (*provider.StreamReader, error) {
	ch := make(chan provider.StreamChunk, 1)
	go func() {
		ch <- provider.StreamChunk{Content: "stream content", Done: true}
		close(p.doneSent)
		select {
		case <-ctx.Done():
			close(p.ctxCanceled)
		case <-p.release:
		}
		close(ch)
	}()
	return provider.NewStreamReader(ch), nil
}

func TestStreamResponseDrainsAgentStreamBeforeCancelingTurnContext(t *testing.T) {
	prov := &delayedCloseStreamProvider{
		release:     make(chan struct{}),
		doneSent:    make(chan struct{}),
		ctxCanceled: make(chan struct{}),
	}
	ag := agent.NewAgent(testResolvedAgent(t, "agent-a"), prov, nil, t.TempDir())
	srv := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	rr := httptest.NewRecorder()
	handlerDone := make(chan struct{})

	go func() {
		defer close(handlerDone)
		srv.streamResponseFromAgent(rr, req, ag, bus.InboundMessage{
			Channel: "api",
			ChatID:  "chat-1",
			UserID:  "subject-user",
			Text:    "hello",
		}, "chatcmpl-test", "test/model", 123)
	}()

	select {
	case <-prov.doneSent:
	case <-time.After(time.Second):
		t.Fatal("provider did not send done chunk")
	}

	select {
	case <-handlerDone:
		t.Fatal("handler returned before agent stream closed")
	case <-prov.ctxCanceled:
		t.Fatal("agent context was canceled before stream close")
	case <-time.After(50 * time.Millisecond):
	}

	close(prov.release)
	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after stream close")
	}

	if body := rr.Body.String(); !strings.Contains(body, "stream content") || !strings.Contains(body, "[DONE]") {
		t.Fatalf("stream response body = %q, want content and done marker", body)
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
