package store

import (
	"context"
	"testing"
)

func TestAgentSourceRoundTrip(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	if err := db.CreateUser(ctx, &UserRecord{ID: "u-src", Username: "src", Email: "src@example.com", Role: "super_admin", Status: "active"}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	want := &AgentRecord{
		ID:         "agt-src",
		UserID:     "u-src",
		Name:       "source agent",
		SourceType: "api_key",
		SourceID:   "k-src",
	}
	if err := db.SaveAgent(ctx, want); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	got, err := db.GetAgent(ctx, want.ID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	if got.SourceType != want.SourceType || got.SourceID != want.SourceID {
		t.Fatalf("source = (%q,%q), want (%q,%q)", got.SourceType, got.SourceID, want.SourceType, want.SourceID)
	}
}

func TestListSessionMessagesPageUsesSeqCursor(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	if err := db.CreateUser(ctx, &UserRecord{ID: "u-msg", Username: "msg", Email: "msg@example.com", Role: "user", Status: "active"}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.SaveAgent(ctx, &AgentRecord{ID: "agt-msg", UserID: "u-msg", Name: "msg agent"}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	for _, content := range []string{"one", "two", "three"} {
		if err := db.AppendSessionMessage(ctx, "u-msg", "agt-msg", "s-msg", SessionMessage{Role: "user", Content: content}); err != nil {
			t.Fatalf("AppendSessionMessage(%s): %v", content, err)
		}
	}
	first, err := db.ListSessionMessagesPage(ctx, SessionMessagesPageQuery{
		UserID: "u-msg", AgentID: "agt-msg", SessionKey: "s-msg", Desc: true, Limit: 2,
	})
	if err != nil {
		t.Fatalf("ListSessionMessagesPage first: %v", err)
	}
	if len(first) != 2 || first[0].Seq != 2 || first[1].Seq != 1 {
		t.Fatalf("first page seqs = %+v, want [2,1]", first)
	}
	cursor := first[len(first)-1].Seq
	second, err := db.ListSessionMessagesPage(ctx, SessionMessagesPageQuery{
		UserID: "u-msg", AgentID: "agt-msg", SessionKey: "s-msg", AfterSeq: &cursor, Desc: true, Limit: 2,
	})
	if err != nil {
		t.Fatalf("ListSessionMessagesPage second: %v", err)
	}
	if len(second) != 1 || second[0].Seq != 0 {
		t.Fatalf("second page seqs = %+v, want [0]", second)
	}
}
