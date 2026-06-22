package channels

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func TestFeishuWebhookPreservesMentions(t *testing.T) {
	mb := bus.New()
	ch, err := NewFeishu("cli_test", "secret", "verify-token", "", false, "cli_test", mb)
	if err != nil {
		t.Fatalf("NewFeishu: %v", err)
	}

	event := map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"event_id":   "ev_1",
			"event_type": "im.message.receive_v1",
			"token":      "verify-token",
			"app_id":     "cli_test",
		},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id":   map[string]any{"open_id": "ou_sender"},
				"sender_type": "user",
			},
			"message": map[string]any{
				"message_id":   "om_1",
				"chat_id":      "oc_group",
				"chat_type":    "group",
				"message_type": "text",
				"content":      `{"text":"@机器人 你好"}`,
				"mentions": []map[string]any{
					{"key": "@_user_1", "name": "机器人"},
				},
			},
		},
	}
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}

	if _, status, err := ch.HandleWebhook(context.Background(), body); err != nil || status != 200 {
		t.Fatalf("HandleWebhook status=%d err=%v", status, err)
	}

	select {
	case got := <-mb.Inbound:
		if len(got.Mentions) != 1 || got.Mentions[0] != "机器人" {
			t.Fatalf("mentions = %#v, want [机器人]", got.Mentions)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}

func TestFeishuLongConnIgnoresMessageReadEvent(t *testing.T) {
	mb := bus.New()
	ch, err := NewFeishu("cli_test", "secret", "verify-token", "", true, "cli_test", mb)
	if err != nil {
		t.Fatalf("NewFeishu: %v", err)
	}

	event := map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"event_id":   "ev_read_1",
			"event_type": "im.message.message_read_v1",
			"app_id":     "cli_test",
		},
		"event": map[string]any{
			"reader": map[string]any{
				"reader_id": map[string]any{"open_id": "ou_reader"},
				"read_time": "1792426207000",
			},
			"message_id_list": []string{"om_1"},
		},
	}
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}

	if _, err := ch.newLongConnEventDispatcher().Do(context.Background(), body); err != nil {
		t.Fatalf("message_read event should be ignored: %v", err)
	}

	select {
	case got := <-mb.Inbound:
		t.Fatalf("message_read produced inbound message: %#v", got)
	default:
	}
}

