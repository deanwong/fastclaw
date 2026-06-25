package apmcore

import (
	"strings"
)

const (
	// Kafka Topics
	DefaultLogKafkaTopic   = "PT-MORPHLING-LOG-2.0"
	DefaultTraceKafkaTopic = "CRM-SDGP-DubboRPC-Trace-1.1.0"

	DefaultKafkaVersion = "0.10.1.1"

	// Kafka Addresses for different environments
	SitNjKafkaAddress     = "168.63.127.153:9092,168.63.127.130:9092,168.63.126.2:9092,168.63.127.76:9092,168.63.126.160:9092"
	ProdHkAwsKafkaAddress = "10.164.136.133:31712,10.164.168.132:31571,10.164.200.132:31721,10.164.136.132:32630"
	ProdHkKafkaAddress    = "10.59.143.42:9092,10.59.143.43:9092,10.59.143.77:9092"
)

// Prod environment kafka clusters
var ProdKafkaClusters = map[string]string{
	"all": "168.11.224.110:9092,168.11.225.80:9092,168.11.224.107:9092,168.9.65.49:9092,168.11.224.111:9092,168.11.224.108:9092,168.11.224.31:9092,168.9.65.137:9092,168.11.224.32:9092,168.11.224.109:9092,168.11.225.104:9092,168.11.225.93:9092,168.11.225.94:9092,168.11.225.95:9092,168.11.225.79:9092,168.9.65.50:9092,168.9.65.51:9092,168.9.65.136:9092,168.11.225.16:9092,168.11.225.17:9092,168.11.225.18:9092,168.11.224.180:9092,168.11.224.181:9092,168.11.224.182:9092,168.11.224.183:9092,168.11.224.184:9092,168.11.224.185:9092,168.11.224.186:9092,168.11.224.187:9092,168.11.224.188:9092,168.11.224.189:9092,168.11.224.190:9092,168.11.224.191:9092,168.11.224.192:9092,168.11.224.193:9092,168.11.224.194:9092,168.15.225.32:9092,168.15.224.32:9092,168.15.224.64:9092,168.15.224.65:9092,168.15.224.17:9092,168.15.224.18:9092,168.15.224.19:9092,168.15.225.33:9092,168.15.225.34:9092,168.15.225.35:9092,168.15.225.36:9092",
	"at":  "168.11.224.110:9092,168.11.225.80:9092,168.11.224.107:9092,168.9.65.49:9092,168.11.224.111:9092,168.11.224.108:9092,168.11.224.31:9092,168.9.65.137:9092,168.11.224.32:9092,168.11.224.109:9092,168.11.225.104:9092,168.11.225.93:9092,168.11.225.94:9092,168.11.225.95:9092,168.11.225.79:9092,168.9.65.50:9092,168.9.65.51:9092,168.9.65.136:9092,168.11.225.16:9092,168.11.225.17:9092,168.11.225.18:9092,168.11.224.180:9092,168.11.224.181:9092,168.11.224.182:9092,168.11.224.183:9092,168.11.224.184:9092,168.11.224.185:9092,168.11.224.186:9092,168.11.224.187:9092,168.11.224.188:9092,168.11.224.189:9092,168.11.224.190:9092,168.11.224.191:9092,168.11.224.192:9092,168.11.224.193:9092,168.11.224.194:9092",
	"js":  "168.15.225.32:9092,168.15.224.32:9092,168.15.224.64:9092,168.15.224.65:9092,168.15.224.17:9092,168.15.224.18:9092,168.15.224.19:9092,168.15.225.33:9092,168.15.225.34:9092,168.15.225.35:9092,168.15.225.36:9092",
}

// KafkaConfig 定义Kafka配置结构
type KafkaConfig struct {
	Address      string
	Topic        string
	KafkaVersion string
}

// EnvironmentConfig 定义环境配置结构
type EnvironmentConfig struct {
	LogKafka              KafkaConfig
	TraceKafka            KafkaConfig
	KafkaClusters         map[string]string
	TraceSamplePercentage int    // 追踪采样百分比
	TraceForcedSample     string // 强制采样标记
	EnableAdaptiveLog     bool   // 是否启用自适应日志
	EnableAdaptiveTrace   bool   // 是否启用自适应追踪
	LogReportLevel        string
	KafkaBatchSize        int
	KafkaBatchTimeout     int
}

