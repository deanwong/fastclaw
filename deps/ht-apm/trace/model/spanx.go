package model

type SpanX struct {

	// TraceID 是整个调用链的唯一标识
	TraceID string `json:"traceId"`

	// ChainID 是调用链中的位置标识，用于确定调用层次
	ChainID string `json:"chainId"`

	Tags map[string]interface{} `json:"tags,omitempty"`

	MessageTypeString string `json:"messageTypeString,omitempty"`

	PSdkCode int `json:"pSdkCode,omitempty"`

	CSdkCode int `json:"cSdkCode,omitempty"`

	PSdkVersion string `json:"pSdkVersion,omitempty"`

	CSdkVersion string `json:"cSdkVersion,omitempty"`

	//event
	//links
}
