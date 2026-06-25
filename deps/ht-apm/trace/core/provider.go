package core

import (
	"context"
	"sync"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core/samplers"
)

// 确保 provider 实现了 api.Provider 接口
var _ api.Provider = (*provider)(nil)

// provider 实现了 api.Provider 接口
type provider struct {
	mu         sync.Mutex
	tracers    map[string]api.Tracer
	processors []api.SpanProcessor
	sampler    api.Sampler
	appName    string
}

// NewProvider 创建一个新的TracerProvider
func NewProvider(options ...api.ProviderOption) api.Provider {
	config := &api.ProviderConfig{
		AppName:         "unknown-app",
		Sampler:         samplers.NewAlwaysSampler(),
		Processors:      []api.SpanProcessor{},
		PropagationType: "default",
	}

	// 应用选项
	for _, option := range options {
		option(config)
	}

	return &provider{
		tracers:    make(map[string]api.Tracer),
		processors: config.Processors,
		sampler:    config.Sampler,
		appName:    config.AppName,
	}
}

// Tracer 获取或创建一个Tracer
func (p *provider) Tracer(name string, options ...api.TracerOption) api.Tracer {
	p.mu.Lock()
	defer p.mu.Unlock()

	// 检查是否已经存在该名称的Tracer
	if t, ok := p.tracers[name]; ok {
		return t
	}

	// 创建新的Tracer，传入propagator
	t := NewTracer(name, p.processors, p.sampler, p.appName, options...)
	p.tracers[name] = t

	return t
}

// Shutdown 关闭TracerProvider及其所有资源
func (p *provider) Shutdown(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var lastError error

	// 关闭所有处理器
	for _, processor := range p.processors {
		if err := processor.Shutdown(ctx); err != nil {
			lastError = err
		}
	}

	// 清空Tracer列表
	p.tracers = make(map[string]api.Tracer)

	return lastError
}

// RegisterSpanProcessor 注册一个Span处理器
func (p *provider) RegisterSpanProcessor(processor api.SpanProcessor) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.processors = append(p.processors, processor)
}

// ForceFlush 强制刷新所有处理器
func (p *provider) ForceFlush(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var lastError error

	// 强制刷新所有处理器
	for _, processor := range p.processors {
		if err := processor.ForceFlush(ctx); err != nil {
			lastError = err
		}
	}

	return lastError
}
