package handler

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/model"
)

type NoopHandler[T any] struct{}

func (n *NoopHandler[T]) Handle(item T) error {
	return nil
}

func (n *NoopHandler[T]) Flush() error {
	return nil
}

func (n *NoopHandler[T]) Close() error {
	return nil
}

func NewNoopHandler() api.EntryHandler[*model.LogMessage] {
	return &NoopHandler[*model.LogMessage]{}
}
