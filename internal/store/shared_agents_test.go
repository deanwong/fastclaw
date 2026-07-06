package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestListSharedAgents(t *testing.T) {
	ctx := context.Background()
	st, err := NewDBStore("sqlite", "file:shared_agents?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 7, 6, 9, 0, 0, 0, time.UTC)
	agents := []AgentRecord{
		{ID: "agt_public_other_1", UserID: "owner-a", Name: "Public A", Visibility: AgentVisibilityPublic, UpdatedAt: base.Add(1 * time.Minute)},
		{ID: "agt_public_other_2", UserID: "owner-a", Name: "Public B", Visibility: AgentVisibilityPublic, UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "agt_public_own", UserID: "viewer", Name: "Own Public", Visibility: AgentVisibilityPublic, UpdatedAt: base.Add(3 * time.Minute)},
		{ID: "agt_restricted_direct", UserID: "owner-a", Name: "Direct", Visibility: AgentVisibilityRestricted, UpdatedAt: base.Add(4 * time.Minute)},
		{ID: "agt_restricted_group", UserID: "owner-a", Name: "Group", Visibility: AgentVisibilityRestricted, UpdatedAt: base.Add(5 * time.Minute)},
		{ID: "agt_restricted_both", UserID: "owner-a", Name: "Both", Visibility: AgentVisibilityRestricted, UpdatedAt: base.Add(6 * time.Minute)},
		{ID: "agt_private_acl", UserID: "owner-a", Name: "Private ACL", Visibility: AgentVisibilityPrivate, UpdatedAt: base.Add(7 * time.Minute)},
		{ID: "agt_restricted_own", UserID: "viewer", Name: "Own Restricted", Visibility: AgentVisibilityRestricted, UpdatedAt: base.Add(8 * time.Minute)},
	}
	for i := range agents {
		if err := st.SaveAgent(ctx, &agents[i]); err != nil {
			t.Fatalf("SaveAgent(%s): %v", agents[i].ID, err)
		}
	}

	group := &GroupRecord{ID: "grp_viewers", Scope: GroupScopeSystem, Name: "Viewers"}
	if err := st.SaveGroup(ctx, group); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	if err := st.SetGroupMembers(ctx, group.ID, []GroupMemberRecord{
		{GroupID: group.ID, UserID: "viewer", Role: "member"},
		{GroupID: group.ID, UserID: "other", Role: "member"},
	}); err != nil {
		t.Fatalf("SetGroupMembers: %v", err)
	}
	if err := st.ReplaceAgentACL(ctx, "agt_restricted_direct", []AgentACLRecord{
		{AgentID: "agt_restricted_direct", PrincipalType: AgentACLPrincipalUser, PrincipalID: "viewer", Permission: AgentACLPermissionChat},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL direct: %v", err)
	}
	if err := st.ReplaceAgentACL(ctx, "agt_restricted_group", []AgentACLRecord{
		{AgentID: "agt_restricted_group", PrincipalType: AgentACLPrincipalGroup, PrincipalID: group.ID, Permission: AgentACLPermissionChat},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL group: %v", err)
	}
	if err := st.ReplaceAgentACL(ctx, "agt_restricted_both", []AgentACLRecord{
		{AgentID: "agt_restricted_both", PrincipalType: AgentACLPrincipalUser, PrincipalID: "viewer", Permission: AgentACLPermissionChat},
		{AgentID: "agt_restricted_both", PrincipalType: AgentACLPrincipalGroup, PrincipalID: group.ID, Permission: AgentACLPermissionChat},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL both: %v", err)
	}
	if err := st.ReplaceAgentACL(ctx, "agt_private_acl", []AgentACLRecord{
		{AgentID: "agt_private_acl", PrincipalType: AgentACLPrincipalUser, PrincipalID: "viewer", Permission: AgentACLPermissionChat},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL private: %v", err)
	}
	if err := st.ReplaceAgentACL(ctx, "agt_restricted_own", []AgentACLRecord{
		{AgentID: "agt_restricted_own", PrincipalType: AgentACLPrincipalUser, PrincipalID: "viewer", Permission: AgentACLPermissionChat},
	}); err != nil {
		t.Fatalf("ReplaceAgentACL own: %v", err)
	}

	public, hasMore, err := st.ListPublicSharedAgents(ctx, SharedAgentsQuery{UserID: "viewer", Limit: 1})
	if err != nil {
		t.Fatalf("ListPublicSharedAgents: %v", err)
	}
	if !hasMore {
		t.Fatal("public hasMore = false, want true")
	}
	if got := agentIDs(public); fmt.Sprint(got) != "[agt_public_other_2]" {
		t.Fatalf("public page ids = %v, want [agt_public_other_2]", got)
	}
	public, hasMore, err = st.ListPublicSharedAgents(ctx, SharedAgentsQuery{UserID: "viewer", Limit: 1, Offset: 1})
	if err != nil {
		t.Fatalf("ListPublicSharedAgents offset: %v", err)
	}
	if hasMore {
		t.Fatal("public offset hasMore = true, want false")
	}
	if got := agentIDs(public); fmt.Sprint(got) != "[agt_public_other_1]" {
		t.Fatalf("public offset ids = %v, want [agt_public_other_1]", got)
	}

	restricted, hasMore, err := st.ListRestrictedSharedAgents(ctx, SharedAgentsQuery{UserID: "viewer", Limit: 10})
	if err != nil {
		t.Fatalf("ListRestrictedSharedAgents: %v", err)
	}
	if hasMore {
		t.Fatal("restricted hasMore = true, want false")
	}
	if got := agentIDs(restricted); fmt.Sprint(got) != "[agt_restricted_both agt_restricted_group agt_restricted_direct]" {
		t.Fatalf("restricted ids = %v, want [agt_restricted_both agt_restricted_group agt_restricted_direct]", got)
	}

	if err := st.SetGroupMembers(ctx, group.ID, []GroupMemberRecord{
		{GroupID: group.ID, UserID: "other", Role: "member"},
	}); err != nil {
		t.Fatalf("SetGroupMembers remove viewer: %v", err)
	}
	restricted, _, err = st.ListRestrictedSharedAgents(ctx, SharedAgentsQuery{UserID: "viewer", Limit: 10})
	if err != nil {
		t.Fatalf("ListRestrictedSharedAgents after group removal: %v", err)
	}
	if got := agentIDs(restricted); fmt.Sprint(got) != "[agt_restricted_both agt_restricted_direct]" {
		t.Fatalf("restricted ids after group removal = %v, want [agt_restricted_both agt_restricted_direct]", got)
	}
}

func agentIDs(records []AgentRecord) []string {
	out := make([]string, 0, len(records))
	for _, rec := range records {
		out = append(out, rec.ID)
	}
	return out
}