func TestFeishuWebhookImageBuildsAttachment(t *testing.T) {
	mb := bus.New()
	ch, err := NewFeishu("cli_test", "secret", "verify-token", "", false, "cli_test", mb)
	if err != nil {
		t.Fatalf("NewFeishu: %v", err)
	}
	ch.accessTok = "tenant-token"
	ch.accessTokExp = time.Now().Add(time.Hour)

	imageBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p9sAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tenant-token" {
			t.Errorf("Authorization = %q, want bearer token", r.Header.Get("Authorization"))
			http.Error(w, "bad auth", http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("type") != "image" {
			t.Errorf("type query = %q, want image", r.URL.Query().Get("type"))
			http.Error(w, "bad type", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="photo.png"`)
		_, _ = w.Write(imageBytes)
	}))
	defer srv.Close()

	oldURL := feishuMessageResourceURL
	feishuMessageResourceURL = func(messageID, fileKey string) string {
		if messageID != "om_image_1" {
			t.Fatalf("messageID = %q, want om_image_1", messageID)
		}
		if fileKey != "img_key_1" {
			t.Fatalf("fileKey = %q, want img_key_1", fileKey)
		}
		return srv.URL + "/resource?type=image"
	}
	defer func() { feishuMessageResourceURL = oldURL }()

	event := map[string]any{
		"schema": "2.0",
		"header": map[string]any{
			"event_id":   "ev_image_1",
			"event_type": "im.message.receive_v1",
			"token":      "verify-token",
			"app_id":     "cli_test",
		},
		"event": map[string]any{
			"sender": map[string]any{
				"sender_id":   map[string]any{"open_id": "ou_sender"},
				"sender_type": "user",
			},
			"message": map[string]any{
				"message_id":   "om_image_1",
				"chat_id":      "oc_group",
				"chat_type":    "group",
				"message_type": "image",
				"content":      `{"image_key":"img_key_1"}`,
			},
		},
	}
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}

	if _, status, err := ch.HandleWebhook(context.Background(), body); err != nil || status != 200 {
		t.Fatalf("HandleWebhook status=%d err=%v", status, err)
	}

	select {
	case got := <-mb.Inbound:
		if got.Text != "" {
			t.Fatalf("Text = %q, want empty", got.Text)
		}
		if len(got.Attachments) != 1 {
			t.Fatalf("Attachments = %#v, want one", got.Attachments)
		}
		att := got.Attachments[0]
		if att.Filename != "photo.png" {
			t.Fatalf("Filename = %q, want photo.png", att.Filename)
		}
		if att.ContentType != "image/png" {
			t.Fatalf("ContentType = %q, want image/png", att.ContentType)
		}
		if string(att.Bytes) != string(imageBytes) {
			t.Fatal("attachment bytes changed")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for inbound image message")
	}
}

func TestFeishuImageFallbackExtensionPrefersJPG(t *testing.T) {
	if got := extensionForContentType("image/jpeg"); got != ".jpg" {
		t.Fatalf("extensionForContentType(image/jpeg) = %q, want .jpg", got)
	}
	if got := fallbackFeishuImageFilename("om/image:1", "img_key_1", "image/jpeg"); got != "feishu-image-om-image-1.jpg" {
		t.Fatalf("fallbackFeishuImageFilename = %q, want feishu-image-om-image-1.jpg", got)
	}
}

func TestBuildFeishuMarkdownCardJSON(t *testing.T) {
	in := "**hello**\n\n![remote](https://via.placeholder.com/150)\n\n| A | B |\n|---|---|\n| 1 | 2 |"
	got, err := buildFeishuMarkdownCardJSON(in)
	if err != nil {
		t.Fatalf("buildFeishuMarkdownCardJSON: %v", err)
	}

	var card map[string]any
	if err := json.Unmarshal(got, &card); err != nil {
		t.Fatalf("unmarshal card json: %v", err)
	}
	if card["schema"] != "2.0" {
		t.Fatalf("schema = %v, want 2.0", card["schema"])
	}

	body, ok := card["body"].(map[string]any)
	if !ok {
		t.Fatalf("body = %#v, want object", card["body"])
	}
	elements, ok := body["elements"].([]any)
	if !ok {
		t.Fatalf("body.elements = %#v, want array", body["elements"])
	}
	if len(elements) != 1 {
		t.Fatalf("len(body.elements) = %d, want 1", len(elements))
	}

	element, ok := elements[0].(map[string]any)
	if !ok {
		t.Fatalf("element = %#v, want object", elements[0])
	}
	if element["tag"] != "markdown" {
		t.Fatalf("element.tag = %v, want markdown", element["tag"])
	}
	wantContent := "**hello**\n\n[remote](https://via.placeholder.com/150)\n\n| A | B |\n|---|---|\n| 1 | 2 |"
	if element["content"] != wantContent {
		t.Fatalf("element.content = %q, want %q", element["content"], wantContent)
	}
}

func TestBuildFeishuStreamingMarkdownCardJSON(t *testing.T) {
	got, err := buildFeishuStreamingMarkdownCardJSON("![remote](https://via.placeholder.com/150)")
	if err != nil {
		t.Fatalf("buildFeishuStreamingMarkdownCardJSON: %v", err)
	}

	var card map[string]any
	if err := json.Unmarshal(got, &card); err != nil {
		t.Fatalf("unmarshal card json: %v", err)
	}
	config, ok := card["config"].(map[string]any)
	if !ok {
		t.Fatalf("config = %#v, want object", card["config"])
	}
	if config["streaming_mode"] != true {
		t.Fatalf("streaming_mode = %v, want true", config["streaming_mode"])
	}
	body, ok := card["body"].(map[string]any)
	if !ok {
		t.Fatalf("body = %#v, want object", card["body"])
	}
	elements, ok := body["elements"].([]any)
	if !ok || len(elements) != 1 {
		t.Fatalf("body.elements = %#v, want one element", body["elements"])
	}
	element, ok := elements[0].(map[string]any)
	if !ok {
		t.Fatalf("element = %#v, want object", elements[0])
	}
	if element["tag"] != "markdown" {
		t.Fatalf("element.tag = %v, want markdown", element["tag"])
	}
	if element["element_id"] != feishuStreamElementID {
		t.Fatalf("element.element_id = %v, want %s", element["element_id"], feishuStreamElementID)
	}
	if element["content"] != "[remote](https://via.placeholder.com/150)" {
		t.Fatalf("element.content = %q, want sanitized remote image", element["content"])
	}
}

func TestBuildFeishuCardContentUpdateJSON(t *testing.T) {
	got, err := buildFeishuCardContentUpdateJSON("hello", 3)
	if err != nil {
		t.Fatalf("buildFeishuCardContentUpdateJSON: %v", err)
	}

	var body map[string]any
	if err := json.Unmarshal(got, &body); err != nil {
		t.Fatalf("unmarshal update json: %v", err)
	}
	if body["content"] != "hello" {
		t.Fatalf("content = %v, want hello", body["content"])
	}
	if body["sequence"] != float64(3) {
		t.Fatalf("sequence = %v, want 3", body["sequence"])
	}
	if body["uuid"] == "" {
		t.Fatalf("uuid is empty")
	}
}
