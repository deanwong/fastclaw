package api

// SamplingResult 表示采样结果
type SamplingResult struct {
	// Sampled 指示是否应该采样
	//Sampled string

	// XSampled 是对外传递的采样标志
	XSampled string
}

// Sampler 定义了采样器的接口
type Sampler interface {
	// ShouldSample 决定是否应该对特定的Span进行采样
	// 参数：
	// - traceID: 追踪ID
	// 返回值：
	// - 采样结果
	ShouldSample(traceID string) SamplingResult

	// Description 返回采样器的描述信息
	// 返回值：
	// - 采样器描述
	Description() string
}
