package log_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"go.uber.org/zap"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log"
)

func init() {
	if _, err := apmcore.NewTestConfigManager(); err != nil {
		panic(err)
	}
}

// TestNewLoggerFromFile 测试FastLogger函数
func TestNewLoggerFromFile(t *testing.T) {
	// 创建一个临时的配置文件用于测试
	configFile := createTempConfigFile(t)

	// 使用默认配置初始化FastLogger
	logger, err := log.NewLoggerFromFile(configFile)
	if err != nil {
		t.Errorf("Failed to initialize fast logger: %v", err)
	}

	// 检查日志记录器是否成功初始化
	if logger == nil {
		t.Error("Logger should not be nil after initialization")
	}

	sugar := logger.Sugar()
	ctx := context.Background()

	// 测试基本日志方法
	logger.Debug(ctx, "debug message")
	logger.Info(ctx, "info message")
	logger.Warn(ctx, "warn message")
	logger.Error(ctx, "error message")

	// 测试带格式的日志方法
	sugar.Debug(ctx, "debug message with format")
	sugar.Info(ctx, "info message with format")
	sugar.Warn(ctx, "warn message with format")
	sugar.Error(ctx, "error message with format")

	// 测试使用zap.Field的方法
	logger.Debug(ctx, "debug message with fields",
		zap.String("string_key", "string_value"),
		zap.Int("int_key", 123),
		zap.Bool("bool_key", true))

	logger.Info(ctx, "info message with fields",
		zap.String("service", "test-service"),
		zap.Int("port", 8080))

	logger.Warn(ctx, "warn message with fields",
		zap.String("error_code", "404"),
		zap.String("path", "/api/test"))

	logger.Error(ctx, "error message with fields",
		zap.String("error_type", "validation"),
		zap.String("details", "invalid input"),
		zap.Int("status", 400))

	// 测试多个字段组合
	logger.Info(ctx, "complex message",
		zap.String("service", "user-service"),
		zap.Int("user_id", 12345),
		zap.String("action", "login"),
		zap.Bool("success", true),
		zap.Int64("timestamp", 1634567890))

	// 清理临时文件和可能创建的日志文件
	cleanUpFiles(configFile)
}

// TestNewLoggerFromFileWithOptions 测试FastLogger函数带自定义选项的情况
func TestNewLoggerFromFileWithOptions(t *testing.T) {
	// 创建一个临时的配置文件用于测试
	configFile := createTempConfigFile(t)

	// 使用自定义选项初始化FastLogger
	logger, err := log.NewLoggerFromFile(configFile,
		log.WithLogLevelOption("DEBUG"),
		log.WithLogFormatOption("json"),
		log.WithMaxSizeOption(200),
	)
	if err != nil {
		t.Errorf("Failed to initialize fast logger with options: %v", err)
	}

	// 检查日志记录器是否成功初始化
	if logger == nil {
		t.Error("Logger should not be nil after initialization with options")
	}

	ctx := context.Background()

	// 测试JSON格式的结构化日志
	logger.Info(ctx, "structured log message",
		zap.String("environment", "testing"),
		zap.Int("version", 1),
		zap.String("logger_type", "fast"),
		zap.Bool("json_format", true))

	// 测试嵌套结构的日志
	logger.Debug(ctx, "nested structured log",
		zap.String("request.method", "POST"),
		zap.String("request.path", "/api/v1/users"),
		zap.Int("response.status", 201),
		zap.String("response.body", "{\"id\": 1}"))

	// 清理临时文件和可能创建的日志文件
	cleanUpFiles(configFile)
}

// TestSugaredLoggerFormatting 测试SugaredLogger的格式化日志功能
func TestSugaredLoggerFormatting(t *testing.T) {
	// 创建一个临时的配置文件用于测试
	configFile := createTempConfigFile(t)
	defer cleanUpFiles(configFile)

	// 初始化日志记录器
	logger, err := log.NewLoggerFromFile(configFile)
	if err != nil {
		t.Fatalf("Failed to initialize logger: %v", err)
	}

	sugar := logger.Sugar()
	ctx := context.Background()

	// 测试基本的格式化日志（不带trace信息）
	t.Run("Basic formatting without trace", func(t *testing.T) {
		sugar.Debugf(ctx, "Debug message with value: %d", 42)
		sugar.Infof(ctx, "Info message with string: %s", "test")
		sugar.Warnf(ctx, "Warn message with float: %.2f", 3.14)
		sugar.Errorf(ctx, "Error message with multiple values: %d, %s", 404, "Not Found")
	})

	// 创建带有trace信息的上下文
	traceInfo := tracecontext.NewContext()
	ctxWithTrace := traceInfo.WithContext(ctx)

	// 测试带trace信息的格式化日志
	t.Run("Formatting with trace information", func(t *testing.T) {
		sugar.Debugf(ctxWithTrace, "Debug message with value: %d", 42)
		sugar.Infof(ctxWithTrace, "Info message with string: %s", "test")
		sugar.Warnf(ctxWithTrace, "Warn message with float: %.2f", 3.14)
		sugar.Errorf(ctxWithTrace, "Error message with multiple values: %d, %s", 404, "Not Found")
	})

	// 测试复杂格式化场景
	t.Run("Complex formatting with trace", func(t *testing.T) {
		// 测试包含JSON字符串的格式化
		jsonStr := `{"key":"value"}`
		sugar.Debugf(ctxWithTrace, "Debug with JSON: %s", jsonStr)
	})
}

// createTempConfigFile 创建一个临时的配置文件并写入默认配置内容
func createTempConfigFile(t *testing.T) string {
	// 创建临时文件
	f, err := os.CreateTemp("", "test_config.json")
	if err != nil {
		t.Fatalf("Failed to create temporary config file: %v", err)
	}

	// 写入默认配置内容
	defaultConfig := log.NewDefaultConfig()
	configData, err := json.Marshal(defaultConfig)
	if err != nil {
		t.Fatalf("Failed to marshal default config to JSON: %v", err)
	}
	_, err = f.Write(configData)
	if err != nil {
		t.Fatalf("Failed to write config data to file: %v", err)
	}

	// 关闭文件并返回文件路径
	f.Close()
	return f.Name()
}

// cleanUpFiles 清理临时文件和可能创建的日志文件
func cleanUpFiles(configFile string) {
	// 删除临时配置文件
	os.Remove(configFile)

	// 删除日志文件和目录
	os.RemoveAll("logs")
}
