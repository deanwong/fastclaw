package log

import (
	"fmt"
	"sync"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/internal/log"
)

var (
	defaultLogger *Logger
	defaultSugar  *SugaredLogger
	loggerOnce    sync.Once
	loggerMu      sync.RWMutex
)

// L returns the global Logger instance
func L() *Logger {
	loggerMu.RLock()
	f := GetDefaultLogger()
	loggerMu.RUnlock()
	return f
}

// S returns the global SugaredLogger instance
func S() *SugaredLogger {
	loggerMu.RLock()
	if defaultSugar == nil {
		defaultSugar = GetDefaultLogger().Sugar()
	}
	f := defaultSugar
	loggerMu.RUnlock()
	return f
}

// ReplaceGlobals 替换全局的Logger实例
func ReplaceGlobals(logger interface{}) error {
	if logger == nil {
		return fmt.Errorf("logger cannot be nil")
	}

	loggerMu.Lock()
	defer loggerMu.Unlock()

	switch l := logger.(type) {
	case *Logger:
		defaultLogger = l
		defaultSugar = l.Sugar()
		log.InitLogger(defaultSugar.ZapSugaredLogger())

		RegisterLogFlusher(l)
	case *SugaredLogger:
		defaultSugar = l
		defaultLogger = l.Desugar()
		log.InitLogger(defaultSugar.ZapSugaredLogger())

		RegisterLogFlusher(defaultLogger)
	default:
		return fmt.Errorf("unsupported logger type: %T", logger)
	}

	return nil
}
