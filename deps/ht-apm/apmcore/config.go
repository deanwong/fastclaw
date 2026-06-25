package apmcore

// Config 定义了外部配置结构
type Config struct {
	ApolloEnv             string  `mapstructure:"apolloEnv" yaml:"apolloEnv" json:",optional"`
	Sysno                 string  `mapstructure:"sysno" yaml:"sysno" json:",optional"`
	TraceSamplePercentage *int    `mapstructure:"traceSamplePercentage" yaml:"traceSamplePercentage" json:",optional"`
	TraceForcedSample     *string `mapstructure:"traceForcedSample" yaml:"traceForcedSample" json:",optional"`
	EnableAdaptiveLog     *bool   `mapstructure:"enableAdaptiveLog" yaml:"enableAdaptiveLog" json:",optional"`
	EnableAdaptiveTrace   *bool   `mapstructure:"enableAdaptiveTrace" yaml:"enableAdaptiveTrace" json:",optional"`
	LogReportLevel        *string `mapstructure:"logReportLevel" yaml:"logReportLevel" json:",optional"`
	LogKafkaAddress       *string `mapstructure:"logKafkaAddress" yaml:"logKafkaAddress" json:",optional"`
	LogKafkaTopic         *string `mapstructure:"logKafkaTopic" yaml:"logKafkaTopic" json:",optional"`
	LogKafkaVersion       *string `mapstructure:"logKafkaVersion" yaml:"logKafkaVersion" json:",optional"`
	TraceKafkaAddress     *string `mapstructure:"traceKafkaAddress" yaml:"traceKafkaAddress" json:",optional"`
	TraceKafkaTopic       *string `mapstructure:"traceKafkaTopic" yaml:"traceKafkaTopic" json:",optional"`
	TraceKafkaVersion     *string `mapstructure:"traceKafkaVersion" yaml:"traceKafkaVersion" json:",optional"`
	KafkaBatchSize        *int    `mapstructure:"kafkaBatchSize" yaml:"kafkaBatchSize" json:",optional"`
	KafkaBatchTimeout     *int    `mapstructure:"kafkaBatchTimeout" yaml:"kafkaBatchTimeout" json:",optional"` //秒
	AppNo                 string  `mapstructure:"appNo" yaml:"appNo" json:",optional"`
	AppName               string  `mapstructure:"appName" yaml:"appName" json:",optional"`
}

// IsValid 检查 Config 是否有效
func (c *Config) IsValid() bool {
	return c.ApolloEnv != "" &&
		c.Sysno != ""
}

// ConfigProvider 是一个接口，用户可以实现该接口来提供自定义配置
type ConfigProvider interface {
	GetConfig() Config
}

// GetConfig 实现ConfigProvider接口
func (c *Config) GetConfig() Config {
	return *c
}

func GetAppNo() string {
	return defaultManager.GetAppNo()
}

func GetAppName() string {
	return defaultManager.GetAppName()
}
