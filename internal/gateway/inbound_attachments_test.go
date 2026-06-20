package gateway

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestMaterializeInboundAttachmentsWritesWorkspaceAndAddsNote(t *testing.T) {
	workspace := t.TempDir()
	ag := agent.NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: workspace,
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	msg := bus.InboundMessage{
		Channel: "wecom",
		ChatID:  "chat-1",
		Text:    "请总结这个文件",
		Attachments: []bus.MediaItem{{
			Filename:    "report.txt",
			ContentType: "text/plain; charset=utf-8",
			Bytes:       []byte("hello from file"),
		}},
	}

	got := (&Gateway{}).materializeInboundAttachments(context.Background(), ag, msg)

	if len(got.Attachments) != 0 {
		t.Fatalf("Attachments = %#v, want cleared", got.Attachments)
	}
	if !strings.Contains(got.Text, "请总结这个文件") || !strings.Contains(got.Text, "/workspace/report.txt") {
		t.Fatalf("Text = %q, want original text and workspace path", got.Text)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "report.txt"))
	if err != nil {
		t.Fatalf("ReadFile materialized attachment: %v", err)
	}
	if string(data) != "hello from file" {
		t.Fatalf("file body = %q, want hello from file", data)
	}
}
