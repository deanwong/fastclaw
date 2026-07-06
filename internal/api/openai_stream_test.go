package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

type delayedCloseStreamProvider struct {
	release     chan struct{}
	doneSent    chan struct{}
	ctxCanceled chan struct{}
}

type staticChatProvider struct{}

func (staticChatProvider) Chat(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.Response, error) {
	return &provider.Response{Content: "ok"}, nil
}

func (staticChatProvider) ChatStream(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.StreamReader, error) {
	ch := make(chan provider.StreamChunk, 1)
	go func() {
		ch <- provider.StreamChunk{Content: "ok", Done: true}
		close(ch)
	}()
	return provider.NewStreamReader(ch), nil
}

func closedTestChannel() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func (p *delayedCloseStreamProvider) Chat(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.Response, error) {
	return &provider.Response{Content: "fallback content"}, nil
}

func (p *delayedCloseStreamProvider) ChatStream(ctx context.Context, _ []provider.Message, _ []provider.Tool, _ string, _ int, _ float64) (*provider.StreamReader, error) {
	ch := make(chan provider.StreamChunk, 1)
	go func() {
		ch <- provider.StreamChunk{Content: "stream content", Done: true}
		close(p.doneSent)
		select {
		case <-ctx.Done():
			close(p.ctxCanceled)
		case <-p.release:
		}
		close(ch)
	}()
	return provider.NewStreamReader(ch), nil
}

func TestStreamResponseDrainsAgentStreamBeforeCancelingTurnContext(t *testing.T) {
	prov := &delayedCloseStreamProvider{
		release:     make(chan struct{}),
		doneSent:    make(chan struct{}),
		ctxCanceled: make(chan struct{}),
	}
	ag := agent.NewAgent(testResolvedAgent(t, "agent-a"), prov, nil, t.TempDir())
	srv := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	rr := httptest.NewRecorder()
	handlerDone := make(chan struct{})

	go func() {
		defer close(handlerDone)
		srv.streamResponseFromAgent(rr, req, ag, "chat-1", "", "subject-user", "hello", nil, nil, "chatcmpl-test", "test/model", 123)
	}()

	select {
	case <-prov.doneSent:
	case <-time.After(time.Second):
		t.Fatal("provider did not send done chunk")
	}

	select {
	case <-handlerDone:
		t.Fatal("handler returned before agent stream closed")
	case <-prov.ctxCanceled:
		t.Fatal("agent context was canceled before stream close")
	case <-time.After(50 * time.Millisecond):
	}

	close(prov.release)
	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after stream close")
	}

	if body := rr.Body.String(); !strings.Contains(body, "stream content") || !strings.Contains(body, "[DONE]") {
		t.Fatalf("stream response body = %q, want content and done marker", body)
	}
}

func testResolvedAgent(t *testing.T, id string) config.ResolvedAgent {
	t.Helper()
	return config.ResolvedAgent{
		ID:          id,
		DisplayName: id,
		UserID:      "owner-user",
		Home:        t.TempDir(),
		Workspace:   t.TempDir(),
		Model:       "test/model",
	}
}
