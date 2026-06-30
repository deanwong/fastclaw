package mcp

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultHTTPTimeoutSec             = 60
	defaultHTTPDialTimeoutSec         = 10
	defaultHTTPKeepAliveSec           = 30
	defaultHTTPMaxIdleConns           = 1000
	defaultHTTPMaxIdleConnsPerHost    = 100
	defaultHTTPMaxConnsPerHost        = 0
	defaultHTTPIdleConnTimeoutSec     = 90
	defaultHTTPTLSHandshakeTimeoutSec = 10
	defaultHTTPExpectContinueSec      = 1
)

type httpTransportConfig struct {
	TimeoutSec             int
	DialTimeoutSec         int
	KeepAliveSec           int
	MaxIdleConns           int
	MaxIdleConnsPerHost    int
	MaxConnsPerHost        int
	IdleConnTimeoutSec     int
	TLSHandshakeTimeoutSec int
	ExpectContinueSec      int
}

var (
	defaultHTTPClientOnce sync.Once
	defaultHTTPClient     *http.Client
)

func newDefaultHTTPClient() *http.Client {
	cfg := httpTransportConfigFromEnv()
	return &http.Client{
		Timeout: time.Duration(cfg.TimeoutSec) * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   time.Duration(cfg.DialTimeoutSec) * time.Second,
				KeepAlive: time.Duration(cfg.KeepAliveSec) * time.Second,
			}).DialContext,
			MaxIdleConns:          cfg.MaxIdleConns,
			MaxIdleConnsPerHost:   cfg.MaxIdleConnsPerHost,
			MaxConnsPerHost:       cfg.MaxConnsPerHost,
			IdleConnTimeout:       time.Duration(cfg.IdleConnTimeoutSec) * time.Second,
			TLSHandshakeTimeout:   time.Duration(cfg.TLSHandshakeTimeoutSec) * time.Second,
			ExpectContinueTimeout: time.Duration(cfg.ExpectContinueSec) * time.Second,
		},
	}
}

func httpTransportConfigFromEnv() httpTransportConfig {
	return httpTransportConfig{
		TimeoutSec:             envInt("FASTCLAW_MCP_HTTP_TIMEOUT_SEC", defaultHTTPTimeoutSec, 0),
		DialTimeoutSec:         envInt("FASTCLAW_MCP_HTTP_DIAL_TIMEOUT_SEC", defaultHTTPDialTimeoutSec, 1),
		KeepAliveSec:           envInt("FASTCLAW_MCP_HTTP_KEEPALIVE_SEC", defaultHTTPKeepAliveSec, 0),
		MaxIdleConns:           envInt("FASTCLAW_MCP_HTTP_MAX_IDLE_CONNS", defaultHTTPMaxIdleConns, 1),
		MaxIdleConnsPerHost:    envInt("FASTCLAW_MCP_HTTP_MAX_IDLE_CONNS_PER_HOST", defaultHTTPMaxIdleConnsPerHost, 1),
		MaxConnsPerHost:        envInt("FASTCLAW_MCP_HTTP_MAX_CONNS_PER_HOST", defaultHTTPMaxConnsPerHost, 0),
		IdleConnTimeoutSec:     envInt("FASTCLAW_MCP_HTTP_IDLE_CONN_TIMEOUT_SEC", defaultHTTPIdleConnTimeoutSec, 0),
		TLSHandshakeTimeoutSec: envInt("FASTCLAW_MCP_HTTP_TLS_HANDSHAKE_TIMEOUT_SEC", defaultHTTPTLSHandshakeTimeoutSec, 1),
		ExpectContinueSec:      envInt("FASTCLAW_MCP_HTTP_EXPECT_CONTINUE_TIMEOUT_SEC", defaultHTTPExpectContinueSec, 0),
	}
}

func envInt(name string, fallback, min int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min {
		return fallback
	}
	return value
}

func defaultHTTPClientForMCP() *http.Client {
	defaultHTTPClientOnce.Do(func() {
		defaultHTTPClient = newDefaultHTTPClient()
	})
	return defaultHTTPClient
}
