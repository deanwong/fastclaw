package model

type Attrs struct {

	// AppName 是应用名称
	AppName string `json:"appName"`

	// ConsumerHost 是消费者主机
	ConsumerHost string `json:"consumerHost"`

	// ConsumerPort 是消费者端口
	ConsumerPort int `json:"consumerPort"`

	// ProviderHost 是提供者主机
	ProviderHost string `json:"providerHost"`

	// ProviderPort 是提供者端口
	ProviderPort int `json:"providerPort"`

	// Initial 标识是否是起始节点
	Initial bool `json:"initial"`

	// ServiceName 是服务名称
	ServiceName string `json:"serviceName"`

	// MethodName 是方法名称
	MethodName string `json:"methodName"`

	// StartTime 是开始时间戳(毫秒)
	StartTime int64 `json:"startTime"`

	// EndTime 是结束时间戳(毫秒)
	EndTime int64 `json:"endTime"`

	// Success 标识是否成功
	Success bool `json:"success"`

	// ConsumerSide 标识是否是消费者端
	ConsumerSide bool `json:"consumerSide"`

	// Protocol 是通信协议
	Protocol string `json:"protocol"`

	// ServiceGroup 是服务分组
	ServiceGroup string `json:"serviceGroup,omitempty"`

	// ServiceVersion 是服务版本
	ServiceVersion string `json:"serviceVersion,omitempty"`

	Code string `json:"code,omitempty"`

	XSampled string `json:"xSampled"`

	CAppName string `json:"cAppName,omitempty"`

	CServiceName string `json:"cServiceName,omitempty"`

	CMethodName string `json:"cMethodName,omitempty"`

	HttpPath string `json:"httpPath,omitempty"`

	HttpMethod string `json:"httpMethod,omitempty"`

	HttpUrl string `json:"httpUrl,omitempty"`
}
