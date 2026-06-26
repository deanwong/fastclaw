package apmtrace

import (
	"fmt"
	"net/http"
	"strings"

	httpmiddleware "gitlab.htzq.htsc.com.cn/pub/ht-apm-contrib/instrumentation/http/middleware"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core/propagators"

	"github.com/fastclaw-ai/fastclaw/internal/apmsdk"
)

// NewHTTPMiddleware builds an ht-apm HTTP server tracing middleware. Paths in
// skipPaths bypass the tracer entirely. Comparison is exact on the normalized
// path (trailing "/" trimmed on both sides) so callers that happen to add a
// trailing slash — for example "/ws/" — still hit the skip list.
func NewHTTPMiddleware(name string, skipPaths []string) (func(http.Handler) http.Handler, error) {
	if err := apmsdk.EnsureConfigured(); err != nil {
		return nil, fmt.Errorf("initialize ht-apm config: %w", err)
	}

	tracer, err := trace.GetTracer(name)
	if err != nil {
		return nil, fmt.Errorf("create ht-apm http tracer: %w", err)
	}

	cfg := httpmiddleware.Config{
		Tracer:     tracer,
		Propagator: propagators.NewHTSCPropagator(),
		Filter:     buildSkipFilter(skipPaths),
	}
	return httpmiddleware.Trace(cfg), nil
}

// buildSkipFilter returns the trace-middleware Filter that lets the tracer
// observe everything EXCEPT requests whose normalized path matches one of
// skipPaths. The middleware contract is "return false to skip", so a hit
// produces false.
//
// We don't use the middleware's own SkipPaths field because its comparison is
// raw-string-equality (`p == path`), which misses trailing slashes — a single
// reverse proxy adding "/" turns a skipped SSE route back on without warning.
func buildSkipFilter(skipPaths []string) func(*http.Request) bool {
	if len(skipPaths) == 0 {
		return nil
	}
	skip := make(map[string]struct{}, len(skipPaths))
	for _, p := range skipPaths {
		p = normalizeTracePath(p)
		if p == "" {
			continue
		}
		skip[p] = struct{}{}
	}
	if len(skip) == 0 {
		return nil
	}
	return func(r *http.Request) bool {
		_, hit := skip[normalizeTracePath(r.URL.Path)]
		return !hit
	}
}

func normalizeTracePath(p string) string {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	return p
}

// SkipPathsWithBasePath returns paths that should bypass ht-apm tracing.
// This is needed because the tracing middleware wraps outside the base-path
// StripPrefix handler and therefore sees the original request path.
func SkipPathsWithBasePath(basePath string, paths []string) []string {
	basePath = "/" + strings.Trim(strings.TrimSpace(basePath), "/")
	if basePath == "/" {
		basePath = ""
	}

	out := make([]string, 0, len(paths)*2)
	seen := make(map[string]bool, len(paths)*2)
	for _, path := range paths {
		path = "/" + strings.Trim(strings.TrimSpace(path), "/")
		if path == "/" {
			continue
		}
		if !seen[path] {
			out = append(out, path)
			seen[path] = true
		}
		if basePath == "" {
			continue
		}
		withBase := basePath + path
		if !seen[withBase] {
			out = append(out, withBase)
			seen[withBase] = true
		}
	}
	return out
}
