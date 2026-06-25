package apmcore

import (
	"os"
	"strings"
	"sync"
	"testing"
)

// resetConfigManager 重置配置管理器单例，仅用于测试
func resetConfigManager() {
	defaultManager = nil
	managerOnce = sync.Once{}
}

func init() {
	// 为测试环境添加默认配置
	defaultConfigs["testEnv"] = EnvironmentConfig{
		LogKafka: KafkaConfig{
			Address:      "test-kafka:9092",
			Topic:        "test-log-topic",
			KafkaVersion: "0.10.1.1",
		},
		TraceKafka: KafkaConfig{
			Address:      "test-kafka:9092",
			Topic:        "test-trace-topic",
			KafkaVersion: "0.10.1.1",
		},
		TraceSamplePercentage: 100,
		EnableAdaptiveLog:     true,
		EnableAdaptiveTrace:   true,
		TraceForcedSample:     "",
	}
	defaultConfigs["envTestEnv"] = defaultConfigs["testEnv"]
}

func TestConfigManagerWithArgs(t *testing.T) {
	// 重置配置管理器
	resetConfigManager()

	// 保存原始命令行参数和环境变量
	originalArgs := os.Args
	defer func() { os.Args = originalArgs }()

	// 设置命令行参数
	os.Args = []string{
		"cmd",
		"--htapm-apollo-env=testEnv",
		//"appNo=123",
		//"appName=AppName",
		"--htapm-sysno=123@AppName",
		"--htapm-trace-sample-percentage=50",
		"--htapm-enable-adaptive-log=true",
		"--htapm-enable-adaptive-trace=false",
	}

	// 清除环境变量
	os.Clearenv()

	// 创建新的配置管理器
	configManager, err := NewConfigManager()
	if err != nil {
		t.Errorf("Failed to create configuration manager: %v", err)
		return
	}

	config := configManager.Get()

	// 验证配置值
	if config.ApolloEnv != "testEnv" {
		t.Errorf("Expected ApolloEnv to be 'testEnv', got '%s'", config.ApolloEnv)
	}

	if config.Sysno != "123@AppName" {
		t.Errorf("Expected Sysno to be '123@AppName', got '%s'", config.Sysno)
	}

	if config.AppNo != "123" {
		t.Errorf("Expected AppNo to be '123', got '%s'", config.AppNo)
	}

	if config.AppName != "AppName" {
		t.Errorf("Expected AppName to be 'AppName', got '%s'", config.AppName)
	}

	if config.TraceSamplePercentage != 50 {
		t.Errorf("Expected TraceSamplePercentage to be 50, got %d", config.TraceSamplePercentage)
	}

	if !config.EnableAdaptiveLog {
		t.Errorf("Expected EnableAdaptiveLog to be true, got %v", config.EnableAdaptiveLog)
	}

	if config.EnableAdaptiveTrace {
		t.Errorf("Expected EnableAdaptiveTrace to be false, got %v", config.EnableAdaptiveTrace)
	}
}

func TestConfigManagerWithEnv(t *testing.T) {
	// 重置配置管理器
	resetConfigManager()

	// 保存原始命令行参数和环境变量
	originalArgs := os.Args
	originalEnv := os.Environ()
	defer func() {
		os.Args = originalArgs
		os.Clearenv()
		for _, env := range originalEnv {
			pair := strings.SplitN(env, "=", 2)
			os.Setenv(pair[0], pair[1])
		}
	}()

	// 清除命令行参数
	os.Args = []string{"cmd"}

	// 清除并设置环境变量
	os.Clearenv()
	os.Setenv("HTAPM_APOLLO_ENV", "envTestEnv")
	//os.Setenv("HTAPM_APP_NO", "456")
	//os.Setenv("HTAPM_APP_NAME", "EnvAppName")
	os.Setenv("HTAPM_SYSNO", "456@EnvAppName")
	os.Setenv("HTAPM_TRACE_SAMPLE_PERCENTAGE", "75")
	os.Setenv("HTAPM_ENABLE_ADAPTIVE_LOG", "false")
	os.Setenv("HTAPM_ENABLE_ADAPTIVE_TRACE", "true")

	// 创建新的配置管理器
	configManager, err := NewConfigManager()
	if err != nil {
		t.Errorf("Failed to create configuration manager: %v", err)
		return
	}

	config := configManager.Get()

	// 验证配置值
	if config.ApolloEnv != "envTestEnv" {
		t.Errorf("Expected ApolloEnv to be 'envTestEnv', got '%s'", config.ApolloEnv)
	}

	if config.Sysno != "456@EnvAppName" {
		t.Errorf("Expected Sysno to be '456@EnvAppName', got '%s'", config.Sysno)
	}

	if config.AppNo != "456" {
		t.Errorf("Expected AppNo to be '456', got '%s'", config.AppNo)
	}

	if config.AppName != "EnvAppName" {
		t.Errorf("Expected AppName to be 'EnvAppName', got '%s'", config.AppName)
	}

	if config.TraceSamplePercentage != 75 {
		t.Errorf("Expected TraceSamplePercentage to be 75, got %d", config.TraceSamplePercentage)
	}

	if config.EnableAdaptiveLog {
		t.Errorf("Expected EnableAdaptiveLog to be false, got %v", config.EnableAdaptiveLog)
	}

	if !config.EnableAdaptiveTrace {
		t.Errorf("Expected EnableAdaptiveTrace to be true, got %v", config.EnableAdaptiveTrace)
	}
}

