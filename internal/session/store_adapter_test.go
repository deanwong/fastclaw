package session

import (
	"context"
	"errors"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestStoreAdapterParentCanReadChildAppUserSession(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewDBStore("sqlite", "file:session_owner_read?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	createUser := func(rec *store.UserRecord) {
		t.Helper()
		if err := st.CreateUser(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	createUser(&store.UserRecord{ID: "u_parent", Username: "parent", Email: "parent@example.com", PasswordHash: "hash", Role: "user", Status: "active"})
	createUser(&store.UserRecord{ID: "u_child", Username: "child", Email: "child@example.com", Role: "app_user", Status: "active", APIKeyID: "owner:u_parent", ExternalID: "ext-child"})
	createUser(&store.UserRecord{ID: "u_other_child", Username: "other-child", Email: "other-child@example.com", Role: "app_user", Status: "active", APIKeyID: "owner:u_other", ExternalID: "ext-other"})

	if err := st.SaveSession(ctx, "u_child", "agent-1", "s-child", &store.SessionRecord{
		Channel: "web",
		ChatID:  "chat-child",
		Messages: []store.SessionMessage{
			{Role: "user", Content: "from child"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendSessionMessage(ctx, "u_child", "agent-1", "s-child", store.SessionMessage{Role: "user", Content: "archived child"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSession(ctx, "u_other_child", "agent-1", "s-other", &store.SessionRecord{
		Channel:  "web",
		ChatID:   "chat-other",
		Messages: []store.SessionMessage{{Role: "user", Content: "from other"}},
	}); err != nil {
		t.Fatal(err)
	}

	adapter := NewStoreAdapter(st, "u_parent")
	msgs, err := adapter.GetSession(ctx, "agent-1", "s-child")
	if err != nil {
		t.Fatalf("GetSession child: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Content != "from child" {
		t.Fatalf("GetSession child messages = %+v", msgs)
	}
	archive, err := adapter.ListMessages(ctx, "agent-1", "s-child")
	if err != nil {
		t.Fatalf("ListMessages child: %v", err)
	}
	if len(archive) != 1 || archive[0].Content != "archived child" {
		t.Fatalf("ListMessages child = %+v", archive)
	}
	ch, _, chatID, err := adapter.LookupSessionTriple(ctx, "agent-1", "s-child")
	if err != nil {
		t.Fatalf("LookupSessionTriple child: %v", err)
	}
	if ch != "web" || chatID != "chat-child" {
		t.Fatalf("triple = %q/%q, want web/chat-child", ch, chatID)
	}

	if _, err := adapter.GetSession(ctx, "agent-1", "s-other"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetSession other child err = %v, want ErrNotFound", err)
	}
	if _, err := adapter.ListMessages(ctx, "agent-1", "s-other"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ListMessages other child err = %v, want ErrNotFound", err)
	}
}
