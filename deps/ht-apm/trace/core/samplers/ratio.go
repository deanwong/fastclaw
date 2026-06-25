package samplers

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

// NewRatioSampler 返回一个基于比率的采样器
// 参数：
// - ratio: 采样比率，范围[0.0, 1.0]
func NewRatioSampler(ratio float64) api.Sampler {
	if ratio <= 0.0 {
		return NewNeverSampler()
	}
	if ratio >= 1.0 {
		return NewAlwaysSampler()
	}
	return &ratioSampler{ratio: ratio}
}

// ratioSampler 是一个基于比率的采样器
type ratioSampler struct {
	ratio float64
}

func (s *ratioSampler) ShouldSample(traceID string) api.SamplingResult {
	// 计数有效的十六进制字符数
	hexCount := 0
	value := uint64(0)

	// 遍历 traceID 直到找到 16 个有效的十六进制字符
	for i := 0; i < len(traceID) && hexCount < 16; i++ {
		c := traceID[i]
		if c >= '0' && c <= '9' {
			value = value*16 + uint64(c-'0')
			hexCount++
		} else if c >= 'a' && c <= 'f' {
			value = value*16 + uint64(c-'a'+10)
			hexCount++
		} else if c >= 'A' && c <= 'F' {
			value = value*16 + uint64(c-'A'+10)
			hexCount++
		}
	}

	// 确保我们得到了足够的十六进制字符
	if hexCount < 16 {
		return api.SamplingResult{
			//Sampled:  tracecontext.ShouldNotSample,
			XSampled: tracecontext.NotSampleFlag,
		}
	}

	// 计算采样决定
	threshold := uint64(float64(^uint64(0)) * s.ratio)
	sampled := value < threshold

	if sampled {
		return api.SamplingResult{
			//Sampled:  tracecontext.ShouldSample,
			XSampled: tracecontext.SampleFlag,
		}
	}

	return api.SamplingResult{
		//Sampled:  tracecontext.ShouldNotSample,
		XSampled: tracecontext.NotSampleFlag,
	}
}

func (s *ratioSampler) Description() string {
	return "RatioSampler"
}
