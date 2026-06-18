package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
)

type captureProvider struct {
	cfgs []toolproviders.ProviderConfig
}

func (p *captureProvider) Category() string { return "web_search" }
func (p *captureProvider) Name() string     { return "tenantsSearch" }
func (p *captureProvider) Execute(_ context.Context, req toolproviders.Request) (toolproviders.Response, error) {
	clone := req.Config
	if req.Config.Options != nil {
		clone.Options = map[string]string{}
		for k, v := range req.Config.Options {
			clone.Options[k] = v
		}
	}
	p.cfgs = append(p.cfgs, clone)
	return toolproviders.Response{Text: "ok"}, nil
}

func TestWebSearchWorkcodeResolverCachesPerTurn(t *testing.T) {
	t.Parallel()

	reg := toolproviders.NewRegistry()
	prov := &captureProvider{}
	reg.Register(prov)

	resolveCalls := 0
	chain := &toolproviders.Chain{
		Category:     "web_search",
		Order:        []string{"tenantsSearch/web"},
		AutoFallback: false,
		Registry:     reg,
		GetConfig: func(name string) toolproviders.ProviderConfig {
			return toolproviders.ProviderConfig{
				APIKey:   "secret",
				Endpoint: "http://example.com",
			}
		},
	}

	r := NewRegistry("", "")
	RegisterWebSearchChainWithWorkcodeResolver(r, chain, func(ctx context.Context, userID string) (string, error) {
		resolveCalls++
		if userID != "u-1" {
			t.Fatalf("resolver userID = %q, want u-1", userID)
		}
		return "W12345", nil
	})

	ctx := WithTurnState(context.Background(), &TurnState{
		ChatterUserID: "u-1",
		failures:      &turnFailureState{},
	})
	raw, err := json.Marshal(map[string]any{"query": "pony ai", "count": 2})
	if err != nil {
		t.Fatal(err)
	}

	fn := r.GetFunc("web_search")
	if _, err := fn(ctx, raw); err != nil {
		t.Fatalf("first call: %v", err)
	}
	if _, err := fn(ctx, raw); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if resolveCalls != 1 {
		t.Fatalf("resolveCalls = %d, want 1", resolveCalls)
	}
	if ts := TurnStateFromContext(ctx); ts == nil || !ts.EnterpriseIdentity.Resolved || !ts.EnterpriseIdentity.Found || ts.EnterpriseIdentity.ExternalID != "W12345" {
		t.Fatalf("turn state did not cache resolved workcode: %#v", ts)
	}
	if len(prov.cfgs) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(prov.cfgs))
	}
	for i, cfg := range prov.cfgs {
		if got := cfg.Options["workcode"]; got != "W12345" {
			t.Fatalf("call %d workcode = %q, want W12345", i+1, got)
		}
	}
}

func TestWebSearchWorkcodeResolverCachesMissPerTurn(t *testing.T) {
	t.Parallel()

	reg := toolproviders.NewRegistry()
	prov := &captureProvider{}
	reg.Register(prov)

	resolveCalls := 0
	chain := &toolproviders.Chain{
		Category:     "web_search",
		Order:        []string{"tenantsSearch/web"},
		AutoFallback: false,
		Registry:     reg,
		GetConfig: func(name string) toolproviders.ProviderConfig {
			return toolproviders.ProviderConfig{
				APIKey:   "secret",
				Endpoint: "http://example.com",
			}
		},
	}

	r := NewRegistry("", "")
	RegisterWebSearchChainWithWorkcodeResolver(r, chain, func(ctx context.Context, userID string) (string, error) {
		resolveCalls++
		return "", nil
	})

	ctx := WithTurnState(context.Background(), &TurnState{
		ChatterUserID: "u-1",
		failures:      &turnFailureState{},
	})
	raw, err := json.Marshal(map[string]any{"query": "pony ai", "count": 2})
	if err != nil {
		t.Fatal(err)
	}

	fn := r.GetFunc("web_search")
	if _, err := fn(ctx, raw); err != nil {
		t.Fatalf("first call: %v", err)
	}
	if _, err := fn(ctx, raw); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if resolveCalls != 1 {
		t.Fatalf("resolveCalls = %d, want 1", resolveCalls)
	}
	if ts := TurnStateFromContext(ctx); ts == nil || !ts.EnterpriseIdentity.Resolved || ts.EnterpriseIdentity.Found {
		t.Fatalf("turn state did not cache workcode miss: %#v", ts)
	}
	for i, cfg := range prov.cfgs {
		if got := cfg.Options["workcode"]; got != "" {
			t.Fatalf("call %d unexpected workcode = %q", i+1, got)
		}
	}
}
