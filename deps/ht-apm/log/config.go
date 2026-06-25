package log

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/internal"
)

// Config 日志配置
type Config struct {
	// 日志级别
	LogLevel *string
	// 日志格式 (json/console)
	LogFormat *string
	// 是否启用控制台输出
	EnableConsole *bool
	// 是否启用文件输出
	EnableFile *bool
	// 日志文件路径
	LogPath *string
	// 日志文件最大大小（MB）
	MaxSize *int
	// 最大备份文件数
	MaxBackups *int
	// 最大保留天数
	MaxAge *int
	// 是否压缩备份文件
	Compress *bool
	// 是否为开发模式
	Development *bool
	// 日志缓冲区大小
	BufferSize *int
	// 刷新间隔（秒）
	FlushInterval *int
	// 调用栈跳过层数
	CallerSkip *int
	// 消息队列大小
	QueueSize *int
}

// ConfigProvider 配置提供器接口
type ConfigProvider interface {
	GetConfig() Config
}

// NewDefaultConfig 创建默认的日志配置实例
func NewDefaultConfig() *Config {
	defaultConfig := internal.GetDefaultConfig()
	return &Config{
		LogPath:       &defaultConfig.LogPath,
		MaxSize:       &defaultConfig.MaxSize,
		MaxBackups:    &defaultConfig.MaxBackups,
		MaxAge:        &defaultConfig.MaxAge,
		Compress:      &defaultConfig.Compress,
		LogLevel:      &defaultConfig.LogLevel,
		LogFormat:     &defaultConfig.LogFormat,
		Development:   &defaultConfig.Development,
		EnableConsole: &defaultConfig.EnableConsole,
		EnableFile:    &defaultConfig.EnableFile,
		CallerSkip:    &defaultConfig.CallerSkip,
		BufferSize:    &defaultConfig.BufferSize,
		FlushInterval: &defaultConfig.FlushInterval,
		QueueSize:     &defaultConfig.QueueSize,
	}
}

// loadConfig 根据配置提供器和默认配置加载最终配置
func loadConfig(provider ConfigProvider) *internal.Config {
	var input *Config
	if provider != nil {
		c := provider.GetConfig()
		input = &c
	}

	// 使用apmcore的ValueProvider
	valueProvider := apmcore.NewValueProvider(input,
		apmcore.WithFlagPrefix("htapmlog"),
		apmcore.WithEnvPrefix("HTAPMLOG"))

	// 创建内部配置实例
	defaultConfig := internal.GetDefaultConfig()
	return &internal.Config{
		LogPath:       valueProvider.GetString("LogPath", defaultConfig.LogPath),
		MaxSize:       valueProvider.GetInt("MaxSize", defaultConfig.MaxSize),
		MaxBackups:    valueProvider.GetInt("MaxBackups", defaultConfig.MaxBackups),
		MaxAge:        valueProvider.GetInt("MaxAge", defaultConfig.MaxAge),
		Compress:      valueProvider.GetBool("Compress", defaultConfig.Compress),
		LogLevel:      valueProvider.GetString("LogLevel", defaultConfig.LogLevel),
		LogFormat:     valueProvider.GetString("LogFormat", defaultConfig.LogFormat),
		Development:   valueProvider.GetBool("Development", defaultConfig.Development),
		EnableConsole: valueProvider.GetBool("EnableConsole", defaultConfig.EnableConsole),
		EnableFile:    valueProvider.GetBool("EnableFile", defaultConfig.EnableFile),
		CallerSkip:    valueProvider.GetInt("CallerSkip", defaultConfig.CallerSkip),
		BufferSize:    valueProvider.GetInt("BufferSize", defaultConfig.BufferSize),
		FlushInterval: valueProvider.GetInt("FlushInterval", defaultConfig.FlushInterval),
		QueueSize:     valueProvider.GetInt("QueueSize", defaultConfig.QueueSize),
	}
}

// GetConfig 实现ConfigProvider接口
func (c *Config) GetConfig() Config {
	return *c
}

// LoadConfigFromFile 从配置文件加载日志配置
func LoadConfigFromFile(configFile string) (*Config, error) {
	file, err := os.Open(configFile)
	if err != nil {
		return nil, fmt.Errorf("failed to open the configuration file: %v", err)
	}
	defer file.Close()

	configData, err := io.ReadAll(transform.NewReader(file, unicode.UTF8.NewDecoder()))
	if err != nil {
		return nil, fmt.Errorf("failed to read the configuration file content: %v", err)
	}

	var config Config
	err = json.Unmarshal(configData, &config)
	if err != nil {
		return nil, fmt.Errorf("failed to parse the configuration file: %v", err)
	}

	return &config, nil
}
