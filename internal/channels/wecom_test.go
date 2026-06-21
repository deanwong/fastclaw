package channels

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func TestWeComTextCallbackPreservesReqID(t *testing.T) {
	mb := bus.New()
	ch, err := NewWeCom("bot_1", "secret", "", "bot_1", mb)
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}

	body := mustJSON(map[string]any{
		"msgid":    "msg_1",
		"chatid":   "chat_1",
		"chattype": "single",
		"from":     map[string]string{"userid": "user_1"},
		"msgtype":  "text",
		"text":     map[string]string{"content": "hello"},
	})
	frame := mustJSON(weComFrame{
		Cmd:     weComCmdCallback,
		Headers: map[string]string{"req_id": "req_1"},
		Body:    body,
	})
	if err := ch.handleFrame(context.Background(), frame); err != nil {
		t.Fatalf("handleFrame: %v", err)
	}

	select {
	case got := <-mb.Inbound:
		if got.Channel != "wecom" || got.AccountID != "bot_1" {
			t.Fatalf("channel/account = %s/%s", got.Channel, got.AccountID)
		}
		if got.ChatID != "chat_1" || got.UserID != "user_1" || got.Text != "hello" {
			t.Fatalf("unexpected inbound: %#v", got)
		}
		if got.ChannelData["wecom.req_id"] != "req_1" {
			t.Fatalf("req_id = %q, want req_1", got.ChannelData["wecom.req_id"])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}

func TestWeComGroupCallbackInjectsBotMention(t *testing.T) {
	mb := bus.New()
	ch, err := NewWeCom("bot_1", "secret", "", "bot_1", mb)
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}

	body := mustJSON(map[string]any{
		"msgid":    "msg_1",
		"chatid":   "chat_group",
		"chattype": "group",
		"from":     map[string]string{"userid": "user_1"},
		"msgtype":  "text",
		"text":     map[string]string{"content": "@bot_1 hello"},
	})
	frame := mustJSON(weComFrame{
		Cmd:     weComCmdCallback,
		Headers: map[string]string{"req_id": "req_1"},
		Body:    body,
	})
	if err := ch.handleFrame(context.Background(), frame); err != nil {
		t.Fatalf("handleFrame: %v", err)
	}

	select {
	case got := <-mb.Inbound:
		if got.PeerKind != "group" {
			t.Fatalf("PeerKind = %q, want group", got.PeerKind)
		}
		if len(got.Mentions) != 1 || got.Mentions[0] != "bot_1" {
			t.Fatalf("Mentions = %#v, want [bot_1]", got.Mentions)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}

func TestWeComResolveImageDataURL(t *testing.T) {
	png := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(png)
	}))
	defer srv.Close()

	ch, err := NewWeCom("bot_1", "secret", "", "bot_1", bus.New())
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}
	got, err := ch.resolveImageDataURL(context.Background(), weComImage{URL: srv.URL})
	if err != nil {
		t.Fatalf("resolveImageDataURL: %v", err)
	}
	if !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Fatalf("data URL = %q", got)
	}
}

func TestWeComResolveImageDataURLReportsDownloadCause(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer srv.Close()

	ch, err := NewWeCom("bot_1", "secret", "", "bot_1", bus.New())
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}
	_, err = ch.resolveImageDataURL(context.Background(), weComImage{URL: srv.URL})
	if err == nil {
		t.Fatal("resolveImageDataURL error = nil, want download error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "读取图片失败") || !strings.Contains(msg, "download HTTP 403") {
		t.Fatalf("error = %q, want wrapped download status", msg)
	}
}

func TestWeComImageCallbackBuildsImageOnlyInbound(t *testing.T) {
	png := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(png)
	}))
	defer srv.Close()

	mb := bus.New()
	ch, err := NewWeCom("bot_1", "secret", "", "bot_1", mb)
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}
	body := mustJSON(map[string]any{
		"msgid":    "msg_1",
		"chatid":   "chat_1",
		"chattype": "single",
		"from":     map[string]string{"userid": "user_1"},
		"msgtype":  "image",
		"image":    map[string]string{"url": srv.URL},
	})
	frame := mustJSON(weComFrame{
		Cmd:     weComCmdCallback,
		Headers: map[string]string{"req_id": "req_1"},
		Body:    body,
	})
	if err := ch.handleFrame(context.Background(), frame); err != nil {
		t.Fatalf("handleFrame: %v", err)
	}

	select {
	case got := <-mb.Inbound:
		if got.Text != "" {
			t.Fatalf("Text = %q, want empty image-only text", got.Text)
		}
		if len(got.PhotoURLs) != 1 || !strings.HasPrefix(got.PhotoURLs[0], "data:image/png;base64,") {
			t.Fatalf("PhotoURLs = %#v, want one PNG data URL", got.PhotoURLs)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}

func TestWeComFileCallbackBuildsAttachment(t *testing.T) {
	bodyBytes := []byte("hello from file")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="report.txt"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(bodyBytes)
	}))
	defer srv.Close()

	mb := bus.New()
	ch, err := NewWeCom("bot_1", "secret", "", "bot_1", mb)
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}
	body := mustJSON(map[string]any{
		"msgid":    "msg_1",
		"chatid":   "chat_1",
		"chattype": "single",
		"from":     map[string]string{"userid": "user_1"},
		"msgtype":  "file",
		"file":     map[string]string{"url": srv.URL},
	})
	frame := mustJSON(weComFrame{
		Cmd:     weComCmdCallback,
		Headers: map[string]string{"req_id": "req_1"},
		Body:    body,
	})
	if err := ch.handleFrame(context.Background(), frame); err != nil {
		t.Fatalf("handleFrame: %v", err)
	}

	select {
	case got := <-mb.Inbound:
		if got.Text != "" || len(got.PhotoURLs) != 0 {
			t.Fatalf("unexpected text/images: text=%q photos=%#v", got.Text, got.PhotoURLs)
		}
		if len(got.Attachments) != 1 {
			t.Fatalf("Attachments = %#v, want one", got.Attachments)
		}
		att := got.Attachments[0]
		if att.Filename != "report.txt" || att.ContentType != "text/plain; charset=utf-8" || !bytes.Equal(att.Bytes, bodyBytes) {
			t.Fatalf("attachment = %#v, want report.txt text payload", att)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for inbound message")
	}
}

