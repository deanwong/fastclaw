package sandbox

import (
	"context"
	"os"
)

type provisionEnvKey struct{}

var hostProvisionEnvKeys = []string{
	"AGENTOS_ENV",
	"AGENTOS_SERVICE",
	"AGENTOS_GATEWAY",
	"TALENTS_HUB_SERVER",
	"HTSKILL_WORKDIR",
}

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
	for _, key := range hostProvisionEnvKeys {
		if val := os.Getenv(key); val != "" {
			if out == nil {
				out = make(map[string]string, len(hostProvisionEnvKeys))
			}
			out[key] = val
		}
	}
	return out
}

func provisionEnvValue(ctx context.Context) map[string]string {
	env, _ := ctx.Value(provisionEnvKey{}).(map[string]string)
	return cloneEnv(env)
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
