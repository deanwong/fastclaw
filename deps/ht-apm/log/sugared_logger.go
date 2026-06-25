package log

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
)

// SugaredLogger 易用的日志记录器
type SugaredLogger struct {
	zapSugar *zap.SugaredLogger
}

// Desugar 将SugaredLogger转换回Logger
func (l *SugaredLogger) Desugar() *Logger {
	return &Logger{
		zapLogger: l.zapSugar.Desugar(),
	}
}

// Sync 刷新缓存日志
func (l *SugaredLogger) Sync() error {
	return l.zapSugar.Sync()
}

// ZapSugaredLogger 返回原始的zap SugaredLogger实例
func (l *SugaredLogger) ZapSugaredLogger() *zap.SugaredLogger {
	return l.zapSugar
}

// Debug 记录DEBUG级别日志
func (l *SugaredLogger) Debug(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Debug(args...)
}

// Info 记录INFO级别日志
func (l *SugaredLogger) Info(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Info(args...)
}

// Warn 记录WARN级别日志
func (l *SugaredLogger) Warn(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Warn(args...)
}

// Error 记录ERROR级别日志
func (l *SugaredLogger) Error(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Error(args...)
}

// DPanic 记录DPANIC级别日志
func (l *SugaredLogger) DPanic(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.DPanic(args...)
}

// Panic 记录PANIC级别日志
func (l *SugaredLogger) Panic(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Panic(args...)
}

// Fatal 记录FATAL级别日志
func (l *SugaredLogger) Fatal(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Fatal(args...)
}

// Debugf 记录DEBUG级别格式化日志
func (l *SugaredLogger) Debugf(ctx context.Context, template string, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			l.zapSugar.Debugw(fmt.Sprintf(template, args...), traceInfo.ToZapField())
			return
		}
	}
	l.zapSugar.Debugf(template, args...)
}

// Infof 记录INFO级别格式化日志
func (l *SugaredLogger) Infof(ctx context.Context, template string, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			l.zapSugar.Infow(fmt.Sprintf(template, args...), traceInfo.ToZapField())
			return
		}
	}
	l.zapSugar.Infof(template, args...)
}

// Warnf 记录WARN级别格式化日志
func (l *SugaredLogger) Warnf(ctx context.Context, template string, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			l.zapSugar.Warnw(fmt.Sprintf(template, args...), traceInfo.ToZapField())
			return
		}
	}
	l.zapSugar.Warnf(template, args...)
}

// Errorf 记录ERROR级别格式化日志
func (l *SugaredLogger) Errorf(ctx context.Context, template string, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			l.zapSugar.Errorw(fmt.Sprintf(template, args...), traceInfo.ToZapField())
			return
		}
	}
	l.zapSugar.Errorf(template, args...)
}

// DPanicf 记录DPANIC级别格式化日志
func (l *SugaredLogger) DPanicf(ctx context.Context, template string, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			l.zapSugar.DPanicw(fmt.Sprintf(template, args...), traceInfo.ToZapField())
			return
		}
	}
	l.zapSugar.DPanicf(template, args...)
}

// Panicf 记录PANIC级别格式化日志
func (l *SugaredLogger) Panicf(ctx context.Context, template string, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			l.zapSugar.Panicw(fmt.Sprintf(template, args...), traceInfo.ToZapField())
			return
		}
	}
	l.zapSugar.Panicf(template, args...)
}

// Fatalf 记录FATAL级别格式化日志
func (l *SugaredLogger) Fatalf(ctx context.Context, template string, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			l.zapSugar.Fatalw(fmt.Sprintf(template, args...), traceInfo.ToZapField())
			return
		}
	}
	l.zapSugar.Fatalf(template, args...)
}

// Debugw 记录DEBUG级别带键值对的日志
func (l *SugaredLogger) Debugw(ctx context.Context, msg string, keysAndValues ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			keysAndValues = append(keysAndValues, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Debugw(msg, keysAndValues...)
}

// Infow 记录INFO级别带键值对的日志
func (l *SugaredLogger) Infow(ctx context.Context, msg string, keysAndValues ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			keysAndValues = append(keysAndValues, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Infow(msg, keysAndValues...)
}

// Warnw 记录WARN级别带键值对的日志
func (l *SugaredLogger) Warnw(ctx context.Context, msg string, keysAndValues ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			keysAndValues = append(keysAndValues, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Warnw(msg, keysAndValues...)
}

// Errorw 记录ERROR级别带键值对的日志
func (l *SugaredLogger) Errorw(ctx context.Context, msg string, keysAndValues ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			keysAndValues = append(keysAndValues, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Errorw(msg, keysAndValues...)
}

// DPanicw 记录DPANIC级别带键值对的日志
func (l *SugaredLogger) DPanicw(ctx context.Context, msg string, keysAndValues ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			keysAndValues = append(keysAndValues, traceInfo.ToZapField())
		}
	}
	l.zapSugar.DPanicw(msg, keysAndValues...)
}

// Panicw 记录PANIC级别带键值对的日志
func (l *SugaredLogger) Panicw(ctx context.Context, msg string, keysAndValues ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			keysAndValues = append(keysAndValues, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Panicw(msg, keysAndValues...)
}

// Fatalw 记录FATAL级别带键值对的日志
func (l *SugaredLogger) Fatalw(ctx context.Context, msg string, keysAndValues ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			keysAndValues = append(keysAndValues, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Fatalw(msg, keysAndValues...)
}

// Debugln 记录DEBUG级别带换行的日志
func (l *SugaredLogger) Debugln(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Debugln(args...)
}

// Infoln 记录INFO级别带换行的日志
func (l *SugaredLogger) Infoln(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Infoln(args...)
}

// Warnln 记录WARN级别带换行的日志
func (l *SugaredLogger) Warnln(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Warnln(args...)
}

// Errorln 记录ERROR级别带换行的日志
func (l *SugaredLogger) Errorln(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Errorln(args...)
}

// DPanicln 记录DPANIC级别带换行的日志
func (l *SugaredLogger) DPanicln(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.DPanicln(args...)
}

// Panicln 记录PANIC级别带换行的日志
func (l *SugaredLogger) Panicln(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Panicln(args...)
}

// Fatalln 记录FATAL级别带换行的日志
func (l *SugaredLogger) Fatalln(ctx context.Context, args ...interface{}) {
	if ctx != nil {
		if traceInfo := tracecontext.FromContext(ctx); traceInfo != nil {
			args = append(args, traceInfo.ToZapField())
		}
	}
	l.zapSugar.Fatalln(args...)
}
