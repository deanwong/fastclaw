package api

import (
	"encoding/json"
	"testing"
)

func TestChatCompletionRequestWorkspaceAttachmentsRoundTrip(t *testing.T) {
	body := []byte(`{
		"model": "claude-opus-4-7",
		"messages": [{"role": "user", "content": "hi"}],
		"attachments": [
			{"path": "uploads/Q4-report.pdf", "name": "Q4-report.pdf"},
			{"path": "images/photo.png"}
		]
	}`)
	var req chatCompletionRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(req.Attachments) != 2 || req.Attachments[0].Name != "Q4-report.pdf" {
		t.Errorf("Attachments = %+v", req.Attachments)
	}
	got := req.workspaceAttachments()
	if len(got) != 2 || got[0].Path != "uploads/Q4-report.pdf" || got[1].Path != "images/photo.png" {
		t.Errorf("workspaceAttachments = %+v", got)
	}
}

func TestValidateChatAttachmentTransportRejectsChatTimePayloads(t *testing.T) {
	req := chatCompletionRequest{
		Images: []string{"data:image/png;base64,AAA"},
	}
	if err := validateChatAttachmentTransport(req); err == nil {
		t.Fatal("expected images transport to be rejected")
	}

	req = chatCompletionRequest{
		Attachments: []attachmentRequest{{URL: "https://x/archive.zip"}},
	}
	if err := validateChatAttachmentTransport(req); err == nil {
		t.Fatal("expected attachments[].url transport to be rejected")
	}
}
