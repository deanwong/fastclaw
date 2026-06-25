package apmcore

// SdkConfig 定义了内部配置结构
type SdkConfig struct {
	ApolloEnv             string
	Sysno                 string
	TraceSamplePercentage int
	TraceForcedSample     string
	EnableAdaptiveLog     bool
	EnableAdaptiveTrace   bool
	LogReportLevel        string
	LogKafkaAddress       string
	LogKafkaTopic         string
	LogKafkaVersion       string
	TraceKafkaAddress     string
	TraceKafkaTopic       string
	TraceKafkaVersion     string
	KafkaBatchSize        int
	KafkaBatchTimeout     int
	AppNo                 string
	AppName               string
	UnitName              string
}

// IsValid 检查 SdkConfig 是否有效
func (c *SdkConfig) IsValid() bool {
	return c.ApolloEnv != "" &&
		c.Sysno != "" &&
		c.UnitName != "" &&
		c.AppNo != "" &&
		c.AppName != "" &&
		c.LogKafkaAddress != "" &&
		c.LogKafkaTopic != "" &&
		c.LogKafkaVersion != "" &&
		c.TraceKafkaAddress != "" &&
		c.TraceKafkaTopic != "" &&
		c.TraceKafkaVersion != ""
}

// NewTestConfig 返回用于测试的配置
func NewTestConfig() *SdkConfig {
	return &SdkConfig{
		ApolloEnv:             "sit_nj",
		Sysno:                 "apm@test",
		AppNo:                 "apm",
		AppName:               "test",
		UnitName:              "test",
		LogKafkaAddress:       "localhost:9092",
		TraceKafkaAddress:     "localhost:9092",
		LogKafkaTopic:         "test-log",
		TraceKafkaTopic:       "test-trace",
		LogKafkaVersion:       "0.10.1.1",
		TraceKafkaVersion:     "0.10.1.1",
		TraceSamplePercentage: 100,
		TraceForcedSample:     "",
		EnableAdaptiveLog:     true,
		EnableAdaptiveTrace:   true,
		LogReportLevel:        "info",
		KafkaBatchSize:        100,
		KafkaBatchTimeout:     1,
	}
}
