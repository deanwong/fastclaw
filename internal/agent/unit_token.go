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
	"path"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

const defaultUnitTokenEnvKey = "AGENTOS_UNIT_TOKEN"

type unitTokenClient struct {
	cfg    config.UnitTokenCfg
	client *http.Client
}

func newUnitTokenClient(cfg config.UnitTokenCfg) (*unitTokenClient, error) {
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.PermissionSetID = strings.TrimSpace(cfg.PermissionSetID)
	cfg.ScenarioKey = strings.TrimSpace(cfg.ScenarioKey)
	cfg.EnvKey = strings.TrimSpace(cfg.EnvKey)
	if cfg.EnvKey == "" {
		cfg.EnvKey = defaultUnitTokenEnvKey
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
	return &unitTokenClient{
		cfg:    cfg,
		client: &http.Client{Timeout: 15 * time.Second},
	}, nil
}

func (c *unitTokenClient) EnvKey() string {
	if c == nil || c.cfg.EnvKey == "" {
		return defaultUnitTokenEnvKey
	}
	return c.cfg.EnvKey
}

func (c *unitTokenClient) Token(ctx context.Context, workcode string) (string, error) {
	if c == nil {
		return "", nil
	}
	workcode = strings.TrimSpace(workcode)
	if workcode == "" {
		return "", nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.ScenarioKey)
	req.Header.Set("X-External-User-Id", workcode)
	slog.Info("unit token request",
		"method", req.Method,
		"url", req.URL.String(),
		"authorization", "Bearer "+c.cfg.ScenarioKey,
		"externalUserID", workcode,
		"permissionSetID", c.cfg.PermissionSetID)
	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("getUnitToken request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	slog.Info("unit token response",
		"status", resp.StatusCode,
		"bytes", len(body),
		"body", strings.TrimSpace(string(body)))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("getUnitToken HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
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

func (c *unitTokenClient) tokenURL() string {
	u, _ := url.Parse(c.cfg.Endpoint)
	u.Path = path.Join(u.Path, "api", "permission-sets", c.cfg.PermissionSetID, "token")
	return u.String()
}
