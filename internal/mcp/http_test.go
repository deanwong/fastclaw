package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestHTTPClientStreamableHTTPHandshakeAndSession(t *testing.T) {
	const sessionID = "session-123"

	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertStreamableAccept(t, r)

		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		methods = append(methods, req.Method)

		switch req.Method {
		case "initialize":
			if got := r.Header.Get(mcpSessionIDHeader); got != "" {
				t.Fatalf("initialize should not send session id, got %q", got)
			}
			w.Header().Set(mcpSessionIDHeader, sessionID)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
		case "notifications/initialized":
			if got := r.Header.Get(mcpSessionIDHeader); got != sessionID {
				t.Fatalf("initialized notification session id = %q, want %q", got, sessionID)
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if got := r.Header.Get(mcpSessionIDHeader); got != sessionID {
				t.Fatalf("tools/list session id = %q, want %q", got, sessionID)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search","description":"Search","inputSchema":{"type":"object"}}]}}`))
		default:
			t.Fatalf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, nil)
	if err := client.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}

	tools, err := client.ListTools()
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "search" {
		t.Fatalf("tools = %+v, want search tool", tools)
	}

	wantMethods := []string{"initialize", "notifications/initialized", "tools/list"}
	if strings.Join(methods, ",") != strings.Join(wantMethods, ",") {
		t.Fatalf("methods = %v, want %v", methods, wantMethods)
	}
}

func TestHTTPClientParsesStreamableHTTPSSE(t *testing.T) {
	const sessionID = "session-sse"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertStreamableAccept(t, r)

		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		switch req.Method {
		case "initialize":
			w.Header().Set(mcpSessionIDHeader, sessionID)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if got := r.Header.Get(mcpSessionIDHeader); got != sessionID {
				t.Fatalf("tools/list session id = %q, want %q", got, sessionID)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\n"))
			_, _ = w.Write([]byte(`data: {"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"crawl","description":"Crawl","inputSchema":{"type":"object"}}]}}` + "\n\n"))
		default:
			t.Fatalf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, nil)
	if err := client.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}

	tools, err := client.ListTools()
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "crawl" {
		t.Fatalf("tools = %+v, want crawl tool", tools)
	}
}

func TestHTTPClientIgnoresConfiguredSessionID(t *testing.T) {
	const (
		configuredSessionID = "configured-shared-session"
		serverSessionID     = "server-owned-session"
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertStreamableAccept(t, r)

		var req struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		switch req.Method {
		case "initialize":
			if got := r.Header.Get(mcpSessionIDHeader); got != "" {
				t.Fatalf("initialize session id = %q, want empty", got)
			}
			w.Header().Set(mcpSessionIDHeader, serverSessionID)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
		case "notifications/initialized":
			if got := r.Header.Get(mcpSessionIDHeader); got != serverSessionID {
				t.Fatalf("initialized session id = %q, want %q", got, serverSessionID)
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if got := r.Header.Get(mcpSessionIDHeader); got != serverSessionID {
				t.Fatalf("tools/list session id = %q, want %q", got, serverSessionID)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[]}}`))
		default:
			t.Fatalf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, map[string]string{
		mcpSessionIDHeader: configuredSessionID,
	})
	if err := client.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := client.ListTools(); err != nil {
		t.Fatalf("list tools: %v", err)
	}
}

func TestHTTPClientReconnectsAndRetriesOnSessionExpired(t *testing.T) {
	const (
		expiredSessionID = "expired-session"
		freshSessionID   = "fresh-session"
	)

	var initializes int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertStreamableAccept(t, r)

		var req struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		switch req.Method {
		case "initialize":
			initializes++
			sessionID := expiredSessionID
			if initializes > 1 {
				sessionID = freshSessionID
			}
			w.Header().Set(mcpSessionIDHeader, sessionID)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
		case "notifications/initialized":
			if got := r.Header.Get(mcpSessionIDHeader); got != expiredSessionID && got != freshSessionID {
				t.Fatalf("initialized session id = %q, want known session", got)
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			switch got := r.Header.Get(mcpSessionIDHeader); got {
			case expiredSessionID:
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"RequestId":"req-1","Code":"SessionExpired","Message":"session expired-session is expired"}`))
			case freshSessionID:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":3,"result":{"tools":[{"name":"search","description":"Search","inputSchema":{"type":"object"}}]}}`))
			default:
				t.Fatalf("tools/list session id = %q, want expired or fresh session", got)
			}
		default:
			t.Fatalf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, nil)
	if err := client.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}

	tools, err := client.ListTools()
	if err != nil {
		t.Fatalf("list tools after reconnect: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "search" {
		t.Fatalf("tools = %+v, want search tool", tools)
	}
	if initializes != 2 {
		t.Fatalf("initializes = %d, want 2", initializes)
	}
	if got := client.currentSessionID(); got != freshSessionID {
		t.Fatalf("current session = %q, want %q", got, freshSessionID)
	}
}

