package agent

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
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

func TestAttachedFilesFromMessageParsesContentAndContentParts(t *testing.T) {
	msg := provider.Message{
		Content: "[Attached: /workspace/report.pdf]\nplease read",
		ContentParts: []provider.ContentPart{
			{Type: "text", Text: "[Attached: /workspace/photo.png]\nlook"},
		},
	}

	got := attachedFilesFromMessage(msg)
	if len(got) != 2 {
		t.Fatalf("attachment count = %d, want 2: %#v", len(got), got)
	}
	if got[0]["name"] != "report.pdf" || got[0]["path"] != "/workspace/report.pdf" || got[0]["isImage"] != false {
		t.Fatalf("first attachment = %#v", got[0])
	}
	if got[1]["name"] != "photo.png" || got[1]["path"] != "/workspace/photo.png" || got[1]["isImage"] != true {
		t.Fatalf("second attachment = %#v", got[1])
	}
}
