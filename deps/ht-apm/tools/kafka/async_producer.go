package kafka

import (
	"fmt"
	"log"
	"time"

	"github.com/IBM/sarama"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/errorx"
)

// AsyncProducer 异步生产者封装
type AsyncProducer struct {
	producer sarama.AsyncProducer
}

// NewAsyncProducer 创建异步生产者实例
func NewAsyncProducer(config *ProducerConfig) (*AsyncProducer, error) {
	if len(config.Brokers) == 0 {
		return nil, errorx.ErrKafkaNoBroker
	}
	kafkaVersion, err := sarama.ParseKafkaVersion(config.KafkaVersion)
	if err != nil {
		return nil, errorx.ErrKafkaInvalidVersion
	}

	// 创建异步生产者配置
	producerConfig := sarama.NewConfig()
	producerConfig.Version = kafkaVersion
	producerConfig.Producer.RequiredAcks = sarama.WaitForLocal
	producerConfig.Producer.Return.Successes = false
	producerConfig.Producer.Return.Errors = true
	// 设置网络超时，防止无法连接时阻塞
	producerConfig.Net.DialTimeout = 3 * time.Second
	producerConfig.Net.ReadTimeout = 3 * time.Second
	producerConfig.Net.WriteTimeout = 3 * time.Second
	producerConfig.Metadata.Retry.Max = 0
	producerConfig.Metadata.Timeout = 3 * time.Second
	// 创建异步生产者
	producer, err := sarama.NewAsyncProducer(config.Brokers, producerConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create Kafka async producer: %w", err)
	}

	ap := &AsyncProducer{
		producer: producer,
	}

	go ap.handleErrors()

	return ap, nil
}

// SendMessage 发送单条消息
func (ap *AsyncProducer) SendMessage(msg *sarama.ProducerMessage) {
	ap.producer.Input() <- msg
}

// SendMessages 发送多条消息
func (ap *AsyncProducer) SendMessages(msgs []*sarama.ProducerMessage) {
	for _, msg := range msgs {
		ap.producer.Input() <- msg
	}
}

// handleErrors 处理错误消息通道
func (ap *AsyncProducer) handleErrors() {
	for err := range ap.producer.Errors() {
		log.Printf("Failed to send Kafka message: %v\n", err)
	}
}

// Close 关闭生产者
func (ap *AsyncProducer) Close() error {
	if err := ap.producer.Close(); err != nil {
		return fmt.Errorf("failed to close Kafka async producer: %w", err)
	}
	return nil
}
