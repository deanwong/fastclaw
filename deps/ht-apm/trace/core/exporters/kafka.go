package exporters

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/IBM/sarama"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/tools/kafka"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/model"
)

// 确保 KafkaExporter 实现了 api.SpanExporter 接口
var _ api.SpanExporter = (*KafkaExporter)(nil)

// KafkaExporter 是一个将Span导出到Kafka的导出器
type KafkaExporter struct {
	producer     *kafka.AsyncProducer
	topic        string
	kafkaVersion string
}

// KafkaExporterOption 定义了配置KafkaExporter的函数类型
type KafkaExporterOption func(*KafkaExporter)

// WithKafkaTopic 设置Kafka主题
func WithKafkaTopic(topic string) KafkaExporterOption {
	return func(e *KafkaExporter) {
		e.topic = topic
	}
}

func WithKafkaVersion(version string) KafkaExporterOption {
	return func(e *KafkaExporter) {
		e.kafkaVersion = version
	}
}

// NewKafkaExporter 创建一个新的Kafka导出器
func NewKafkaExporter(brokers []string, options ...KafkaExporterOption) (*KafkaExporter, error) {
	exporter := &KafkaExporter{}
	// 应用选项
	for _, option := range options {
		option(exporter)
	}
	// 创建同步生产者
	producer, err := kafka.NewAsyncProducer(&kafka.ProducerConfig{
		Brokers:      brokers,
		KafkaVersion: exporter.kafkaVersion,
	})
	exporter.producer = producer
	return exporter, err
}

// ExportSpans 导出多个Span数据到Kafka
func (e *KafkaExporter) ExportSpans(ctx context.Context, spans []model.SpanData) error {
	// 准备批量消息
	messages := make([]*sarama.ProducerMessage, 0, len(spans))
	for _, span := range spans {
		spanReports := []model.SpanReport{{
			SpanData:   span,
			Attributes: &span.Attrs,
		}}
		value, err := json.Marshal(spanReports)
		if err != nil {
			continue
		}

		messages = append(messages, &sarama.ProducerMessage{
			Topic: e.topic,
			Key:   sarama.StringEncoder(span.TraceID),
			Value: sarama.ByteEncoder(value),
		})
	}

	// 批量发送
	e.producer.SendMessages(messages)
	return nil
}

// Shutdown 关闭导出器
func (e *KafkaExporter) Shutdown(ctx context.Context) error {
	if err := e.producer.Close(); err != nil {
		return fmt.Errorf("failed to close Kafka producer: %w", err)
	}
	return nil
}
