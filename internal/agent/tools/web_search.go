package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/toolproviders"
)

func RegisterWebSearchChainWithEnterpriseIdentityResolver(r *Registry, chain *toolproviders.Chain, resolveIdentity EnterpriseIdentityResolver) {
	if chain == nil {
		return
	}
	if resolveIdentity != nil {
		baseDecorate := chain.DecorateConfig
		chain.DecorateConfig = func(ctx context.Context, providerName string, cfg toolproviders.ProviderConfig) toolproviders.ProviderConfig {
			if baseDecorate != nil {
				cfg = baseDecorate(ctx, providerName, cfg)
			}
			if providerName != "tenantsSearch" {
				return cfg
			}
			if strings.TrimSpace(cfg.Options["workcode"]) != "" {
				return cfg
			}
			identity, err := resolveChatterEnterpriseIdentity(ctx, r, resolveIdentity)
			if err != nil {
				return cfg
			}
			workcode := strings.TrimSpace(identity.ExternalID)
			if workcode == "" {
				return cfg
			}
			if cfg.Options == nil {
				cfg.Options = map[string]string{}
			}
			cfg.Options["workcode"] = workcode
			return cfg
		}
	}
	RegisterWebSearchChain(r, chain)
}

func RegisterWebSearchChainWithWorkcodeResolver(r *Registry, chain *toolproviders.Chain, resolveWorkcode WorkcodeResolver) {
	RegisterWebSearchChainWithEnterpriseIdentityResolver(r, chain, func(ctx context.Context, userID string) (EnterpriseIdentityContext, error) {
		if resolveWorkcode == nil {
			return EnterpriseIdentityContext{}, nil
		}
		workcode, err := resolveWorkcode(ctx, userID)
		if err != nil {
			return EnterpriseIdentityContext{}, err
		}
		workcode = strings.TrimSpace(workcode)
		return EnterpriseIdentityContext{
			Resolved:   true,
			Found:      workcode != "",
			Provider:   "corp_gateway",
			ExternalID: workcode,
		}, nil
	})
}

// RegisterWebSearchChain exposes the web_search tool backed by a
// toolproviders.Chain. When the chain has no configured provider, nothing is
// registered at all — the LLM doesn't see a tool it can't use. One tool, many
// providers, fallback chosen at runtime.
func RegisterWebSearchChain(r *Registry, chain *toolproviders.Chain) {
	if chain == nil {
		return
	}
	// "none" is a sentinel meaning the admin explicitly opted out of
	// fastclaw's web_search. Detected anywhere in the chain → don't
	// register the tool at all so the model falls back to its own
	// native search (or simply has no search).
	for _, ref := range chain.Order {
		name := ref
		if i := strings.IndexByte(ref, '/'); i >= 0 {
			name = ref[:i]
		}
		if name == "none" {
			return
		}
	}
	if !chain.Available() {
		return
	}
	r.Register("web_search", "Search the web and return results with titles, URLs, and snippets. Backed by a configurable provider chain (e.g. exa, brave, searxng) with automatic fallback.", map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{
				"type":        "string",
				"description": "The search query",
			},
			"count": map[string]interface{}{
				"type":        "integer",
				"description": "Number of results to return (default 5, max 20)",
			},
		},
		"required": []string{"query"},
	}, func(ctx context.Context, rawArgs json.RawMessage) (string, error) {
		var args map[string]any
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "", fmt.Errorf("parse args: %w", err)
		}
		resp, err := chain.Execute(ctx, args)
		if err != nil {
			return "", err
		}
		return resp.Text, nil
	})
}
