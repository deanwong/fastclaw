package errorx

import "errors"

var (
	ErrApmSdkNotInitialized  = errors.New("apm sdk is not initialized yet")
	ErrKafkaNoBroker         = errors.New("at least one Kafka broker is required")
	ErrKafkaInvalidVersion   = errors.New("invalid Kafka Version")
	ErrInvalidLogReportLevel = errors.New("invalid log report level")
)
