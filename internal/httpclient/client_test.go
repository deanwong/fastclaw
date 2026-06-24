package httpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDoJSONSendsHeadersQueryAndDecodesResponse(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s", r.Method)
		}
		if got := r.URL.Query().Get("q"); got != "pony" {
			t.Fatalf("query q = %q", got)
		}
		if got := r.Header.Get("X-Test"); got != "yes" {
			t.Fatalf("X-Test = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != ContentTypeJSON {
			t.Fatalf("Content-Type = %q", got)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	client := New()
	resp, err := client.DoJSON(context.Background(), http.MethodPost, srv.URL, map[string]string{"hello": "world"},
		WithHeader("X-Test", "yes"),
		WithQueryParam("q", "pony"),
	)
	if err != nil {
		t.Fatalf("DoJSON: %v", err)
	}
	if !resp.StatusOK() {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err := resp.DecodeJSON(&out); err != nil {
		t.Fatalf("DecodeJSON: %v", err)
	}
	if !out.OK {
		t.Fatal("expected ok response")
	}
}

func TestDoLimitsResponseBody(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("abcdef"))
	}))
	defer srv.Close()

	resp, err := New().Do(context.Background(), http.MethodGet, srv.URL, nil, WithMaxBodyBytes(3))
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if string(resp.Body) != "abc" {
		t.Fatalf("body = %q", string(resp.Body))
	}
}
