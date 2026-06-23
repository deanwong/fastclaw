package agent

import (
	"context"
	"fmt"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/sandbox"
)

func (a *Agent) withSandboxProvisionEnv(ctx context.Context, workspaceSessionID string) context.Context {
	if ctxWithUnitToken, err := a.withUnitTokenEnv(ctx); err != nil {
		logx.Error(ctx, "sandbox unit token unavailable; continuing without injected unit token",
			"agent", a.name, "session", workspaceSessionID, "error", err)
	} else {
		ctx = ctxWithUnitToken
	}
	if ctxWithHTSkillToken, err := a.withHTSkillTokenEnv(ctx); err != nil {
		logx.Error(ctx, "sandbox htskill token unavailable; continuing without injected htskill token",
			"agent", a.name, "session", workspaceSessionID, "error", err)
	} else {
		ctx = ctxWithHTSkillToken
	}
	return ctx
}

func (a *Agent) withUnitTokenEnv(ctx context.Context) (context.Context, error) {
	if a.unitTokenClient == nil {
		return ctx, nil
	}
	identity, err := tools.EnsureChatterEnterpriseIdentity(ctx, a.enterpriseIdentityResolver)
	if err != nil {
		return ctx, fmt.Errorf("resolve enterprise identity for unit token: %w", err)
	}
	if !identity.Found {
		logx.Info(ctx, "skip unit token injection: enterprise workcode not found")
		return ctx, nil
	}
	token, err := a.unitTokenClient.Token(ctx, identity.ExternalID)
	if err != nil {
		return ctx, err
	}
	if token == "" {
		return ctx, nil
	}
	envKey := a.unitTokenClient.EnvKey()
	logx.Info(ctx, "sandbox unit token env prepared",
		"agent", a.name,
		"workcode", identity.ExternalID,
		"envKey", envKey,
		"token", token)
	return sandbox.WithProvisionEnv(ctx, map[string]string{
		envKey: token,
	}), nil
}

func (a *Agent) withHTSkillTokenEnv(ctx context.Context) (context.Context, error) {
	if a.htSkillTokenClient == nil {
		return ctx, nil
	}
	identity, err := tools.EnsureChatterEnterpriseIdentity(ctx, a.enterpriseIdentityResolver)
	if err != nil {
		return ctx, fmt.Errorf("resolve enterprise identity for htskill token: %w", err)
	}
	if !identity.Found {
		logx.Info(ctx, "skip htskill token injection: enterprise workcode not found")
		return ctx, nil
	}
	token, err := a.htSkillTokenClient.Token(ctx, identity.ExternalID)
	if err != nil {
		return ctx, err
	}
	if token == "" {
		return ctx, nil
	}
	envKey := a.htSkillTokenClient.EnvKey()
	logx.Info(ctx, "sandbox htskill token env prepared",
		"agent", a.name,
		"workcode", identity.ExternalID,
		"envKey", envKey,
		"token", token)
	return sandbox.WithProvisionEnv(ctx, map[string]string{
		envKey: token,
	}), nil
}