// defaultConfigs 定义默认配置
var defaultConfigs = map[string]EnvironmentConfig{
	"sit_nj": {
		LogKafka: KafkaConfig{
			Address:      SitNjKafkaAddress,
			Topic:        DefaultLogKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		TraceKafka: KafkaConfig{
			Address:      SitNjKafkaAddress,
			Topic:        DefaultTraceKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		TraceSamplePercentage: 100,  // 测试环境默认100%采样
		TraceForcedSample:     "",   // 默认不强制采样
		EnableAdaptiveLog:     true, // 默认启用自适应日志
		EnableAdaptiveTrace:   true, // 默认启用自适应追踪
		LogReportLevel:        "info",
		KafkaBatchSize:        100,
		KafkaBatchTimeout:     1,
	},
	"prod_hk_aws": {
		LogKafka: KafkaConfig{
			Address:      ProdHkAwsKafkaAddress,
			Topic:        DefaultLogKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		TraceKafka: KafkaConfig{
			Address:      ProdHkAwsKafkaAddress,
			Topic:        DefaultTraceKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		TraceSamplePercentage: 100,   // 生产环境默认100%采样
		TraceForcedSample:     "",    // 默认不强制采样
		EnableAdaptiveLog:     false, // 默认不启用自适应日志
		EnableAdaptiveTrace:   false, // 默认不启用自适应追踪
		LogReportLevel:        "info",
		KafkaBatchSize:        500,
		KafkaBatchTimeout:     5,
	},
	"prod_hk": {
		LogKafka: KafkaConfig{
			Address:      ProdHkKafkaAddress,
			Topic:        DefaultLogKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		TraceKafka: KafkaConfig{
			Address:      ProdHkKafkaAddress,
			Topic:        DefaultTraceKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		TraceSamplePercentage: 100,   // 生产环境默认100%采样
		TraceForcedSample:     "",    // 默认不强制采样
		EnableAdaptiveLog:     false, // 默认不启用自适应日志
		EnableAdaptiveTrace:   false, // 默认不启用自适应追踪
		LogReportLevel:        "info",
		KafkaBatchSize:        500,
		KafkaBatchTimeout:     5,
	},
	"prod": {
		LogKafka: KafkaConfig{
			Topic:        DefaultLogKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		TraceKafka: KafkaConfig{
			Topic:        DefaultTraceKafkaTopic,
			KafkaVersion: DefaultKafkaVersion,
		},
		KafkaClusters:         ProdKafkaClusters,
		TraceSamplePercentage: 100,   // 生产环境默认100%采样
		TraceForcedSample:     "",    // 默认不强制采样
		EnableAdaptiveLog:     false, // 默认不启用自适应日志
		EnableAdaptiveTrace:   false, // 默认不启用自适应追踪
		LogReportLevel:        "info",
		KafkaBatchSize:        500,
		KafkaBatchTimeout:     5,
	},
}

// GetDefaultEnvConfig 获取指定环境的默认配置
func GetDefaultEnvConfig(env string) (EnvironmentConfig, bool) {
	config, exists := defaultConfigs[env]
	if !exists {
		return EnvironmentConfig{
			LogKafka:   KafkaConfig{},
			TraceKafka: KafkaConfig{},
		}, false
	}

	// 如果是生产环境，根据数据中心设置 Kafka 地址
	if env == "prod" {
		// 处理 DataCenter 配置
		dc := GetEnvIgnoreCase("dataCenter")
		// 如果没有设置 DataCenter，尝试自动检测
		if dc == "" {
			dc = GetDataCenter()
		}

		// 根据数据中心选择 Kafka 地址
		address := config.KafkaClusters["all"] // 默认使用所有集群
		if strings.EqualFold(dc, DataCenterAt) {
			if atAddress, ok := config.KafkaClusters["at"]; ok {
				address = atAddress
			}
		} else if strings.EqualFold(dc, DataCenterJs) {
			if jsAddress, ok := config.KafkaClusters["js"]; ok {
				address = jsAddress
			}
		}

		// 设置 Kafka 地址
		config.LogKafka.Address = address
		config.TraceKafka.Address = address
	}

	return config, true
}
