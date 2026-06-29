package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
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

func TestBuildTurnMessagesPreservesSystemBlockOrder(t *testing.T) {
	ag := NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	ag.splitReplies = true

	msg := bus.InboundMessage{
		Channel:    "telegram",
		ChatID:     "chat-1",
		UserID:     "user-1",
		SenderName: "Alice",
		PeerKind:   "group",
		Params:     map[string]any{"mode": "fast"},
	}
	sessionMsgs := []provider.Message{{Role: "user", Content: "hello"}}

	messages := ag.buildTurnMessages(msg, newBufferedTurnRequest(msg).Options, "system prompt", sessionMsgs, nil)
	if len(messages) != 5 {
		t.Fatalf("messages len = %d, want 5: %#v", len(messages), messages)
	}
	if messages[0].Role != "system" || messages[0].Content != "system prompt" {
		t.Fatalf("first message = %#v", messages[0])
	}
	if !strings.Contains(messages[1].Content, "Reply Format") {
		t.Fatalf("second message missing channel hints: %q", messages[1].Content)
	}
	if !strings.Contains(messages[2].Content, "Current Sender") {
		t.Fatalf("third message missing sender: %q", messages[2].Content)
	}
	if !strings.Contains(messages[3].Content, "Client Parameters") {
		t.Fatalf("fourth message missing params: %q", messages[3].Content)
	}
	if messages[4].Role != "user" || messages[4].Content != "hello" {
		t.Fatalf("session message = %#v", messages[4])
	}
}

func TestBuildTurnMessagesUsesInjectedClientCaps(t *testing.T) {
	ag := NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	ag.splitReplies = true

	msg := bus.InboundMessage{Channel: "custom", ChatID: "chat-1", UserID: "user-1"}
	opts := newBufferedTurnRequest(msg).Options
	opts.ClientCaps.SupportsSplitReply = true

	messages := ag.buildTurnMessages(msg, opts, "system prompt", nil, nil)
	if len(messages) < 2 {
		t.Fatalf("messages len = %d, want split hint", len(messages))
	}
	if !strings.Contains(messages[1].Content, "Reply Format") {
		t.Fatalf("missing injected channel hint: %#v", messages)
	}
}

func TestNewBoundTurnStateCopiesPerTurnFields(t *testing.T) {
	ag := NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	msg := bus.InboundMessage{
		Channel:   "web",
		ChatID:    "chat-1",
		ProjectID: "project-1",
		UserID:    "user-1",
	}
	sess := ag.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	disabled := map[string]bool{"skill-a": true}

	ts := ag.newBoundTurnState(context.Background(), msg, sess, "req-1", "user-1", "summary", []string{"/skills/a"}, disabled)
	if ts.RequestID != "req-1" {
		t.Fatalf("RequestID = %q", ts.RequestID)
	}
	if ts.GoalSessionKey != sess.SessionKey() {
		t.Fatalf("GoalSessionKey = %q, want %q", ts.GoalSessionKey, sess.SessionKey())
	}
	if ts.ChatterUserID != "user-1" {
		t.Fatalf("ChatterUserID = %q", ts.ChatterUserID)
	}
	if ts.SkillsSummary != "summary" {
		t.Fatalf("SkillsSummary = %q", ts.SkillsSummary)
	}
	if len(ts.SkillDirs) != 1 || ts.SkillDirs[0] != "/skills/a" {
		t.Fatalf("SkillDirs = %#v", ts.SkillDirs)
	}
	if !ts.DisabledSkills["skill-a"] {
		t.Fatalf("DisabledSkills = %#v", ts.DisabledSkills)
	}
	if ts.MessageChannel != "web" || ts.MessageChatID != "chat-1" {
		t.Fatalf("message address = %q/%q", ts.MessageChannel, ts.MessageChatID)
	}
	if ts.SessionID != sess.SessionKey() {
		t.Fatalf("SessionID = %q, want %q", ts.SessionID, sess.SessionKey())
	}
	if ts.ProjectID != "project-1" {
		t.Fatalf("ProjectID = %q", ts.ProjectID)
	}
}