func TestHTTPClientSessionsArePerClientForSameURL(t *testing.T) {
	var (
		mu            sync.Mutex
		nextSessionID = 1
		seenSessions  = map[string]bool{}
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assertStreamableAccept(t, r)

		var req struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}

		switch req.Method {
		case "initialize":
			if got := r.Header.Get(mcpSessionIDHeader); got != "" {
				t.Fatalf("initialize session id = %q, want empty", got)
			}
			mu.Lock()
			sessionID := fmt.Sprintf("session-%d", nextSessionID)
			nextSessionID++
			seenSessions[sessionID] = true
			mu.Unlock()

			w.Header().Set(mcpSessionIDHeader, sessionID)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
		case "notifications/initialized", "tools/list":
			sessionID := r.Header.Get(mcpSessionIDHeader)
			mu.Lock()
			ok := seenSessions[sessionID]
			mu.Unlock()
			if !ok {
				t.Fatalf("%s used unknown session id %q", req.Method, sessionID)
			}
			if req.Method == "notifications/initialized" {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[]}}`))
		default:
			t.Fatalf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()

	first := NewHTTPClient(server.URL, nil)
	if err := first.Connect(); err != nil {
		t.Fatalf("connect first: %v", err)
	}
	second := NewHTTPClient(server.URL, nil)
	if err := second.Connect(); err != nil {
		t.Fatalf("connect second: %v", err)
	}

	if first.currentSessionID() == "" || second.currentSessionID() == "" {
		t.Fatalf("expected both clients to have sessions")
	}
	if first.currentSessionID() == second.currentSessionID() {
		t.Fatalf("clients share session id %q", first.currentSessionID())
	}
}

func TestHTTPClientsShareTransportClientButNotSessionState(t *testing.T) {
	first := NewHTTPClient("https://example.test/mcp", nil)
	second := NewHTTPClient("https://example.test/mcp", nil)

	if first == second {
		t.Fatal("expected distinct MCP clients")
	}
	if first.client == nil || second.client == nil {
		t.Fatal("expected HTTP client to be configured")
	}
	if first.client != second.client {
		t.Fatal("expected MCP clients to share the default HTTP transport client")
	}

	first.setSessionID("session-a")
	second.setSessionID("session-b")
	if first.currentSessionID() != "session-a" {
		t.Fatalf("first session = %q, want session-a", first.currentSessionID())
	}
	if second.currentSessionID() != "session-b" {
		t.Fatalf("second session = %q, want session-b", second.currentSessionID())
	}
}

func assertStreamableAccept(t *testing.T, r *http.Request) {
	t.Helper()

	values := r.Header.Values("Accept")
	if !acceptsMediaType(values, "application/json") {
		t.Fatalf("Accept %q does not include application/json", values)
	}
	if !acceptsMediaType(values, "text/event-stream") {
		t.Fatalf("Accept %q does not include text/event-stream", values)
	}
}
