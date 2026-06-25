// Package benchmark 包含日志基准测试
package benchmark

import (
	"context"
	"testing"

	"go.uber.org/zap"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log"
)

func BenchmarkLogger(b *testing.B) {
	// 初始化配置管理器
	config := &apmcore.Config{
		ApolloEnv: "sit_nj",
		AppNo:     "test",
		AppName:   "benchmark-test",
		Sysno:     "test@benchmark-test",
	}
	_, err := apmcore.NewConfigManager(config)
	if err != nil {
		b.Fatal(err)
	}

	logger, _ := log.NewLogger(log.NewDefaultConfig(),
		log.WithEnableConsoleOption(false),
		log.WithEnableFileOption(true),
		//log.WithFlushIntervalOption(3),
	)

	// 创建一个带trace信息的context
	traceInfo := &tracecontext.TraceContext{
		TraceID: "test-trace-id-001",
		ChainID: "test-chain-id-001",
		//Sampled:  tracecontext.ShouldSample,
		XSampled: tracecontext.SampleFlag,
	}
	ctx := context.WithValue(context.Background(), tracecontext.Key(), traceInfo)

	b.Run("Info", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			logger.Info(ctx, "test message")
		}
	})

	b.Run("Info with field", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			logger.Info(ctx, "test message", zap.String("key", "value"))
		}
	})

	b.Run("With field", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			logger.With(zap.String("key", "value")).Info(ctx, "test message")
		}
	})

	b.Run("Info with multiple fields", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			logger.With(zap.String("key1", "value1"), zap.Int("key2", 2), zap.Bool("key3", true)).Info(ctx, "test message")
		}
	})

	sugar := logger.Sugar()

	b.Run("Sugar Info", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sugar.Info(ctx, "test message")
		}
	})

	b.Run("Sugar Infow", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sugar.Infow(ctx, "test message", "key", "value")
		}
	})

	b.Run("Sugar Infof", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sugar.Infof(ctx, "test message %s", "value")
		}
	})

	// 测试原生zap logger
	zapLogger := logger.ZapLogger()

	b.Run("Zap Info", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			zapLogger.Info("test message")
		}
	})

	b.Run("Zap Info with field", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			zapLogger.Info("test message", zap.String("key", "value"))
		}
	})

	b.Run("Zap With field", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			zapLogger.With(zap.String("key", "value")).Info("test message")
		}
	})

	b.Run("Zap With multiple fields", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			zapLogger.With(
				zap.String("key1", "value1"),
				zap.Int("key2", 2),
				zap.Bool("key3", true),
			).Info("test message")
		}
	})

	// 测试原生zap sugared logger
	zapSugar := sugar.ZapSugaredLogger()

	b.Run("Zap Sugar Info", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			zapSugar.Info("test message")
		}
	})

	b.Run("Zap Sugar Infow", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			zapSugar.Infow("test message", "key", "value")
		}
	})

	b.Run("Zap Sugar Infof", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			zapSugar.Infof("test message %s", "value")
		}
	})
}
