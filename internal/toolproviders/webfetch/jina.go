package webfetch

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	ghttp "github.com/fastclaw-ai/fastclaw/internal/httpclient"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
)

// Jina calls r.jina.ai, which proxies an arbitrary URL and returns
// LLM-friendly markdown. The free tier works without a key but is rate
// limited; an API key (Bearer) raises the quota. We mark this provider as
// CredentialFree so admins can use it key-less from the dashboard, and
// pass the key through as a Bearer token when one is configured.
type Jina struct{}

func (Jina) Category() string     { return Category }
func (Jina) Name() string         { return "jina" }
func (Jina) CredentialFree() bool { return true }

const (
	jinaTimeout = 30 * time.Second
	jinaBase    = "https://r.jina.ai/"
)

func (j *Jina) Execute(ctx context.Context, req toolproviders.Request) (toolproviders.Response, error) {
	a, err := parseArgs(req.Args)
	if err != nil {
		return toolproviders.Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, jinaTimeout)
	defer cancel()

	// r.jina.ai expects the target URL appended verbatim (not query-
	// escaped) — query-escaping breaks their router and yields 4xx.
	target := jinaBase + strings.TrimSpace(a.URL)
	opts := []ghttp.RequestOption{
		ghttp.WithHeader("Accept", "text/plain"),
		ghttp.WithMaxBodyBytes(int64(a.MaxLen * 3)),
	}
	if k := strings.TrimSpace(req.Config.APIKey); k != "" {
		opts = append(opts, ghttp.WithHeader("Authorization", "Bearer "+k))
	}
	resp, err := ghttp.Do(ctx, http.MethodGet, target, nil, opts...)
	if err != nil {
		return toolproviders.Response{}, toolproviders.Retry(fmt.Errorf("jina request: %w", err))
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("jina HTTP %d", resp.StatusCode)
		switch {
		case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500:
			return toolproviders.Response{}, toolproviders.Retry(err)
		default:
			return toolproviders.Response{}, err
		}
	}
	// Jina already returns clean markdown — no HTML stripping needed,
	// just truncate to the caller's cap.
	return toolproviders.Response{Text: truncate(strings.TrimSpace(string(resp.Body)), a.MaxLen)}, nil
}
