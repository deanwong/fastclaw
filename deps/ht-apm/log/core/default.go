package core

import (
	"log"
	"strings"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/errorx"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/adapter"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/conf"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/handler"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/model"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/writer"
	"go.uber.org/zap/zapcore"
)

func MustNewHandlerChain() api.EntryHandler[*model.LogMessage] {
	chain, err := NewHandlerChain()
	if err != nil {
		log.Printf("failed to create default handler chain, fallback to noop handler: %v\n", err)
		return handler.NewNoopHandler()
	}
	return chain
}

func NewHandlerChain() (api.EntryHandler[*model.LogMessage], error) {
	batch, err := NewBatchHandler()
	if err != nil {
		return nil, err
	}
	return handler.NewHandlerChain[*model.LogMessage](batch), nil
}

func NewBatchHandler() (api.EntryHandler[*model.LogMessage], error) {
	m, err := apmcore.GetConfigManager()
	if err != nil {
		return nil, err
	}
	level, err := zapcore.ParseLevel(m.GetLogReportLevel())
	if err != nil {
		return nil, errorx.ErrInvalidLogReportLevel
	}
	kafkaWriter, err := NewKafkaWriter()
	if err != nil {
		return nil, err
	}
	logAdapter := adapter.NewLogAdapter(kafkaWriter, apmcore.Ptr(m.Get()), level)

	batch, err := handler.NewBatchHandler[*model.LogMessage](
		handler.WithWriter[*model.LogMessage](logAdapter.Write),
	)
	if err != nil {
		return nil, err
	}
	return batch, nil
}

func NewKafkaWriter() (api.Writer, error) {
	m, err := apmcore.GetConfigManager()
	if err != nil {
		return nil, err
	}
	sdkConfig := m.Get()

	kafkaConfig := &conf.KafkaWriterConfig{
		Brokers:      strings.Split(sdkConfig.LogKafkaAddress, ","),
		Topic:        sdkConfig.LogKafkaTopic,
		KafkaVersion: sdkConfig.LogKafkaVersion,
	}
	return writer.NewKafkaWriter(kafkaConfig)
}
