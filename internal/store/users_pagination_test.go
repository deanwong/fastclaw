package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestListUsersPageFiltersAndPages(t *testing.T) {
	ctx := context.Background()
	st, err := NewDBStore("sqlite", "file:users_page?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 6, 18, 8, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		rec := &UserRecord{
			ID:           fmt.Sprintf("u%d", i),
			Username:     fmt.Sprintf("user%d", i),
			Email:        fmt.Sprintf("user%d@example.com", i),
			PasswordHash: "hash",
			Role:         "user",
			Status:       "active",
			CreatedAt:    base.Add(time.Duration(i) * time.Minute),
		}
		if err := st.CreateUser(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.CreateUser(ctx, &UserRecord{
		ID:           "app1",
		Username:     "app1",
		Email:        "app1@example.com",
		PasswordHash: "hash",
		Role:         "app_user",
		Status:       "active",
		CreatedAt:    base.Add(3 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	page, total, err := st.ListUsersPage(ctx, ListUsersOptions{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if got := ids(page); fmt.Sprint(got) != "[u2 u1]" {
		t.Fatalf("page ids = %v, want [u2 u1]", got)
	}

	page, total, err = st.ListUsersPage(ctx, ListUsersOptions{Limit: 2, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("total with offset = %d, want 3", total)
	}
	if got := ids(page); fmt.Sprint(got) != "[u0]" {
		t.Fatalf("offset page ids = %v, want [u0]", got)
	}

	page, total, err = st.ListUsersPage(ctx, ListUsersOptions{Limit: 10, IncludeAppUsers: true})
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 {
		t.Fatalf("total including app users = %d, want 4", total)
	}
	if got := ids(page); fmt.Sprint(got) != "[app1 u2 u1 u0]" {
		t.Fatalf("include app users ids = %v, want [app1 u2 u1 u0]", got)
	}
}

func ids(records []UserRecord) []string {
	out := make([]string, 0, len(records))
	for _, rec := range records {
		out = append(out, rec.ID)
	}
	return out
}

func TestListAdminChatSessionsPagePagesJoinedRows(t *testing.T) {
	ctx := context.Background()
	st, err := NewDBStore("sqlite", "file:admin_chats_page?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 6, 18, 8, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		rec := &UserRecord{
			ID:           fmt.Sprintf("u%d", i),
			Username:     fmt.Sprintf("user%d", i),
			Email:        fmt.Sprintf("user%d@example.com", i),
			PasswordHash: "hash",
			DisplayName:  fmt.Sprintf("User %d", i),
			Role:         "user",
			Status:       "active",
			ExternalID:   fmt.Sprintf("owner-ext-%d", i),
			CreatedAt:    base.Add(time.Duration(i) * time.Minute),
		}
		if err := st.CreateUser(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		ag := &AgentRecord{
			ID:        fmt.Sprintf("agt_%d", i),
			UserID:    fmt.Sprintf("u%d", i),
			Name:      fmt.Sprintf("agent%d", i),
			CreatedAt: base,
		}
		if err := st.SaveAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}
	chatter := &UserRecord{
		ID:          "u_chatter",
		Username:    "chatter",
		Email:       "chatter@example.com",
		DisplayName: "Chatter User",
		Role:        "app_user",
		Status:      "active",
		APIKeyID:    "owner:u0",
		ExternalID:  "chatter-ext",
		CreatedAt:   base,
	}
	if err := st.CreateUser(ctx, chatter); err != nil {
		t.Fatal(err)
	}

	sessions := []struct {
		userID  string
		agentID string
		key     string
		mins    int
	}{
		{userID: "u0", agentID: "agt_0", key: "s0", mins: 0},
		{userID: "u1", agentID: "agt_1", key: "s1", mins: 1},
		{userID: "u0", agentID: "agt_1", key: "s2", mins: 2},
	}
	for _, tc := range sessions {
		saveCtx := ctx
		if tc.key == "s2" {
			saveCtx = WithChatterUserID(ctx, "u_chatter")
		}
		if err := st.SaveSession(saveCtx, tc.userID, tc.agentID, tc.key, &SessionRecord{
			Channel:   "web",
			ChatID:    tc.key,
			Messages:  []SessionMessage{{Role: "user", Content: tc.key}},
			UpdatedAt: base.Add(time.Duration(tc.mins) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveSession(ctx, "u0", "missing_agent", "orphan", &SessionRecord{
		Channel:   "web",
		ChatID:    "orphan",
		Messages:  []SessionMessage{{Role: "user", Content: "orphan"}},
		UpdatedAt: base.Add(3 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	page, total, err := st.ListAdminChatSessionsPage(ctx, PagingOptions{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if got := adminChatKeys(page); fmt.Sprint(got) != "[s2 s1]" {
		t.Fatalf("page keys = %v, want [s2 s1]", got)
	}
	if page[0].AgentName != "agent1" || page[0].OwnerUsername != "user0" {
		t.Fatalf("joined row = %+v, want agent1/user0", page[0])
	}
	if page[0].OwnerExternalID != "owner-ext-0" {
		t.Fatalf("owner external id = %q, want owner-ext-0", page[0].OwnerExternalID)
	}
	if page[0].ChatterUserID != "u_chatter" || page[0].ChatterExternalID != "chatter-ext" || page[0].ChatterDisplayName != "Chatter User" {
		t.Fatalf("chatter identity = %+v, want u_chatter/chatter-ext/Chatter User", page[0])
	}

	page, total, err = st.ListAdminChatSessionsPage(ctx, PagingOptions{Limit: 2, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("offset total = %d, want 3", total)
	}
	if got := adminChatKeys(page); fmt.Sprint(got) != "[s0]" {
		t.Fatalf("offset page keys = %v, want [s0]", got)
	}
}

func adminChatKeys(records []AdminChatSessionRecord) []string {
	out := make([]string, 0, len(records))
	for _, rec := range records {
		out = append(out, rec.Key)
	}
	return out
}
