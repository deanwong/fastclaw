package writer

import (
	"fmt"

	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/conf"
	pb "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/proto"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/tools/kafka"
)

// KafkaWriter 实现 Writer 接口，将日志发送到 Kafka
type KafkaWriter struct {
	producer *kafka.SyncProducer
	topic    string
}

// NewKafkaWriter 创建 Kafka 写入器实例
func NewKafkaWriter(config *conf.KafkaWriterConfig) (*KafkaWriter, error) {
	// 创建同步生产者
	producer, err := kafka.NewSyncProducer(&kafka.ProducerConfig{
		Brokers:      config.Brokers,
		KafkaVersion: config.KafkaVersion,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create kafka producer: %w", err)
	}
	return &KafkaWriter{
		producer: producer,
		topic:    config.Topic,
	}, nil
}

// Write 实现 Writer 接口 - 单条写入
func (kw *KafkaWriter) Write(entry *pb.Entry) error {
	// 序列化日志条目
	value, err := proto.Marshal(entry)
	if err != nil {
		return fmt.Errorf("serialize log entry failed: %w", err)
	}
	// 构造 Kafka 消息
	msg := &sarama.ProducerMessage{
		Topic: kw.topic,
		Key:   sarama.StringEncoder(*entry.TraceId),
		Value: sarama.ByteEncoder(value),
	}
	// 发送消息
	_, _, err = kw.producer.SendMessage(msg)
	if err != nil {
		return err
	}
	return nil
}

// WriteLogs 实现 Writer 接口 - 批量写入
func (kw *KafkaWriter) WriteLogs(entries []*pb.Entry) error {
	// 准备批量消息
	messages := make([]*sarama.ProducerMessage, 0, len(entries))
	for _, entry := range entries {
		value, err := proto.Marshal(entry)
		if err != nil {
			return fmt.Errorf("serialize log entry failed: %w", err)
		}
		messages = append(messages, &sarama.ProducerMessage{
			Topic: kw.topic,
			Key:   sarama.StringEncoder(*entry.TraceId),
			Value: sarama.ByteEncoder(value),
		})
	}
	// 批量发送
	err := kw.producer.SendMessages(messages)
	if err != nil {
		return err
	}
	return nil
}

// Close 实现 Writer 接口
func (kw *KafkaWriter) Close() error {
	if err := kw.producer.Close(); err != nil {
		return fmt.Errorf("failed to close kafka producer: %w", err)
	}
	return nil
}
