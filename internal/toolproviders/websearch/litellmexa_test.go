package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
)

func TestLiteLLMExaExecute(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != litellmExaDefaultPath {
			t.Fatalf("path = %s, want %s", r.URL.Path, litellmExaDefaultPath)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Fatalf("authorization = %q, want bearer token", got)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if got := body["query"]; got != "AI infrastructure startups" {
			t.Fatalf("query = %v, want AI infrastructure startups", got)
		}
		if got := body["type"]; got != "deep" {
			t.Fatalf("type = %v, want deep", got)
		}
		if got := body["numResults"]; got != float64(3) {
			t.Fatalf("numResults = %v, want 3", got)
		}
		if _, ok := body["contents"]; ok {
			t.Fatalf("contents = %#v, want omitted by default", body["contents"])
		}
		if got := body["category"]; got != "news" {
			t.Fatalf("category = %v, want news", got)
		}
		if got := body["moderation"]; got != true {
			t.Fatalf("moderation = %v, want true", got)
		}
		includeDomains, ok := body["includeDomains"].([]any)
		if !ok || len(includeDomains) != 2 || includeDomains[0] != "example.com" || includeDomains[1] != "openai.com" {
			t.Fatalf("includeDomains = %#v, want two domains", body["includeDomains"])
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [
				{"title":"Result A","url":"https://example.com/a","highlights":["Highlight A1","Highlight A2"],"text":"Text A"},
				{"title":"Result B","url":"https://example.com/b","summary":"Summary B","text":"Text B"},
				{"title":"Result C","url":"https://example.com/c","text":"Text C"}
			]
		}`))
	}))
	defer srv.Close()

	p := &LiteLLMExa{}
	resp, err := p.Execute(context.Background(), toolproviders.Request{
		Args: map[string]any{
			"query": "AI infrastructure startups",
			"count": 3,
		},
		Config: toolproviders.ProviderConfig{
			APIKey:   "secret",
			Endpoint: srv.URL,
			Model:    "deep",
			Options: map[string]string{
				"category":       "news",
				"includeDomains": "example.com, openai.com",
				"moderation":     "true",
			},
		},
	})
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
	for _, want := range []string{"Result A", "Highlight A1 Highlight A2", "Summary B", "Text C"} {
		if !strings.Contains(resp.Text, want) {
			t.Fatalf("response missing %q: %s", want, resp.Text)
		}
	}
}

func TestLiteLLMExaURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		endpoint string
		want     string
	}{
		{name: "base host", endpoint: "http://127.0.0.1:8080", want: "http://127.0.0.1:8080/web_search/search"},
		{name: "base host trailing slash", endpoint: "http://127.0.0.1:8080/", want: "http://127.0.0.1:8080/web_search/search"},
		{name: "full path", endpoint: "http://127.0.0.1:8080/web_search/search", want: "http://127.0.0.1:8080/web_search/search"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := litellmExaURL(tc.endpoint); got != tc.want {
				t.Fatalf("litellmExaURL(%q) = %q, want %q", tc.endpoint, got, tc.want)
			}
		})
	}
}

func TestLiteLLMExaDefaultsTypeToAuto(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if got := body["type"]; got != "auto" {
			t.Fatalf("type = %v, want auto", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"Result A","url":"https://example.com/a","text":"Text A"}]}`))
	}))
	defer srv.Close()

	p := &LiteLLMExa{}
	_, err := p.Execute(context.Background(), toolproviders.Request{
		Args: map[string]any{"query": "query"},
		Config: toolproviders.ProviderConfig{
			APIKey:   "secret",
			Endpoint: srv.URL,
			Options: map[string]string{
				"type": "deep",
			},
		},
	})
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
}
