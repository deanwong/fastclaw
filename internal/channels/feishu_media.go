package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

const (
	feishuMaxInboundImageBytes  = 25 * 1024 * 1024
	feishuMaxOutboundImageBytes = 10 * 1024 * 1024
	feishuMaxOutboundFileBytes  = 25 * 1024 * 1024
)

var (
	feishuMessageResourceURL = func(messageID, fileKey string) string {
		return feishuBaseURL + "/open-apis/im/v1/messages/" +
			url.PathEscape(messageID) + "/resources/" + url.PathEscape(fileKey) + "?type=image"
	}
)

func (l *Feishu) resolveImageAttachment(ctx context.Context, ev feishuMessageEvent) (bus.MediaItem, error) {
	var content struct {
		ImageKey string `json:"image_key"`
		FileKey  string `json:"file_key"`
	}
	if err := json.Unmarshal([]byte(ev.Message.Content), &content); err != nil {
		return bus.MediaItem{}, fmt.Errorf("parse image content: %w", err)
	}
	fileKey := content.ImageKey
	if fileKey == "" {
		fileKey = content.FileKey
	}
	if ev.Message.MessageID == "" {
		return bus.MediaItem{}, errors.New("image message missing message_id")
	}
	if fileKey == "" {
		return bus.MediaItem{}, errors.New("image message missing image_key")
	}

	data, filename, err := l.downloadMessageResource(ctx, ev.Message.MessageID, fileKey)
	if err != nil {
		return bus.MediaItem{}, fmt.Errorf("读取图片失败: %w", err)
	}
	if len(data) == 0 {
		return bus.MediaItem{}, errors.New("图片为空")
	}
	if len(data) > feishuMaxInboundImageBytes {
		return bus.MediaItem{}, errors.New("图片超过 25MB，请发送更小的图片。")
	}

	contentType := http.DetectContentType(data)
	if extType := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename))); strings.HasPrefix(extType, "image/") {
		contentType = extType
	}
	if !strings.HasPrefix(contentType, "image/") {
		return bus.MediaItem{}, errors.New("暂不支持该图片格式，请发送 JPG 或 PNG 图片。")
	}
	if filename == "" {
		filename = fallbackFeishuImageFilename(ev.Message.MessageID, fileKey, contentType)
	}
	return bus.MediaItem{
		Filename:    filename,
		ContentType: contentType,
		Bytes:       data,
	}, nil
}

func (l *Feishu) downloadMessageResource(ctx context.Context, messageID, fileKey string) ([]byte, string, error) {
	tok, err := l.tenantAccessToken(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("feishu token: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feishuMessageResourceURL(messageID, fileKey), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)

	resp, err := l.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, feishuMaxInboundImageBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("download HTTP %d: %s", resp.StatusCode, string(data))
	}
	return data, filenameFromDisposition(resp.Header.Get("Content-Disposition")), nil
}

func fallbackFeishuImageFilename(messageID, fileKey, contentType string) string {
	token := compactFilenameToken(messageID)
	if token == "" {
		token = compactFilenameToken(fileKey)
	}
	name := "feishu-image"
	if token != "" {
		name += "-" + token
	}
	return name + extensionForContentType(contentType)
}

func compactFilenameToken(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		var out rune
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.':
			out = r
			lastDash = false
		default:
			if lastDash || b.Len() == 0 {
				continue
			}
			out = '-'
			lastDash = true
		}
		b.WriteRune(out)
		if b.Len() >= 32 {
			break
		}
	}
	return strings.Trim(b.String(), "-_.")
}

func extensionForContentType(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/jpeg", "image/pjpeg":
		return ".jpg"
	}
	if exts, err := mime.ExtensionsByType(contentType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".img"
}
