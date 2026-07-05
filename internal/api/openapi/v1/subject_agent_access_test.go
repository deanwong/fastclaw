package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

func TestListAgentsUsesSubjectAccess(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	seedSubjectAgent(t, db)
	createV1Subject(t, db, "u-other", "other", "W002")
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-natural", UserID: "u-subject", Name: "Natural"}); err != nil {
		t.Fatalf("SaveAgent subject: %v", err)
	}
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-other-private", UserID: "u-other", Name: "Other"}); err != nil {
		t.Fatalf("SaveAgent other private: %v", err)
	}
	if err := db.SaveAgent(ctx, &store.AgentRecord{
		ID: "agt-other-public", UserID: "u-other", Name: "Public", Visibility: store.AgentVisibilityPublic,
	}); err != nil {
		t.Fatalf("SaveAgent public: %v", err)
	}

	rr := serveListAgentsForSubject(t, srv, "/v1/agents?pagesize=20", "W001")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Pager struct {
			Total int             `json:"total"`
			Data  []agentResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	ids := map[string]bool{}
	for _, agent := range body.Pager.Data {
		ids[agent.ID] = true
	}
	if !ids["agt-msg"] || !ids["agt-natural"] || !ids["agt-other-public"] {
		t.Fatalf("missing accessible agents: %+v", ids)
	}
	if ids["agt-other-private"] {
		t.Fatalf("private foreign agent leaked: %+v", ids)
	}
	if body.Pager.Total != 3 {
		t.Fatalf("total = %d, want 3; ids=%+v", body.Pager.Total, ids)
	}
}

func TestListSessionsAllowsSubjectOwnedNaturalAgent(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	seedSubjectAgent(t, db)
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-natural", UserID: "u-subject", Name: "Natural"}); err != nil {
		t.Fatalf("SaveAgent natural: %v", err)
	}
	if err := db.SaveSession(ctx, "u-subject", "agt-natural", "sess-natural", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession natural: %v", err)
	}

	req := requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-natural/sessions?pagesize=10", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-natural")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.withSubject(srv.handleListSessions)(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Pager struct {
			Data []sessionResponse `json:"data"`
		} `json:"pager"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if len(body.Pager.Data) != 1 || body.Pager.Data[0].ID != "sess-natural" {
		t.Fatalf("items = %+v", body.Pager.Data)
	}
	if body.Pager.Data[0].UserID != "u-subject" {
		t.Fatalf("user_id = %q, want u-subject", body.Pager.Data[0].UserID)
	}
}

func TestSubjectMarkdownAllowsSubjectReadableNaturalAgent(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	srv := New(db, nil, Options{})
	seedSubjectAgent(t, db)
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-natural", UserID: "u-subject", Name: "Natural"}); err != nil {
		t.Fatalf("SaveAgent natural: %v", err)
	}

	req := requestWithIdentity(t, http.MethodGet, "/v1/agents/agt-natural/markdown/USER.md", nil, adminIdentity())
	req.SetPathValue("agent_id", "agt-natural")
	req.SetPathValue("name", "USER.md")
	req.Header.Set(subjectWorkcodeHeader, "W001")
	rr := httptest.NewRecorder()
	srv.handleGetMarkdown(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var body struct {
		Scope   string `json:"scope"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Scope != "user" || body.Content != "" {
		t.Fatalf("body = %+v", body)
	}
	var raw map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw body: %v", err)
	}
	if _, ok := raw["source"]; ok {
		t.Fatalf("markdown response leaked source: %s", rr.Body.String())
	}
}

func createV1Subject(t *testing.T, db *store.DBStore, id, username, workcode string) {
	t.Helper()
	ctx := context.Background()
	if err := db.CreateUser(ctx, &store.UserRecord{
		ID: id, Username: username, Email: username + "@example.com", Role: users.RoleAppUser,
		Status: users.StatusActive, AuthSource: users.AuthSourceCorpGateway,
	}); err != nil {
		t.Fatalf("CreateUser %s: %v", id, err)
	}
	if err := db.UpsertExternalIdentity(ctx, &store.ExternalIdentityRecord{
		Provider: enterpriseauth.ProviderCorpGateway, ExternalID: workcode, UserID: id, Status: users.StatusActive,
	}); err != nil {
		t.Fatalf("UpsertExternalIdentity %s: %v", workcode, err)
	}
}

func serveListAgentsForSubject(t *testing.T, srv *Server, target, workcode string) *httptest.ResponseRecorder {
	t.Helper()
	req := requestWithIdentity(t, http.MethodGet, target, nil, adminIdentity())
	req.Header.Set(subjectWorkcodeHeader, workcode)
	rr := httptest.NewRecorder()
	srv.handleListAgents(rr, req)
	return rr
}
