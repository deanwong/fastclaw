package log

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/internal/log"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/internal"
)

// Logger 结构化的高性能日志记录器
type Logger struct {
	zapLogger *zap.Logger
}

// NewLogger 根据配置文件和可选的自定义选项初始化日志记录器
func NewLogger(provider ConfigProvider, opts ...Option) (*Logger, error) {
	// 加载配置
	finalConfig := loadConfig(provider)

	// 检查日志文件是否存在，如果不存在则创建
	if !isLogFileExists(finalConfig) {
		err := createLogFile(finalConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to create log file: %v", err)
		}
	}

	if finalConfig.Development {
		finalConfig.LogLevel = "DEBUG"
		finalConfig.LogFormat = "console"
		finalConfig.EnableConsole = true
	}

	logger, err := newLogger(finalConfig, opts...)
	if err != nil {
		return nil, err
	}

	//将应用生成的logger也设置为sdk自身打印的logger
	log.InitLogger(logger.zapLogger.Sugar())

	// 注册到全局刷新注册表
	RegisterLogFlusher(logger)

	return logger, nil
}

// NewLoggerFromFile 根据配置文件和可选的自定义选项初始化日志记录器
func NewLoggerFromFile(configFile string, opts ...Option) (*Logger, error) {
	config, err := LoadConfigFromFile(configFile)
	if err != nil {
		return nil, err
	}
	return NewLogger(config, opts...)
}

// GetDefaultLogger 获取默认的Logger实例
func GetDefaultLogger() *Logger {
	loggerOnce.Do(func() {
		finalConfig := loadConfig(NewDefaultConfig())

		// 使用默认配置初始化logger
		logger, err := newLogger(finalConfig)
		if err != nil {
			// 如果初始化失败，修改配置为只输出到控制台
			finalConfig.EnableConsole = true
			finalConfig.EnableFile = false
			logger, err = newLogger(finalConfig)
			if err != nil {
				panic(fmt.Sprintf("failed to setup default logger: %v", err))
			}
		}

		// 将应用生成的logger也设置为sdk自身打印的logger
		log.InitLogger(logger.zapLogger.Sugar())

		// 注册到全局刷新注册表
		RegisterLogFlusher(logger)

		defaultLogger = logger
	})

	return defaultLogger
}

// newLogger 创建一个新的Logger实例
func newLogger(config *internal.Config, opts ...Option) (*Logger, error) {
	for _, option := range opts {
		option(config)
	}

	baseLogger, err := newZapLogger(config)
	if err != nil {
		return nil, err
	}

	return &Logger{
		zapLogger: baseLogger,
	}, nil
}

// With 创建一个带有额外字段的Logger
func (l *Logger) With(fields ...zap.Field) *Logger {
	return &Logger{
		zapLogger: l.zapLogger.With(fields...),
	}
}

// Sugar 将Logger转换为SugaredLogger
func (l *Logger) Sugar() *SugaredLogger {
	return &SugaredLogger{
		zapSugar: l.zapLogger.Sugar(),
	}
}

// Sync 刷新缓存日志
func (l *Logger) Sync() error {
	return l.zapLogger.Sync()
}

// Debug 记录DEBUG级别日志
func (l *Logger) Debug(ctx context.Context, msg string, fields ...zap.Field) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			fields = append(fields, traceInfo.ToZapField())
		}
	}
	l.zapLogger.Debug(msg, fields...)
}

// Info 记录INFO级别日志
func (l *Logger) Info(ctx context.Context, msg string, fields ...zap.Field) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			fields = append(fields, traceInfo.ToZapField())
		}
	}
	l.zapLogger.Info(msg, fields...)
}

// Warn 记录WARN级别日志
func (l *Logger) Warn(ctx context.Context, msg string, fields ...zap.Field) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			fields = append(fields, traceInfo.ToZapField())
		}
	}
	l.zapLogger.Warn(msg, fields...)
}

// Error 记录ERROR级别日志
func (l *Logger) Error(ctx context.Context, msg string, fields ...zap.Field) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			fields = append(fields, traceInfo.ToZapField())
		}
	}
	l.zapLogger.Error(msg, fields...)
}

// DPanic 记录DPANIC级别日志
func (l *Logger) DPanic(ctx context.Context, msg string, fields ...zap.Field) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			fields = append(fields, traceInfo.ToZapField())
		}
	}
	l.zapLogger.DPanic(msg, fields...)
}

// Panic 记录PANIC级别日志
func (l *Logger) Panic(ctx context.Context, msg string, fields ...zap.Field) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			fields = append(fields, traceInfo.ToZapField())
		}
	}
	l.zapLogger.Panic(msg, fields...)
}

// Fatal 记录FATAL级别日志
func (l *Logger) Fatal(ctx context.Context, msg string, fields ...zap.Field) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			fields = append(fields, traceInfo.ToZapField())
		}
	}
	l.zapLogger.Fatal(msg, fields...)
}

// Named 返回一个带有指定名称的Logger
func (l *Logger) Named(name string) *Logger {
	return &Logger{
		zapLogger: l.zapLogger.Named(name),
	}
}

// WithOptions 返回一个带有指定选项的Logger
func (l *Logger) WithOptions(opts ...zap.Option) *Logger {
	return &Logger{
		zapLogger: l.zapLogger.WithOptions(opts...),
	}
}

// ZapLogger 返回原始的zap logger实例
func (l *Logger) ZapLogger() *zap.Logger {
	return l.zapLogger
}
