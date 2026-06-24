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

func TestTenantsSearchExecute(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != tenantsSearchDefaultPath {
			t.Fatalf("path = %s, want %s", r.URL.Path, tenantsSearchDefaultPath)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Fatalf("authorization = %q, want bearer token", got)
		}
		if got := r.Header.Get("USERID"); got != "W12345" {
			t.Fatalf("USERID = %q, want W12345", got)
		}
		if got := r.Header.Get("X-WORKCODE"); got != "" {
			t.Fatalf("X-WORKCODE = %q, want empty", got)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if got := body["query"]; got != "pony ai" {
			t.Fatalf("query = %v, want pony ai", got)
		}
		if got := body["count"]; got != float64(3) {
			t.Fatalf("count = %v, want 3", got)
		}
		if got := body["searchType"]; got != "web" {
			t.Fatalf("searchType = %v, want web", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Result": {
				"WebResults": [
					{"Title":"Result A","Url":"https://example.com/a","Snippet":"Snippet A"},
					{"Title":"Result B","Url":"https://example.com/b","Summary":"Summary B"},
					{"Title":"Result C","Url":"https://example.com/c","Content":"Content C that should be truncated only when needed"}
				]
			}
		}`))
	}))
	defer srv.Close()

	p := &TenantsSearch{}
	resp, err := p.Execute(context.Background(), toolproviders.Request{
		Args: map[string]any{
			"query": "pony ai",
			"count": 3,
		},
		Config: toolproviders.ProviderConfig{
			APIKey:   "secret",
			Endpoint: srv.URL,
			Options: map[string]string{
				"workcode": "W12345",
			},
		},
	})
	if err != nil {
		t.Fatalf("Execute error = %v", err)
	}
	for _, want := range []string{"Result A", "Snippet A", "Summary B", "Content C"} {
		if !strings.Contains(resp.Text, want) {
			t.Fatalf("response missing %q: %s", want, resp.Text)
		}
	}
}

func TestTenantsSearchURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		endpoint string
		want     string
	}{
		{name: "base host", endpoint: "http://127.0.0.1:8083", want: "http://127.0.0.1:8083/search_api/web_search"},
		{name: "base host trailing slash", endpoint: "http://127.0.0.1:8083/", want: "http://127.0.0.1:8083/search_api/web_search"},
		{name: "full path", endpoint: "http://127.0.0.1:8083/search_api/web_search", want: "http://127.0.0.1:8083/search_api/web_search"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tenantsSearchURL(tc.endpoint); got != tc.want {
				t.Fatalf("tenantsSearchURL(%q) = %q, want %q", tc.endpoint, got, tc.want)
			}
		})
	}
}
