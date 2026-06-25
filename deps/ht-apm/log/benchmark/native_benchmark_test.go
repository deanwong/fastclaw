package benchmark

import (
	"testing"

	"go.uber.org/zap"
)

func BenchmarkNativeZap(b *testing.B) {
	// 创建原生 zap logger，禁用输出
	cfg := zap.NewProductionConfig()
	cfg.OutputPaths = []string{"/dev/null"}
	rawLogger, _ := cfg.Build()
	defer rawLogger.Sync()

	b.Run("NativeInfo", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rawLogger.Info("test message")
		}
	})

	b.Run("NativeInfoWithFields", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rawLogger.Info("test message", zap.String("key", "value"))
		}
	})

	b.Run("NativeWithFields", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rawLogger.With(zap.String("key", "value")).Info("test message")
		}
	})

	b.Run("NativeWithMultipleFields", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rawLogger.With(
				zap.String("key1", "value1"),
				zap.Int("key2", 2),
				zap.Bool("key3", true),
			).Info("test message")
		}
	})

	// 测试原生 Sugar Logger
	nativeSugar := rawLogger.Sugar()

	b.Run("NativeSugarInfo", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			nativeSugar.Info("test message")
		}
	})

	b.Run("NativeSugarInfow", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			nativeSugar.Infow("test message", "key", "value")
		}
	})

	b.Run("NativeSugarInfof", func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			nativeSugar.Infof("test message %s", "value")
		}
	})
}
