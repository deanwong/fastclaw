package propagators

import (
	"context"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

// NoopPropagator 是一个空的 Propagator。
type NoopPropagator struct{}

// Inject 不执行任何操作。
func (n NoopPropagator) Inject(ctx context.Context, carrier api.Carrier) {}

// Extract 不执行任何操作。
func (n NoopPropagator) Extract(ctx context.Context, carrier api.Carrier) context.Context {
	return ctx
}

func (n NoopPropagator) Fields() []string {
	return nil
}
