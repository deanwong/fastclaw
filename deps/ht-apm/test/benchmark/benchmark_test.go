package benchmark

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"go.uber.org/zap"

	apm "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log"
)

// 检查Kafka是否可用
func isKafkaAvailable(address string) bool {
	// 1. 创建Sarama配置
	config := sarama.NewConfig()
	config.Version = sarama.V2_8_2_0         // 指定Kafka版本
	config.Net.DialTimeout = 5 * time.Second // 设置连接超时
	config.Metadata.Retry.Max = 1            // 减少重试次数

	// 2. 拆分地址为broker列表
	brokers := strings.Split(address, ",")
	if len(brokers) == 0 {
		return false
	}

	// 3. 创建客户端（会尝试连接）
	client, err := sarama.NewClient(brokers, config)
	if err != nil {
		return false
	}
	defer client.Close()

	// 4. 验证集群元数据
	_ = client.Brokers()

	// 5. 验证主题列表（可选增强检查）
	if _, err := client.Topics(); err != nil {
		return false
	}

	return true
}

// 模拟业务逻辑
func doSomeBusiness() {
	//time.Sleep(time.Millisecond) // 模拟一个微小的业务操作
}

// 基准测试1：不使用任何日志
func BenchmarkNoLogging(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		doSomeBusiness()
	}
}

// 基准测试2：仅使用Zap日志
func BenchmarkZapOnly(b *testing.B) {
	// 创建zap logger
	config := zap.NewProductionConfig()
	config.OutputPaths = []string{"/dev/null"} // 丢弃输出
	logger, _ := config.Build()
	defer logger.Sync()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		doSomeBusiness()
		logger.Info("business operation completed",
			zap.Int("iteration", i),
			zap.String("status", "success"))
	}
}

// NoopConfigProvider 实现 ConfigProvider 接口
type NoopConfigProvider struct{}

func (p *NoopConfigProvider) GetConfig() apmcore.Config {
	return apmcore.Config{}
}

// KafkaConfigProvider 实现 ConfigProvider 接口
type KafkaConfigProvider struct{}

func (p *KafkaConfigProvider) GetConfig() apmcore.Config {
	addr := "localhost:9092"
	logTopic := "test-log"
	traceTopic := "test-trace"
	return apmcore.Config{
		ApolloEnv:         "benchmark",
		Sysno:             "test@benchmark",
		AppNo:             "test",
		AppName:           "benchmark",
		LogKafkaAddress:   &addr,
		LogKafkaTopic:     &logTopic,
		TraceKafkaAddress: &addr,
		TraceKafkaTopic:   &traceTopic,
	}
}

// 基准测试3：使用SDK的Noop模式（不发送数据）
func BenchmarkSDKNoop(b *testing.B) {
	// 配置SDK为Noop模式
	provider := &NoopConfigProvider{}
	apm.Init(provider)

	// 创建logger
	logConfig := log.NewDefaultConfig()
	enableConsole := false
	logConfig.EnableConsole = &enableConsole
	logger, err := log.NewLogger(logConfig)
	if err != nil {
		b.Fatal(err)
	}
	defer logger.Sync()

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		doSomeBusiness()
		logger.Info(ctx, "business operation completed",
			zap.Int("iteration", i),
			zap.String("status", "success"))
	}
}

// 基准测试4：使用SDK的Kafka模式（需要本地运行Kafka）
func BenchmarkSDKKafka(b *testing.B) {
	// 检查Kafka是否可用
	if !isKafkaAvailable("localhost:9092") {
		b.Skip("跳过Kafka测试：Kafka服务器在localhost:9092不可用")
	}

	// 配置SDK为Kafka模式
	provider := &KafkaConfigProvider{}
	apm.Init(provider)

	// 创建logger
	logConfig := log.NewDefaultConfig()
	enableConsole := false
	logConfig.EnableConsole = &enableConsole
	logger, err := log.NewLogger(logConfig)
	if err != nil {
		b.Fatal(err)
	}
	defer logger.Sync()

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		doSomeBusiness()
		logger.Info(ctx, "business operation completed",
			zap.Int("iteration", i),
			zap.String("status", "success"))
	}
}
