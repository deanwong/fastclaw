package api

import (
	"context"
)

// Tracer 是调用链追踪器的核心接口
type Tracer interface {
	// Start 创建并开始一个新的Span
	// 参数：
	// - ctx: 当前上下文
	// - spanName: Span名称
	// - options: Span选项
	// 返回值：
	// - 包含Span的上下文
	// - 新创建的Span
	Start(ctx context.Context, spanName string, options ...SpanStartOption) (context.Context, Span)
}
