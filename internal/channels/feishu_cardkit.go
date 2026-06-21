package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/google/uuid"
)

const (
	feishuStreamElementID      = "markdown_1"
	feishuStreamInitialContent = "正在生成..."
)

var (
	feishuCardCreateURL  = feishuBaseURL + "/open-apis/cardkit/v1/cards"
	feishuCardContentURL = func(cardID, elementID string) string {
		return feishuBaseURL + "/open-apis/cardkit/v1/cards/" +
			url.PathEscape(cardID) + "/elements/" + url.PathEscape(elementID) + "/content"
	}
)

// CardStream is an in-place card reply that can receive full-text updates.
type CardStream interface {
	Update(ctx context.Context, text string) error
	Finish(ctx context.Context, text string) error
}

// CardStreamingChannel is implemented by channels that can render one reply
// incrementally by updating a card instead of sending repeated text messages.
type CardStreamingChannel interface {
	Channel
	BeginCardStream(ctx context.Context, chatID string) (CardStream, error)
}

type feishuCardStream struct {
	feishu    *Feishu
	token     string
	cardID    string
	elementID string

	mu       sync.Mutex
	sequence int
	closed   bool
}

func (l *Feishu) BeginCardStream(ctx context.Context, chatID string) (CardStream, error) {
	tok, err := l.tenantAccessToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("feishu token: %w", err)
	}
	cardID, err := l.createStreamingMarkdownCard(ctx, tok)
	if err != nil {
		return nil, err
	}
	if err := l.sendCardEntity(ctx, tok, chatID, cardID); err != nil {
		return nil, err
	}
	return &feishuCardStream{
		feishu:    l,
		token:     tok,
		cardID:    cardID,
		elementID: feishuStreamElementID,
	}, nil
}

func (s *feishuCardStream) Update(ctx context.Context, text string) error {
	return s.update(ctx, text, false)
}

func (s *feishuCardStream) Finish(ctx context.Context, text string) error {
	return s.update(ctx, text, true)
}

func (s *feishuCardStream) update(ctx context.Context, text string, finish bool) error {
	text = sanitizeFeishuMarkdown(strings.TrimSpace(strings.ReplaceAll(text, SplitMessageMarker, "\n\n")))
	if text == "" {
		if !finish {
			return nil
		}
		text = "正在生成..."
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.sequence++
	seq := s.sequence
	if finish {
		s.closed = true
	}
	s.mu.Unlock()

	return s.feishu.updateCardStreamContent(ctx, s.token, s.cardID, s.elementID, text, seq)
}

func (l *Feishu) createStreamingMarkdownCard(ctx context.Context, tok string) (string, error) {
	cardJSON, err := buildFeishuStreamingMarkdownCardJSON(feishuStreamInitialContent)
	if err != nil {
		return "", err
	}
	payload := map[string]string{
		"type": "card_json",
		"data": string(cardJSON),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("feishu marshal card create: %w", err)
	}
	respBody, err := l.doFeishuJSON(ctx, http.MethodPost, feishuCardCreateURL, tok, body)
	if err != nil {
		return "", fmt.Errorf("feishu create card: %w", err)
	}
	var out struct {
		Data struct {
			CardID string `json:"card_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", fmt.Errorf("feishu create card parse: %w", err)
	}
	if out.Data.CardID == "" {
		return "", fmt.Errorf("feishu create card: empty card_id")
	}
	return out.Data.CardID, nil
}

func (l *Feishu) sendCardEntity(ctx context.Context, tok, chatID, cardID string) error {
	contentJSON, err := json.Marshal(map[string]any{
		"type": "card",
		"data": map[string]string{"card_id": cardID},
	})
	if err != nil {
		return fmt.Errorf("feishu marshal card content: %w", err)
	}
	payload := map[string]string{
		"receive_id": chatID,
		"content":    string(contentJSON),
		"msg_type":   "interactive",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("feishu marshal card send: %w", err)
	}
	if _, err := l.doFeishuJSON(ctx, http.MethodPost, feishuMessageSendURL(), tok, body); err != nil {
		return fmt.Errorf("feishu send card entity card_id=%s: %w", cardID, err)
	}
	return nil
}

func (l *Feishu) updateCardStreamContent(ctx context.Context, tok, cardID, elementID, text string, sequence int) error {
	body, err := buildFeishuCardContentUpdateJSON(text, sequence)
	if err != nil {
		return err
	}
	if _, err := l.doFeishuJSON(ctx, http.MethodPut, feishuCardContentURL(cardID, elementID), tok, body); err != nil {
		return fmt.Errorf("feishu update card content: %w", err)
	}
	return nil
}

func (l *Feishu) doFeishuJSON(ctx context.Context, method, endpoint, tok string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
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

func buildFeishuStreamingMarkdownCardJSON(content string) ([]byte, error) {
	content = sanitizeFeishuMarkdown(content)
	card := map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"streaming_mode": true,
			"summary": map[string]string{
				"content": "",
			},
			"streaming_config": map[string]any{
				"print_frequency_ms": map[string]int{"default": 70},
				"print_step":         map[string]int{"default": 1},
				"print_strategy":     "fast",
			},
		},
		"body": map[string]any{
			"elements": []map[string]any{
				{
					"tag":        "markdown",
					"content":    content,
					"element_id": feishuStreamElementID,
				},
			},
		},
	}
	cardJSON, err := json.Marshal(card)
	if err != nil {
		return nil, fmt.Errorf("feishu marshal streaming card: %w", err)
	}
	return cardJSON, nil
}

func buildFeishuCardContentUpdateJSON(content string, sequence int) ([]byte, error) {
	body, err := json.Marshal(map[string]any{
		"uuid":     uuid.NewString(),
		"content":  content,
		"sequence": sequence,
	})
	if err != nil {
		return nil, fmt.Errorf("feishu marshal card content update: %w", err)
	}
	return body, nil
}

var _ CardStreamingChannel = (*Feishu)(nil)
