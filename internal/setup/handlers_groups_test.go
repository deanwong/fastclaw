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

func TestSystemGroupManagementRequiresAdmin(t *testing.T) {
	ctx := context.Background()
	s, resolver, admin, regular := newAuthTestServer(t, ctx)
	member := createAuthTestUser(t, ctx, s.accounts, "system-group-member", "user")

	body := `{"scope":"system","name":"All Staff","members":["` + member.ID + `"]}`
	createReq := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/groups", admin.ID, body)
	createRR := httptest.NewRecorder()
	s.authMiddleware(s.handleCreateGroup)(createRR, createReq)
	if createRR.Code != http.StatusOK {
		t.Fatalf("admin create system group status = %d, want %d", createRR.Code, http.StatusOK)
	}
	var createResp struct {
		Group store.GroupRecord `json:"group"`
	}
	if err := json.NewDecoder(bytes.NewReader(createRR.Body.Bytes())).Decode(&createResp); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if createResp.Group.Scope != store.GroupScopeSystem {
		t.Fatalf("scope = %q, want %q", createResp.Group.Scope, store.GroupScopeSystem)
	}
	if createResp.Group.UserID != "" {
		t.Fatalf("system group userID = %q, want empty", createResp.Group.UserID)
	}

	regularCreateReq := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/groups", regular.ID, `{"scope":"system","name":"Forbidden"}`)
	regularCreateRR := httptest.NewRecorder()
	s.authMiddleware(s.handleCreateGroup)(regularCreateRR, regularCreateReq)
	if regularCreateRR.Code != http.StatusForbidden {
		t.Fatalf("regular create system group status = %d, want %d", regularCreateRR.Code, http.StatusForbidden)
	}

	updateReq := authTestJSONRequest(t, ctx, resolver, http.MethodPut, "/api/groups/"+createResp.Group.ID, regular.ID, `{"name":"Nope"}`)
	updateReq.SetPathValue("id", createResp.Group.ID)
	updateRR := httptest.NewRecorder()
	s.authMiddleware(s.handleUpdateGroup)(updateRR, updateReq)
	if updateRR.Code != http.StatusForbidden {
		t.Fatalf("regular update system group status = %d, want %d", updateRR.Code, http.StatusForbidden)
	}

	listReq := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/groups", regular.ID)
	listRR := httptest.NewRecorder()
	s.authMiddleware(s.handleListGroups)(listRR, listReq)
	if listRR.Code != http.StatusOK {
		t.Fatalf("regular list groups status = %d, want %d", listRR.Code, http.StatusOK)
	}
	var listResp struct {
		Groups []struct {
			ID    string `json:"id"`
			Scope string `json:"scope"`
		} `json:"groups"`
	}
	if err := json.NewDecoder(bytes.NewReader(listRR.Body.Bytes())).Decode(&listResp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	foundSystem := false
	for _, g := range listResp.Groups {
		if g.ID == createResp.Group.ID && g.Scope == store.GroupScopeSystem {
			foundSystem = true
		}
	}
	if !foundSystem {
		t.Fatal("regular user should see system groups for ACL selection")
	}
}

func TestAgentACLAllowsSystemGroup(t *testing.T) {
	ctx := context.Background()
	s, resolver, admin, owner := newAuthTestServer(t, ctx)
	member := createAuthTestUser(t, ctx, s.accounts, "system-acl-member", "user")

	group := &store.GroupRecord{
		ID:    "grp_system_acl",
		Scope: store.GroupScopeSystem,
		Name:  "System ACL Group",
	}
	if err := s.dataStore.SaveGroup(ctx, group); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	if err := s.dataStore.SetGroupMembers(ctx, group.ID, []store.GroupMemberRecord{
		{GroupID: group.ID, UserID: member.ID, Role: "member"},
	}); err != nil {
		t.Fatalf("SetGroupMembers: %v", err)
	}
	agent := &store.AgentRecord{
		ID:     "agt_system_group_acl",
		UserID: owner.ID,
		Name:   "System Group ACL",
	}
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	putACLBody := `{"visibility":"restricted","entries":[{"principalType":"group","principalId":"` + group.ID + `"}]}`
	putACLReq := authTestJSONRequest(t, ctx, resolver, http.MethodPut, "/api/agents/"+agent.ID+"/acl", owner.ID, putACLBody)
	putACLReq.SetPathValue("id", agent.ID)
	putACLRR := httptest.NewRecorder()
	s.authMiddleware(s.handlePutAgentACL)(putACLRR, putACLReq)
	if putACLRR.Code != http.StatusOK {
		t.Fatalf("owner put system group acl status = %d, want %d body=%s", putACLRR.Code, http.StatusOK, putACLRR.Body.String())
	}

	getReq := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/"+agent.ID, member.ID)
	getReq.SetPathValue("id", agent.ID)
	getRR := httptest.NewRecorder()
	s.authMiddleware(s.handleGetAgent)(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("system group member read status = %d, want %d", getRR.Code, http.StatusOK)
	}

	deleteReq := authTestRequest(t, ctx, resolver, http.MethodDelete, "/api/groups/"+group.ID, admin.ID)
	deleteReq.SetPathValue("id", group.ID)
	deleteRR := httptest.NewRecorder()
	s.authMiddleware(s.handleDeleteGroup)(deleteRR, deleteReq)
	if deleteRR.Code != http.StatusOK {
		t.Fatalf("admin delete system group status = %d, want %d", deleteRR.Code, http.StatusOK)
	}
	ok, err := s.dataStore.UserCanAccessAgentACL(ctx, agent.ID, member.ID)
	if err != nil {
		t.Fatalf("UserCanAccessAgentACL: %v", err)
	}
	if ok {
		t.Fatal("system group ACL should be removed when system group is deleted")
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

func TestListGroupsReturnsPagedSummaries(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	member := createAuthTestUser(t, ctx, s.accounts, "group-member-summary", "user")

	group := &store.GroupRecord{
		ID:     "grp_member_summaries",
		UserID: owner.ID,
		Name:   "Readers",
	}
	if err := s.dataStore.SaveGroup(ctx, group); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	if err := s.dataStore.SetGroupMembers(ctx, group.ID, []store.GroupMemberRecord{
		{GroupID: group.ID, UserID: member.ID, Role: "member"},
	}); err != nil {
		t.Fatalf("SetGroupMembers: %v", err)
	}

	req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/groups?limit=1&offset=0", owner.ID)
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleListGroups)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	var resp struct {
		Groups []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Scope       string `json:"scope"`
			UserID      string `json:"userId"`
			MemberCount int    `json:"memberCount"`
		} `json:"groups"`
		Total   int  `json:"total"`
		Limit   int  `json:"limit"`
		Offset  int  `json:"offset"`
		HasMore bool `json:"hasMore"`
	}
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Groups) != 1 {
		t.Fatalf("groups len = %d, want 1", len(resp.Groups))
	}
	if resp.Total != 1 {
		t.Fatalf("total = %d, want 1", resp.Total)
	}
	if resp.Limit != 1 || resp.Offset != 0 {
		t.Fatalf("paging = limit %d offset %d, want 1/0", resp.Limit, resp.Offset)
	}
	if resp.HasMore {
		t.Fatal("hasMore = true, want false")
	}
	got := resp.Groups[0]
	if got.ID != group.ID {
		t.Fatalf("group id = %q, want %q", got.ID, group.ID)
	}
	if got.Name != group.Name {
		t.Fatalf("group name = %q, want %q", got.Name, group.Name)
	}
	if got.Scope != store.GroupScopeUser {
		t.Fatalf("group scope = %q, want %q", got.Scope, store.GroupScopeUser)
	}
	if got.UserID != owner.ID {
		t.Fatalf("group userId = %q, want %q", got.UserID, owner.ID)
	}
	if got.MemberCount != 1 {
		t.Fatalf("memberCount = %d, want 1", got.MemberCount)
	}
}

