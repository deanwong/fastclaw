package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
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
	if firstBody.NextCursor == nil || *firstBody.NextCursor != 1 {
		t.Fatalf("first next_cursor = %v, want 1", firstBody.NextCursor)
	}
	if firstBody.Items[0]["cursor"] != float64(2) || firstBody.Items[0]["id"] != float64(2) {
		t.Fatalf("first message cursor/id = %+v", firstBody.Items[0])
	}

	second := serveWithSubject(t, srv, http.MethodGet, "/v1/agents/agt-msg/sessions/sess-msg/messages?limit=2&cursor="+strconv.FormatInt(*firstBody.NextCursor, 10), nil)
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
	if secondBody.NextCursor != nil {
		t.Fatalf("second next_cursor = %v, want nil", *secondBody.NextCursor)
	}
}

func TestListAgentsUsesPageNoPagination(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	seedSubjectAgent(t, db)
	for _, id := range []string{"agt-a", "agt-b", "agt-c"} {
		if err := db.SaveAgent(ctx, &store.AgentRecord{ID: id, UserID: "u-subject", Name: id}); err != nil {
			t.Fatalf("SaveAgent %s: %v", id, err)
		}
		time.Sleep(time.Millisecond)
	}

	firstReq := requestWithIdentity(t, http.MethodGet, "/v1/agents?pagesize=2", nil, adminIdentity())
	firstReq.Header.Set(subjectWorkcodeHeader, "W001")
	first := httptest.NewRecorder()
	srv.handleListAgents(first, firstReq)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	var firstBody struct {
		Pager struct {
			Total      int             `json:"total"`
			PageNo     int             `json:"pageno"`
			PageSize   int             `json:"pagesize"`
			HasNext    bool            `json:"hasnext"`
			SortOption sortOption      `json:"sort_option"`
			Data       []agentResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if firstBody.Pager.Total != 4 || firstBody.Pager.PageNo != 1 || firstBody.Pager.PageSize != 2 ||
		len(firstBody.Pager.Data) != 2 || !firstBody.Pager.HasNext {
		t.Fatalf("first page = %+v", firstBody)
	}
	if firstBody.Pager.SortOption.Field != "created_at" || firstBody.Pager.SortOption.Order != "desc" {
		t.Fatalf("sort option = %+v", firstBody.Pager.SortOption)
	}

	secondReq := requestWithIdentity(t, http.MethodGet, "/v1/agents?pageno=2&pagesize=2", nil, adminIdentity())
	secondReq.Header.Set(subjectWorkcodeHeader, "W001")
	second := httptest.NewRecorder()
	srv.handleListAgents(second, secondReq)
	if second.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", second.Code, second.Body.String())
	}
	var secondBody struct {
		Pager struct {
			Total    int             `json:"total"`
			PageNo   int             `json:"pageno"`
			PageSize int             `json:"pagesize"`
			HasNext  bool            `json:"hasnext"`
			Data     []agentResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if secondBody.Pager.Total != 4 || secondBody.Pager.PageNo != 2 ||
		len(secondBody.Pager.Data) != 2 || secondBody.Pager.HasNext {
		t.Fatalf("second page = %+v", secondBody)
	}

	ascReq := requestWithIdentity(t, http.MethodGet, "/v1/agents?pagesize=4&sort_field=id&sort_order=asc", nil, adminIdentity())
	ascReq.Header.Set(subjectWorkcodeHeader, "W001")
	asc := httptest.NewRecorder()
	srv.handleListAgents(asc, ascReq)
	if asc.Code != http.StatusOK {
		t.Fatalf("asc status = %d, body = %s", asc.Code, asc.Body.String())
	}
	var ascBody struct {
		Pager struct {
			SortOption sortOption      `json:"sort_option"`
			Data       []agentResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(asc.Body.Bytes(), &ascBody); err != nil {
		t.Fatalf("decode asc: %v", err)
	}
	if ascBody.Pager.SortOption.Field != "id" || ascBody.Pager.SortOption.Order != "asc" {
		t.Fatalf("sort option = %+v", ascBody.Pager.SortOption)
	}
	if len(ascBody.Pager.Data) != 4 || ascBody.Pager.Data[0].ID != "agt-a" || ascBody.Pager.Data[3].ID != "agt-msg" {
		t.Fatalf("asc order = %+v", ascBody.Pager.Data)
	}
}

func TestListSessionsUsesPageNoPagination(t *testing.T) {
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

	first := serveListSessions(t, srv, "/v1/agents/agt-msg/sessions?pagesize=2")
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}
	var firstBody struct {
		Pager struct {
			Total    int               `json:"total"`
			PageNo   int               `json:"pageno"`
			PageSize int               `json:"pagesize"`
			HasNext  bool              `json:"hasnext"`
			Data     []sessionResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if firstBody.Pager.Total != 3 || firstBody.Pager.PageNo != 1 || firstBody.Pager.PageSize != 2 ||
		len(firstBody.Pager.Data) != 2 || !firstBody.Pager.HasNext {
		t.Fatalf("first page = %+v", firstBody)
	}
	if firstBody.Pager.Data[0].ID != "sess-c" || firstBody.Pager.Data[1].ID != "sess-b" {
		t.Fatalf("default order = %+v, want sess-c,sess-b", firstBody.Pager.Data)
	}
	if firstBody.Pager.Data[0].UserID != "u-subject" {
		t.Fatalf("user_id = %q, want u-subject", firstBody.Pager.Data[0].UserID)
	}
	var rawFirst map[string]any
	if err := json.Unmarshal(first.Body.Bytes(), &rawFirst); err != nil {
		t.Fatalf("decode raw first: %v", err)
	}
	firstPager := rawFirst["pager"].(map[string]any)
	firstData := firstPager["data"].([]any)
	firstItem := firstData[0].(map[string]any)
	if _, ok := firstItem["subject"]; ok {
		t.Fatalf("session item leaked nested subject: %s", first.Body.String())
	}
	if title, ok := firstItem["title"]; !ok || title != "" {
		t.Fatalf("session title field = (%v,%v), want present empty string; body=%s", title, ok, first.Body.String())
	}

	second := serveListSessions(t, srv, "/v1/agents/agt-msg/sessions?pageno=2&pagesize=2")
	if second.Code != http.StatusOK {
		t.Fatalf("second status = %d, body = %s", second.Code, second.Body.String())
	}
	var secondBody struct {
		Pager struct {
			Total   int               `json:"total"`
			PageNo  int               `json:"pageno"`
			HasNext bool              `json:"hasnext"`
			Data    []sessionResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if secondBody.Pager.Total != 3 || secondBody.Pager.PageNo != 2 ||
		len(secondBody.Pager.Data) != 1 || secondBody.Pager.HasNext {
		t.Fatalf("second page = %+v", secondBody)
	}

	asc := serveListSessions(t, srv, "/v1/agents/agt-msg/sessions?pagesize=3&sort_field=id&sort_order=asc")
	if asc.Code != http.StatusOK {
		t.Fatalf("asc status = %d, body = %s", asc.Code, asc.Body.String())
	}
	var ascBody struct {
		Pager struct {
			SortOption sortOption        `json:"sort_option"`
			Data       []sessionResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(asc.Body.Bytes(), &ascBody); err != nil {
		t.Fatalf("decode asc: %v", err)
	}
	if ascBody.Pager.SortOption.Field != "id" || ascBody.Pager.SortOption.Order != "asc" {
		t.Fatalf("sort option = %+v", ascBody.Pager.SortOption)
	}
	if len(ascBody.Pager.Data) != 3 || ascBody.Pager.Data[0].ID != "sess-a" || ascBody.Pager.Data[2].ID != "sess-c" {
		t.Fatalf("asc order = %+v", ascBody.Pager.Data)
	}
}

func TestCreateSessionDefaultsToAPIChannel(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	seedSubjectAgent(t, db)

	req := requestWithIdentity(t, http.MethodPost, "/v1/agents/agt-msg/sessions", map[string]any{
		"title": "API session",
	}, adminIdentity())
	req.SetPathValue("agent_id", "agt-msg")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleCreateSession)(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rr.Code, rr.Body.String())
	}
	var body struct {
		Session sessionResponse `json:"session"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Session.ID == "" || body.Session.Channel != "api" || body.Session.ChatID != body.Session.ID {
		t.Fatalf("session = %+v, want api channel with chat_id=session id", body.Session)
	}
	rec, err := db.GetSession(ctx, "u-subject", "agt-msg", body.Session.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if rec.Channel != "api" || rec.ChatID != body.Session.ID {
		t.Fatalf("stored route = %q/%q, want api/session id", rec.Channel, rec.ChatID)
	}
}

type listMessagesBody struct {
	Items      []map[string]any `json:"items"`
	NextCursor *int64           `json:"next_cursor"`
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
