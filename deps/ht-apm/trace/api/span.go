package api

import (
	"context"
)

// Span 表示调用链中的一个操作单元
type Span interface {
	// End 结束当前Span
	// 参数：
	// - options: 结束Span时的选项
	End(options ...SpanEndOption)

	// SetName 设置Span名称
	// 参数：
	// - name: 新的Span名称
	SetName(name string)

	// SetAttribute 设置Span属性
	// 参数：
	// - key: 属性键
	// - value: 属性值
	SetAttribute(key string, value interface{})

	// SetAttributeSafe 设置Span属性（空值不覆盖已有值）
	// 参数：
	// - key: 属性键
	// - value: 属性值
	SetAttributeSafe(key string, value interface{})

	// SetAttributes 批量设置Span属性
	// 参数：
	// - attrs: 属性键值对
	SetAttributes(attrs map[string]interface{})

	// SetStatus 设置Span状态
	// 参数：
	// - code: 状态码
	// - message: 状态描述
	SetStatus(code string, success bool)

	// Context 返回Span的上下文
	// 返回值：
	// - Span上下文
	Context() context.Context

	// IsRecording 返回Span是否正在记录
	// 返回值：
	// - 是否记录中
	IsRecording() bool
}

// SpanKind 表示Span的类型
type SpanKind int

const (
	// SpanKindInternal 表示内部操作
	SpanKindInternal SpanKind = iota
	// SpanKindConsumer 表示消费者操作
	SpanKindConsumer
	// SpanKindProvider 表示服务提供者操作
	SpanKindProvider
)

// SpanStartOption 定义了创建Span时的选项函数类型
type SpanStartOption func(span Span)

// SpanEndOption 定义了结束Span时的选项函数类型
type SpanEndOption func(span Span)

// WithAttributes 返回设置属性的SpanStartOption
// 参数：
// - attrs: 要设置的属性
func WithAttributes(attrs map[string]interface{}) SpanStartOption {
	return func(span Span) {
		span.SetAttributes(attrs)
	}
}

// WithAttribute 返回设置单个属性的SpanStartOption
// 参数：
// - key: 属性键
// - value: 属性值
func WithAttribute(key string, value interface{}) SpanStartOption {
	return func(span Span) {
		span.SetAttribute(key, value)
	}
}

// WithSpanKind 设置Span类型的选项
func WithSpanKind(kind SpanKind) SpanStartOption {
	return func(span Span) {
		span.SetAttribute("spanKind", int(kind))
	}
}

// WithSuccess 返回设置成功状态的SpanEndOption
// 参数：
// - success: 是否成功
func WithSuccess() SpanEndOption {
	return func(span Span) {
		span.SetStatus("0", true)
	}
}

func WithFail(code ...string) SpanEndOption {
	return func(span Span) {
		if len(code) > 0 {
			span.SetStatus(code[0], false)
		} else {
			span.SetStatus("", false)
		}
	}
}

// WithError 返回设置错误的SpanEndOption
// 参数：
// - err: 错误信息
func WithError(err error, code ...string) SpanEndOption {
	return func(span Span) {
		if err != nil {
			span.SetAttribute("error", err.Error())
			if len(code) > 0 {
				span.SetStatus(code[0], false)
			} else {
				span.SetStatus("", false)
			}
		}
	}
}
