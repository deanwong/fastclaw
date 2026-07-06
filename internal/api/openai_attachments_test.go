package api

import (
	"encoding/json"
	"testing"
)

func TestChatCompletionRequestWorkspaceAttachmentsRoundTrip(t *testing.T) {
	body := []byte(`{
		"model": "claude-opus-4-7",
		"messages": [{"role": "user", "content": "hi"}],
		"images": ["https://x/photo.png"],
		"attachments": [
			{"path": "uploads/Q4-report.pdf", "name": "Q4-report.pdf"},
			{"path": "images/photo.png"},
			{"url": "https://x/archive.zip"}
		]
	}`)
	var req chatCompletionRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(req.Attachments) != 3 || req.Attachments[0].Name != "Q4-report.pdf" {
		t.Errorf("Attachments = %+v", req.Attachments)
	}
	got := req.workspaceAttachments()
	if len(got) != 2 || got[0].Path != "uploads/Q4-report.pdf" || got[1].Path != "images/photo.png" {
		t.Errorf("workspaceAttachments = %+v", got)
	}
	urls := req.urlAttachments()
	if len(urls) != 2 || urls[0].URL != "https://x/photo.png" || urls[1].URL != "https://x/archive.zip" {
		t.Errorf("urlAttachments = %+v", urls)
	}
}

func TestValidateChatAttachmentTransportAllowsHTTPURLs(t *testing.T) {
	req := chatCompletionRequest{
		Images:      []string{"https://x/photo.png"},
		ImageURLs:   []string{"http://x/other.jpg"},
		Attachments: []attachmentRequest{{URL: "https://x/archive.zip"}, {Path: "uploads/report.pdf"}},
	}
	if err := validateChatAttachmentTransport(req); err != nil {
		t.Fatalf("validateChatAttachmentTransport: %v", err)
	}
}

func TestValidateChatAttachmentTransportRejectsDataURLs(t *testing.T) {
	req := chatCompletionRequest{
		Images: []string{"data:image/png;base64,AAA"},
	}
	if err := validateChatAttachmentTransport(req); err == nil {
		t.Fatal("expected images transport to be rejected")
	}

	req = chatCompletionRequest{
		Attachments: []attachmentRequest{{URL: "data:application/pdf;base64,AAA"}},
	}
	if err := validateChatAttachmentTransport(req); err == nil {
		t.Fatal("expected attachments[].url data URL to be rejected")
	}
}
