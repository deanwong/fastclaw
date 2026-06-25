package tracecontext

// 采样标志常量
const (
	//ShouldSample    = "1" // 应该采样
	//ShouldNotSample = "0" // 不应该采样

	NotSampleFlag   = "0" // 不采样标志
	SampleFlag      = "1" // 采样标志
	ForceSampleFlag = "2" // 强制采样标志
)

//const (
//	ContextKey = "traceContext"
//)

const (
	LogTraceId = "traceId"
	LogChainId = "chainId"
	//LogSampled  = "sampled"
	LogXSampled = "x-Sampled"
)

const (
	RootChainID = "0"
	key         = "traceContext"
)
