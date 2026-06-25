package sandboxtokens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	ghttp "github.com/fastclaw-ai/fastclaw/internal/httpclient"
)

const DefaultHTSkillEnvKey = "HTSKILL_TOKEN"

type HTSkillClient struct {
	cfg    config.HTSkillTokenCfg
	client *ghttp.Client
}

func NewHTSkillClient(cfg config.HTSkillTokenCfg) (*HTSkillClient, error) {
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.EnvKey = strings.TrimSpace(cfg.EnvKey)
	if !cfg.Enabled {
		return nil, nil
	}
	if cfg.ClientID == "" {
		return nil, errors.New("htskill token clientId is required")
	}
	if cfg.EnvKey == "" {
		cfg.EnvKey = DefaultHTSkillEnvKey
	}
	timeout := defaultTokenTimeout
	if cfg.TimeoutSec > 0 {
		timeout = time.Duration(cfg.TimeoutSec) * time.Second
	}
	return &HTSkillClient{
		cfg:    cfg,
		client: ghttp.New(ghttp.WithTimeout(timeout), ghttp.WithMaxResponseBytes(1<<20)),
	}, nil
}

func (c *HTSkillClient) EnvKey() string {
	if c == nil || c.cfg.EnvKey == "" {
		return DefaultHTSkillEnvKey
	}
	return c.cfg.EnvKey
}

func (c *HTSkillClient) Token(ctx context.Context, workcode string) (string, error) {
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
	slog.Info("htskill token request",
		"method", http.MethodPost,
		"url", tokenURL,
		"clientId", c.cfg.ClientID,
		"xUserID", workcode,
		"body", "")
	resp, err := c.client.Do(ctx, http.MethodPost, tokenURL, http.NoBody,
		ghttp.WithHeader("Content-Type", ghttp.ContentTypeJSON),
		ghttp.WithHeader("X-user-id", workcode),
	)
	if err != nil {
		return "", fmt.Errorf("getHTSkillToken request: %w", err)
	}
	slog.Info("htskill token response",
		"status", resp.StatusCode,
		"bytes", len(resp.Body),
		"body", resp.BodyString())
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("getHTSkillToken HTTP %d: %s", resp.StatusCode, resp.BodyString())
	}
	var out struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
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

func (c *HTSkillClient) tokenURL() (string, error) {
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
