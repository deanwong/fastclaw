package log

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/internal"
)

// TestLoadConfig_WithPartialConfig 测试部分配置的情况
func TestLoadConfig_WithPartialConfig(t *testing.T) {
	logPath := "logs/custom.log"
	maxSize := 100

	// 创建一个只设置了部分字段的配置
	partialConfig := &Config{
		LogPath: &logPath,
		MaxSize: &maxSize,
		// 其他字段为nil，表示未设置
	}

	// 加载配置
	config := loadConfig(partialConfig)

	// 验证自定义的值被正确保留
	assert.Equal(t, "logs/custom.log", config.LogPath)
	assert.Equal(t, 100, config.MaxSize)

	// 验证未指定的字段使用了默认值
	defaultConfig := internal.GetDefaultConfig()
	assert.Equal(t, defaultConfig.MaxBackups, config.MaxBackups)
	assert.Equal(t, defaultConfig.MaxAge, config.MaxAge)
	assert.Equal(t, defaultConfig.Compress, config.Compress)
	assert.Equal(t, defaultConfig.LogLevel, config.LogLevel)
	assert.Equal(t, defaultConfig.LogFormat, config.LogFormat)
	assert.Equal(t, defaultConfig.Development, config.Development)
	assert.Equal(t, defaultConfig.EnableConsole, config.EnableConsole)
	assert.Equal(t, defaultConfig.CallerSkip, config.CallerSkip)
	assert.Equal(t, defaultConfig.BufferSize, config.BufferSize)
	assert.Equal(t, defaultConfig.FlushInterval, config.FlushInterval)
}

// TestLoadConfig_WithNilProvider 测试无配置提供器的情况
func TestLoadConfig_WithNilProvider(t *testing.T) {
	// 加载配置，不提供任何自定义配置
	config := loadConfig(nil)

	// 验证所有字段都使用了默认值
	defaultConfig := internal.GetDefaultConfig()
	assert.Equal(t, defaultConfig.LogPath, config.LogPath)
	assert.Equal(t, defaultConfig.MaxSize, config.MaxSize)
	assert.Equal(t, defaultConfig.MaxBackups, config.MaxBackups)
	assert.Equal(t, defaultConfig.MaxAge, config.MaxAge)
	assert.Equal(t, defaultConfig.Compress, config.Compress)
	assert.Equal(t, defaultConfig.LogLevel, config.LogLevel)
	assert.Equal(t, defaultConfig.LogFormat, config.LogFormat)
	assert.Equal(t, defaultConfig.Development, config.Development)
	assert.Equal(t, defaultConfig.EnableConsole, config.EnableConsole)
	assert.Equal(t, defaultConfig.CallerSkip, config.CallerSkip)
	assert.Equal(t, defaultConfig.BufferSize, config.BufferSize)
	assert.Equal(t, defaultConfig.FlushInterval, config.FlushInterval)
}

// CustomConfigProvider 用于测试的自定义配置提供器
type CustomConfigProvider struct {
	config Config
}

func (c *CustomConfigProvider) GetConfig() Config {
	return c.config
}

// TestLoadConfig_WithCustomProvider 测试自定义配置提供器的情况
func TestLoadConfig_WithCustomProvider(t *testing.T) {
	logPath := "custom_logs/provider.log"
	maxSize := 500
	logLevel := "DEBUG"
	enableConsole := true

	// 创建一个自定义配置提供器，只设置部分字段
	provider := &CustomConfigProvider{
		config: Config{
			LogPath:       &logPath,
			MaxSize:       &maxSize,
			LogLevel:      &logLevel,
			EnableConsole: &enableConsole,
		},
	}

	// 加载配置
	config := loadConfig(provider)

	// 验证自定义的值被正确保留
	assert.Equal(t, "custom_logs/provider.log", config.LogPath)
	assert.Equal(t, 500, config.MaxSize)
	assert.Equal(t, "DEBUG", config.LogLevel)
	assert.Equal(t, true, config.EnableConsole)

	// 验证未指定的字段使用了默认值
	defaultConfig := internal.GetDefaultConfig()
	assert.Equal(t, defaultConfig.MaxBackups, config.MaxBackups)
	assert.Equal(t, defaultConfig.MaxAge, config.MaxAge)
	assert.Equal(t, defaultConfig.Compress, config.Compress)
	assert.Equal(t, defaultConfig.LogFormat, config.LogFormat)
	assert.Equal(t, defaultConfig.Development, config.Development)
	assert.Equal(t, defaultConfig.CallerSkip, config.CallerSkip)
	assert.Equal(t, defaultConfig.BufferSize, config.BufferSize)
	assert.Equal(t, defaultConfig.FlushInterval, config.FlushInterval)
}
