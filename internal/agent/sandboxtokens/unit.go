package sandboxtokens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	ghttp "github.com/fastclaw-ai/fastclaw/internal/httpclient"
)

const DefaultUnitEnvKey = "AGENTOS_UNIT_TOKEN"
const defaultTokenTimeout = 15 * time.Second

type UnitClient struct {
	cfg    config.UnitTokenCfg
	client *ghttp.Client
}

func NewUnitClient(cfg config.UnitTokenCfg) (*UnitClient, error) {
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.PermissionSetID = strings.TrimSpace(cfg.PermissionSetID)
	cfg.ScenarioKey = strings.TrimSpace(cfg.ScenarioKey)
	cfg.EnvKey = strings.TrimSpace(cfg.EnvKey)
	if cfg.EnvKey == "" {
		cfg.EnvKey = DefaultUnitEnvKey
	}
	if !cfg.Enabled {
		return nil, nil
	}
	if cfg.Endpoint == "" {
		return nil, errors.New("unit token endpoint is required")
	}
	if cfg.PermissionSetID == "" {
		return nil, errors.New("unit token permissionSetId is required")
	}
	if cfg.ScenarioKey == "" {
		return nil, errors.New("unit token scenarioKey is required")
	}
	if _, err := url.ParseRequestURI(cfg.Endpoint); err != nil {
		return nil, fmt.Errorf("unit token endpoint: %w", err)
	}
	timeout := defaultTokenTimeout
	if cfg.TimeoutSec > 0 {
		timeout = time.Duration(cfg.TimeoutSec) * time.Second
	}
	return &UnitClient{
		cfg:    cfg,
		client: ghttp.New(ghttp.WithTimeout(timeout), ghttp.WithMaxResponseBytes(1<<20)),
	}, nil
}

func (c *UnitClient) EnvKey() string {
	if c == nil || c.cfg.EnvKey == "" {
		return DefaultUnitEnvKey
	}
	return c.cfg.EnvKey
}

func (c *UnitClient) Token(ctx context.Context, workcode string) (string, error) {
	if c == nil {
		return "", nil
	}
	workcode = strings.TrimSpace(workcode)
	if workcode == "" {
		return "", nil
	}
	tokenURL := c.tokenURL()
	slog.Info("unit token request",
		"method", http.MethodPost,
		"url", tokenURL,
		"authorization", "Bearer "+c.cfg.ScenarioKey,
		"externalUserID", workcode,
		"permissionSetID", c.cfg.PermissionSetID)
	resp, err := c.client.Do(ctx, http.MethodPost, tokenURL, nil,
		ghttp.WithHeader("Authorization", "Bearer "+c.cfg.ScenarioKey),
		ghttp.WithHeader("X-External-User-Id", workcode),
	)
	if err != nil {
		return "", fmt.Errorf("getUnitToken request: %w", err)
	}
	slog.Info("unit token response",
		"status", resp.StatusCode,
		"bytes", len(resp.Body),
		"body", resp.BodyString())
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("getUnitToken HTTP %d: %s", resp.StatusCode, resp.BodyString())
	}
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return "", fmt.Errorf("decode getUnitToken response: %w", err)
	}
	if out.Code != 0 {
		return "", fmt.Errorf("getUnitToken code %d: %s", out.Code, out.Message)
	}
	token := strings.TrimSpace(out.Data.Token)
	if token == "" {
		return "", errors.New("getUnitToken response missing data.token")
	}
	return token, nil
}

func (c *UnitClient) tokenURL() string {
	u, _ := url.Parse(c.cfg.Endpoint)
	u.Path = path.Join(u.Path, "api", "permission-sets", c.cfg.PermissionSetID, "token")
	return u.String()
}
