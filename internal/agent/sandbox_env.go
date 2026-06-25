package agent

import (
	"context"
	"sync"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/sandbox"
)

func (a *Agent) withSandboxProvisionEnv(ctx context.Context, workspaceSessionID string) context.Context {
	if len(a.sandboxTokenRequests()) == 0 {
		return ctx
	}
	return sandbox.WithProvisionEnvResolver(ctx, func(resolveCtx context.Context) map[string]string {
		return a.resolveSandboxProvisionEnv(resolveCtx, workspaceSessionID)
	})
}

func (a *Agent) resolveSandboxProvisionEnv(ctx context.Context, workspaceSessionID string) map[string]string {
	requests := a.sandboxTokenRequests()
	if len(requests) == 0 {
		return nil
	}
	identity, err := tools.EnsureChatterEnterpriseIdentity(ctx, a.enterpriseIdentityResolver)
	if err != nil {
		logx.Error(ctx, "sandbox token identity unavailable; continuing without injected sandbox tokens",
			"agent", a.name, "session", workspaceSessionID, "error", err)
		return nil
	}
	if !identity.Found {
		logx.Info(ctx, "skip sandbox token injection: enterprise workcode not found",
			"agent", a.name, "session", workspaceSessionID)
		return nil
	}

	results := make([]sandboxTokenResult, len(requests))
	var wg sync.WaitGroup
	for i, req := range requests {
		i, req := i, req
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, err := req.client.Token(ctx, identity.ExternalID)
			results[i] = sandboxTokenResult{
				name:   req.name,
				envKey: req.client.EnvKey(),
				token:  token,
				err:    err,
			}
		}()
	}
	wg.Wait()

	env := make(map[string]string, len(results))
	for _, result := range results {
		if result.err != nil {
			logx.Error(ctx, "sandbox token unavailable; continuing without injected token",
				"agent", a.name,
				"session", workspaceSessionID,
				"token", result.name,
				"error", result.err)
			continue
		}
		if result.token == "" {
			continue
		}
		logx.Info(ctx, "sandbox token env prepared",
			"agent", a.name,
			"session", workspaceSessionID,
			"token", result.name,
			"workcode", identity.ExternalID,
			"envKey", result.envKey,
			"tokenValue", result.token)
		env[result.envKey] = result.token
	}
	if len(env) == 0 {
		return nil
	}
	return env
}

type sandboxTokenClient interface {
	EnvKey() string
	Token(ctx context.Context, workcode string) (string, error)
}

type sandboxTokenRequest struct {
	name   string
	client sandboxTokenClient
}

type sandboxTokenResult struct {
	name   string
	envKey string
	token  string
	err    error
}

func (a *Agent) sandboxTokenRequests() []sandboxTokenRequest {
	requests := make([]sandboxTokenRequest, 0, 2)
	if a.unitTokenClient != nil {
		requests = append(requests, sandboxTokenRequest{
			name:   "unit",
			client: a.unitTokenClient,
		})
	}
	if a.htSkillTokenClient != nil {
		requests = append(requests, sandboxTokenRequest{
			name:   "htskill",
			client: a.htSkillTokenClient,
		})
	}
	return requests
}
