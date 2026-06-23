package channels

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func TestFeishuSendMessageUploadsImage(t *testing.T) {
	ch, err := NewFeishu("cli_test", "secret", "verify-token", "", false, "cli_test", bus.New())
	if err != nil {
		t.Fatalf("NewFeishu: %v", err)
	}
	ch.accessTok = "tenant-token"
	ch.accessTokExp = time.Now().Add(time.Hour)

	var sentTypes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tenant-token" {
			t.Fatalf("Authorization = %q, want bearer token", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/images":
			assertMultipartImage(t, r)
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"image_key":"img_key_1"}}`))
		case "/messages":
			sentTypes = append(sentTypes, assertMediaMessage(t, r))
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{}}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	oldImageURL := feishuImageUploadURL
	oldSendURL := feishuMessageSendURL
	feishuImageUploadURL = srv.URL + "/images"
	feishuMessageSendURL = func() string {
		return srv.URL + "/messages"
	}
	defer func() {
		feishuImageUploadURL = oldImageURL
		feishuMessageSendURL = oldSendURL
	}()

	err = ch.SendMessage(bus.OutboundMessage{
		ChatID: "oc_1",
		MediaItems: []bus.MediaItem{
			{Filename: "photo.png", ContentType: "image/png", Bytes: []byte("png data")},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if len(sentTypes) != 1 || sentTypes[0] != "image" {
		t.Fatalf("sentTypes = %#v, want [image]", sentTypes)
	}
}

func TestFeishuSendMediaItemsContinuesAfterFailure(t *testing.T) {
	ch, err := NewFeishu("cli_test", "secret", "verify-token", "", false, "cli_test", bus.New())
	if err != nil {
		t.Fatalf("NewFeishu: %v", err)
	}
	ch.accessTok = "tenant-token"
	ch.accessTokExp = time.Now().Add(time.Hour)

	var sentTypes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/images":
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"image_key":"img_key_1"}}`))
		case "/messages":
			sentTypes = append(sentTypes, assertMediaMessage(t, r))
			_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{}}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	oldImageURL := feishuImageUploadURL
	oldSendURL := feishuMessageSendURL
	feishuImageUploadURL = srv.URL + "/images"
	feishuMessageSendURL = func() string {
		return srv.URL + "/messages"
	}
	defer func() {
		feishuImageUploadURL = oldImageURL
		feishuMessageSendURL = oldSendURL
	}()

	err = ch.SendMessage(bus.OutboundMessage{
		ChatID: "oc_1",
		MediaItems: []bus.MediaItem{
			{Filename: "photo.png", ContentType: "image/png", Bytes: []byte("png data")},
			{Filename: "report.pdf", ContentType: "application/pdf", Bytes: []byte("%PDF data")},
			{Filename: "avatar.png", ContentType: "image/png", Bytes: []byte("avatar data")},
		},
	})
	if err == nil {
		t.Fatal("SendMessage succeeded, want aggregate error")
	}
	if !strings.Contains(err.Error(), "report.pdf") {
		t.Fatalf("error = %v, want failed filename", err)
	}
	if len(sentTypes) != 2 || sentTypes[0] != "image" || sentTypes[1] != "image" {
		t.Fatalf("sentTypes = %#v, want remaining attachments sent", sentTypes)
	}
}

func assertMultipartImage(t *testing.T, r *http.Request) {
	t.Helper()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;") {
		t.Fatalf("image Content-Type = %q, want multipart", r.Header.Get("Content-Type"))
	}
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		t.Fatalf("ParseMultipartForm image: %v", err)
	}
	if got := r.FormValue("image_type"); got != "message" {
		t.Fatalf("image_type = %q, want message", got)
	}
	if _, _, err := r.FormFile("image"); err != nil {
		t.Fatalf("image form file: %v", err)
	}
}

func assertMediaMessage(t *testing.T, r *http.Request) string {
	t.Helper()
	body, _ := io.ReadAll(r.Body)
	var payload struct {
		Content string `json:"content"`
		MsgType string `json:"msg_type"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("message payload parse: %v", err)
	}
	var content map[string]string
	if err := json.Unmarshal([]byte(payload.Content), &content); err != nil {
		t.Fatalf("%s content parse: %v", payload.MsgType, err)
	}
	switch payload.MsgType {
	case "image":
		if content["image_key"] != "img_key_1" {
			t.Fatalf("image_key = %q, want img_key_1", content["image_key"])
		}
	default:
		t.Fatalf("unexpected msg_type %q", payload.MsgType)
	}
	return payload.MsgType
}
