package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

const (
	defaultHTSkillTokenEnvKey = "HTSKILL_TOKEN"
)

type htSkillTokenClient struct {
	cfg    config.HTSkillTokenCfg
	client *http.Client
}

func newHTSkillTokenClient(cfg config.HTSkillTokenCfg) (*htSkillTokenClient, error) {
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.EnvKey = strings.TrimSpace(cfg.EnvKey)
	if cfg.ClientID == "" {
		return nil, nil
	}
	if cfg.EnvKey == "" {
		cfg.EnvKey = defaultHTSkillTokenEnvKey
	}
	return &htSkillTokenClient{
		cfg:    cfg,
		client: &http.Client{Timeout: 15 * time.Second},
	}, nil
}

func (c *htSkillTokenClient) EnvKey() string {
	if c == nil || c.cfg.EnvKey == "" {
		return defaultHTSkillTokenEnvKey
	}
	return c.cfg.EnvKey
}

func (c *htSkillTokenClient) Token(ctx context.Context, workcode string) (string, error) {
	if c == nil {
		return "", nil
	}
	workcode = strings.TrimSpace(workcode)
	if workcode == "" {
		return "", nil
	}
	tokenURL, err := c.tokenURL()
	if err != nil {
		return "", err
	}
	if tokenURL == "" {
		return "", nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, http.NoBody)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-user-id", workcode)
	slog.Info("htskill token request",
		"method", req.Method,
		"url", req.URL.String(),
		"clientId", c.cfg.ClientID,
		"xUserID", workcode,
		"body", "")
	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("getHTSkillToken request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	slog.Info("htskill token response",
		"status", resp.StatusCode,
		"bytes", len(body),
		"body", strings.TrimSpace(string(body)))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("getHTSkillToken HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("decode getHTSkillToken response: %w", err)
	}
	if !out.Success || strings.TrimSpace(out.Code) != "200" {
		return "", fmt.Errorf("getHTSkillToken code %s: %s", strings.TrimSpace(out.Code), out.Message)
	}
	token := strings.TrimSpace(out.Data.AccessToken)
	if token == "" {
		return "", errors.New("getHTSkillToken response missing data.accessToken")
	}
	return token, nil
}

func (c *htSkillTokenClient) tokenURL() (string, error) {
	server := strings.TrimSpace(os.Getenv("TALENTS_HUB_SERVER"))
	if server == "" {
		return "", nil
	}
	parsed, err := url.Parse(server)
	if err != nil {
		return "", fmt.Errorf("TALENTS_HUB_SERVER: %w", err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("TALENTS_HUB_SERVER must be an absolute URL")
	}
	parsed.Path = path.Join(parsed.Path, "ai_skillhub_service", "api", "v1", "auth", "token")
	query := parsed.Query()
	query.Set("clientId", c.cfg.ClientID)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}
