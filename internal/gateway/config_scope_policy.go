package gateway

import (
	"context"
	"os"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type settingScopePolicy string

const (
	settingScopeSystemOnly  settingScopePolicy = "system_only"
	settingScopeScopedMerge settingScopePolicy = "scoped_merge"
)

func toolsProvidersScopePolicy() settingScopePolicy {
	return settingScopePolicyFromEnv("FASTCLAW_TOOLS_PROVIDERS_SCOPE_POLICY")
}

func toolsCategoriesScopePolicy() settingScopePolicy {
	return settingScopePolicyFromEnv("FASTCLAW_TOOLS_CATEGORIES_SCOPE_POLICY")
}

func sandboxScopePolicy() settingScopePolicy {
	return settingScopePolicyFromEnv("FASTCLAW_SANDBOX_SCOPE_POLICY")
}

func settingScopePolicyFromEnv(key string) settingScopePolicy {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case string(settingScopeScopedMerge):
		return settingScopeScopedMerge
	case "", string(settingScopeSystemOnly):
		return settingScopeSystemOnly
	default:
		return settingScopeSystemOnly
	}
}

func settingIntoByScopePolicy(ctx context.Context, st store.Store, namespace, userID, agentID string, dst interface{}, policy settingScopePolicy) error {
	if policy == settingScopeScopedMerge {
		return scope.SettingInto(ctx, st, namespace, userID, agentID, dst)
	}
	return scope.SettingInto(ctx, st, namespace, "", "", dst)
}