func TestGetGroupIncludesMemberUserSummaries(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	member := createAuthTestUser(t, ctx, s.accounts, "group-detail-member", "user")

	group := &store.GroupRecord{
		ID:     "grp_detail_members",
		UserID: owner.ID,
		Name:   "Readers",
	}
	if err := s.dataStore.SaveGroup(ctx, group); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	if err := s.dataStore.SetGroupMembers(ctx, group.ID, []store.GroupMemberRecord{
		{GroupID: group.ID, UserID: member.ID, Role: "member"},
	}); err != nil {
		t.Fatalf("SetGroupMembers: %v", err)
	}

	req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/groups/"+group.ID, owner.ID)
	req.SetPathValue("id", group.ID)
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleGetGroup)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	var resp struct {
		Group struct {
			ID          string   `json:"id"`
			Members     []string `json:"members"`
			MemberCount int      `json:"memberCount"`
			MemberUsers []struct {
				ID          string `json:"id"`
				Username    string `json:"username"`
				Email       string `json:"email"`
				DisplayName string `json:"displayName"`
			} `json:"memberUsers"`
		} `json:"group"`
	}
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Group.ID != group.ID {
		t.Fatalf("group id = %q, want %q", resp.Group.ID, group.ID)
	}
	if len(resp.Group.Members) != 1 || resp.Group.Members[0] != member.ID {
		t.Fatalf("members = %#v, want [%q]", resp.Group.Members, member.ID)
	}
	if resp.Group.MemberCount != 1 {
		t.Fatalf("memberCount = %d, want 1", resp.Group.MemberCount)
	}
	if len(resp.Group.MemberUsers) != 1 {
		t.Fatalf("memberUsers len = %d, want 1", len(resp.Group.MemberUsers))
	}
	if resp.Group.MemberUsers[0].ID != member.ID {
		t.Fatalf("member user id = %q, want %q", resp.Group.MemberUsers[0].ID, member.ID)
	}
	if resp.Group.MemberUsers[0].Username != member.Username {
		t.Fatalf("member username = %q, want %q", resp.Group.MemberUsers[0].Username, member.Username)
	}
	if resp.Group.MemberUsers[0].Email != member.Email {
		t.Fatalf("member email = %q, want %q", resp.Group.MemberUsers[0].Email, member.Email)
	}
}

