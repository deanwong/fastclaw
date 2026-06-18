package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
)

const tenantsSearchDefaultPath = "/search_api/web_search"

// TenantsSearch calls an internal multi-tenant search endpoint that accepts a
// POST JSON body and bearer-token auth. X-WORKCODE is expected to be injected
// into req.Config.Options by the caller from the current chatter context.
type TenantsSearch struct{}

func (TenantsSearch) Category() string { return Category }
func (TenantsSearch) Name() string     { return "tenantsSearch" }

func (p *TenantsSearch) Execute(ctx context.Context, req toolproviders.Request) (toolproviders.Response, error) {
	a, err := parseArgs(req.Args)
	if err != nil {
		return toolproviders.Response{}, err
	}
	if req.Config.APIKey == "" {
		return toolproviders.Response{}, fmt.Errorf("tenantsSearch: missing api key")
	}
	endpoint := tenantsSearchURL(req.Config.Endpoint)
	if endpoint == "" {
		return toolproviders.Response{}, fmt.Errorf("tenantsSearch: missing endpoint")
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
	buf, err := json.Marshal(payload)
	if err != nil {
		return toolproviders.Response{}, fmt.Errorf("tenantsSearch: encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(buf))
	if err != nil {
		return toolproviders.Response{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+req.Config.APIKey)
	if workcode := strings.TrimSpace(req.Config.Options["workcode"]); workcode != "" {
		httpReq.Header.Set("X-WORKCODE", workcode)
	}

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return toolproviders.Response{}, toolproviders.Retry(fmt.Errorf("tenantsSearch request: %w", err))
	}
	defer resp.Body.Close()
	if err := retriableHTTP("tenantsSearch", resp); err != nil {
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
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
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
