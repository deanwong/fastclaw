package log

import "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/internal"

// Option 用于在初始化Logger时自定义配置的接口
type Option func(*internal.Config)

// WithLogLevelOption 用于设置特定的日志级别
func WithLogLevelOption(level string) Option {
	return func(config *internal.Config) {
		config.LogLevel = level
	}
}

// WithLogFormatOption 用于设置特定的日志格式
func WithLogFormatOption(format string) Option {
	return func(config *internal.Config) {
		config.LogFormat = format
	}
}

// WithMaxSizeOption 用于设置日志文件的最大大小（MB）
func WithMaxSizeOption(maxSize int) Option {
	return func(config *internal.Config) {
		config.MaxSize = maxSize
	}
}

// WithDevelopmentOption 用于设置是否为开发模式
func WithDevelopmentOption(isDev bool) Option {
	return func(config *internal.Config) {
		config.Development = isDev
	}
}

// WithCompressOption 用于设置是否压缩日志文件
func WithCompressOption(compress bool) Option {
	return func(config *internal.Config) {
		config.Compress = compress
	}
}

// WithLogPathOption 用于设置日志文件路径
func WithLogPathOption(path string) Option {
	return func(config *internal.Config) {
		config.LogPath = path
	}
}

// WithMaxBackupsOption 用于设置最大备份文件数
func WithMaxBackupsOption(maxBackups int) Option {
	return func(config *internal.Config) {
		config.MaxBackups = maxBackups
	}
}

// WithMaxAgeOption 用于设置日志文件保留的最大天数
func WithMaxAgeOption(maxAge int) Option {
	return func(config *internal.Config) {
		config.MaxAge = maxAge
	}
}

// WithBufferSizeOption 用于设置日志缓冲区大小（字节）
func WithBufferSizeOption(size int) Option {
	return func(config *internal.Config) {
		config.BufferSize = size
	}
}

// WithFlushIntervalOption 用于设置刷新间隔（秒）
func WithFlushIntervalOption(interval int) Option {
	return func(config *internal.Config) {
		config.FlushInterval = interval
	}
}

// WithCallerSkipOption 用于设置调用栈跳过层数
func WithCallerSkipOption(skip int) Option {
	return func(config *internal.Config) {
		config.CallerSkip = skip
	}
}

// WithQueueSizeOption 用于设置消息队列大小
func WithQueueSizeOption(size int) Option {
	return func(config *internal.Config) {
		config.QueueSize = size
	}
}

// WithEnableConsoleOption 用于设置是否启用控制台输出
func WithEnableConsoleOption(enable bool) Option {
	return func(config *internal.Config) {
		config.EnableConsole = enable
	}
}

// WithEnableFileOption 用于设置是否启用文件输出
func WithEnableFileOption(enable bool) Option {
	return func(config *internal.Config) {
		config.EnableFile = enable
	}
}
