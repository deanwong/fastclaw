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
		identity, err := tools.EnsureChatterEnterpriseIdentity(resolveCtx, a.enterpriseIdentityResolver)
		if err != nil {
			logx.Warn(resolveCtx, "enterprise workcode unavailable for provider request", "agent", a.name, "error", err)
			return "", nil
		}
		if !identity.Found {
			return "", nil
		}
		return strings.TrimSpace(identity.ExternalID), nil
	})
}
