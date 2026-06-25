package tracecontext

import (
	"context"
	"fmt"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// TraceContext 表示追踪上下文信息
type TraceContext struct {
	// TraceID 是整个调用链的唯一标识
	TraceID string

	// ChainID 是调用链中的位置标识，用于确定调用层次
	ChainID string

	// SpanID 兼容otel
	SpanID string

	// Sampled 指示是否应该采样
	//Sampled string

	// XSampled 是对外传递的采样标志
	XSampled string

	//ConsumerAppName consumer单元名（p端数据上报使用）
	ConsumerAppName string

	//ConsumerHost consumer节点IP信息（p端数据上报使用）
	ConsumerHost string

	//ConsumerServiceName consumer服务名，推荐使用本次调用中consumer节点作为provider暴露的服务名，可用于追踪接口级别的调用关系（p端数据上报使用）
	ConsumerServiceName string

	//ConsumerMethodName consumer方法名（p端数据上报使用）
	ConsumerMethodName string

	// Baggage 在Trace的所有调用中全局传输，可以用来存储业务数据（如customerID等）。存储数量量太大或元素太多，可能降低吞吐量、增加RPC延迟。（各信息间使用逗号隔开）（p端数据上报使用）
	Baggage map[string]string

	// counter 用于生成子ChainID
	counter int
}

// NextChainID 生成下一个ChainID
func (tc *TraceContext) NextChainID() string {
	nextID := fmt.Sprintf("%s.%d", tc.ChainID, tc.counter)
	tc.counter++
	return nextID
}

// Clone 深度复制当前上下文
func (tc *TraceContext) Clone() *TraceContext {
	if tc == nil {
		return nil
	}

	clone := &TraceContext{
		TraceID: tc.TraceID,
		ChainID: tc.ChainID,
		//Sampled:  tc.Sampled,
		XSampled:            tc.XSampled,
		ConsumerAppName:     tc.ConsumerAppName,
		ConsumerHost:        tc.ConsumerHost,
		ConsumerServiceName: tc.ConsumerServiceName,
		ConsumerMethodName:  tc.ConsumerMethodName,
		counter:             tc.counter,
	}

	if tc.Baggage != nil {
		clone.Baggage = make(map[string]string, len(tc.Baggage))
		for k, v := range tc.Baggage {
			clone.Baggage[k] = v
		}
	}

	return clone
}

// AddBaggage 添加Baggage项
func (tc *TraceContext) AddBaggage(key, value string) {
	if tc.Baggage == nil {
		tc.Baggage = make(map[string]string)
	}
	tc.Baggage[key] = value
}

// GetBaggage 获取Baggage项
func (tc *TraceContext) GetBaggage(key string) string {
	if tc.Baggage == nil {
		return ""
	}
	return tc.Baggage[key]
}

// GetAllBaggage 获取所有Baggage项
func (tc *TraceContext) GetAllBaggage() map[string]string {
	if tc.Baggage == nil {
		return make(map[string]string)
	}
	baggage := make(map[string]string, len(tc.Baggage))
	for k, v := range tc.Baggage {
		baggage[k] = v
	}
	return baggage
}

// WithContext 将TraceContext添加到context中
func (tc *TraceContext) WithContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, Key(), tc)
}

// GenerateTraceID 生成TraceID的函数
// 这里是一个简单实现，实际应用中可能需要更复杂的生成方式
var GenerateTraceID = func() string {
	// 默认实现将在SDK中提供
	return "placeholder-trace-id"
}

// MarshalLogObject 实现 zapcore.ObjectMarshaler 接口
func (tc *TraceContext) MarshalLogObject(enc zapcore.ObjectEncoder) error {
	if tc == nil {
		return nil
	}
	enc.AddString(LogTraceId, tc.TraceID)
	enc.AddString(LogChainId, tc.ChainID)
	//enc.AddString(LogSampled, tc.Sampled)
	enc.AddString(LogXSampled, tc.XSampled)
	return nil
}

// ToZapField 将追踪信息转换为zap日志字段
func (tc *TraceContext) ToZapField() zapcore.Field {
	if tc == nil {
		return zap.Skip()
	}
	return zapcore.Field{
		Key:       key,
		Type:      zapcore.ObjectMarshalerType,
		Interface: tc,
	}
}

// ToString 返回 TraceContext 的主要字段字符串表示
func (tc *TraceContext) ToString() string {
	if tc == nil {
		return "<nil TraceContext>"
	}
	return fmt.Sprintf(
		"TraceID=%s, ChainID=%s, XSampled=%s, ConsumerAppName=%s, ConsumerHost=%s, ConsumerServiceName=%s, ConsumerMethodName=%s, Baggage=%v",
		tc.TraceID,
		tc.ChainID,
		tc.XSampled,
		tc.ConsumerAppName,
		tc.ConsumerHost,
		tc.ConsumerServiceName,
		tc.ConsumerMethodName,
		tc.Baggage,
	)
}

func NewContext(opts ...Option) *TraceContext {
	tc := &TraceContext{
		TraceID:  GenerateTraceID(),
		ChainID:  RootChainID,
		XSampled: SampleFlag,
		Baggage:  make(map[string]string),
		counter:  0,
	}
	for _, opt := range opts {
		opt(tc)
	}
	return tc
}

func NewChildContext(parentContext *TraceContext) *TraceContext {
	clone := parentContext.Clone()

	clone.ChainID = parentContext.NextChainID()
	clone.counter = 0
	return clone
}

func Background() context.Context {
	tc := NewContext()
	return tc.WithContext(context.Background())
}

func Key() *ContextKey {
	return &ContextKey{}
}

// FromContext 从context中获取TraceContext
func FromContext(ctx context.Context) *TraceContext {
	if ctx == nil {
		return nil
	}
	if tc, ok := ctx.Value(Key()).(*TraceContext); ok {
		return tc
	}
	//兼容key只能为string类型的context, 例如: gin.Context
	if tc, ok := ctx.Value(Key().String()).(*TraceContext); ok {
		return tc
	}
	return nil
}
