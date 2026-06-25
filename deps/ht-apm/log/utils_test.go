package log

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/internal"
)

func TestStacktraceInErrorLogs(t *testing.T) {
	// 初始化 ConfigManager
	_, err := apmcore.NewConfigManager(&testConfigProvider{
		config: apmcore.Config{
			ApolloEnv: "sit_nj",
			Sysno:     "test@test",
		},
	})
	if err != nil {
		t.Fatalf("Failed to initialize ConfigManager: %v", err)
	}

	// 创建一个buffer来捕获日志输出
	var buf bytes.Buffer

	// 创建一个自定义的WriteSyncer
	ws := zapcore.AddSync(&buf)

	// 创建测试配置
	config := &internal.Config{
		LogLevel:   "error",
		LogFormat:  "json",
		CallerSkip: 1,
		LogPath:    "logs/test.log",
	}

	// 创建encoder
	encoder := zapcore.NewJSONEncoder(zapcore.EncoderConfig{
		TimeKey:        "ts",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.EpochTimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	})

	// 创建core
	baseCore := zapcore.NewCore(encoder, ws, getZapLevel(config.LogLevel))
	wrappedCore := core.NewCore(baseCore, core.MustNewHandlerChain())

	// 创建logger
	logger := zap.New(wrappedCore,
		zap.AddCaller(),
		zap.AddCallerSkip(config.CallerSkip),
		zap.AddStacktrace(zapcore.ErrorLevel))

	// 记录一条错误日志
	logger.Error("test error message")

	// 获取日志输出
	output := buf.String()

	// 打印完整的日志输出
	fmt.Printf("Error log output:\n%s\n", output)

	// 验证日志中包含关键信息
	if !strings.Contains(output, "test error message") {
		t.Error("Log output should contain the error message")
	}
	if !strings.Contains(output, "\"stacktrace\"") {
		t.Error("Log output should contain stacktrace")
	}

	// 记录一条INFO级别的日志
	buf.Reset()
	logger.Info("test info message")

	// 获取INFO日志输出
	infoOutput := buf.String()

	// 打印INFO日志输出
	fmt.Printf("\nInfo log output:\n%s\n", infoOutput)

	// 验证INFO级别日志不包含堆栈信息
	if strings.Contains(infoOutput, "\"stacktrace\"") {
		t.Error("Info level log should not contain stacktrace")
	}
}

// testConfigProvider 用于测试的配置提供器
type testConfigProvider struct {
	config apmcore.Config
}

func (p *testConfigProvider) GetConfig() apmcore.Config {
	return p.config
}
