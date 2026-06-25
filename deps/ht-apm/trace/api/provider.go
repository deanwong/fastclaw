package api

import (
	"context"
)

// Provider 负责创建和管理Tracer实例
type Provider interface {
	// Tracer 返回一个Tracer实例
	// 参数：
	// - name: Tracer名称，通常是服务名或包名
	// - options: Tracer配置选项
	Tracer(name string, options ...TracerOption) Tracer

	// ForceFlush 强制刷新所有待处理的数据
	// 参数：
	// - ctx: 上下文，可以用于控制刷新超时
	ForceFlush(ctx context.Context) error

	// Shutdown 关闭TracerProvider及其所有资源
	// 参数：
	// - ctx: 上下文，可以用于控制关闭超时
	Shutdown(ctx context.Context) error
}
