package session

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestSessionAppendPersistsTurnIDToArchive(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewDBStore("sqlite", "file:session_turn_context?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	adapter := NewStoreAdapter(st, "user-1")
	mgr := NewManagerWithStoreForUser(t.TempDir(), adapter, "user-1", "agent-1")
	sess := mgr.Get("web", "", "chat-1", "")
	sess.SetTurnID("turn-1")
	sess.Append(provider.Message{Role: "assistant", Content: "done"})

	msgs, err := st.ListSessionMessages(ctx, "user-1", "agent-1", sess.SessionKey())
	if err != nil {
		t.Fatalf("ListSessionMessages: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("message count = %d, want 1", len(msgs))
	}
	if msgs[0].TurnID != "turn-1" {
		t.Fatalf("message turn id = %q, want turn-1", msgs[0].TurnID)
	}
}
