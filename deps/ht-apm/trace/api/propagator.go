package api

import "context"

// Propagator 定义了上下文传播器的接口
type Propagator interface {
	// Inject 将追踪上下文注入到载体中
	Inject(ctx context.Context, carrier Carrier)

	// Extract 从载体中提取追踪上下文
	Extract(ctx context.Context, carrier Carrier) context.Context

	// Fields 返回此传播器使用的所有键
	Fields() []string
}
