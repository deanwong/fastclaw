package core

import (
	"context"
	"sync"
	"time"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/model"
)

// 确保 span 实现了 api.Span 接口
var _ api.Span = (*span)(nil)

// SpanDataProvider 定义了可以提供SpanData的对象
type SpanDataProvider interface {
	// SpanData 返回Span数据
	SpanData() model.SpanData
}

// 确保span实现了SpanDataProvider接口
var _ SpanDataProvider = (*span)(nil)

// span 结构体实现了 api.Span 接口
type span struct {
	mu sync.Mutex

	// 是否已结束
	ended bool

	// 是否正在记录
	recording bool

	// 基础数据
	data model.SpanData

	// 上下文
	ctx context.Context

	// 父上下文
	tracer *tracer

	// 处理器列表
	processors []api.SpanProcessor

	// 采样标志
	xsampled string
	//sampled  string

	// 开始时间
	startTime time.Time

	// 结束时间
	endTime time.Time
}

// NewSpan 创建新的Span
func NewSpan(
	ctx context.Context,
	tracer *tracer,
	name string,
	spanKind api.SpanKind,
	traceContext *tracecontext.TraceContext,
	isConsumer bool,
	initial bool,
	processors []api.SpanProcessor,
	options ...api.SpanStartOption,
) api.Span {
	startTime := time.Now()

	s := &span{
		ctx:        ctx,
		tracer:     tracer,
		recording:  true,
		processors: processors,
		startTime:  startTime,
		data: model.SpanData{
			Attrs: model.Attrs{
				AppName:        tracer.appName,
				MethodName:     name,
				Initial:        initial,
				ServiceName:    tracer.name,
				StartTime:      startTime.UnixMilli(),
				Success:        true,
				ConsumerSide:   isConsumer,
				Protocol:       tracer.protocol,
				ServiceVersion: tracer.version,
			},
			SpanX: model.SpanX{
				TraceID: traceContext.TraceID,
				ChainID: traceContext.ChainID,
				Tags:    make(map[string]interface{}),
			},
		},
		xsampled: traceContext.XSampled,
	}

	localIP := tracer.systemInfo.LocalIP
	if spanKind == api.SpanKindConsumer {
		s.data.ConsumerHost = localIP.String()
	} else if spanKind == api.SpanKindProvider {
		s.data.ProviderHost = localIP.String()
		s.data.CAppName = traceContext.ConsumerAppName
		s.data.ConsumerHost = traceContext.ConsumerHost
		s.data.CServiceName = traceContext.ConsumerServiceName
		s.data.CMethodName = traceContext.ConsumerMethodName
	} else {
		s.data.ProviderHost = localIP.String()
		s.data.CAppName = tracer.appName
		s.data.ConsumerHost = localIP.String()
		s.data.CServiceName = tracer.name
		s.data.CMethodName = name
	}

	// 应用选项
	for _, opt := range options {
		opt(s)
	}

	// 通知处理器Span已创建
	for _, processor := range processors {
		processor.OnStart(s)
	}

	return s
}

// End 结束Span
func (s *span) End(options ...api.SpanEndOption) {
	//s.mu.Lock()
	//defer s.mu.Unlock()

	if s.ended {
		return
	}

	// 应用结束选项
	for _, opt := range options {
		opt(s)
	}

	s.ended = true
	s.endTime = time.Now()
	s.data.EndTime = s.endTime.UnixMilli()

	// 添加采样标记
	s.data.XSampled = s.xsampled

	// 是否应该强制采样
	if !s.data.Success {
		s.xsampled = tracecontext.ForceSampleFlag
		//s.sampled = tracecontext.ShouldSample
	}
	// 判断是否需要记录
	if s.IsRecording() {
		// 通知处理器Span已结束
		for _, processor := range s.processors {
			processor.OnEnd(s)
		}
	}
}

// SetName 设置Span名称
func (s *span) SetName(name string) {
	//s.mu.Lock()
	//defer s.mu.Unlock()

	if s.ended {
		return
	}

	s.data.MethodName = name
}

// SetAttribute 设置单个属性
func (s *span) SetAttribute(key string, value interface{}) {
	//s.mu.Lock()
	//defer s.mu.Unlock()

	if s.ended {
		return
	}

	if s.data.Tags == nil {
		s.data.Tags = make(map[string]interface{})
	}

	// 处理特定字段
	switch key {
	case ProtocolKey:
		s.data.Protocol = toString(value)
	case AppNameKey:
		s.data.AppName = toString(value)
	case ServiceGroupKey:
		s.data.ServiceGroup = toString(value)
	case ServiceNameKey:
		s.data.ServiceName = toString(value)
	case ServiceVersionKey:
		s.data.ServiceVersion = toString(value)
	case ConsumerHostKey:
		s.data.ConsumerHost = toString(value)
	case ConsumerPortKey:
		if portVal, ok := value.(int); ok {
			s.data.ConsumerPort = portVal
		}
	case ProviderHostKey:
		s.data.ProviderHost = toString(value)
	case ProviderPortKey:
		if portVal, ok := value.(int); ok {
			s.data.ProviderPort = portVal
		}
	case ConsumerAppNameKey:
		s.data.CAppName = toString(value)
	case ConsumerServiceNameKey:
		s.data.CServiceName = toString(value)
	case ConsumerMethodNameKey:
		s.data.CMethodName = toString(value)
	case HttpPathKey:
		s.data.HttpPath = toString(value)
	case HttpUrlKey:
		s.data.HttpUrl = toString(value)
	case HttpMethodKey:
		s.data.HttpMethod = toString(value)
	default:
		// 其他属性存储到Tags中
		s.data.Tags[key] = value
	}
}

