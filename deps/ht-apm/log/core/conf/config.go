package conf

import (
	"time"

	"go.uber.org/zap/zapcore"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
)

// DefaultEncoderConfig 返回默认的编码器配置
var DefaultEncoderConfig = zapcore.EncoderConfig{
	TimeKey:        "ts",
	LevelKey:       "level",
	NameKey:        "logger",
	CallerKey:      "caller",
	FunctionKey:    zapcore.OmitKey,
	MessageKey:     "msg",
	StacktraceKey:  "stacktrace",
	LineEnding:     zapcore.DefaultLineEnding,
	EncodeLevel:    zapcore.LowercaseLevelEncoder,
	EncodeTime:     zapcore.RFC3339NanoTimeEncoder,
	EncodeDuration: zapcore.SecondsDurationEncoder,
	EncodeCaller:   zapcore.ShortCallerEncoder,
}

type HandlerConfig struct {
	BatchHandlerConfig
	//CollectHandlerConfig
}

// BatchHandlerConfig 定义批量处理器的配置选项
type BatchHandlerConfig struct {
	BatchQueueSize int
	Writer         api.Writer
	BatchSize      int
	BatchTimeout   time.Duration
}

//type CollectHandlerConfig struct {
//	CollectQueueSize int
//}

// KafkaWriterConfig Kafka 写入器配置
type KafkaWriterConfig struct {
	Brokers      []string
	Topic        string
	KafkaVersion string
}
