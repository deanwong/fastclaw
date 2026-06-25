package samplers

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

// ParentBasedSampler 是基于父采样决策的采样器
type ParentBasedSampler struct {
	root         api.Sampler
	remoteParent struct {
		sampled    api.Sampler
		notSampled api.Sampler
	}
}

// 确保 ParentBasedSampler 实现了 api.Sampler 接口
var _ api.Sampler = (*ParentBasedSampler)(nil)

// NewParentBasedSampler 创建一个基于父采样决策的采样器
func NewParentBasedSampler(root api.Sampler) *ParentBasedSampler {
	return &ParentBasedSampler{
		root: root,
		remoteParent: struct {
			sampled    api.Sampler
			notSampled api.Sampler
		}{
			sampled:    NewAlwaysSampler(),
			notSampled: NewNeverSampler(),
		},
	}
}

// WithRemoteParentSampled 设置远程父采样时的采样器
func (s *ParentBasedSampler) WithRemoteParentSampled(sampler api.Sampler) *ParentBasedSampler {
	s.remoteParent.sampled = sampler
	return s
}

// WithRemoteParentNotSampled 设置远程父不采样时的采样器
func (s *ParentBasedSampler) WithRemoteParentNotSampled(sampler api.Sampler) *ParentBasedSampler {
	s.remoteParent.notSampled = sampler
	return s
}

// ShouldSample 决定是否应该采样
func (s *ParentBasedSampler) ShouldSample(traceID string) api.SamplingResult {
	// 在实际使用中，这里需要知道当前是否有父Span以及父Span的采样决策
	// 为了简化示例，这里仅使用根采样器
	return s.root.ShouldSample(traceID)
}

// Description 返回采样器描述
func (s *ParentBasedSampler) Description() string {
	return "ParentBasedSampler{root=" + s.root.Description() + "}"
}