// toString 将值转换为字符串
func toString(value interface{}) string {
	if value == nil {
		return ""
	}
	if str, ok := value.(string); ok {
		return str
	}
	return ""
}

// SetAttributeSafe 安全设置属性（空值不覆盖已有值）
func (s *span) SetAttributeSafe(key string, value interface{}) {
	//s.mu.Lock()
	//defer s.mu.Unlock()

	if s.ended || isEmpty(value) {
		return
	}

	switch key {
	case ProtocolKey:
		if s.data.Protocol == "" {
			s.data.Protocol = toString(value)
		}
	case AppNameKey:
		if s.data.AppName == "" {
			s.data.AppName = toString(value)
		}
	case ServiceGroupKey:
		if s.data.ServiceGroup == "" {
			s.data.ServiceGroup = toString(value)
		}
	case ServiceNameKey:
		if s.data.ServiceName == "" {
			s.data.ServiceName = toString(value)
		}
	case ServiceVersionKey:
		if s.data.ServiceVersion == "" {
			s.data.ServiceVersion = toString(value)
		}
	case ConsumerHostKey:
		if s.data.ConsumerHost == "" {
			s.data.ConsumerHost = toString(value)
		}
	case ConsumerPortKey:
		if s.data.ConsumerPort == 0 {
			if portVal, ok := value.(int); ok {
				s.data.ConsumerPort = portVal
			}
		}
	case ConsumerAppNameKey:
		if s.data.CAppName == "" {
			s.data.CAppName = toString(value)
		}
	case ConsumerServiceNameKey:
		if s.data.CServiceName == "" {
			s.data.CServiceName = toString(value)
		}
	case ConsumerMethodNameKey:
		if s.data.CMethodName == "" {
			s.data.CMethodName = toString(value)
		}
	case ProviderHostKey:
		if s.data.ProviderHost == "" {
			s.data.ProviderHost = toString(value)
		}
	case ProviderPortKey:
		if s.data.ProviderPort == 0 {
			if portVal, ok := value.(int); ok {
				s.data.ProviderPort = portVal
			}
		}
	default:
		if currentVal, exists := s.data.Tags[key]; !exists || isEmpty(currentVal) {
			s.data.Tags[key] = value
		}
	}
}

// isEmpty 判断值是否为空（支持string/nil/指针类型）
func isEmpty(value interface{}) bool {
	if value == nil {
		return true
	}
	if s, ok := value.(string); ok {
		return s == ""
	}
	return false
}

// SetAttributes 批量设置属性
func (s *span) SetAttributes(attrs map[string]interface{}) {
	//s.mu.Lock()
	//defer s.mu.Unlock()

	if s.ended {
		return
	}

	if s.data.Tags == nil {
		s.data.Tags = make(map[string]interface{})
	}

	for k, v := range attrs {
		// 处理特定字段
		switch k {
		case ProtocolKey:
			s.data.Protocol = toString(v)
		case AppNameKey:
			s.data.AppName = toString(v)
		case ServiceGroupKey:
			s.data.ServiceGroup = toString(v)
		case ServiceNameKey:
			s.data.ServiceName = toString(v)
		case ServiceVersionKey:
			s.data.ServiceVersion = toString(v)
		case ConsumerHostKey:
			s.data.ConsumerHost = toString(v)
		case ConsumerPortKey:
			if portVal, ok := v.(int); ok {
				s.data.ConsumerPort = portVal
			}
		case ProviderHostKey:
			s.data.ProviderHost = toString(v)
		case ProviderPortKey:
			if portVal, ok := v.(int); ok {
				s.data.ProviderPort = portVal
			}
		case ConsumerAppNameKey:
			s.data.CAppName = toString(v)
		case ConsumerServiceNameKey:
			s.data.CServiceName = toString(v)
		case ConsumerMethodNameKey:
			s.data.CMethodName = toString(v)
		case HttpPathKey:
			s.data.HttpPath = toString(v)
		case HttpUrlKey:
			s.data.HttpUrl = toString(v)
		case HttpMethodKey:
			s.data.HttpMethod = toString(v)
		default:
			// 其他属性存储到Tags中
			s.data.Tags[k] = v
		}
	}
}

// SetStatus 设置状态
func (s *span) SetStatus(code string, success bool) {
	//s.mu.Lock()
	//defer s.mu.Unlock()

	if s.ended {
		return
	}

	s.data.Code = code
	s.data.Success = success
}

// Context 返回Span上下文
func (s *span) Context() context.Context {
	return s.ctx
}

// IsRecording 返回Span是否正在记录
func (s *span) IsRecording() bool {
	return s.recording && s.needSample()
}

// needSample 检查是否需要采样
func (s *span) needSample() bool {
	return s.xsampled != tracecontext.NotSampleFlag
}

// isSample 检查是否应该采样
//func (s *span) isSample() bool {
//	return s.sampled != tracecontext.ShouldNotSample
//}

// SpanData 返回Span的数据，实现SpanDataProvider接口
func (s *span) SpanData() model.SpanData {
	//s.mu.Lock()
	//defer s.mu.Unlock()

	data := s.data
	return data
}
