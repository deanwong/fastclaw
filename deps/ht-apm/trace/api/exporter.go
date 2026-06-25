package api

import (
	"context"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/model"
)

// SpanExporter 定义了Span数据的导出接口
type SpanExporter interface {
	// ExportSpans 导出多个Span数据
	// 参数：
	// - ctx: 上下文
	// - spans: 要导出的Span数据
	ExportSpans(ctx context.Context, spans []model.SpanData) error

	// Shutdown 关闭导出器
	// 参数：
	// - ctx: 上下文，可用于控制关闭超时
	Shutdown(ctx context.Context) error
}
