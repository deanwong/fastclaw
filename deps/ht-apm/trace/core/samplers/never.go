package samplers

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

// NewNeverSampler 返回一个从不进行采样的采样器
func NewNeverSampler() api.Sampler {
	return &neverSampler{}
}

// neverSampler 是一个从不进行采样的采样器
type neverSampler struct{}

func (s *neverSampler) ShouldSample(traceID string) api.SamplingResult {
	return api.SamplingResult{
		//Sampled:  tracecontext.ShouldNotSample,
		XSampled: tracecontext.NotSampleFlag,
	}
}

func (s *neverSampler) Description() string {
	return "NeverSampler"
}

// RatioSamplerConfig 是比率采样器的配置
type RatioSamplerConfig struct {
	// Ratio 是采样比率，范围[0.0, 1.0]
	Ratio float64
}
