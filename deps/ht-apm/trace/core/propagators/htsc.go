package propagators

import (
	"context"
	"strings"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

const (
	TraceIdHeader             = "TraceId"
	ChainIdHeader             = "ChainId"
	XSampledHeader            = "X-Sampled"
	ConsumerHostHeader        = "ConsumerHost"
	ConsumerAppNameHeader     = "ConsumerAppName"
	ConsumerServiceNameHeader = "ConsumerServiceName"
	ConsumerMethodNameHeader  = "ConsumerMethodName"
	BaggageHeader             = "Baggage"
)

type Get func(key string) string

type KeyMather struct {
	KeyMap map[string][]string
}

func (km *KeyMather) Getter(get Get) Get {
	return func(key string) string {
		if km != nil && km.KeyMap != nil {
			maybes := km.KeyMap[key]
			for _, maybe := range maybes {
				value := get(maybe)
				if value != "" {
					return value
				}
			}
		}
		return get(key)
	}
}

type HTSCPropagator struct {
	KeyMather *KeyMather
}

type PropagatorOption func(*HTSCPropagator)

func WithTraceIDKeys(keys ...string) PropagatorOption {
	return func(p *HTSCPropagator) {
		if len(keys) > 0 {
			p.KeyMather.KeyMap[TraceIdHeader] = append(keys, p.KeyMather.KeyMap[TraceIdHeader]...)
		}
	}
}

func NewHTSCPropagator(opts ...PropagatorOption) *HTSCPropagator {
	p := &HTSCPropagator{
		KeyMather: &KeyMather{
			KeyMap: map[string][]string{
				TraceIdHeader:             {"traceId", "traceid", "traceID", "TraceId", "Traceid"},
				ChainIdHeader:             {"chainId", "chainid", "chainID", "ChainId", "Chainid"},
				XSampledHeader:            {"x-Sampled", "x-sampled", "X-sampled", "X-Sampled"},
				ConsumerAppNameHeader:     {"consumerAppName", "consumerappname", "ConsumerAppName", "Consumerappname", "cAppName", "CAppName", "cappname"},
				ConsumerHostHeader:        {"consumerHost", "consumerhost", "ConsumerHost", "Consumerhost"},
				ConsumerServiceNameHeader: {"consumerServiceName", "consumerservicename", "ConsumerServiceName", "Consumerservicename", "cServiceName", "CServiceName", "cservicename"},
				ConsumerMethodNameHeader:  {"consumerMethodName", "consumermethodname", "ConsumerMethodName", "Consumermethodname", "cMethodName", "CMethodName", "cmethodname"},
				BaggageHeader:             {"baggage", "Baggage"},
			},
		},
	}

	for _, opt := range opts {
		opt(p)
	}

	return p
}

// Inject 将追踪上下文注入到载体中
func (p *HTSCPropagator) Inject(ctx context.Context, carrier api.Carrier) {
	if carrier == nil {
		return
	}
	traceContext := tracecontext.FromContext(ctx)
	if traceContext == nil {
		return
	}

	// 注入核心字段
	if traceContext.TraceID != "" {
		carrier.Set(TraceIdHeader, traceContext.TraceID)
	}
	if traceContext.ChainID != "" {
		carrier.Set(ChainIdHeader, traceContext.ChainID)
	}
	if traceContext.XSampled != "" {
		carrier.Set(XSampledHeader, traceContext.XSampled)
	}
	if traceContext.ConsumerAppName != "" {
		carrier.Set(ConsumerAppNameHeader, traceContext.ConsumerAppName)
	}
	if traceContext.ConsumerHost != "" {
		carrier.Set(ConsumerHostHeader, traceContext.ConsumerHost)
	}
	if traceContext.ConsumerServiceName != "" {
		carrier.Set(ConsumerServiceNameHeader, traceContext.ConsumerServiceName)
	}
	if traceContext.ConsumerMethodName != "" {
		carrier.Set(ConsumerMethodNameHeader, traceContext.ConsumerMethodName)
	}

	// 注入Baggage
	if len(traceContext.Baggage) > 0 {
		var baggageItems []string
		for k, v := range traceContext.Baggage {
			baggageItems = append(baggageItems, k+"="+v)
		}
		if len(baggageItems) > 0 {
			carrier.Set(BaggageHeader, strings.Join(baggageItems, ","))
		}
	}
}

// Extract 从载体中提取追踪上下文
func (p *HTSCPropagator) Extract(ctx context.Context, carrier api.Carrier) context.Context {

	if carrier == nil {
		return ctx
	}

	get := p.KeyMather.Getter(carrier.Get)

	traceID := get(TraceIdHeader)
	if traceID == "" {
		return ctx
	}

	chainID := get(ChainIdHeader)
	if chainID == "" {
		chainID = tracecontext.RootChainID
	}

	xSampled := get(XSampledHeader)
	if xSampled == "" {
		xSampled = tracecontext.SampleFlag // 默认采样标志
	}

	// 创建追踪上下文
	traceContext := &tracecontext.TraceContext{
		TraceID:             traceID,
		ChainID:             chainID,
		XSampled:            xSampled,
		ConsumerAppName:     get(ConsumerAppNameHeader),
		ConsumerHost:        get(ConsumerHostHeader),
		ConsumerMethodName:  get(ConsumerMethodNameHeader),
		ConsumerServiceName: get(ConsumerServiceNameHeader),
		Baggage:             make(map[string]string),
	}

	// 提取Baggage
	if baggage := get(BaggageHeader); baggage != "" {
		items := strings.Split(baggage, ",")
		for _, item := range items {
			parts := strings.SplitN(item, "=", 2)
			if len(parts) == 2 {
				key := strings.TrimSpace(parts[0])
				value := strings.TrimSpace(parts[1])
				traceContext.Baggage[key] = value
			}
		}
	}

	return traceContext.WithContext(ctx)
}

// Fields 返回此传播器使用的所有键
func (p *HTSCPropagator) Fields() []string {
	return []string{
		TraceIdHeader,
		ChainIdHeader,
		XSampledHeader,
		ConsumerAppNameHeader,
		ConsumerHostHeader,
		ConsumerServiceNameHeader,
		ConsumerMethodNameHeader,
		BaggageHeader,
	}
}
