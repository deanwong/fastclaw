package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestCreateAgentPersistsInternalSourceAndOmitsSourceResponse(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})

	req := requestWithIdentity(t, http.MethodPost, "/v1/agents", map[string]any{
		"name":  "External Agent",
		"model": "openai/gpt-4o",
	}, adminIdentity())
	rr := httptest.NewRecorder()

	srv.handleCreateAgent(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Agent agentResponse `json:"agent"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw body: %v", err)
	}
	if agentMap, _ := raw["agent"].(map[string]any); agentMap["source"] != nil {
		t.Fatalf("response leaked source: %s", rr.Body.String())
	}
	got, err := db.GetAgent(ctx, body.Agent.ID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	if got.SourceType != "api_key" || got.SourceID != "k-admin" {
		t.Fatalf("source = (%q,%q), want (api_key,k-admin)", got.SourceType, got.SourceID)
	}
	if model, _ := got.Config["model"].(string); model != "openai/gpt-4o" {
		t.Fatalf("model = %q, want openai/gpt-4o", model)
	}
}

func TestCreateAgentRequiresAdminAPIKey(t *testing.T) {
	db := openTestDB(t)
	srv := New(db, nil, Options{})

	req := requestWithIdentity(t, http.MethodPost, "/v1/agents", map[string]any{"name": "Denied"}, auth.Identity{
		UserID:     "u-admin",
		AuthMethod: "apikey",
		APIKeyID:   "k-user",
		APIKeyType: users.APIKeyTypeUser,
	})
	rr := httptest.NewRecorder()

	srv.handleCreateAgent(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
}

func TestCreateAgentRejectsClientSource(t *testing.T) {
	db := openTestDB(t)
	srv := New(db, nil, Options{})

	req := requestWithIdentity(t, http.MethodPost, "/v1/agents", map[string]any{
		"name":   "External Agent",
		"source": map[string]any{"type": "api_key", "id": "k-other"},
	}, adminIdentity())
	rr := httptest.NewRecorder()

	srv.handleCreateAgent(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
}

func TestDeleteAgentDisabledByDefault(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "u-owner", Username: "owner", Email: "owner@example.com", Role: users.RoleSuperAdmin, Status: users.StatusActive}); err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-delete", UserID: "u-owner", Name: "Delete", SourceType: "api_key", SourceID: "k-admin"}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	req := requestWithIdentity(t, http.MethodDelete, "/v1/agents/agt-delete", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-delete")
	rr := httptest.NewRecorder()

	srv.handleDeleteAgent(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if _, err := db.GetAgent(ctx, "agt-delete"); err != nil {
		t.Fatalf("agent should not be deleted: %v", err)
	}
}

func TestSubjectWorkcodeRequiredAndResolved(t *testing.T) {
	db := openTestDB(t)
	srv := New(db, nil, Options{})

	req := requestWithIdentity(t, http.MethodGet, "/v1/agents/agt/sessions", nil, adminIdentity())
	rr := httptest.NewRecorder()
	if _, ok := srv.resolveSubject(rr, req); ok {
		t.Fatal("resolveSubject succeeded without workcode")
	}
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("missing status = %d, body = %s", rr.Code, rr.Body.String())
	}

	req = requestWithIdentity(t, http.MethodGet, "/v1/agents/agt/sessions", nil, adminIdentity())
	req.Header.Set(subjectWorkcodeHeader, "W404")
	rr = httptest.NewRecorder()
	if _, ok := srv.resolveSubject(rr, req); ok {
		t.Fatal("resolveSubject succeeded for unknown workcode")
	}
	if rr.Code != http.StatusNotFound {
		t.Fatalf("unknown status = %d, body = %s", rr.Code, rr.Body.String())
	}

	if err := db.CreateUser(context.Background(), &store.UserRecord{
		ID:         "u-subject",
		Username:   "subject",
		Email:      "subject@example.com",
		Role:       users.RoleAppUser,
		Status:     users.StatusActive,
		AuthSource: users.AuthSourceCorpGateway,
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.UpsertExternalIdentity(context.Background(), &store.ExternalIdentityRecord{
		Provider:   enterpriseauth.ProviderCorpGateway,
		ExternalID: "W001",
		UserID:     "u-subject",
		Status:     users.StatusActive,
	}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}
	req = requestWithIdentity(t, http.MethodGet, "/v1/agents/agt/sessions", nil, adminIdentity())
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr = httptest.NewRecorder()
	subj, ok := srv.resolveSubject(rr, req)
	if !ok {
		t.Fatalf("resolveSubject failed: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if subj.UserID != "u-subject" || subj.ExternalID != "W001" {
		t.Fatalf("subject = %+v", subj)
	}
}

func TestSubjectUserIDResolverIsInternalOptIn(t *testing.T) {
	db := openTestDB(t)
	if err := db.CreateUser(context.Background(), &store.UserRecord{
		ID:       "u-subject",
		Username: "subject",
		Email:    "subject@example.com",
		Role:     users.RoleAppUser,
		Status:   users.StatusActive,
	}); err != nil {
		t.Fatalf("CreateUser active: %v", err)
	}
	if err := db.CreateUser(context.Background(), &store.UserRecord{
		ID:       "u-disabled",
		Username: "disabled",
		Email:    "disabled@example.com",
		Role:     users.RoleAppUser,
		Status:   users.StatusDisabled,
	}); err != nil {
		t.Fatalf("CreateUser disabled: %v", err)
	}

	req := requestWithIdentity(t, http.MethodGet, "/v1/agents/agt/sessions", nil, adminIdentity())
	req.Header.Set(subjectUserIDHeader, "u-subject")
	rr := httptest.NewRecorder()
	if _, ok := New(db, nil, Options{}).resolveSubject(rr, req); ok {
		t.Fatal("resolveSubject accepted user id without opt-in")
	}
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("default status = %d, body = %s", rr.Code, rr.Body.String())
	}

	srv := New(db, nil, Options{AllowSubjectUserID: true})
	req = requestWithIdentity(t, http.MethodGet, "/v1/agents/agt/sessions", nil, adminIdentity())
	req.Header.Set(subjectUserIDHeader, "u-subject")
	rr = httptest.NewRecorder()
	subj, ok := srv.resolveSubject(rr, req)
	if !ok {
		t.Fatalf("resolveSubject failed with opt-in: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if subj.UserID != "u-subject" || subj.ExternalType != "user_id" || subj.ExternalID != "u-subject" {
		t.Fatalf("subject = %+v", subj)
	}

	req = requestWithIdentity(t, http.MethodGet, "/v1/agents/agt/sessions", nil, adminIdentity())
	req.Header.Set(subjectUserIDHeader, "u-disabled")
	rr = httptest.NewRecorder()
	if _, ok := srv.resolveSubject(rr, req); ok {
		t.Fatal("resolveSubject accepted disabled user")
	}
	if rr.Code != http.StatusNotFound {
		t.Fatalf("disabled status = %d, body = %s", rr.Code, rr.Body.String())
	}
}

func TestListMessagesUsesSeqCursor(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "u-owner", Username: "owner", Email: "owner@example.com", Role: users.RoleSuperAdmin, Status: users.StatusActive}); err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "u-subject", Username: "subject", Email: "subject@example.com", Role: users.RoleAppUser, Status: users.StatusActive, AuthSource: users.AuthSourceCorpGateway}); err != nil {
		t.Fatalf("CreateUser subject: %v", err)
	}
	if err := db.UpsertExternalIdentity(ctx, &store.ExternalIdentityRecord{Provider: enterpriseauth.ProviderCorpGateway, ExternalID: "W001", UserID: "u-subject", Status: users.StatusActive}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-msg", UserID: "u-owner", Name: "Messages", SourceType: "api_key", SourceID: "k-admin"}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	for _, content := range []string{"one", "two", "three"} {
		if err := db.AppendSessionMessage(ctx, "u-subject", "agt-msg", "sess-msg", store.SessionMessage{Role: "user", Content: content}); err != nil {
			t.Fatalf("AppendSessionMessage: %v", err)
		}
	}

	first := serveWithSubject(t, srv, http.MethodGet, "/v1/agents/agt-msg/sessions/sess-msg/messages?limit=2", nil)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	var firstBody listMessagesBody
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if len(firstBody.Items) != 2 || firstBody.Items[0]["content"] != "three" || firstBody.Items[1]["content"] != "two" {
		t.Fatalf("first items = %+v", firstBody.Items)
	}
	if firstBody.NextCursor == "" {
		t.Fatalf("missing first next_cursor: %+v", firstBody)
	}

	second := serveWithSubject(t, srv, http.MethodGet, "/v1/agents/agt-msg/sessions/sess-msg/messages?limit=2&cursor="+firstBody.NextCursor, nil)
	if second.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", second.Code, second.Body.String())
	}
	var secondBody listMessagesBody
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if len(secondBody.Items) != 1 || secondBody.Items[0]["content"] != "one" {
		t.Fatalf("second items = %+v", secondBody.Items)
	}
	if secondBody.NextCursor != "" {
		t.Fatalf("second next_cursor = %q, want empty", secondBody.NextCursor)
	}
}

func TestListAgentsConsumesCursor(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "u-owner", Username: "owner", Email: "owner@example.com", Role: users.RoleSuperAdmin, Status: users.StatusActive}); err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	for _, id := range []string{"agt-a", "agt-b", "agt-c"} {
		if err := db.SaveAgent(ctx, &store.AgentRecord{ID: id, UserID: "u-owner", Name: id, SourceType: "api_key", SourceID: "k-admin"}); err != nil {
			t.Fatalf("SaveAgent %s: %v", id, err)
		}
		time.Sleep(time.Millisecond)
	}

	firstReq := requestWithIdentity(t, http.MethodGet, "/v1/agents?limit=2", nil, adminIdentity())
	first := httptest.NewRecorder()
	srv.handleListAgents(first, firstReq)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	var firstBody struct {
		Items      []agentResponse `json:"items"`
		NextCursor string          `json:"next_cursor"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if len(firstBody.Items) != 2 || firstBody.NextCursor == "" {
		t.Fatalf("first page = %+v", firstBody)
	}

	secondReq := requestWithIdentity(t, http.MethodGet, "/v1/agents?limit=2&cursor="+firstBody.NextCursor, nil, adminIdentity())
	second := httptest.NewRecorder()
	srv.handleListAgents(second, secondReq)
	if second.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", second.Code, second.Body.String())
	}
	var secondBody struct {
		Items      []agentResponse `json:"items"`
		NextCursor string          `json:"next_cursor"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if len(secondBody.Items) != 1 || secondBody.NextCursor != "" {
		t.Fatalf("second page = %+v", secondBody)
	}
}

func TestListSessionsConsumesCursor(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	seedSubjectAgent(t, db)
	for _, id := range []string{"sess-a", "sess-b", "sess-c"} {
		if err := db.SaveSession(ctx, "u-subject", "agt-msg", id, &store.SessionRecord{}); err != nil {
			t.Fatalf("SaveSession %s: %v", id, err)
		}
		time.Sleep(time.Millisecond)
	}

	first := serveListSessions(t, srv, "/v1/agents/agt-msg/sessions?limit=2")
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	var firstBody struct {
		Items      []sessionResponse `json:"items"`
		NextCursor string            `json:"next_cursor"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if len(firstBody.Items) != 2 || firstBody.NextCursor == "" {
		t.Fatalf("first page = %+v", firstBody)
	}

	second := serveListSessions(t, srv, "/v1/agents/agt-msg/sessions?limit=2&cursor="+firstBody.NextCursor)
	if second.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", second.Code, second.Body.String())
	}
	var secondBody struct {
		Items      []sessionResponse `json:"items"`
		NextCursor string            `json:"next_cursor"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if len(secondBody.Items) != 1 || secondBody.NextCursor != "" {
		t.Fatalf("second page = %+v", secondBody)
	}
}

func TestWorkspaceFilesDoesNotUseNonUserScopedStore(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedSubjectAgent(t, db)
	if err := db.SaveSession(ctx, "u-subject", "agt-msg", "sess-msg", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	srv := New(db, failListWorkspaceStore{}, Options{})

	req := requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-msg/workspace/files?session_id=sess-msg", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleListWorkspaceFiles)(rr, req)

	if rr.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
}

type listMessagesBody struct {
	Items      []map[string]any `json:"items"`
	NextCursor string           `json:"next_cursor"`
}

func openTestDB(t *testing.T) *store.DBStore {
	t.Helper()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func adminIdentity() auth.Identity {
	return auth.Identity{
		UserID:     "u-admin",
		Role:       users.RoleSuperAdmin,
		AuthMethod: "apikey",
		APIKeyID:   "k-admin",
		APIKeyType: users.APIKeyTypeAdmin,
	}
}

func requestWithIdentity(t *testing.T, method, target string, body any, ident auth.Identity) *http.Request {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
	}
	req := httptest.NewRequest(method, target, bytes.NewReader(raw))
	return req.WithContext(auth.WithIdentity(req.Context(), ident))
}

func serveWithSubject(t *testing.T, srv *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	req := requestWithIdentity(t, method, target, body, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.SetPathValue("session_id", "sess-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleListMessages)(rr, req)
	return rr
}

func serveListSessions(t *testing.T, srv *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := requestWithIdentity(t, http.MethodGet, target, nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleListSessions)(rr, req)
	return rr
}

func seedSubjectAgent(t *testing.T, db *store.DBStore) {
	t.Helper()
	ctx := context.Background()
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "u-owner", Username: "owner", Email: "owner@example.com", Role: users.RoleSuperAdmin, Status: users.StatusActive}); err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	if err := db.CreateUser(ctx, &store.UserRecord{ID: "u-subject", Username: "subject", Email: "subject@example.com", Role: users.RoleAppUser, Status: users.StatusActive, AuthSource: users.AuthSourceCorpGateway}); err != nil {
		t.Fatalf("CreateUser subject: %v", err)
	}
	if err := db.UpsertExternalIdentity(ctx, &store.ExternalIdentityRecord{Provider: enterpriseauth.ProviderCorpGateway, ExternalID: "W001", UserID: "u-subject", Status: users.StatusActive}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-msg", UserID: "u-owner", Name: "Messages", SourceType: "api_key", SourceID: "k-admin"}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
}

type failListWorkspaceStore struct{}

func (failListWorkspaceStore) Put(context.Context, string, string, string, string, io.Reader, int64, string) error {
	return nil
}

func (failListWorkspaceStore) Get(context.Context, string, string, string, string) (io.ReadCloser, error) {
	return nil, workspace.ErrNotFound
}

func (failListWorkspaceStore) Stat(context.Context, string, string, string, string) (*workspace.ObjectInfo, error) {
	return nil, workspace.ErrNotFound
}

func (failListWorkspaceStore) List(context.Context, string, string, string) ([]workspace.ObjectInfo, error) {
	return nil, errors.New("workspace.List must not be called by v1 handler")
}

func (failListWorkspaceStore) Delete(context.Context, string, string, string, string) error {
	return nil
}

func (failListWorkspaceStore) Move(context.Context, string, string, string, string, string) error {
	return nil
}

func (failListWorkspaceStore) SignedURL(context.Context, string, string, string, string, time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}
