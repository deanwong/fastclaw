package apmcore

import (
	"sync"
	"sync/atomic"
	"testing"
)

func BenchmarkConfigAccess(b *testing.B) {
	// 初始化配置
	config := Config{
		ApolloEnv: "testEnv",
		//AppNo:     "123",
		//AppName:   "TestApp",
		Sysno: "123@TestApp",
	}

	// 使用 atomic.Value 的配置管理器
	atomicManager := &struct {
		config atomic.Value
	}{}
	atomicManager.config.Store(config)

	// 使用 sync.RWMutex 的配置管理器
	mutexManager := &struct {
		config Config
		mu     sync.RWMutex
	}{config: config}

	// 直接返回值的配置管理器
	valueManager := &struct {
		config Config
	}{config: config}

	// Benchmark atomic.Value
	b.Run("atomic.Value", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				_ = atomicManager.config.Load().(Config)
			}
		})
	})

	// Benchmark sync.RWMutex
	b.Run("sync.RWMutex", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				mutexManager.mu.RLock()
				_ = mutexManager.config
				mutexManager.mu.RUnlock()
			}
		})
	})

	// Benchmark 直接返回值
	b.Run("DirectValue", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				_ = valueManager.config
			}
		})
	})

	// Benchmark atomic.Value 返回指针
	atomicPtrManager := &struct {
		config atomic.Value
	}{}
	atomicPtrManager.config.Store(&config)
	b.Run("atomic.Value_Ptr", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				_ = atomicPtrManager.config.Load().(*Config)
			}
		})
	})

	// Benchmark 直接返回指针
	ptrManager := &struct {
		config *Config
	}{config: &config}
	b.Run("DirectPtr", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				_ = ptrManager.config
			}
		})
	})
}
