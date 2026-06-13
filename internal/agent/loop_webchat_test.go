package agent

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestHandleWebChatRequiresUserID(t *testing.T) {
	ag := NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, nil, nil, t.TempDir())

	got := ag.HandleWebChat(context.Background(), "session-1", "", "", "hello", nil, nil)
	if got != "unauthorized: web chat user_id is required" {
		t.Fatalf("reply = %q", got)
	}
}

func TestHandleWebChatStreamRequiresUserID(t *testing.T) {
	ag := NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, nil, nil, t.TempDir())

	got := ag.HandleWebChatStream(context.Background(), "session-1", "", "", "hello", nil, nil, nil)
	if got != "unauthorized: web chat user_id is required" {
		t.Fatalf("reply = %q", got)
	}
}
