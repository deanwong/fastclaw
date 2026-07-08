package sandbox

import (
	"context"
	"os"
	"strings"
)

type provisionEnvKey struct{}
type provisionEnvResolverKey struct{}

type ProvisionEnvResolver func(context.Context) map[string]string

const hostSandboxEnvPrefix = "FASTCLAW_SANDBOX_ENV_"

// WithProvisionEnv returns ctx tagged with environment variables that should
// be injected only when provisioning a fresh sandbox.
func WithProvisionEnv(ctx context.Context, env map[string]string) context.Context {
	if ctx == nil {
		return nil
	}
	if len(env) == 0 {
		return ctx
	}
	clean := provisionEnvValue(ctx)
	for k, v := range env {
		if k == "" || v == "" {
			continue
		}
		if clean == nil {
			clean = make(map[string]string, len(env))
		}
		clean[k] = v
	}
	if len(clean) == 0 {
		return ctx
	}
	return context.WithValue(ctx, provisionEnvKey{}, clean)
}

// ProvisionEnvFromContext extracts fresh-sandbox environment variables from
// ctx. The returned map is a copy so callers may safely pass it to backend
// setup code that stores or mutates env.
func ProvisionEnvFromContext(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	out := hostProvisionEnv()
	for _, resolve := range provisionEnvResolvers(ctx) {
		for k, v := range resolve(ctx) {
			if k == "" || v == "" {
				continue
			}
			if out == nil {
				out = make(map[string]string)
			}
			out[k] = v
		}
	}
	for k, v := range provisionEnvValue(ctx) {
		if out == nil {
			out = make(map[string]string)
		}
		out[k] = v
	}
	return out
}

func hostProvisionEnv() map[string]string {
	var out map[string]string
	for _, item := range os.Environ() {
		key, val, ok := strings.Cut(item, "=")
		if !ok || val == "" || !strings.HasPrefix(key, hostSandboxEnvPrefix) {
			continue
		}
		sandboxKey := strings.TrimPrefix(key, hostSandboxEnvPrefix)
		if sandboxKey == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[sandboxKey] = val
	}
	return out
}

func provisionEnvValue(ctx context.Context) map[string]string {
	env, _ := ctx.Value(provisionEnvKey{}).(map[string]string)
	return cloneEnv(env)
}

// WithProvisionEnvResolver registers a lazy resolver that is called only when
// a fresh sandbox actually needs provision-time env.
func WithProvisionEnvResolver(ctx context.Context, resolve ProvisionEnvResolver) context.Context {
	if ctx == nil || resolve == nil {
		return ctx
	}
	resolvers := provisionEnvResolvers(ctx)
	resolvers = append(resolvers, resolve)
	return context.WithValue(ctx, provisionEnvResolverKey{}, resolvers)
}

func provisionEnvResolvers(ctx context.Context) []ProvisionEnvResolver {
	if ctx == nil {
		return nil
	}
	resolvers, _ := ctx.Value(provisionEnvResolverKey{}).([]ProvisionEnvResolver)
	if len(resolvers) == 0 {
		return nil
	}
	out := make([]ProvisionEnvResolver, len(resolvers))
	copy(out, resolvers)
	return out
}

func cloneEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		out[k] = v
	}
	return out
}
