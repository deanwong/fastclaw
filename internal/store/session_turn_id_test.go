package store

import (
	"context"
	"testing"
)

func TestSessionTurnIDRoundTrip(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := WithTurnID(context.Background(), "turn-1")
	uid, agent, key := "user-1", "agent-A", "s-turn-id"
	if err := db.AppendSessionMessage(ctx, uid, agent, key, SessionMessage{Role: "user", Content: "hi"}); err != nil {
		t.Fatalf("AppendSessionMessage: %v", err)
	}
	if _, err := db.AppendSessionEvent(ctx, uid, agent, key, "content", []byte(`{"content":"hi"}`)); err != nil {
		t.Fatalf("AppendSessionEvent: %v", err)
	}

	msgs, err := db.ListSessionMessages(context.Background(), uid, agent, key)
	if err != nil {
		t.Fatalf("ListSessionMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].TurnID != "turn-1" {
		t.Fatalf("message turn id = %#v, want turn-1", msgs)
	}
	events, err := db.ListSessionEventsSince(context.Background(), uid, agent, key, -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	if len(events) != 1 || events[0].TurnID != "turn-1" {
		t.Fatalf("event turn id = %#v, want turn-1", events)
	}
}

func TestSessionTurnIDMigrationKeepsLegacyRowsReadable(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	for _, stmt := range []string{
		`DROP TABLE session_messages`,
		`DROP TABLE session_events`,
		`CREATE TABLE session_messages (
			user_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			session_key TEXT NOT NULL,
			seq INTEGER NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL DEFAULT '',
			content_parts TEXT NOT NULL DEFAULT '',
			tool_calls TEXT NOT NULL DEFAULT '',
			tool_call_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			metadata TEXT NOT NULL DEFAULT '',
			thinking TEXT NOT NULL DEFAULT '',
			raw_assistant TEXT NOT NULL DEFAULT '',
			origin TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			chatter_user_id TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (user_id, agent_id, session_key, seq)
		)`,
		`CREATE TABLE session_events (
			user_id TEXT NOT NULL,
			agent_id TEXT NOT NULL,
			session_key TEXT NOT NULL,
			seq INTEGER NOT NULL,
			type TEXT NOT NULL,
			data TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			chatter_user_id TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (user_id, agent_id, session_key, seq)
		)`,
		`INSERT INTO session_messages (user_id, agent_id, session_key, seq, role, content) VALUES ('u', 'a', 's', 0, 'user', 'legacy')`,
		`INSERT INTO session_events (user_id, agent_id, session_key, seq, type, data) VALUES ('u', 'a', 's', 0, 'content', '{}')`,
	} {
		if _, err := db.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("simulate legacy: %v (sql: %s)", err, stmt)
		}
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	msgs, err := db.ListSessionMessages(ctx, "u", "a", "s")
	if err != nil {
		t.Fatalf("ListSessionMessages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].TurnID != "" {
		t.Fatalf("legacy message turn id = %#v, want empty", msgs)
	}
	events, err := db.ListSessionEventsSince(ctx, "u", "a", "s", -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	if len(events) != 1 || events[0].TurnID != "" {
		t.Fatalf("legacy event turn id = %#v, want empty", events)
	}
}