func TestSearchGroupOptionsFiltersByNameAndScope(t *testing.T) {
	ctx := context.Background()
	s, resolver, admin, owner := newAuthTestServer(t, ctx)

	userGroup := &store.GroupRecord{ID: "grp_ops_user", UserID: owner.ID, Name: "ops-team"}
	if err := s.dataStore.SaveGroup(ctx, userGroup); err != nil {
		t.Fatalf("SaveGroup user: %v", err)
	}
	systemGroup := &store.GroupRecord{ID: "grp_ops_system", Scope: store.GroupScopeSystem, Name: "ops-global"}
	if err := s.dataStore.SaveGroup(ctx, systemGroup); err != nil {
		t.Fatalf("SaveGroup system: %v", err)
	}
	otherSystem := &store.GroupRecord{ID: "grp_sales_system", Scope: store.GroupScopeSystem, Name: "sales-global"}
	if err := s.dataStore.SaveGroup(ctx, otherSystem); err != nil {
		t.Fatalf("SaveGroup other system: %v", err)
	}
	_ = admin

	req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/groups/options?scope=system&q=ops", owner.ID)
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleSearchGroupOptions)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}

	var resp struct {
		Groups []struct {
			ID    string `json:"id"`
			Scope string `json:"scope"`
			Name  string `json:"name"`
		} `json:"groups"`
	}
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Groups) != 1 {
		t.Fatalf("groups len = %d, want 1", len(resp.Groups))
	}
	if resp.Groups[0].ID != systemGroup.ID {
		t.Fatalf("group id = %q, want %q", resp.Groups[0].ID, systemGroup.ID)
	}
	if resp.Groups[0].Scope != store.GroupScopeSystem {
		t.Fatalf("group scope = %q, want %q", resp.Groups[0].Scope, store.GroupScopeSystem)
	}
}
