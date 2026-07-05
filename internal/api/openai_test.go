package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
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
	if err := mgr.AddAgent(rc, &delayedCloseStreamProvider{
		release:     closedTestChannel(),
		doneSent:    make(chan struct{}),
		ctxCanceled: make(chan struct{}),
	}, nil); err != nil {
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

func TestChatCompletionsMaterializesImagesAndAttachmentsToWorkspace(t *testing.T) {
	ws := newAPIChatMemoryWorkspaceStore()
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"), agent.WithWorkspaceStore(ws))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if err := mgr.AddAgent(rc, &delayedCloseStreamProvider{
		release:     closedTestChannel(),
		doneSent:    make(chan struct{}),
		ctxCanceled: make(chan struct{}),
	}, nil); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	resolver := &fakeUserResolver{space: &UserSpaceView{UserID: "app-user", Agents: mgr}}
	srv := &Server{resolver: resolver}
	body := `{
		"messages": [{"role": "user", "content": "请分析这个文件和图片"}],
		"images": ["data:image/png;base64,aW1hZ2UtYnl0ZXM="],
		"attachments": [{"url": "data:application/pdf;base64,cGRmLWJ5dGVz", "name": "report.pdf"}]
	}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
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

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	files, err := ws.List(context.Background(), "agent-a", "", "session-workspace")
	if err != nil {
		t.Fatalf("List workspace: %v", err)
	}
	if !workspaceListHasExt(files, ".png") {
		t.Fatalf("workspace files = %+v, want uploaded image", files)
	}
	if !workspaceListHasPath(files, "report.pdf") {
		t.Fatalf("workspace files = %+v, want report.pdf", files)
	}
}

func workspaceListHasExt(files []workspace.ObjectInfo, ext string) bool {
	for _, file := range files {
		if path.Ext(file.Path) == ext {
			return true
		}
	}
	return false
}

func workspaceListHasPath(files []workspace.ObjectInfo, p string) bool {
	for _, file := range files {
		if file.Path == p {
			return true
		}
	}
	return false
}

type apiChatMemoryWorkspaceStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
}

func newAPIChatMemoryWorkspaceStore() *apiChatMemoryWorkspaceStore {
	return &apiChatMemoryWorkspaceStore{
		objects: make(map[string][]byte),
		types:   make(map[string]string),
	}
}

func (s *apiChatMemoryWorkspaceStore) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.key(agentID, projectID, sessionID, p)
	s.objects[k] = data
	s.types[k] = contentType
	return nil
}

func (s *apiChatMemoryWorkspaceStore) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[s.key(agentID, projectID, sessionID, p)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *apiChatMemoryWorkspaceStore) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*workspace.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.key(agentID, projectID, sessionID, p)
	data, ok := s.objects[k]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return &workspace.ObjectInfo{Path: p, Size: int64(len(data)), ContentType: s.types[k]}, nil
}

func (s *apiChatMemoryWorkspaceStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := s.key(agentID, projectID, sessionID, "")
	out := make([]workspace.ObjectInfo, 0)
	for k, data := range s.objects {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		p := strings.TrimPrefix(k, prefix)
		out = append(out, workspace.ObjectInfo{Path: p, Size: int64(len(data)), ContentType: s.types[k]})
	}
	return out, nil
}

func (s *apiChatMemoryWorkspaceStore) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.key(agentID, projectID, sessionID, p)
	delete(s.objects, k)
	delete(s.types, k)
	return nil
}

func (s *apiChatMemoryWorkspaceStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (s *apiChatMemoryWorkspaceStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, p string, ttl time.Duration) (string, error) {
	return "", nil
}

func (s *apiChatMemoryWorkspaceStore) key(agentID, projectID, sessionID, p string) string {
	return agentID + "/" + projectID + "/" + sessionID + "/" + p
}

type delayedCloseStreamProvider struct {
	release     chan struct{}
	doneSent    chan struct{}
	ctxCanceled chan struct{}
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
