package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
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

func TestMaterializeInboundAttachmentsWritesImagesAndKeepsVisionInput(t *testing.T) {
	workspace := t.TempDir()
	ag := agent.NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: workspace,
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	png := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	}
	imageURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	msg := bus.InboundMessage{
		Channel:   "wecom",
		ChatID:    "chat-1",
		Text:      "看看这张图",
		PhotoURLs: []string{imageURL},
	}

	got := (&Gateway{}).materializeInboundAttachments(context.Background(), ag, msg)

	if len(got.PhotoURLs) != 1 || got.PhotoURLs[0] != imageURL {
		t.Fatalf("PhotoURLs = %#v, want original image URL preserved", got.PhotoURLs)
	}
	if !strings.Contains(got.Text, "/workspace/") || !strings.Contains(got.Text, ".png") {
		t.Fatalf("Text = %q, want workspace image path", got.Text)
	}
	entries, err := os.ReadDir(workspace)
	if err != nil {
		t.Fatalf("ReadDir workspace: %v", err)
	}
	var foundPNG bool
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".png") {
			foundPNG = true
			data, readErr := os.ReadFile(filepath.Join(workspace, entry.Name()))
			if readErr != nil {
				t.Fatalf("ReadFile image: %v", readErr)
			}
			if string(data) != string(png) {
				t.Fatalf("image body = %v, want original png bytes", data)
			}
		}
	}
	if !foundPNG {
		t.Fatalf("workspace entries = %v, want a materialized PNG", entries)
	}
}

func TestMaterializeInboundImageAttachmentAddsVisionInput(t *testing.T) {
	workspace := t.TempDir()
	ag := agent.NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: workspace,
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	png := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	}
	msg := bus.InboundMessage{
		Channel: "wecom",
		ChatID:  "chat-1",
		Text:    "看看这个附件图片",
		Attachments: []bus.MediaItem{{
			Filename:    "minion-eyes.png",
			ContentType: "application/octet-stream",
			Bytes:       png,
		}},
	}

	got := (&Gateway{}).materializeInboundAttachments(context.Background(), ag, msg)

	if len(got.Attachments) != 0 {
		t.Fatalf("Attachments = %#v, want cleared", got.Attachments)
	}
	if len(got.PhotoURLs) != 1 || !strings.HasPrefix(got.PhotoURLs[0], "data:image/png;base64,") {
		t.Fatalf("PhotoURLs = %#v, want image data URL for vision", got.PhotoURLs)
	}
	if !strings.Contains(got.Text, "看看这个附件图片") || !strings.Contains(got.Text, "/workspace/minion-eyes.png") {
		t.Fatalf("Text = %q, want original text and workspace image path", got.Text)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "minion-eyes.png"))
	if err != nil {
		t.Fatalf("ReadFile materialized image attachment: %v", err)
	}
	if string(data) != string(png) {
		t.Fatalf("image body = %v, want original png bytes", data)
	}
	entries, err := os.ReadDir(workspace)
	if err != nil {
		t.Fatalf("ReadDir workspace: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("workspace entries = %v, want one materialized image", entries)
	}
}

func TestMaterializeInboundImageAttachmentCompressesVisionInput(t *testing.T) {
	workspace := t.TempDir()
	ag := agent.NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: workspace,
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	pngBytes := testPNG(t, 3200, 1200)
	msg := bus.InboundMessage{
		Channel: "wecom",
		ChatID:  "chat-1",
		Attachments: []bus.MediaItem{{
			Filename:    "wide.png",
			ContentType: "image/png",
			Bytes:       pngBytes,
		}},
	}

	got := (&Gateway{}).materializeInboundAttachments(context.Background(), ag, msg)

	if len(got.PhotoURLs) != 1 || !strings.HasPrefix(got.PhotoURLs[0], "data:image/jpeg;base64,") {
		t.Fatalf("PhotoURLs = %#v, want compressed JPEG data URL", got.PhotoURLs)
	}
	visionBytes, _, err := decodeDataURL(got.PhotoURLs[0])
	if err != nil {
		t.Fatalf("decode vision data URL: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(visionBytes))
	if err != nil {
		t.Fatalf("decode compressed image config: %v", err)
	}
	if cfg.Width > visionImageMaxEdge || cfg.Height > visionImageMaxEdge {
		t.Fatalf("compressed dimensions = %dx%d, want max edge <= %d", cfg.Width, cfg.Height, visionImageMaxEdge)
	}
	original, err := os.ReadFile(filepath.Join(workspace, "wide.png"))
	if err != nil {
		t.Fatalf("ReadFile materialized image: %v", err)
	}
	if !bytes.Equal(original, pngBytes) {
		t.Fatal("workspace image changed; want original bytes preserved")
	}
}

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8(x % 256),
				G: uint8(y % 256),
				B: uint8((x + y) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}
