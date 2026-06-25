package limiter

import (
	"errors"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdaptiveLimiter_Success(t *testing.T) {
	limiter := NewDefaultAdaptiveLimiter()

	err := limiter.Do(func() error {
		return nil // 模拟成功
	})

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	// 检查内部状态
	limiter.mu.RLock()
	failCount := limiter.failCount
	limiter.mu.RUnlock()

	if failCount != 0 {
		t.Errorf("Expected failCount to be 0, got %d", failCount)
	}
}

func TestAdaptiveLimiter_Failure(t *testing.T) {
	limiter := NewDefaultAdaptiveLimiter()

	err := limiter.Do(func() error {
		return errors.New("failure") // 模拟失败
	})

	if err == nil {
		t.Errorf("Expected error, got nil")
	}

	// 检查内部状态
	limiter.mu.RLock()
	failCount := limiter.failCount
	limiter.mu.RUnlock()

	if failCount != 1 {
		t.Errorf("Expected failCount to be 1, got %d", failCount)
	}
}

func TestAdaptiveLimiter_ExponentialBackoff(t *testing.T) {
	limiter := &AdaptiveLimiter{
		BackOffLimit: 3,
	}

	// 第一次调用：应该执行并返回错误
	err := limiter.Do(func() error {
		return errors.New("failure")
	})
	if err == nil {
		t.Error("First call: expected error, got nil")
	}

	// 立即重试：应该被限流，返回nil
	err = limiter.Do(func() error {
		t.Error("Should not execute during backoff period")
		return nil
	})
	if err != nil {
		t.Errorf("Second call: expected nil when rate limited, got %v", err)
	}

	// 等待足够的时间（3秒，大于第一次失败的退避时间2秒）
	time.Sleep(3 * time.Second)

	// 第三次调用：应该执行并返回错误
	err = limiter.Do(func() error {
		return errors.New("failure")
	})
	if err == nil {
		t.Error("Third call: expected error, got nil")
	}

	// 检查失败计数是否为2
	limiter.mu.RLock()
	failCount := limiter.failCount
	limiter.mu.RUnlock()
	if failCount != 2 {
		t.Errorf("Expected failCount to be 2, got %d", failCount)
	}

	// 再次等待（5秒，大于第二次失败的退避时间4秒）
	time.Sleep(5 * time.Second)

	// 第四次调用：应该执行并返回错误
	err = limiter.Do(func() error {
		return errors.New("failure")
	})
	if err == nil {
		t.Error("Fourth call: expected error, got nil")
	}

	// 此时达到BackOffLimit(3)，下一次调用应该重置并执行
	err = limiter.Do(func() error {
		return nil // 成功
	})
	if err != nil {
		t.Errorf("Final call: expected nil after reset, got %v", err)
	}

	// 验证重置后计数为0
	limiter.mu.RLock()
	failCount = limiter.failCount
	limiter.mu.RUnlock()
	if failCount != 0 {
		t.Errorf("After reset: expected failCount to be 0, got %d", failCount)
	}
}

func TestAdaptiveLimiter_Concurrent(t *testing.T) {
	limiter := &AdaptiveLimiter{
		BackOffLimit: 3,
	}

	var wg sync.WaitGroup
	numGoroutines := 10
	wg.Add(numGoroutines)

	// 用于记录实际执行的次数
	executionCount := int32(0)

	for i := 0; i < numGoroutines; i++ {
		go func() {
			defer wg.Done()
			err := limiter.Do(func() error {

				atomic.AddInt32(&executionCount, 1)
				time.Sleep(time.Duration(rand.Intn(200)) * time.Millisecond)
				return errors.New("failure")
			})
			if err == nil {
				t.Errorf("Expected error, got nil")
			}
		}()
	}

	wg.Wait()

	// 检查实际执行的次数
	if executionCount == 0 {
		t.Error("Expected at least some executions to occur")
	}

	// 模拟成功，检查是否重置
	err := limiter.Do(func() error {
		return nil
	})

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	limiter.mu.RLock()
	failCount := limiter.failCount
	limiter.mu.RUnlock()

	if failCount != 0 {
		t.Errorf("Expected failCount to be reset to 0, got %d", failCount)
	}
}
