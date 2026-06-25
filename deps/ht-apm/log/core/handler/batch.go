package handler

import (
	"fmt"
	"log"
	"sync"
	"time"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/tools"
)

// BatchHandler 是通用批处理实现
type BatchHandler[T any] struct {
	buffer       *tools.RingBuffer[T]
	batchSize    int
	batchTimeout time.Duration
	timer        *time.Timer
	processChan  chan struct{}
	shutdown     chan struct{}
	wg           sync.WaitGroup
	closeOnce    sync.Once
	writer       func([]T) error
}

// Option 是 BatchHandler 的可选配置
type Option[T any] func(*BatchHandler[T])

// 默认值
const (
	defaultQueueSize  = 20480
	defaultBatchSize  = 128
	defaultBatchDelay = 2 * time.Second
)

// WithQueueSize 设置队列大小
func WithQueueSize[T any](size int) Option[T] {
	return func(h *BatchHandler[T]) {
		if size > 0 {
			h.buffer = tools.NewRingBuffer[T](size)
		}
	}
}

// WithBatchSize 设置批处理大小
func WithBatchSize[T any](size int) Option[T] {
	return func(h *BatchHandler[T]) {
		if size > 0 {
			h.batchSize = size
		}
	}
}

// WithBatchTimeout 设置批处理超时
func WithBatchTimeout[T any](timeout time.Duration) Option[T] {
	return func(h *BatchHandler[T]) {
		if timeout > 0 {
			h.batchTimeout = timeout
		}
	}
}

// WithWriter 设置写入函数
func WithWriter[T any](writer func([]T) error) Option[T] {
	return func(h *BatchHandler[T]) {
		h.writer = writer
	}
}

// NewBatchHandler 创建新的批处理实例 (返回接口)
func NewBatchHandler[T any](opts ...Option[T]) (api.EntryHandler[T], error) {
	h := &BatchHandler[T]{
		buffer:       tools.NewRingBuffer[T](defaultQueueSize),
		batchSize:    defaultBatchSize,
		batchTimeout: defaultBatchDelay,
		writer:       nil,
	}

	// 应用 options
	for _, opt := range opts {
		opt(h)
	}

	if h.writer == nil {
		return nil, fmt.Errorf("writer is nil")
	}
	if h.timer == nil {
		h.timer = time.NewTimer(h.batchTimeout)
	}
	h.processChan = make(chan struct{}, 1)
	h.shutdown = make(chan struct{})

	h.wg.Add(1)
	go h.worker()
	return h, nil
}

// Handle 添加元素到队列
func (h *BatchHandler[T]) Handle(item T) error {
	count := h.buffer.Write(item)
	if count >= h.batchSize {
		select {
		case h.processChan <- struct{}{}:
		default:
		}
	}
	return nil
}

// Flush 手动刷新缓冲区
func (h *BatchHandler[T]) Flush() error {
	items := h.buffer.ReadAll()
	if len(items) == 0 {
		return nil
	}
	return h.writer(items)
}

// Close 关闭 handler
func (h *BatchHandler[T]) Close() error {
	var closeErr error
	h.closeOnce.Do(func() {
		close(h.shutdown)
		h.wg.Wait()
	})
	return closeErr
}

// worker 批处理循环
func (h *BatchHandler[T]) worker() {
	defer h.wg.Done()
	defer h.timer.Stop()

	for {
		select {
		case <-h.timer.C:
			h.flush(h.batchSize)
			h.timer.Reset(h.batchTimeout)
		case <-h.processChan:
			if !h.timer.Stop() {
				select {
				case <-h.timer.C:
				default:
				}
			}
			h.flush(h.batchSize)
			h.timer.Reset(h.batchTimeout)
		case <-h.shutdown:
			//_ = h.Flush()
			return
		}
	}
}

// flush 批量写入
func (h *BatchHandler[T]) flush(n int) {
	items := h.buffer.Read(n)
	if len(items) == 0 {
		return
	}
	if err := h.writer(items); err != nil {
		log.Printf("failed to write batch: %v\n", err)
	}
}
