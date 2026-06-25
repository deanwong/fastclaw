package handler

import (
	"sync"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
)

type Chain[T any] struct {
	handlers []api.EntryHandler[T]
	mu       sync.RWMutex
}

// NewHandlerChain 创建一个新的处理器链
func NewHandlerChain[T any](handlers ...api.EntryHandler[T]) *Chain[T] {
	// 过滤掉nil处理器
	validHandlers := make([]api.EntryHandler[T], 0, len(handlers))
	for _, h := range handlers {
		if h != nil {
			validHandlers = append(validHandlers, h)
		}
	}

	return &Chain[T]{
		handlers: validHandlers,
	}
}

// Handle 按顺序执行链中的所有处理器
func (c *Chain[T]) Handle(item T) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	for _, entryHandler := range c.handlers {
		if err := entryHandler.Handle(item); err != nil {
			return err
		}
	}
	return nil
}

// Close 关闭链中的所有处理器
func (c *Chain[T]) Close() error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	for _, entryHandler := range c.handlers {
		if err := entryHandler.Close(); err != nil {
			return err
		}
	}
	return nil
}

// Flush 刷新链中的所有处理器
func (c *Chain[T]) Flush() error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	for _, entryHandler := range c.handlers {
		if err := entryHandler.Flush(); err != nil {
			return err
		}
	}
	return nil
}

// AddHandler 向链中添加处理器
func (c *Chain[T]) AddHandler(handler api.EntryHandler[T]) {
	if handler == nil {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.handlers = append(c.handlers, handler)
}

// RemoveHandler 从链中移除处理器（通过引用比较）
func (c *Chain[T]) RemoveHandler(handler api.EntryHandler[T]) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	for i, h := range c.handlers {
		if h == handler {
			c.handlers = append(c.handlers[:i], c.handlers[i+1:]...)
			return true
		}
	}
	return false
}
