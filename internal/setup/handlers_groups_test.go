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

func TestAgentRestrictedACLAllowsGroupMemberRead(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	member := createAuthTestUser(t, ctx, s.accounts, "member", "user")
	outsider := createAuthTestUser(t, ctx, s.accounts, "outsider", "user")

	agent := &store.AgentRecord{
		ID:         "agt_restricted",
		UserID:     owner.ID,
		Name:       "Restricted Agent",
		Visibility: store.AgentVisibilityPrivate,
	}
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	group := &store.GroupRecord{
		ID:     "grp_team",
		UserID: owner.ID,
		Name:   "Team",
	}
	if err := s.dataStore.SaveGroup(ctx, group); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	if err := s.dataStore.SetGroupMembers(ctx, group.ID, []store.GroupMemberRecord{
		{GroupID: group.ID, UserID: owner.ID, Role: "owner"},
		{GroupID: group.ID, UserID: member.ID, Role: "member"},
	}); err != nil {
		t.Fatalf("SetGroupMembers: %v", err)
	}
	if err := s.dataStore.ReplaceAgentACL(ctx, agent.ID, []store.AgentACLRecord{
		{
			AgentID:         agent.ID,
			PrincipalType:   store.AgentACLPrincipalGroup,
			PrincipalID:     group.ID,
			Permission:      store.AgentACLPermissionChat,
			CreatedByUserID: owner.ID,
		},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL: %v", err)
	}
	agent.Visibility = store.AgentVisibilityRestricted
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent restricted: %v", err)
	}

	getHandler := s.authMiddleware(s.handleGetAgent)

	t.Run("group member can read", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/"+agent.ID, member.ID)
		req.SetPathValue("id", agent.ID)
		getHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
		}
	})

	t.Run("outsider is forbidden", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/"+agent.ID, outsider.ID)
		req.SetPathValue("id", agent.ID)
		getHandler(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusForbidden)
		}
	})
}

func TestAgentRestrictedACLAllowsDirectUserRead(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	allowed := createAuthTestUser(t, ctx, s.accounts, "direct-allowed", "user")
	outsider := createAuthTestUser(t, ctx, s.accounts, "direct-outsider", "user")

	agent := &store.AgentRecord{
		ID:         "agt_restricted_direct",
		UserID:     owner.ID,
		Name:       "Restricted Direct Agent",
		Visibility: store.AgentVisibilityRestricted,
	}
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	if err := s.dataStore.ReplaceAgentACL(ctx, agent.ID, []store.AgentACLRecord{
		{
			AgentID:         agent.ID,
			PrincipalType:   store.AgentACLPrincipalUser,
			PrincipalID:     allowed.ID,
			Permission:      store.AgentACLPermissionChat,
			CreatedByUserID: owner.ID,
		},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL: %v", err)
	}

	getHandler := s.authMiddleware(s.handleGetAgent)

	t.Run("direct user can read", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/"+agent.ID, allowed.ID)
		req.SetPathValue("id", agent.ID)
		getHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
		}
	})

	t.Run("non-grantee is forbidden", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/"+agent.ID, outsider.ID)
		req.SetPathValue("id", agent.ID)
		getHandler(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", rr.Code, http.StatusForbidden)
		}
	})
}

func TestOwnerCanManageGroupsAndACL(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	member := createAuthTestUser(t, ctx, s.accounts, "group-member", "user")
	agent := &store.AgentRecord{
		ID:     "agt_manage_acl",
		UserID: owner.ID,
		Name:   "Manage ACL",
	}
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	createGroupBody := `{"name":"Readers","members":["` + member.ID + `"]}`
	createGroupReq := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/groups", owner.ID, createGroupBody)
	createGroupRR := httptest.NewRecorder()
	s.authMiddleware(s.handleCreateGroup)(createGroupRR, createGroupReq)
	if createGroupRR.Code != http.StatusOK {
		t.Fatalf("create group status = %d, want %d", createGroupRR.Code, http.StatusOK)
	}
	var createGroupResp struct {
		Group store.GroupRecord `json:"group"`
	}
	if err := json.NewDecoder(bytes.NewReader(createGroupRR.Body.Bytes())).Decode(&createGroupResp); err != nil {
		t.Fatalf("decode create group: %v", err)
	}
	if createGroupResp.Group.ID == "" {
		t.Fatal("created group id is empty")
	}

	putACLBody := `{"visibility":"restricted","entries":[{"principalType":"group","principalId":"` + createGroupResp.Group.ID + `"}]}`
	putACLReq := authTestJSONRequest(t, ctx, resolver, http.MethodPut, "/api/agents/"+agent.ID+"/acl", owner.ID, putACLBody)
	putACLReq.SetPathValue("id", agent.ID)
	putACLRR := httptest.NewRecorder()
	s.authMiddleware(s.handlePutAgentACL)(putACLRR, putACLReq)
	if putACLRR.Code != http.StatusOK {
		t.Fatalf("put acl status = %d, want %d", putACLRR.Code, http.StatusOK)
	}

	rec, err := s.dataStore.GetAgent(ctx, agent.ID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	if rec.Visibility != store.AgentVisibilityRestricted {
		t.Fatalf("visibility = %q, want %q", rec.Visibility, store.AgentVisibilityRestricted)
	}
	ok, err := s.dataStore.UserCanAccessAgentACL(ctx, agent.ID, member.ID)
	if err != nil {
		t.Fatalf("UserCanAccessAgentACL: %v", err)
	}
	if !ok {
		t.Fatal("group member should have ACL access")
	}
}

func TestCreateGroupDoesNotAutoAddOwner(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	member := createAuthTestUser(t, ctx, s.accounts, "group-member-only", "user")

	body := `{"name":"Readers","members":["` + member.ID + `"]}`
	req := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/groups", owner.ID, body)
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleCreateGroup)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	var resp struct {
		Group store.GroupRecord `json:"group"`
	}
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	members, err := s.dataStore.ListGroupMembers(ctx, resp.Group.ID)
	if err != nil {
		t.Fatalf("ListGroupMembers: %v", err)
	}
	if len(members) != 1 {
		t.Fatalf("members len = %d, want 1", len(members))
	}
	if members[0].UserID != member.ID {
		t.Fatalf("member userID = %q, want %q", members[0].UserID, member.ID)
	}
	if members[0].Role != "member" {
		t.Fatalf("member role = %q, want member", members[0].Role)
	}
}
