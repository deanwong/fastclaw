package provider

import (
	"context"
	"net/http"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestOpenAIProviderBuildRequestSendsConfiguredWorkcodeHeader(t *testing.T) {
	t.Parallel()

	p := NewOpenAI("test-key", "https://maas.example.com/v1", WithOpenAIWorkcodeHeader("USERID"))
	ctx := WithRequestWorkcode(context.Background(), " W12345 ")

	req, err := p.buildRequest(ctx, []Message{{Role: "user", Content: "hello"}}, nil, "model-a", 0, 0, false)
	if err != nil {
		t.Fatalf("buildRequest error = %v", err)
	}
	if got := req.Header.Get("USERID"); got != "W12345" {
		t.Fatalf("USERID = %q, want W12345", got)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer test-key" {
		t.Fatalf("Authorization = %q, want bearer token", got)
	}
}

func TestNewProviderForConfigEnablesMaaSWorkcodeHeader(t *testing.T) {
	t.Parallel()

	resolveCalls := 0
	p := NewProviderForConfig(config.DefaultMaaSVendorID, config.ProviderConfig{
		VendorID:  config.VendorTalentsView,
		ProfileID: "talentsview_test",
		APIKey:    "test-key",
		APIBase:   "https://maas.example.com/v1",
		APIType:   "openai-chat",
	})
	openai, ok := p.(*OpenAIProvider)
	if !ok {
		t.Fatalf("provider type = %T, want *OpenAIProvider", p)
	}

	ctx := WithRequestWorkcodeResolver(context.Background(), func(context.Context) (string, error) {
		resolveCalls++
		return "W12345", nil
	})
	req, err := openai.buildRequest(ctx, []Message{{Role: "user", Content: "hello"}}, nil, "model-a", 0, 0, false)
	if err != nil {
		t.Fatalf("buildRequest error = %v", err)
	}
	if got := req.Header.Get("USERID"); got != "W12345" {
		t.Fatalf("USERID = %q, want W12345", got)
	}
	if resolveCalls != 1 {
		t.Fatalf("resolve calls = %d, want 1", resolveCalls)
	}
}

func TestNewProviderUsesOpenAIChatRootAPIType(t *testing.T) {
	t.Parallel()

	p := NewProvider("test-key", "http://litellm.example.com", "openai-chat-root")
	openai, ok := p.(*OpenAIProvider)
	if !ok {
		t.Fatalf("provider type = %T, want *OpenAIProvider", p)
	}
	req, err := openai.buildRequest(context.Background(), []Message{{Role: "user", Content: "hello"}}, nil, "model-a", 0, 0, false)
	if err != nil {
		t.Fatalf("buildRequest error = %v", err)
	}
	if got, want := req.URL.String(), "http://litellm.example.com/chat/completions"; got != want {
		t.Fatalf("url = %q, want %q", got, want)
	}
}

func TestOpenAIProviderBuildRequestSkipsWorkcodeHeaderWhenUnset(t *testing.T) {
	t.Parallel()

	resolveCalls := 0
	p := NewOpenAI("test-key", "https://api.example.com/v1")
	ctx := WithRequestWorkcodeResolver(context.Background(), func(context.Context) (string, error) {
		resolveCalls++
		return "W12345", nil
	})
	req, err := p.buildRequest(ctx, []Message{{Role: "user", Content: "hello"}}, nil, "model-a", 0, 0, false)
	if err != nil {
		t.Fatalf("buildRequest error = %v", err)
	}
	if got := req.Header.Get("USERID"); got != "" {
		t.Fatalf("USERID = %q, want empty", got)
	}
	if resolveCalls != 0 {
		t.Fatalf("resolve calls = %d, want 0", resolveCalls)
	}
	if req.Method != http.MethodPost {
		t.Fatalf("method = %s, want POST", req.Method)
	}
}
