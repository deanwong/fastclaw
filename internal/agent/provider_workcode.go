package agent

import (
	"context"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func (a *Agent) contextWithProviderWorkcodeResolver(ctx context.Context) context.Context {
	if a.enterpriseIdentityResolver == nil {
		return ctx
	}
	return provider.WithRequestWorkcodeResolver(ctx, func(resolveCtx context.Context) (string, error) {
		return a.enterpriseWorkcodeForContext(resolveCtx, "provider request")
	})
}

func (a *Agent) mcpWorkcodeForContext(ctx context.Context) (string, error) {
	return a.enterpriseWorkcodeForContext(ctx, "MCP request")
}

func (a *Agent) enterpriseWorkcodeForContext(ctx context.Context, purpose string) (string, error) {
	if a.enterpriseIdentityResolver == nil {
		return "", nil
	}
	identity, err := tools.EnsureChatterEnterpriseIdentity(ctx, a.enterpriseIdentityResolver)
	if err != nil {
		logx.Warn(ctx, "enterprise workcode unavailable for "+purpose, "agent", a.name, "error", err)
		return "", nil
	}
	if !identity.Found {
		return "", nil
	}
	return strings.TrimSpace(identity.ExternalID), nil
}