func TestFilenameFromDispositionDecodesPercentEncodedUTF8(t *testing.T) {
	got := filenameFromDisposition(`attachment; filename="%E8%BF%99%E6%98%AF%E4%B8%80%E4%B8%AA.txt"`)
	if got != "这是一个.txt" {
		t.Fatalf("filename = %q, want decoded Chinese filename", got)
	}
}

func TestFilenameFromDispositionDecodesRFC5987UTF8(t *testing.T) {
	got := filenameFromDisposition(`attachment; filename*=UTF-8''%E8%BF%99%E6%98%AF%E4%B8%80%E4%B8%AA.txt`)
	if got != "这是一个.txt" {
		t.Fatalf("filename = %q, want decoded Chinese filename", got)
	}
}

func TestDecryptWeComMedia(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	plain := []byte("hello encrypted image bytes")
	encrypted := encryptWeComTestMedia(t, key, plain)

	got, err := decryptWeComMedia(encrypted, base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatalf("decryptWeComMedia: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("plain = %q, want %q", got, plain)
	}
}

func TestDecryptWeComMediaAcceptsUnpaddedAESKey(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	plain := []byte("hello encrypted image bytes")
	encrypted := encryptWeComTestMedia(t, key, plain)
	aesKey := strings.TrimRight(base64.StdEncoding.EncodeToString(key), "=")

	got, err := decryptWeComMedia(encrypted, aesKey)
	if err != nil {
		t.Fatalf("decryptWeComMedia: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("plain = %q, want %q", got, plain)
	}
}

func TestWeComRunReturnsWhenContextCanceledDuringIdleRead(t *testing.T) {
	upgrader := websocket.Upgrader{}
	frames := make(chan weComFrame, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()

		var frame weComFrame
		if err := conn.ReadJSON(&frame); err != nil {
			t.Errorf("ReadJSON subscribe: %v", err)
			return
		}
		frames <- frame
		_, _, _ = conn.ReadMessage()
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ch, err := NewWeCom("bot_1", "secret", wsURL, "bot_1", bus.New())
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	type runResult struct {
		connected bool
		err       error
	}
	done := make(chan runResult, 1)
	go func() {
		connected, err := ch.run(ctx)
		done <- runResult{connected: connected, err: err}
	}()

	select {
	case frame := <-frames:
		if frame.Cmd != weComCmdSubscribe {
			t.Fatalf("first cmd = %q, want subscribe", frame.Cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscribe")
	}

	cancel()
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("run returned error after cancel: %v", result.err)
		}
		if !result.connected {
			t.Fatal("run connected = false, want true after subscribe")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for run exit after cancel")
	}
}

func TestWeComSendStreamReplyFrame(t *testing.T) {
	upgrader := websocket.Upgrader{}
	frames := make(chan weComFrame, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		for i := 0; i < 2; i++ {
			var frame weComFrame
			if err := conn.ReadJSON(&frame); err != nil {
				t.Errorf("ReadJSON: %v", err)
				return
			}
			frames <- frame
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ch, err := NewWeCom("bot_1", "secret", wsURL, "bot_1", bus.New())
	if err != nil {
		t.Fatalf("NewWeCom: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := ch.run(ctx)
		done <- err
	}()

	select {
	case frame := <-frames:
		if frame.Cmd != weComCmdSubscribe {
			t.Fatalf("first cmd = %q, want subscribe", frame.Cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscribe")
	}

	if err := ch.SendStreamReply(ctx, "req_1", "stream_1", "chat_1", "hello", false); err != nil {
		t.Fatalf("SendStreamReply: %v", err)
	}
	select {
	case frame := <-frames:
		if frame.Cmd != weComCmdRespondMsg || frame.Headers["req_id"] != "req_1" {
			t.Fatalf("unexpected frame header: %#v", frame)
		}
		var body struct {
			MsgType string `json:"msgtype"`
			Stream  struct {
				ID      string `json:"id"`
				Finish  bool   `json:"finish"`
				Content string `json:"content"`
			} `json:"stream"`
		}
		if err := json.Unmarshal(frame.Body, &body); err != nil {
			t.Fatalf("unmarshal body: %v", err)
		}
		if body.MsgType != "stream" || body.Stream.ID != "stream_1" ||
			body.Stream.Finish || body.Stream.Content != "hello" {
			t.Fatalf("unexpected stream body: %#v", body)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stream reply")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for run exit")
	}
}

func encryptWeComTestMedia(t *testing.T, key, plain []byte) []byte {
	t.Helper()
	pad := 32 - len(plain)%32
	if pad == 0 {
		pad = 32
	}
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, key[:aes.BlockSize]).CryptBlocks(out, padded)
	return out
}
