package websearch

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	ghttp "github.com/fastclaw-ai/fastclaw/internal/httpclient"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
)

const (
	tenantsSearchDefaultPath     = "/search_api/web_search"
	tenantsSearchMaxLogBodyBytes = 1024
)

// TenantsSearch calls an internal multi-tenant search endpoint that accepts a
// POST JSON body and bearer-token auth. USERID is populated from workcode in
// req.Config.Options by the caller from the current chatter context.
type TenantsSearch struct{}

func (TenantsSearch) Category() string { return Category }
func (TenantsSearch) Name() string     { return "tenantsSearch" }

func (p *TenantsSearch) Execute(ctx context.Context, req toolproviders.Request) (toolproviders.Response, error) {
	a, err := parseArgs(req.Args)
	if err != nil {
		logx.Error(ctx, "tenantsSearch args invalid", "error", err)
		return toolproviders.Response{}, err
	}
	if req.Config.APIKey == "" {
		err := fmt.Errorf("tenantsSearch: missing api key")
		logx.Error(ctx, "tenantsSearch config invalid", "error", err)
		return toolproviders.Response{}, err
	}
	endpoint := tenantsSearchURL(req.Config.Endpoint)
	if endpoint == "" {
		err := fmt.Errorf("tenantsSearch: missing endpoint")
		logx.Error(ctx, "tenantsSearch config invalid", "error", err)
		return toolproviders.Response{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	searchType := strings.TrimSpace(req.Config.Model)
	if searchType == "" {
		searchType = strings.TrimSpace(req.Config.Options["searchType"])
	}
	if searchType == "" {
		searchType = "web"
	}
	payload := map[string]any{
		"query":      a.Query,
		"count":      a.Count,
		"searchType": searchType,
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+req.Config.APIKey)
	if workcode := strings.TrimSpace(req.Config.Options["workcode"]); workcode != "" {
		headers.Set("USERID", workcode)
	}
	logHeaders := headers.Clone()
	logHeaders.Set("Content-Type", ghttp.ContentTypeJSON)
	logx.Info(ctx, "tenantsSearch request",
		"method", http.MethodPost,
		"url", endpoint,
		"headers", logHeaders,
		"body", payload)
	resp, err := ghttp.DoJSON(ctx, http.MethodPost, endpoint, payload, ghttp.WithHeaders(headers))
	if err != nil {
		err = fmt.Errorf("tenantsSearch request: %w", err)
		logx.Error(ctx, "tenantsSearch request failed", "error", err)
		return toolproviders.Response{}, toolproviders.Retry(err)
	}
	logx.Info(ctx, "tenantsSearch response",
		"status", resp.StatusCode,
		"bytes", len(resp.Body),
		"body", tenantsSearchLogBody(resp.Body))
	if err := retriableHTTP("tenantsSearch", resp); err != nil {
		logx.Error(ctx, "tenantsSearch response failed",
			"status", resp.StatusCode,
			"error", err)
		return toolproviders.Response{}, err
	}

	var out struct {
		Result struct {
			WebResults []struct {
				Title   string `json:"Title"`
				URL     string `json:"Url"`
				Snippet string `json:"Snippet"`
				Summary string `json:"Summary"`
				Content string `json:"Content"`
			} `json:"WebResults"`
		} `json:"Result"`
	}
	if err := resp.DecodeJSON(&out); err != nil {
		logx.Error(ctx, "tenantsSearch decode failed", "error", err)
		return toolproviders.Response{}, fmt.Errorf("tenantsSearch decode: %w", err)
	}

	items := make([]resultItem, 0, len(out.Result.WebResults))
	for _, r := range out.Result.WebResults {
		snippet := strings.TrimSpace(r.Snippet)
		if snippet == "" {
			snippet = strings.TrimSpace(r.Summary)
		}
		if snippet == "" {
			snippet = truncate(strings.TrimSpace(r.Content), 280)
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

func tenantsSearchLogBody(body []byte) string {
	body = []byte(strings.TrimSpace(string(body)))
	if len(body) <= tenantsSearchMaxLogBodyBytes {
		return string(body)
	}
	return string(body[:tenantsSearchMaxLogBodyBytes])
}

func tenantsSearchURL(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	endpoint = strings.TrimRight(endpoint, "/")
	if strings.HasSuffix(endpoint, tenantsSearchDefaultPath) {
		return endpoint
	}
	return endpoint + tenantsSearchDefaultPath
}
