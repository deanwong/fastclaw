package core

import (
	"context"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

var _ api.Tracer = (*tracer)(nil)

type tracer struct {
	name       string
	processors []api.SpanProcessor
	protocol   string
	version    string
	sampler    api.Sampler
	appName    string
	systemInfo *apmcore.SystemInfo
}

func NewTracer(
	name string,
	processors []api.SpanProcessor,
	sampler api.Sampler,
	appName string,
	options ...api.TracerOption,
) api.Tracer {
	config := &api.TracerConfig{
		Version:  "1.0.0",
		Protocol: "default",
	}

	// 应用选项
	for _, option := range options {
		option(config)
	}

	return &tracer{
		name:       name,
		processors: processors,
		protocol:   config.Protocol,
		version:    config.Version,
		sampler:    sampler,
		appName:    appName,
		systemInfo: apmcore.GetSystemInfo(),
	}
}

func (t *tracer) Start(ctx context.Context, spanName string, options ...api.SpanStartOption) (context.Context, api.Span) {
	var (
		traceContext *tracecontext.TraceContext
		isConsumer   bool
		isInitial    bool
		spanKind     = api.SpanKindInternal
	)
	for _, opt := range options {
		tempSpan := &spanOptionExtractor{}
		opt(tempSpan)
		if tempSpan.kind != nil {
			spanKind = *tempSpan.kind
		}
	}

	// 从上下文中获取现有的追踪信息
	existingContext := tracecontext.FromContext(ctx)
	if spanKind == api.SpanKindConsumer {
		isConsumer = true
		if existingContext != nil {
			traceContext = tracecontext.NewChildContext(existingContext)
		}
	} else if spanKind == api.SpanKindProvider {
		isConsumer = false
		if existingContext != nil {
			traceContext = existingContext.Clone()
		}
	} else {
		// 内部Span
		isConsumer = false
		if existingContext != nil {
			traceContext = tracecontext.NewChildContext(existingContext)
		}
	}

	if traceContext == nil {
		// 创建新的追踪上下文
		traceContext = tracecontext.NewContext()
		// 应用采样决策
		result := t.sampler.ShouldSample(traceContext.TraceID)
		//traceContext.Sampled = result.Sampled
		traceContext.XSampled = result.XSampled
		isInitial = true
	}

	// 创建Span
	span := NewSpan(
		traceContext.WithContext(ctx),
		t,
		spanName,
		spanKind,
		traceContext,
		isConsumer,
		isInitial,
		t.processors,
		options...,
	)

	//更新consumer
	traceContext.ConsumerAppName = t.appName
	traceContext.ConsumerHost = t.systemInfo.LocalIP.String()
	traceContext.ConsumerServiceName = t.name
	traceContext.ConsumerMethodName = spanName

	// 创建新的上下文
	newCtx := traceContext.WithContext(ctx)

	return newCtx, span
}

type spanOptionExtractor struct {
	kind *api.SpanKind
}

func (s *spanOptionExtractor) End(options ...api.SpanEndOption) {}

func (s *spanOptionExtractor) SetName(name string) {}

func (s *spanOptionExtractor) SetAttribute(key string, value interface{}) {
	if key == "spanKind" {
		if kindValue, ok := value.(int); ok {
			kind := api.SpanKind(kindValue)
			s.kind = &kind
		}
	}
}

func (s *spanOptionExtractor) SetAttributeSafe(key string, value interface{}) {}

func (s *spanOptionExtractor) SetAttributes(attrs map[string]interface{}) {
	if kindValue, ok := attrs["spanKind"].(int); ok {
		kind := api.SpanKind(kindValue)
		s.kind = &kind
	}
}

func (s *spanOptionExtractor) SetStatus(code string, success bool) {}

func (s *spanOptionExtractor) Context() context.Context { return nil }

func (s *spanOptionExtractor) IsRecording() bool { return true }
