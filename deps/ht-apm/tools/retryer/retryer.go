package retryer

import (
	"math"
	"sync"
	"time"
)

// Config 配置结构体
type Config struct {
	MinBackoff  time.Duration // 最小退避时间
	MaxBackoff  time.Duration // 最大退避时间
	MaxAttempts int           // 最大尝试次数（0 表示无限制）
	Factor      float64       // 指数增长因子
	SkipOnFail  bool          // 失败时是否跳过执行（而非等待）
	Jitter      bool          // 是否添加抖动避免并发高峰
}

// DefaultConfig 返回默认配置
func DefaultConfig() Config {
	return Config{
		MinBackoff:  100 * time.Millisecond,
		MaxBackoff:  10 * time.Second,
		MaxAttempts: 0, // 默认无限制
		Factor:      2.0,
		SkipOnFail:  false,
		Jitter:      true,
	}
}

// Retryer 改进后的自适应限流器
type Retryer struct {
	config       Config
	attemptCount int
	lastFailTime int64
	mu           sync.RWMutex
}

// NewRetryer 创建新的 Retryer
func NewRetryer(cfg Config) *Retryer {
	if cfg.MinBackoff <= 0 {
		cfg.MinBackoff = DefaultConfig().MinBackoff
	}
	if cfg.MaxBackoff <= 0 || cfg.MaxBackoff < cfg.MinBackoff {
		cfg.MaxBackoff = DefaultConfig().MaxBackoff
	}
	if cfg.Factor <= 1.0 {
		cfg.Factor = DefaultConfig().Factor
	}

	return &Retryer{
		config: cfg,
	}
}

// DoFunc 定义执行函数类型
type DoFunc func() error

// Do 执行提供的函数，应用限流和重试逻辑
func (a *Retryer) Do(do DoFunc) error {
	for {
		// 使用读锁检查状态
		a.mu.RLock()
		attempt := a.attemptCount
		lastFail := a.lastFailTime
		a.mu.RUnlock()

		// 计算下次执行时间
		if attempt > 0 {
			delay := a.calculateBackoff(attempt)
			nextExecTime := lastFail + int64(delay/time.Millisecond)
			now := time.Now().UnixMilli()

			// 如果未达到延迟时间
			if now < nextExecTime {
				if a.config.SkipOnFail {
					return nil // 跳过执行
				}
				// 等待剩余时间
				time.Sleep(time.Duration(nextExecTime-now) * time.Millisecond)
			}
		}

		// 执行用户函数
		err := do()
		a.updateState(err)

		// 根据结果决定是否返回
		if err == nil {
			return nil
		}

		// 检查最大尝试次数
		a.mu.RLock()
		if a.config.MaxAttempts > 0 && a.attemptCount >= a.config.MaxAttempts {
			a.mu.RUnlock()
			return err
		}
		a.mu.RUnlock()
	}
}

// calculateBackoff 计算退避时间
func (a *Retryer) calculateBackoff(attempt int) time.Duration {
	// 指数退避：minBackoff * factor^(attempt-1)
	backoff := float64(a.config.MinBackoff) * math.Pow(a.config.Factor, float64(attempt-1))
	if backoff > float64(a.config.MaxBackoff) {
		backoff = float64(a.config.MaxBackoff)
	}

	// 添加抖动（可选）
	if a.config.Jitter {
		// 随机抖动范围：0.5x 到 1x
		jitter := time.Duration(backoff * (0.5 + 0.5*float64(time.Now().Nanosecond())/float64(1e9)))
		return jitter
	}
	return time.Duration(backoff)
}

// updateState 更新状态
func (a *Retryer) updateState(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if err == nil {
		a.attemptCount = 0
		a.lastFailTime = 0
	} else {
		a.attemptCount++
		a.lastFailTime = time.Now().UnixMilli()
	}
}

// Reset 重置限流器状态
func (a *Retryer) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.attemptCount = 0
	a.lastFailTime = 0
}

// NewDefaultRetryer 创建默认实例
func NewDefaultRetryer() *Retryer {
	return NewRetryer(DefaultConfig())
}
