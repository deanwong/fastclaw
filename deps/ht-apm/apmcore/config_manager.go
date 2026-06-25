package apmcore

import (
	"fmt"
	"strings"
	"sync"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/errorx"
)

// ConfigManager 是一个配置管理器
type ConfigManager struct {
	sdkConfig SdkConfig // 用于存储配置
	provider  *ValueProvider
}

var (
	defaultManager *ConfigManager
	managerOnce    sync.Once
)

// NewTestConfigManager 创建一个用于测试的配置管理器
func NewTestConfigManager() (*ConfigManager, error) {
	manager := &ConfigManager{
		provider:  NewValueProvider(nil),
		sdkConfig: *NewTestConfig(),
	}
	defaultManager = manager
	return manager, nil
}

// NewConfigManager 创建并初始化一个配置管理器
func NewConfigManager(provider ...ConfigProvider) (*ConfigManager, error) {
	var manager *ConfigManager
	var err error
	managerOnce.Do(func() {
		var config *Config
		if len(provider) > 0 && provider[0] != nil {
			c := provider[0].GetConfig()
			config = &c
		}
		manager = &ConfigManager{
			sdkConfig: SdkConfig{},
			provider:  NewValueProvider(config),
		}
		err = manager.loadConfig()
		if err == nil {
			defaultManager = manager
		}
	})
	if err != nil {
		return nil, err
	}
	return manager, nil
}

func GetConfigManager() (*ConfigManager, error) {
	if defaultManager == nil {
		return nil, errorx.ErrApmSdkNotInitialized
	}
	return defaultManager, nil
}

// loadConfig 加载配置
func (m *ConfigManager) loadConfig() error {
	// 1. 使用 ValueProvider 获取配置，它会按照优先级顺序：结构体参数 > 启动参数 > 环境变量 > 默认值
	m.sdkConfig.ApolloEnv = m.provider.GetString("ApolloEnv", "")
	if m.sdkConfig.ApolloEnv == "" {
		return fmt.Errorf("required configuration ApolloEnv is missing")
	}

	m.sdkConfig.Sysno = m.provider.GetString("Sysno", "")
	if m.sdkConfig.Sysno == "" {
		return fmt.Errorf("required configuration Sysno is missing")
	}

	m.sdkConfig.AppNo = m.provider.GetString("AppNo", "")
	m.sdkConfig.AppName = m.provider.GetString("AppName", "")

	// Sysno解析
	if app, err := ParseSysno(m.sdkConfig.Sysno); err != nil {
		return err
	} else {
		m.sdkConfig.UnitName = app.AppName
		if m.sdkConfig.AppNo == "" {
			m.sdkConfig.AppNo = app.AppNo
		}
		if m.sdkConfig.AppName == "" {
			m.sdkConfig.AppName = app.AppName
		}
	}

	if m.sdkConfig.UnitName == "" {
		return fmt.Errorf("required configuration UnitName is missing, please check sysno is like '123@test'")
	}

	// 2. 获取环境默认配置
	envConfig, _ := GetDefaultEnvConfig(m.sdkConfig.ApolloEnv)

	// Kafka配置
	m.sdkConfig.LogKafkaAddress = m.provider.GetString("LogKafkaAddress", envConfig.LogKafka.Address)
	m.sdkConfig.TraceKafkaAddress = m.provider.GetString("TraceKafkaAddress", envConfig.TraceKafka.Address)
	m.sdkConfig.LogKafkaTopic = m.provider.GetString("LogKafkaTopic", envConfig.LogKafka.Topic)
	m.sdkConfig.TraceKafkaTopic = m.provider.GetString("TraceKafkaTopic", envConfig.TraceKafka.Topic)
	m.sdkConfig.LogKafkaVersion = m.provider.GetString("LogKafkaVersion", envConfig.LogKafka.KafkaVersion)
	m.sdkConfig.TraceKafkaVersion = m.provider.GetString("TraceKafkaVersion", envConfig.TraceKafka.KafkaVersion)

	// 其他配置项
	m.sdkConfig.TraceSamplePercentage = m.provider.GetInt("TraceSamplePercentage", envConfig.TraceSamplePercentage)
	m.sdkConfig.TraceForcedSample = m.provider.GetString("TraceForcedSample", envConfig.TraceForcedSample)
	m.sdkConfig.EnableAdaptiveLog = m.provider.GetBool("EnableAdaptiveLog", envConfig.EnableAdaptiveLog)
	m.sdkConfig.EnableAdaptiveTrace = m.provider.GetBool("EnableAdaptiveTrace", envConfig.EnableAdaptiveTrace)
	m.sdkConfig.LogReportLevel = m.provider.GetString("LogReportLevel", envConfig.LogReportLevel)
	m.sdkConfig.KafkaBatchSize = m.provider.GetInt("KafkaBatchSize", envConfig.KafkaBatchSize)
	m.sdkConfig.KafkaBatchTimeout = m.provider.GetInt("KafkaBatchTimeout", envConfig.KafkaBatchTimeout)

	// 3. 最终检查配置是否有效
	if !m.sdkConfig.IsValid() {
		return fmt.Errorf("invalid configuration after loading: required fields are missing")
	}

	return nil
}

// Get 返回当前配置
func (m *ConfigManager) Get() SdkConfig {
	return m.sdkConfig
}

func (m *ConfigManager) GetAppNo() string {
	if m == nil {
		return ""
	}
	return m.sdkConfig.AppNo
}

// GetAppName 获取应用名称
func (m *ConfigManager) GetAppName() string {
	if m == nil {
		return ""
	}
	return m.sdkConfig.AppName
}

// GetSysno 获取系统编号
func (m *ConfigManager) GetSysno() string {
	if m == nil {
		return ""
	}
	return m.sdkConfig.Sysno
}

func (m *ConfigManager) GetLogReportLevel() string {
	if m == nil {
		return ""
	}
	return m.sdkConfig.LogReportLevel
}

// GetTraceSamplePercentage 获取追踪采样百分比
func (m *ConfigManager) GetTraceSamplePercentage() int {
	if m == nil {
		return 0
	}
	return m.sdkConfig.TraceSamplePercentage
}

type AppInfo struct {
	AppNo   string
	AppName string
}

// ParseSysno 解析系统编号
func ParseSysno(sysno string) (*AppInfo, error) {
	parts := strings.Split(sysno, "@")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid sysno: %s", sysno)
	}
	return &AppInfo{
		AppNo:   parts[0],
		AppName: parts[1],
	}, nil
}
