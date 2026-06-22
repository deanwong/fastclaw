package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

type WorkcodeResolver func(ctx context.Context, userID string) (string, error)
type EnterpriseIdentityResolver func(ctx context.Context, userID string) (EnterpriseIdentityContext, error)

// ChatterEnterpriseIdentityFromContext returns the chatter-bound enterprise
// identity cached on the current turn, if any. It never resolves or mutates;
// callers that need lazy lookup should go through the resolver helpers.
func ChatterEnterpriseIdentityFromContext(ctx context.Context) EnterpriseIdentityContext {
	ts := TurnStateFromContext(ctx)
	if ts == nil {
		return EnterpriseIdentityContext{}
	}
	return ts.EnterpriseIdentity
}

// EnsureChatterEnterpriseIdentity resolves and caches the chatter-bound
// enterprise identity on TurnState. Callers at different execution boundaries
// (sandbox provisioning, tool-use, LLM request assembly) can share this so a
// turn only looks up external_identities once.
func EnsureChatterEnterpriseIdentity(ctx context.Context, resolve EnterpriseIdentityResolver) (EnterpriseIdentityContext, error) {
	ts := TurnStateFromContext(ctx)
	if ts == nil {
		return EnterpriseIdentityContext{}, fmt.Errorf("turn state not available for enterprise identity")
	}
	if ts.EnterpriseIdentity.Resolved {
		return ts.EnterpriseIdentity, nil
	}
	userID := strings.TrimSpace(ts.ChatterUserID)
	if userID == "" {
		return EnterpriseIdentityContext{}, fmt.Errorf("current FastClaw user id not available for enterprise identity")
	}
	if resolve == nil {
		return EnterpriseIdentityContext{}, fmt.Errorf("enterprise identity resolver not configured")
	}
	identity, err := resolve(ctx, userID)
	if err != nil {
		return EnterpriseIdentityContext{}, err
	}
	identity.Resolved = true
	identity.ExternalID = strings.TrimSpace(identity.ExternalID)
	if identity.Provider == "" {
		identity.Provider = "corp_gateway"
	}
	identity.Found = identity.Found && identity.ExternalID != ""
	ts.EnterpriseIdentity = identity
	if !identity.Found {
		logx.Info(ctx, "enterprise workcode not found for chatter", "user", userID)
	}
	return identity, nil
}

func WorkcodeResolverFromEnterprise(resolve EnterpriseIdentityResolver) WorkcodeResolver {
	if resolve == nil {
		return nil
	}
	return func(ctx context.Context, userID string) (string, error) {
		identity, err := resolve(ctx, userID)
		if err != nil {
			return "", err
		}
		if !identity.Found {
			return "", nil
		}
		return identity.ExternalID, nil
	}
}

func (r *Registry) chatterEnterpriseIdentityFor(ctx context.Context) EnterpriseIdentityContext {
	return ChatterEnterpriseIdentityFromContext(ctx)
}

func resolveChatterEnterpriseIdentity(ctx context.Context, r *Registry, resolve EnterpriseIdentityResolver) (EnterpriseIdentityContext, error) {
	if r == nil {
		return EnterpriseIdentityContext{}, fmt.Errorf("tool registry not configured")
	}
	return EnsureChatterEnterpriseIdentity(ctx, resolve)
}

func resolveChatterWorkcode(ctx context.Context, r *Registry, resolve WorkcodeResolver) (string, error) {
	identity, err := resolveChatterEnterpriseIdentity(ctx, r, func(ctx context.Context, userID string) (EnterpriseIdentityContext, error) {
		if resolve == nil {
			return EnterpriseIdentityContext{}, fmt.Errorf("enterprise workcode resolver not configured")
		}
		workcode, err := resolve(ctx, userID)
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
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(identity.ExternalID), nil
}
