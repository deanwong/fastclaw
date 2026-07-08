package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	agenttools "github.com/fastclaw-ai/fastclaw/internal/agent/tools"
)

func TestHTTPClientInjectsWorkcodeHeaderOnlyForToolCalls(t *testing.T) {
	const sessionID = "session-workcode"

	var resolverCalls int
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
			if got := r.Header.Get(mcpWorkcodeHeader); got != "" {
				t.Fatalf("initialize %s = %q, want empty", mcpWorkcodeHeader, got)
			}
			w.Header().Set(mcpSessionIDHeader, sessionID)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`))
		case "notifications/initialized":
			if got := r.Header.Get(mcpWorkcodeHeader); got != "" {
				t.Fatalf("initialized %s = %q, want empty", mcpWorkcodeHeader, got)
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if got := r.Header.Get(mcpWorkcodeHeader); got != "" {
				t.Fatalf("tools/list %s = %q, want empty", mcpWorkcodeHeader, got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[]}}`))
		case "tools/call":
			if got := r.Header.Get(mcpWorkcodeHeader); got != "W12345" {
				t.Fatalf("tools/call %s = %q, want W12345", mcpWorkcodeHeader, got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		default:
			t.Fatalf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()

	client := NewHTTPClientWithWorkcodeResolver(server.URL, map[string]string{
		mcpWorkcodeHeader: "static-user",
	}, func(ctx context.Context) (string, error) {
		resolverCalls++
		turnState := agenttools.TurnStateFromContext(ctx)
		if turnState == nil {
			t.Fatal("resolver missing turn state")
		}
		userID := turnState.ChatterUserID
		if userID != "u-chatter" {
			t.Fatalf("resolver userID = %q, want u-chatter", userID)
		}
		return " W12345 ", nil
	})
	if err := client.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := client.ListTools(); err != nil {
		t.Fatalf("list tools: %v", err)
	}

	ctx := agenttools.WithTurnState(context.Background(), &agenttools.TurnState{ChatterUserID: "u-chatter"})
	got, err := client.CallTool(ctx, "lookup", json.RawMessage(`{"q":"x"}`))
	if err != nil {
		t.Fatalf("call tool: %v", err)
	}
	if got != "ok" {
		t.Fatalf("tool result = %q, want ok", got)
	}
	if resolverCalls != 1 {
		t.Fatalf("resolver calls = %d, want 1", resolverCalls)
	}
}

func TestHTTPClientSkipsWorkcodeHeaderWhenIdentityMissing(t *testing.T) {
	const sessionID = "session-no-workcode"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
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
		case "tools/call":
			if got := r.Header.Get(mcpWorkcodeHeader); got != "" {
				t.Fatalf("tools/call %s = %q, want empty", mcpWorkcodeHeader, got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		default:
			t.Fatalf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()

	client := NewHTTPClientWithWorkcodeResolver(server.URL, nil, func(context.Context) (string, error) {
		return "", nil
	})
	if err := client.Connect(); err != nil {
		t.Fatalf("connect: %v", err)
	}

	ctx := agenttools.WithTurnState(context.Background(), &agenttools.TurnState{ChatterUserID: "u-chatter"})
	if _, err := client.CallTool(ctx, "lookup", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("call tool: %v", err)
	}
}
