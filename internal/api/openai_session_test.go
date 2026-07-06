package api

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func sessionStoreForUser(st store.Store, userID string) *session.StoreAdapter {
	return session.NewStoreAdapter(st, userID)
}

func TestChatCompletionsCreatesAPISessionWhenMissingHeader(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "app-user", Username: "app", Email: "app@example.com", Role: users.RoleAppUser, Status: users.StatusActive}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"), agent.WithSessionStore(sessionStoreForUser(db, "app-user")))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if err := mgr.AddAgent(rc, staticChatProvider{}, nil); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	resolver := &fakeUserResolver{space: &UserSpaceView{UserID: "app-user", Agents: mgr}}
	srv := &Server{resolver: resolver}
	srv.SetStore(db)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
		"messages": [{"role": "user", "content": "hi"}],
		"stream": false
	}`))
	req.Header.Set(agentIDHeader, "agent-a")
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
	var body chatCompletionResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.SessionKey == "" || rr.Header().Get(sessionKeyHeader) != body.SessionKey {
		t.Fatalf("session key body=%q header=%q", body.SessionKey, rr.Header().Get(sessionKeyHeader))
	}
	rec, err := db.GetSession(ctx, "app-user", "agent-a", body.SessionKey)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if rec.Channel != "api" || rec.ChatID != body.SessionKey {
		t.Fatalf("session route = %q/%q, want api/session_key", rec.Channel, rec.ChatID)
	}
}

func TestChatCompletionsRejectsNonAPISessionKey(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "app-user", Username: "app", Email: "app@example.com", Role: users.RoleAppUser, Status: users.StatusActive}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.SaveSession(ctx, "app-user", "agent-a", "web-session", &store.SessionRecord{Channel: "web", ChatID: "web-session"}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	rc := testResolvedAgent(t, "agent-a")
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID("app-user"), agent.WithSessionStore(sessionStoreForUser(db, "app-user")))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	if err := mgr.AddAgent(rc, staticChatProvider{}, nil); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	resolver := &fakeUserResolver{space: &UserSpaceView{UserID: "app-user", Agents: mgr}}
	srv := &Server{resolver: resolver}
	srv.SetStore(db)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
		"messages": [{"role": "user", "content": "hi"}]
	}`))
	req.Header.Set(agentIDHeader, "agent-a")
	req.Header.Set(sessionKeyHeader, "web-session")
	req = req.WithContext(auth.WithIdentity(req.Context(), auth.Identity{
		UserID:       "app-user",
		AuthMethod:   "apikey",
		APIKeyID:     "key-1",
		APIKeyType:   users.APIKeyTypeAgent,
		APIKeyAgents: []string{"agent-a"},
	}))

	rr := httptest.NewRecorder()
	srv.HandleChatCompletions(rr, req)

	if rr.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", rr.Code, rr.Body.String())
	}
}

func TestResolveAPIChatSessionConsistentAcrossAPIKeyTypes(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "app-user", Username: "app", Email: "app@example.com", Role: users.RoleAppUser, Status: users.StatusActive}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	srv := &Server{}
	srv.SetStore(db)

	for _, keyType := range []string{users.APIKeyTypeAdmin, users.APIKeyTypeUser, users.APIKeyTypeAgent} {
		t.Run(keyType, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			req = req.WithContext(auth.WithIdentity(req.Context(), apiKeyIdentityForSessionTest(keyType)))
			rr := httptest.NewRecorder()
			sessionKey, projectID, ok := srv.resolveAPIChatSession(rr, req, "agent-a", "app-user")
			if !ok || sessionKey == "" || projectID != "" {
				t.Fatalf("resolve created session = key:%q project:%q ok:%v body:%s", sessionKey, projectID, ok, rr.Body.String())
			}
			rec, err := db.GetSession(ctx, "app-user", "agent-a", sessionKey)
			if err != nil {
				t.Fatalf("GetSession created: %v", err)
			}
			if rec.Channel != "api" || rec.ChatID != sessionKey {
				t.Fatalf("created route = %q/%q, want api/session key", rec.Channel, rec.ChatID)
			}

			req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			req.Header.Set(sessionKeyHeader, sessionKey)
			req = req.WithContext(auth.WithIdentity(req.Context(), apiKeyIdentityForSessionTest(keyType)))
			rr = httptest.NewRecorder()
			gotKey, _, ok := srv.resolveAPIChatSession(rr, req, "agent-a", "app-user")
			if !ok || gotKey != sessionKey {
				t.Fatalf("resolve existing session = key:%q ok:%v body:%s", gotKey, ok, rr.Body.String())
			}

			webKey := "web-session-" + keyType
			if err := db.SaveSession(ctx, "app-user", "agent-a", webKey, &store.SessionRecord{Channel: "web", ChatID: webKey}); err != nil {
				t.Fatalf("SaveSession web: %v", err)
			}
			req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			req.Header.Set(sessionKeyHeader, webKey)
			req = req.WithContext(auth.WithIdentity(req.Context(), apiKeyIdentityForSessionTest(keyType)))
			rr = httptest.NewRecorder()
			if _, _, ok := srv.resolveAPIChatSession(rr, req, "agent-a", "app-user"); ok || rr.Code != http.StatusConflict {
				t.Fatalf("resolve non-api session ok=%v status=%d body=%s", ok, rr.Code, rr.Body.String())
			}
		})
	}
}

func apiKeyIdentityForSessionTest(keyType string) auth.Identity {
	agents := []string{"agent-a"}
	if keyType == users.APIKeyTypeAdmin {
		agents = nil
	}
	return auth.Identity{
		UserID:       "app-user",
		AuthMethod:   "apikey",
		APIKeyID:     "key-" + keyType,
		APIKeyType:   keyType,
		APIKeyAgents: agents,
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
