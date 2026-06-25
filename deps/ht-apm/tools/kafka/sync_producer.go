package kafka

import (
	"errors"
	"fmt"
	"time"

	"github.com/IBM/sarama"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/errorx"
)

// SyncProducer 同步生产者封装
type SyncProducer struct {
	producer sarama.SyncProducer
}

// NewSyncProducer 创建同步生产者实例
func NewSyncProducer(config *ProducerConfig) (*SyncProducer, error) {
	if len(config.Brokers) == 0 {
		return nil, errorx.ErrKafkaNoBroker
	}
	kafkaVersion, err := sarama.ParseKafkaVersion(config.KafkaVersion)
	if err != nil {
		return nil, errorx.ErrKafkaInvalidVersion
	}
	// 创建同步生产者配置
	producerConfig := sarama.NewConfig()
	producerConfig.Version = kafkaVersion
	producerConfig.Producer.RequiredAcks = sarama.WaitForLocal
	// 同步模式必须双开
	producerConfig.Producer.Return.Successes = true
	producerConfig.Producer.Return.Errors = true
	// 设置网络超时，防止无法连接时阻塞
	producerConfig.Net.DialTimeout = 3 * time.Second
	producerConfig.Net.ReadTimeout = 3 * time.Second
	producerConfig.Net.WriteTimeout = 3 * time.Second
	producerConfig.Metadata.Retry.Max = 0
	producerConfig.Metadata.Timeout = 3 * time.Second
	// 创建同步生产者
	producer, err := sarama.NewSyncProducer(config.Brokers, producerConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create Kafka sync producer: %w", err)
	}
	return &SyncProducer{
		producer: producer,
	}, nil
}

// SendMessage 发送单条消息
func (sp *SyncProducer) SendMessage(msg *sarama.ProducerMessage) (partition int32, offset int64, err error) {
	partition, offset, err = sp.producer.SendMessage(msg)
	if err != nil {
		err = fmt.Errorf("failed to send message: %w", err)
	}
	return partition, offset, err
}

// SendMessages 发送多条消息
func (sp *SyncProducer) SendMessages(msgs []*sarama.ProducerMessage) error {
	err := sp.producer.SendMessages(msgs)
	if err != nil {
		if errors.Is(err, sarama.ErrMessageSizeTooLarge) {
			err = fmt.Errorf("message too large to send in batch: %w", err)
		}
		err = fmt.Errorf("batch send failed: %w", err)
	}
	return err
}

// Close 关闭生产者
func (sp *SyncProducer) Close() error {
	if err := sp.producer.Close(); err != nil {
		return fmt.Errorf("failed to close Kafka sync producer: %w", err)
	}
	return nil
}
