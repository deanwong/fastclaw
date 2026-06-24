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

// Firecrawl calls api.firecrawl.dev's /v1/scrape endpoint, which renders
// JS-heavy pages with a headless browser and returns markdown. Requires
// an API key (Bearer). The default formats=["markdown"] keeps responses
// LLM-readable; an admin can flip to "html" via the per-provider Options
// map (key "format") if they want raw HTML to post-process.
type Firecrawl struct{}

func (Firecrawl) Category() string { return Category }
func (Firecrawl) Name() string     { return "firecrawl" }

const (
	firecrawlTimeout = 45 * time.Second
	firecrawlURL     = "https://api.firecrawl.dev/v1/scrape"
)

func (f *Firecrawl) Execute(ctx context.Context, req toolproviders.Request) (toolproviders.Response, error) {
	a, err := parseArgs(req.Args)
	if err != nil {
		return toolproviders.Response{}, err
	}
	if strings.TrimSpace(req.Config.APIKey) == "" {
		return toolproviders.Response{}, fmt.Errorf("firecrawl: missing api key")
	}
	ctx, cancel := context.WithTimeout(ctx, firecrawlTimeout)
	defer cancel()

	format := "markdown"
	if v := strings.TrimSpace(req.Config.Options["format"]); v != "" {
		format = v
	}
	body := map[string]any{
		"url":     a.URL,
		"formats": []string{format},
	}
	resp, err := ghttp.DoJSON(ctx, http.MethodPost, firecrawlURL, body,
		ghttp.WithHeader("Authorization", "Bearer "+req.Config.APIKey),
	)
	if err != nil {
		return toolproviders.Response{}, toolproviders.Retry(fmt.Errorf("firecrawl request: %w", err))
	}
	if resp.StatusCode != http.StatusOK {
		raw := resp.BodyString()
		if len(raw) > 512 {
			raw = raw[:512]
		}
		err := fmt.Errorf("firecrawl HTTP %d: %s", resp.StatusCode, raw)
		switch {
		case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500:
			return toolproviders.Response{}, toolproviders.Retry(err)
		default:
			return toolproviders.Response{}, err
		}
	}
	var out struct {
		Success bool `json:"success"`
		Data    struct {
			Markdown string `json:"markdown"`
			HTML     string `json:"html"`
		} `json:"data"`
		Error string `json:"error"`
	}
	if err := resp.DecodeJSON(&out); err != nil {
		return toolproviders.Response{}, fmt.Errorf("firecrawl decode: %w", err)
	}
	if !out.Success && out.Error != "" {
		return toolproviders.Response{}, fmt.Errorf("firecrawl: %s", out.Error)
	}
	text := out.Data.Markdown
	if text == "" && out.Data.HTML != "" {
		text = stripHTML(out.Data.HTML)
	}
	if strings.TrimSpace(text) == "" {
		return toolproviders.Response{}, toolproviders.ErrNoResults
	}
	return toolproviders.Response{Text: truncate(text, a.MaxLen)}, nil
}
