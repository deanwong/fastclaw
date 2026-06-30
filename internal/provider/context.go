package provider

import (
	"context"
	"strings"
)

type requestWorkcodeKey struct{}
type requestWorkcodeResolverKey struct{}

type RequestWorkcodeResolver func(ctx context.Context) (string, error)

// WithRequestWorkcode attaches the enterprise workcode that selected provider
// transports may forward to deployment-owned gateways.
func WithRequestWorkcode(ctx context.Context, workcode string) context.Context {
	workcode = strings.TrimSpace(workcode)
	if ctx == nil || workcode == "" {
		return ctx
	}
	return context.WithValue(ctx, requestWorkcodeKey{}, workcode)
}

func WithRequestWorkcodeResolver(ctx context.Context, resolve RequestWorkcodeResolver) context.Context {
	if ctx == nil || resolve == nil {
		return ctx
	}
	return context.WithValue(ctx, requestWorkcodeResolverKey{}, resolve)
}

func requestWorkcodeFromContext(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", nil
	}
	workcode, _ := ctx.Value(requestWorkcodeKey{}).(string)
	if workcode = strings.TrimSpace(workcode); workcode != "" {
		return workcode, nil
	}
	resolve, _ := ctx.Value(requestWorkcodeResolverKey{}).(RequestWorkcodeResolver)
	if resolve == nil {
		return "", nil
	}
	workcode, err := resolve(ctx)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(workcode), nil
}
