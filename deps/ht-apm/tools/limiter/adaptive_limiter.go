package limiter

import (
	"sync"
	"time"
)

type AdaptiveLimiter struct {
	BackOffLimit int
	failCount    int
	lastFailTime int64
	mu           sync.RWMutex
}

type DoFunc func() error

func NewDefaultAdaptiveLimiter() *AdaptiveLimiter {
	return &AdaptiveLimiter{
		BackOffLimit: 10,
	}
}

// Do 尝试执行提供的函数，应用限流逻辑。
func (a *AdaptiveLimiter) Do(do DoFunc) error {
	// 使用写锁保护整个检查和更新过程
	a.mu.Lock()

	var shouldDo bool
	// 检查是否应该执行
	if a.failCount == 0 {
		shouldDo = true
	} else if a.failCount >= a.BackOffLimit {
		// 达到最大重试次数，重置并执行
		a.failCount = 0
		a.lastFailTime = 0
		shouldDo = true
	} else {
		delay := a.lastFailTime + (1<<a.failCount)*1000
		if delay < time.Now().UnixMilli() {
			shouldDo = true
		}
	}

	// 如果不需要执行，直接返回
	if !shouldDo {
		a.mu.Unlock()
		return nil
	}

	// 释放锁，执行用户函数
	a.mu.Unlock()

	// 执行用户提供的函数
	err := do()

	// 根据执行结果更新状态
	a.mu.Lock()
	if err == nil {
		a.failCount = 0
		a.lastFailTime = 0
	} else {
		a.failCount++
		a.lastFailTime = time.Now().UnixMilli()
	}
	a.mu.Unlock()

	return err
}
