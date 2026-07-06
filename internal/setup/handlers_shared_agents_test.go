package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestSharedAgentsHandlers(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	ownerRec, err := s.dataStore.GetUser(ctx, owner.ID)
	if err != nil {
		t.Fatalf("GetUser owner: %v", err)
	}
	ownerRec.DisplayName = "Shared Owner"
	if err := s.dataStore.UpdateUser(ctx, ownerRec); err != nil {
		t.Fatalf("UpdateUser owner: %v", err)
	}
	viewer := createAuthTestUser(t, ctx, s.accounts, "shared-viewer", "user")

	publicAgent := &store.AgentRecord{
		ID:         "agt_shared_public",
		UserID:     owner.ID,
		Name:       "Public Shared",
		Config:     map[string]any{"description": "public desc"},
		Visibility: store.AgentVisibilityPublic,
	}
	if err := s.dataStore.SaveAgent(ctx, publicAgent); err != nil {
		t.Fatalf("SaveAgent public: %v", err)
	}
	ownPublic := &store.AgentRecord{
		ID:         "agt_shared_own_public",
		UserID:     viewer.ID,
		Name:       "Own Public",
		Visibility: store.AgentVisibilityPublic,
	}
	if err := s.dataStore.SaveAgent(ctx, ownPublic); err != nil {
		t.Fatalf("SaveAgent own public: %v", err)
	}
	restrictedAgent := &store.AgentRecord{
		ID:         "agt_shared_restricted",
		UserID:     owner.ID,
		Name:       "Restricted Shared",
		Visibility: store.AgentVisibilityRestricted,
	}
	if err := s.dataStore.SaveAgent(ctx, restrictedAgent); err != nil {
		t.Fatalf("SaveAgent restricted: %v", err)
	}
	if err := s.dataStore.ReplaceAgentACL(ctx, restrictedAgent.ID, []store.AgentACLRecord{
		{AgentID: restrictedAgent.ID, PrincipalType: store.AgentACLPrincipalUser, PrincipalID: viewer.ID, Permission: store.AgentACLPermissionChat},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL: %v", err)
	}

	publicReq := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/shared/public?limit=1&offset=0", viewer.ID)
	publicRR := httptest.NewRecorder()
	s.authMiddleware(s.handleListPublicSharedAgents)(publicRR, publicReq)
	if publicRR.Code != http.StatusOK {
		t.Fatalf("public status = %d, want %d body=%s", publicRR.Code, http.StatusOK, publicRR.Body.String())
	}
	var publicResp struct {
		Agents []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			UserID      string `json:"userId"`
			OwnerName   string `json:"ownerDisplayName"`
			Role        string `json:"role"`
			Visibility  string `json:"visibility"`
			IsPublic    bool   `json:"isPublic"`
		} `json:"agents"`
		Offset  int  `json:"offset"`
		Limit   int  `json:"limit"`
		HasMore bool `json:"hasMore"`
	}
	if err := json.NewDecoder(bytes.NewReader(publicRR.Body.Bytes())).Decode(&publicResp); err != nil {
		t.Fatalf("decode public response: %v", err)
	}
	if len(publicResp.Agents) != 1 {
		t.Fatalf("public agents len = %d, want 1", len(publicResp.Agents))
	}
	if publicResp.Agents[0].ID != publicAgent.ID {
		t.Fatalf("public agent id = %q, want %q", publicResp.Agents[0].ID, publicAgent.ID)
	}
	if publicResp.Agents[0].Role != "viewer" {
		t.Fatalf("public role = %q, want viewer", publicResp.Agents[0].Role)
	}
	if publicResp.Agents[0].Description != "public desc" {
		t.Fatalf("public description = %q, want public desc", publicResp.Agents[0].Description)
	}
	if publicResp.Agents[0].OwnerName != "Shared Owner" {
		t.Fatalf("public ownerDisplayName = %q, want Shared Owner", publicResp.Agents[0].OwnerName)
	}
	if publicResp.Limit != 1 || publicResp.Offset != 0 {
		t.Fatalf("public paging = limit %d offset %d, want 1/0", publicResp.Limit, publicResp.Offset)
	}

	restrictedReq := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/shared/restricted?limit=20&offset=0", viewer.ID)
	restrictedRR := httptest.NewRecorder()
	s.authMiddleware(s.handleListRestrictedSharedAgents)(restrictedRR, restrictedReq)
	if restrictedRR.Code != http.StatusOK {
		t.Fatalf("restricted status = %d, want %d body=%s", restrictedRR.Code, http.StatusOK, restrictedRR.Body.String())
	}
	var restrictedResp struct {
		Agents []struct {
			ID         string `json:"id"`
			Role       string `json:"role"`
			Visibility string `json:"visibility"`
		} `json:"agents"`
		Offset  int  `json:"offset"`
		Limit   int  `json:"limit"`
		HasMore bool `json:"hasMore"`
	}
	if err := json.NewDecoder(bytes.NewReader(restrictedRR.Body.Bytes())).Decode(&restrictedResp); err != nil {
		t.Fatalf("decode restricted response: %v", err)
	}
	if len(restrictedResp.Agents) != 1 {
		t.Fatalf("restricted agents len = %d, want 1", len(restrictedResp.Agents))
	}
	if restrictedResp.Agents[0].ID != restrictedAgent.ID {
		t.Fatalf("restricted agent id = %q, want %q", restrictedResp.Agents[0].ID, restrictedAgent.ID)
	}
	if restrictedResp.Agents[0].Role != "viewer" {
		t.Fatalf("restricted role = %q, want viewer", restrictedResp.Agents[0].Role)
	}
	if restrictedResp.Agents[0].Visibility != store.AgentVisibilityRestricted {
		t.Fatalf("restricted visibility = %q, want %q", restrictedResp.Agents[0].Visibility, store.AgentVisibilityRestricted)
	}
}

func TestSharedAgentsHandlersRejectInvalidPaging(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, regular := newAuthTestServer(t, ctx)

	req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/shared/public?limit=0", regular.ID)
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleListPublicSharedAgents)(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid limit status = %d, want %d", rr.Code, http.StatusBadRequest)
	}

	req = authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/shared/restricted?offset=-1", regular.ID)
	rr = httptest.NewRecorder()
	s.authMiddleware(s.handleListRestrictedSharedAgents)(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid offset status = %d, want %d", rr.Code, http.StatusBadRequest)
	}
}