func TestConfigManagerWithArgsAndEnv(t *testing.T) {
	// 重置配置管理器
	resetConfigManager()

	// 保存原始命令行参数和环境变量
	originalArgs := os.Args
	originalEnv := os.Environ()
	defer func() {
		os.Args = originalArgs
		os.Clearenv()
		for _, env := range originalEnv {
			pair := strings.SplitN(env, "=", 2)
			os.Setenv(pair[0], pair[1])
		}
	}()

	// 设置命令行参数（优先级高）
	os.Args = []string{
		"cmd",
		"--htapm-apollo-env=testEnv",
		//"appNo=123",
		//"appName=AppName",
		"--htapm-sysno=123@AppName",
		"--htapm-trace-sample-percentage=75",
		"--htapm-enable-adaptive-log=true",
		"--htapm-enable-adaptive-trace=false",
	}

	// 清除并设置环境变量（优先级低）
	os.Clearenv()
	os.Setenv("HTAPM_APOLLO_ENV", "envTestEnv")
	//os.Setenv("HTAPM_APP_NO", "456")
	//os.Setenv("HTAPM_APP_NAME", "EnvAppName")
	os.Setenv("HTAPM_SYSNO", "456@EnvAppName")
	os.Setenv("HTAPM_TRACE_SAMPLE_PERCENTAGE", "50")
	os.Setenv("HTAPM_ENABLE_ADAPTIVE_LOG", "false")
	os.Setenv("HTAPM_ENABLE_ADAPTIVE_TRACE", "true")

	// 创建新的配置管理器
	configManager, err := NewConfigManager()
	if err != nil {
		t.Errorf("Failed to create configuration manager: %v", err)
		return
	}

	config := configManager.Get()

	// 验证配置值（应该使用命令行参数的值）
	if config.ApolloEnv != "testEnv" {
		t.Errorf("Expected ApolloEnv to be 'testEnv', got '%s'", config.ApolloEnv)
	}

	if config.Sysno != "123@AppName" {
		t.Errorf("Expected Sysno to be '123@AppName', got '%s'", config.Sysno)
	}

	if config.AppNo != "123" {
		t.Errorf("Expected AppNo to be '123', got '%s'", config.AppNo)
	}

	if config.AppName != "AppName" {
		t.Errorf("Expected AppName to be 'AppName', got '%s'", config.AppName)
	}

	if config.TraceSamplePercentage != 75 {
		t.Errorf("Expected TraceSamplePercentage to be 75, got %d", config.TraceSamplePercentage)
	}

	if !config.EnableAdaptiveLog {
		t.Errorf("Expected EnableAdaptiveLog to be true, got %v", config.EnableAdaptiveLog)
	}

	if config.EnableAdaptiveTrace {
		t.Errorf("Expected EnableAdaptiveTrace to be false, got %v", config.EnableAdaptiveTrace)
	}
}

// testConfigProvider 是一个用于测试的配置提供者
type testConfigProvider struct {
	config Config
}

func (p *testConfigProvider) GetConfig() Config {
	return p.config
}

func TestConfigManagerWithProvider(t *testing.T) {
	// 重置配置管理器
	resetConfigManager()

	// 设置必需的命令行参数
	originalArgs := os.Args
	defer func() { os.Args = originalArgs }()
	os.Args = []string{
		"cmd",
		"--htapm-apollo-env=testEnv",
		//"appNo=789",
		//"appName=ProviderApp",
		"--htapm-sysno=789@ProviderApp",
	}

	// 创建一个带有初始配置的提供者
	provider := &testConfigProvider{
		config: Config{
			ApolloEnv: "testEnv",
			AppNo:     "789",
			AppName:   "ProviderApp",
			Sysno:     "789@ProviderApp",
		},
	}

	// 创建新的配置管理器
	configManager, err := NewConfigManager(provider)
	if err != nil {
		t.Errorf("Failed to create configuration manager: %v", err)
		return
	}

	config := configManager.Get()

	// 验证配置值
	if config.ApolloEnv != "testEnv" {
		t.Errorf("Expected ApolloEnv to be 'testEnv', got '%s'", config.ApolloEnv)
	}

	if config.Sysno != "789@ProviderApp" {
		t.Errorf("Expected Sysno to be '789@ProviderApp', got '%s'", config.Sysno)
	}

	if config.AppNo != "789" {
		t.Errorf("Expected AppNo to be '789', got '%s'", config.AppNo)
	}

	if config.AppName != "ProviderApp" {
		t.Errorf("Expected AppName to be 'ProviderApp', got '%s'", config.AppName)
	}
}

func TestGet(t *testing.T) {
	appName := GetAppName()
	t.Log(appName)
}
