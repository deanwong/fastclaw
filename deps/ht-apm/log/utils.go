package log

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/conf"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/internal"
)

// newZapLogger 创建基础日志记录器
func newZapLogger(config *internal.Config) (*zap.Logger, error) {
	// 创建日志输出
	var cores []zapcore.Core

	// 控制台输出
	if config.EnableConsole {
		consoleEncoder := zapcore.NewConsoleEncoder(conf.DefaultEncoderConfig)
		consoleCore := zapcore.NewCore(
			consoleEncoder,
			zapcore.Lock(os.Stdout),
			getZapLevel(config.LogLevel),
		)
		cores = append(cores, consoleCore)
	}

	// 文件输出
	if config.EnableFile {
		// 确保日志目录存在
		if err := ensureLogDir(config); err != nil {
			return nil, err
		}

		fileEncoder := zapcore.NewJSONEncoder(conf.DefaultEncoderConfig)

		// 创建 lumberjack logger
		lumber := &lumberjack.Logger{
			Filename:   config.LogPath,
			MaxSize:    config.MaxSize,
			MaxBackups: config.MaxBackups,
			MaxAge:     config.MaxAge,
			Compress:   config.Compress,
		}

		// 创建带缓冲的 writer
		bufferedWriter := zapcore.BufferedWriteSyncer{
			WS:            zapcore.AddSync(lumber),
			Size:          config.BufferSize,
			FlushInterval: time.Duration(config.FlushInterval) * time.Second,
		}

		fileCore := zapcore.NewCore(
			fileEncoder,
			&bufferedWriter,
			getZapLevel(config.LogLevel),
		)
		cores = append(cores, fileCore)
	}

	// 创建基础日志记录器
	baseCore := zapcore.NewTee(cores...)
	opts := []zap.Option{
		zap.AddCaller(),
		zap.AddCallerSkip(config.CallerSkip),
		core.WrapCore(),
	}

	if config.Development {
		opts = append(opts, zap.Development())
	}

	return zap.New(baseCore, opts...), nil
}

// getZapLevel 将字符串日志级别转换为 zapcore.Level
func getZapLevel(logLevel string) zapcore.Level {
	level := strings.ToLower(logLevel)
	switch level {
	case "debug":
		return zapcore.DebugLevel
	case "info":
		return zapcore.InfoLevel
	case "warn":
		return zapcore.WarnLevel
	case "error":
		return zapcore.ErrorLevel
	case "dpanic":
		return zapcore.DPanicLevel
	case "panic":
		return zapcore.PanicLevel
	case "fatal":
		return zapcore.FatalLevel
	default:
		return zapcore.InfoLevel
	}
}

// ensureLogDir 确保日志目录存在
func ensureLogDir(config *internal.Config) error {
	if !config.EnableFile {
		return nil
	}

	// 获取日志目录
	logDir := filepath.Dir(config.LogPath)

	// 检查日志目录是否存在
	if _, err := os.Stat(logDir); os.IsNotExist(err) {
		// 创建日志目录
		if err := os.MkdirAll(logDir, 0755); err != nil {
			return err
		}
	}

	// 检查日志文件是否可写
	file, err := os.OpenFile(config.LogPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	return file.Close()
}

// isLogFileExists 检查日志文件是否存在
func isLogFileExists(config *internal.Config) bool {
	if !config.EnableFile {
		return true
	}
	_, err := os.Stat(config.LogPath)
	return !os.IsNotExist(err)
}

// createLogFile 创建日志文件
func createLogFile(config *internal.Config) error {
	if !config.EnableFile {
		return nil
	}
	return ensureLogDir(config)
}
