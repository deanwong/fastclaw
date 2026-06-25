package samplers

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

// NewAlwaysSampler 返回一个始终进行采样的采样器
func NewAlwaysSampler() api.Sampler {
	return &alwaysSampler{}
}

// alwaysSampler 是一个始终进行采样的采样器
type alwaysSampler struct{}

func (s *alwaysSampler) ShouldSample(traceID string) api.SamplingResult {
	return api.SamplingResult{
		//Sampled:  tracecontext.ShouldSample,
		XSampled: tracecontext.SampleFlag,
	}
}

func (s *alwaysSampler) Description() string {
	return "AlwaysSampler"
}
