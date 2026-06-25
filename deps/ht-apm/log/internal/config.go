package internal

import (
	"sync"
)

var (
	defaultConfig *Config
	configOnce    sync.Once
)

// Config 日志配置
type Config struct {
	// 日志级别
	LogLevel string
	// 日志格式 (json/console)
	LogFormat string
	// 是否启用控制台输出
	EnableConsole bool
	// 是否启用文件输出
	EnableFile bool
	// 日志文件路径
	LogPath string
	// 日志文件最大大小（MB）
	MaxSize int
	// 最大备份文件数
	MaxBackups int
	// 最大保留天数
	MaxAge int
	// 是否压缩备份文件
	Compress bool
	// 是否为开发模式
	Development bool
	// 日志缓冲区大小
	BufferSize int
	// 刷新间隔（秒）
	FlushInterval int
	// 调用栈跳过层数
	CallerSkip int
	// 消息队列大小
	QueueSize int
}

// GetDefaultConfig 获取默认配置单例
func GetDefaultConfig() *Config {
	configOnce.Do(func() {
		defaultConfig = &Config{
			LogLevel:      "info",
			LogFormat:     "json",
			EnableConsole: true,
			EnableFile:    true,
			LogPath:       "logs/app.log",
			MaxSize:       100,
			MaxBackups:    15,
			MaxAge:        15,
			Compress:      true,
			Development:   false,
			BufferSize:    256 * 1024,
			FlushInterval: 5,
			CallerSkip:    1,
			QueueSize:     20000,
		}
	})
	return defaultConfig
}
