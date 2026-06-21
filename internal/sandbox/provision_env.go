package sandbox

import "context"

type provisionEnvKey struct{}

// WithProvisionEnv returns ctx tagged with environment variables that should
// be injected only when provisioning a fresh sandbox.
func WithProvisionEnv(ctx context.Context, env map[string]string) context.Context {
	if ctx == nil || len(env) == 0 {
		return ctx
	}
	clean := make(map[string]string, len(env))
	for k, v := range env {
		if k == "" || v == "" {
			continue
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
	env, _ := ctx.Value(provisionEnvKey{}).(map[string]string)
	if len(env) == 0 {
		return nil
	}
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
