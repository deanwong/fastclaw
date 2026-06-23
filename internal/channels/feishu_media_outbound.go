package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

var (
	feishuImageUploadURL = feishuBaseURL + "/open-apis/im/v1/images"
)

func (l *Feishu) sendMediaItems(ctx context.Context, tok, chatID string, items []bus.MediaItem) error {
	var errs []error
	for i, item := range items {
		if err := l.sendMediaItem(ctx, tok, chatID, item); err != nil {
			itemErr := fmt.Errorf("feishu send media item %d (%s): %w", i, item.Filename, err)
			logx.Warn(ctx, "feishu media item send failed", "chat", chatID, "index", i, "filename", item.Filename, "error", err)
			errs = append(errs, itemErr)
			continue
		}
	}
	return errors.Join(errs...)
}

func (l *Feishu) sendMediaItem(ctx context.Context, tok, chatID string, item bus.MediaItem) error {
	contentType := item.ContentType
	if contentType == "" && len(item.Bytes) > 0 {
		contentType = http.DetectContentType(item.Bytes)
	}
	if !strings.HasPrefix(strings.ToLower(contentType), "image/") {
		return fmt.Errorf("unsupported feishu media content type %q", contentType)
	}
	imageKey, err := l.uploadImage(ctx, tok, item)
	if err != nil {
		return err
	}
	return l.sendImageMessage(tok, chatID, imageKey)
}

func (l *Feishu) uploadImage(ctx context.Context, tok string, item bus.MediaItem) (string, error) {
	if len(item.Bytes) == 0 {
		return "", errors.New("image is empty")
	}
	if len(item.Bytes) > feishuMaxOutboundImageBytes {
		return "", fmt.Errorf("image exceeds %d bytes", feishuMaxOutboundImageBytes)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("image_type", "message"); err != nil {
		return "", err
	}
	filename := safeFeishuFilename(item, "image")
	part, err := writer.CreateFormFile("image", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(item.Bytes); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}

	respBody, err := l.doFeishuMultipart(ctx, feishuImageUploadURL, tok, writer.FormDataContentType(), body.Bytes())
	if err != nil {
		return "", fmt.Errorf("feishu upload image: %w", err)
	}
	var out struct {
		Data struct {
			ImageKey string `json:"image_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", fmt.Errorf("feishu upload image parse: %w", err)
	}
	if out.Data.ImageKey == "" {
		return "", errors.New("feishu upload image: empty image_key")
	}
	return out.Data.ImageKey, nil
}

func (l *Feishu) doFeishuMultipart(ctx context.Context, endpoint, tok, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", contentType)
	resp, err := l.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(respBody))
	}
	var apiResp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	if apiResp.Code != 0 {
		return nil, fmt.Errorf("code=%d msg=%s", apiResp.Code, apiResp.Msg)
	}
	return respBody, nil
}

func (l *Feishu) sendImageMessage(tok, chatID, imageKey string) error {
	contentJSON, err := json.Marshal(map[string]string{"image_key": imageKey})
	if err != nil {
		return fmt.Errorf("feishu marshal image content: %w", err)
	}
	return l.doSend(tok, map[string]string{
		"receive_id": chatID,
		"content":    string(contentJSON),
		"msg_type":   "image",
	})
}

func safeFeishuFilename(item bus.MediaItem, fallback string) string {
	name := filepath.Base(strings.TrimSpace(item.Filename))
	if name == "." || name == string(filepath.Separator) || name == "" {
		ext := extensionForContentType(item.ContentType)
		if ext == ".img" {
			ext = ""
		}
		name = fallback + ext
	}
	return name
}
