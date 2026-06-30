package mcp

import (
	"net/http"
	"testing"
	"time"
)

func TestHTTPTransportConfigFromEnv(t *testing.T) {
	t.Setenv("FASTCLAW_MCP_HTTP_TIMEOUT_SEC", "45")
	t.Setenv("FASTCLAW_MCP_HTTP_DIAL_TIMEOUT_SEC", "5")
	t.Setenv("FASTCLAW_MCP_HTTP_KEEPALIVE_SEC", "15")
	t.Setenv("FASTCLAW_MCP_HTTP_MAX_IDLE_CONNS", "321")
	t.Setenv("FASTCLAW_MCP_HTTP_MAX_IDLE_CONNS_PER_HOST", "32")
	t.Setenv("FASTCLAW_MCP_HTTP_MAX_CONNS_PER_HOST", "64")
	t.Setenv("FASTCLAW_MCP_HTTP_IDLE_CONN_TIMEOUT_SEC", "75")
	t.Setenv("FASTCLAW_MCP_HTTP_TLS_HANDSHAKE_TIMEOUT_SEC", "6")
	t.Setenv("FASTCLAW_MCP_HTTP_EXPECT_CONTINUE_TIMEOUT_SEC", "2")

	cfg := httpTransportConfigFromEnv()
	if cfg.TimeoutSec != 45 ||
		cfg.DialTimeoutSec != 5 ||
		cfg.KeepAliveSec != 15 ||
		cfg.MaxIdleConns != 321 ||
		cfg.MaxIdleConnsPerHost != 32 ||
		cfg.MaxConnsPerHost != 64 ||
		cfg.IdleConnTimeoutSec != 75 ||
		cfg.TLSHandshakeTimeoutSec != 6 ||
		cfg.ExpectContinueSec != 2 {
		t.Fatalf("config = %+v", cfg)
	}

	client := newDefaultHTTPClient()
	if client.Timeout != 45*time.Second {
		t.Fatalf("client timeout = %s, want 45s", client.Timeout)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", client.Transport)
	}
	if transport.MaxIdleConns != 321 ||
		transport.MaxIdleConnsPerHost != 32 ||
		transport.MaxConnsPerHost != 64 ||
		transport.IdleConnTimeout != 75*time.Second ||
		transport.TLSHandshakeTimeout != 6*time.Second ||
		transport.ExpectContinueTimeout != 2*time.Second {
		t.Fatalf("transport = %+v", transport)
	}
}

func TestHTTPTransportConfigInvalidEnvFallsBack(t *testing.T) {
	t.Setenv("FASTCLAW_MCP_HTTP_TIMEOUT_SEC", "-1")
	t.Setenv("FASTCLAW_MCP_HTTP_MAX_IDLE_CONNS", "not-a-number")
	t.Setenv("FASTCLAW_MCP_HTTP_MAX_CONNS_PER_HOST", "-1")

	cfg := httpTransportConfigFromEnv()
	if cfg.TimeoutSec != defaultHTTPTimeoutSec {
		t.Fatalf("timeout = %d, want default %d", cfg.TimeoutSec, defaultHTTPTimeoutSec)
	}
	if cfg.MaxIdleConns != defaultHTTPMaxIdleConns {
		t.Fatalf("max idle = %d, want default %d", cfg.MaxIdleConns, defaultHTTPMaxIdleConns)
	}
	if cfg.MaxConnsPerHost != defaultHTTPMaxConnsPerHost {
		t.Fatalf("max conns per host = %d, want default %d", cfg.MaxConnsPerHost, defaultHTTPMaxConnsPerHost)
	}
}

func TestDefaultHTTPClientForMCPIsShared(t *testing.T) {
	first := defaultHTTPClientForMCP()
	second := defaultHTTPClientForMCP()
	if first == nil || second == nil {
		t.Fatal("expected default client")
	}
	if first != second {
		t.Fatal("expected shared default client")
	}
}
