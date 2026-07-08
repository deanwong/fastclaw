package websearch

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	ghttp "github.com/fastclaw-ai/fastclaw/internal/httpclient"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
)

const litellmExaDefaultPath = "/web_search/search"

// LiteLLMExa calls a LiteLLM-wrapped Exa Search endpoint. It keeps the
// fastclaw web_search tool contract stable while adapting to Exa's
// query/type/numResults request shape.
type LiteLLMExa struct{}

func (LiteLLMExa) Category() string { return Category }
func (LiteLLMExa) Name() string     { return "litellmexa" }

func (p *LiteLLMExa) Execute(ctx context.Context, req toolproviders.Request) (toolproviders.Response, error) {
	a, err := parseArgs(req.Args)
	if err != nil {
		return toolproviders.Response{}, err
	}
	if strings.TrimSpace(req.Config.APIKey) == "" {
		return toolproviders.Response{}, fmt.Errorf("litellmexa: missing api key")
	}
	endpoint := litellmExaURL(req.Config.Endpoint)
	if endpoint == "" {
		return toolproviders.Response{}, fmt.Errorf("litellmexa: missing endpoint")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	searchType := strings.TrimSpace(req.Config.Model)
	if searchType == "" {
		searchType = "auto"
	}
	body := map[string]any{
		"query":      a.Query,
		"type":       searchType,
		"numResults": a.Count,
	}
	addStringOption(body, req.Config.Options, "category")
	addStringOption(body, req.Config.Options, "userLocation")
	addStringOption(body, req.Config.Options, "startPublishedDate")
	addStringOption(body, req.Config.Options, "endPublishedDate")
	addStringOption(body, req.Config.Options, "startCrawlDate")
	addStringOption(body, req.Config.Options, "endCrawlDate")
	addStringOption(body, req.Config.Options, "systemPrompt")
	addStringOption(body, req.Config.Options, "compliance")
	addBoolOption(body, req.Config.Options, "moderation")
	addCSVOption(body, req.Config.Options, "includeDomains")
	addCSVOption(body, req.Config.Options, "excludeDomains")
	addCSVOption(body, req.Config.Options, "additionalQueries")

	resp, err := ghttp.DoJSON(ctx, http.MethodPost, endpoint, body,
		ghttp.WithHeader("Authorization", "Bearer "+strings.TrimSpace(req.Config.APIKey)),
	)
	if err != nil {
		return toolproviders.Response{}, toolproviders.Retry(fmt.Errorf("litellmexa request: %w", err))
	}
	if err := retriableHTTP("litellmexa", resp); err != nil {
		return toolproviders.Response{}, err
	}

	var out struct {
		Results []struct {
			Title      string   `json:"title"`
			URL        string   `json:"url"`
			Text       string   `json:"text"`
			Summary    string   `json:"summary"`
			Highlights []string `json:"highlights"`
		} `json:"results"`
	}
	if err := resp.DecodeJSON(&out); err != nil {
		return toolproviders.Response{}, fmt.Errorf("litellmexa decode: %w", err)
	}

	items := make([]resultItem, 0, len(out.Results))
	for _, r := range out.Results {
		snippet := strings.TrimSpace(strings.Join(r.Highlights, " "))
		if snippet == "" {
			snippet = strings.TrimSpace(r.Summary)
		}
		if snippet == "" {
			snippet = truncate(strings.TrimSpace(r.Text), 280)
		}
		items = append(items, resultItem{
			Title:   strings.TrimSpace(r.Title),
			URL:     strings.TrimSpace(r.URL),
			Snippet: snippet,
		})
	}
	if len(items) == 0 {
		return toolproviders.Response{}, toolproviders.ErrNoResults
	}
	return toolproviders.Response{Text: render(a.Query, items)}, nil
}

func litellmExaURL(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	endpoint = strings.TrimRight(endpoint, "/")
	if strings.HasSuffix(endpoint, litellmExaDefaultPath) {
		return endpoint
	}
	return endpoint + litellmExaDefaultPath
}

func addStringOption(body map[string]any, opts map[string]string, key string) {
	if opts == nil {
		return
	}
	if v := strings.TrimSpace(opts[key]); v != "" {
		body[key] = v
	}
}

func addBoolOption(body map[string]any, opts map[string]string, key string) {
	if opts == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(opts[key])) {
	case "true", "1", "yes":
		body[key] = true
	case "false", "0", "no":
		body[key] = false
	}
}

func addCSVOption(body map[string]any, opts map[string]string, key string) {
	if opts == nil {
		return
	}
	raw := strings.TrimSpace(opts[key])
	if raw == "" {
		return
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	if len(out) > 0 {
		body[key] = out
	}
}
