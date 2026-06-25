package api

import "context"

// SpanProcessor 定义了Span数据的处理器接口
type SpanProcessor interface {
	// OnStart 处理新创建的Span
	// 参数：
	// - span: 新创建的Span
	OnStart(span Span)

	// OnEnd 处理已结束的Span
	// 参数：
	// - span: 已结束的Span
	OnEnd(span Span)

	// ForceFlush 强制刷新所有待处理的Span
	// 参数：
	// - ctx: 上下文，可用于控制刷新超时
	ForceFlush(ctx context.Context) error

	// Shutdown 关闭处理器
	// 参数：
	// - ctx: 上下文，可用于控制关闭超时
	Shutdown(ctx context.Context) error
}
