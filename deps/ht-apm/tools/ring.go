package tools

import "sync"

// RingBuffer 是一个固定大小的环形缓冲区
type RingBuffer[T any] struct {
	buf   []T
	size  int // 缓冲区大小
	r     int // 读指针
	w     int // 写指针
	count int // 当前元素数量
	mu    sync.Mutex
}

// NewRingBuffer 创建一个新的环形缓冲区
func NewRingBuffer[T any](size int) *RingBuffer[T] {
	if size < 1 {
		panic("capacity must be at least 1")
	}
	return &RingBuffer[T]{
		buf:  make([]T, size),
		size: size,
	}
}

// Write 写入一个元素到缓冲区，并返回当前元素数量
func (r *RingBuffer[T]) Write(item T) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.count == r.size {
		// 缓冲区已满，覆盖最旧的元素
		r.r = (r.r + 1) % r.size
	} else {
		// 缓冲区未满，增加计数
		r.count++
	}

	// 写入元素并移动写指针
	r.buf[r.w] = item
	r.w = (r.w + 1) % r.size

	return r.count
}

// ReadAll 读取缓冲区中的所有元素
func (r *RingBuffer[T]) ReadAll() []T {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.count == 0 {
		return nil
	}

	items := make([]T, r.count)
	for i := 0; i < r.count; i++ {
		items[i] = r.buf[(r.r+i)%r.size]
	}

	// 重置读指针和计数
	r.r = 0
	r.w = 0
	r.count = 0

	return items
}

// Read 读取多个元素（最多n个）
func (r *RingBuffer[T]) Read(n int) []T {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.count == 0 {
		return nil
	}

	// 确定实际可读取的元素数量
	if n > r.count {
		n = r.count
	}

	items := make([]T, n)
	for i := 0; i < n; i++ {
		items[i] = r.buf[(r.r+i)%r.size]
	}

	// 更新读指针和计数
	r.r = (r.r + n) % r.size
	r.count -= n

	return items
}

// Count 返回当前缓冲区中的元素数量
func (r *RingBuffer[T]) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// Capacity 返回缓冲区的总容量
func (r *RingBuffer[T]) Capacity() int {
	return r.size
}
