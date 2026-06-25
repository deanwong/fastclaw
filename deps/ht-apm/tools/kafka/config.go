package kafka

type ProducerConfig struct {
	Brokers      []string // Kafka broker 地址列表
	KafkaVersion string   // Kafka 版本
}
