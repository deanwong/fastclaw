package apmtrace

import (
	"net/http/httptest"
	"testing"
)

func TestNewHTTPMiddlewareReturnsErrorWithoutAPMConfig(t *testing.T) {
	t.Setenv("HTAPM_APOLLO_ENV", "")
	t.Setenv("HTAPM_SYSNO", "")

	middleware, err := NewHTTPMiddleware("test", nil)
	if err == nil {
		t.Fatal("NewHTTPMiddleware returned nil error without APM config")
	}
	if middleware != nil {
		t.Fatal("NewHTTPMiddleware returned middleware without APM config")
	}
}

func TestSkipPathsWithBasePath(t *testing.T) {
	got := SkipPathsWithBasePath("/base", []string{"/api/chat/stream", "ws", "/api/chat/stream"})
	want := []string{"/api/chat/stream", "/base/api/chat/stream", "/ws", "/base/ws"}
	if len(got) != len(want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("paths = %v, want %v", got, want)
		}
	}
}

func TestBuildSkipFilterTracesByDefault(t *testing.T) {
	filter := buildSkipFilter(nil)
	if filter != nil {
		t.Fatal("buildSkipFilter(nil) should return nil so the middleware traces everything")
	}
	filter = buildSkipFilter([]string{"", " ", "/"})
	if filter != nil {
		t.Fatal("buildSkipFilter with empty/space/root-only entries should normalize away to nil")
	}
}

func TestBuildSkipFilterTolerantOfTrailingSlash(t *testing.T) {
	filter := buildSkipFilter([]string{"/ws", "/api/chat/stream/"})
	if filter == nil {
		t.Fatal("buildSkipFilter returned nil for non-empty input")
	}

	cases := []struct {
		path    string
		wantHit bool // true = path matches skip set, filter should return false
	}{
		{"/ws", true},
		{"/ws/", true},     // tolerance: caller added trailing slash
		{"/api/chat/stream", true},
		{"/api/chat/stream/", true},
		{"/api/chat/stream/extra", false},
		{"/api/chat", false},
		{"/healthz", false},
		{"", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "http://x"+tc.path, nil)
		got := filter(req)
		wantTrace := !tc.wantHit
		if got != wantTrace {
			t.Fatalf("filter(%q) = %v, want %v", tc.path, got, wantTrace)
		}
	}
}
