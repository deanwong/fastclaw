//go:build !js && !wasm
// +build !js,!wasm

package apm

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/internal/log"
	logpkg "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

// RegisterShutdownHook 注册程序退出钩子，确保在程序退出前上报所有缓存的 log 和 trace 数据。
// 该钩子会在程序正常退出时触发清理操作。
//
// 注意：该函数无法捕获通过 [os.Exit] 调用的退出行为，
// 因此对于使用 [os.Exit] 的场景，应用需要在调用前主动调用 [FlushAndShutdown] 来确保数据刷新。
func RegisterShutdownHook() {
	shutdownHookMutex.Lock()
	defer shutdownHookMutex.Unlock()

	if shutdownHookRegistered {
		return // 避免重复注册
	}

	// 注册信号处理
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	// 启动后台goroutine监听信号
	go func() {
		sig := <-sigCh
		log.Infof("Received exit signal %v, executing APM data flush...", sig)
		FlushAndShutdown()
		// 对于强制终止信号，刷新后退出程序
		if sig == syscall.SIGTERM {
			os.Exit(0)
		}
	}()

	shutdownHookRegistered = true
	log.Info("APM shutdown hook registered successfully")
}

func FlushAndShutdown() {
	if !IsInitialized() {
		log.Debug("APM not properly initialized, skipping flush and shutdown")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		flushAllTraceProviders(ctx)
	}()

	go func() {
		defer wg.Done()
		flushAllLoggers(ctx)
	}()

	wg.Wait()

	log.Info("APM data flush completed")
	doSync(log.Logger)
}

// flushAllTraceProviders 刷新所有Trace Provider
func flushAllTraceProviders(ctx context.Context) {
	providers := trace.GetAllTracerProviders()
	if len(providers) == 0 {
		log.Debug("No registered Provider, no data to flush")
		return
	}

	done := make(chan struct{})

	// 在后台并行处理所有Provider
	go func() {
		var wg sync.WaitGroup

		for _, provider := range providers {
			wg.Add(1)
			// 使用闭包避免变量共享问题
			go func(p api.Provider) {
				defer wg.Done()

				if err := p.ForceFlush(ctx); err != nil {
					log.Errorf("Failed to flush Provider data: %v", err)
				}

				if err := p.Shutdown(ctx); err != nil {
					log.Errorf("Failed to shutdown Provider: %v", err)
				}
			}(provider)
		}

		wg.Wait()
		close(done)
	}()

	// 等待完成或超时
	select {
	case <-done:
		log.Infof("Completed flushing and shutting down all TracerProviders (%d)", len(providers))
	case <-ctx.Done():
		log.Warnf("Trace provider flush and shutdown timeout")
	}
}

// flushAllLoggers 刷新所有Logger
func flushAllLoggers(ctx context.Context) {
	flushers := logpkg.GetAllLogFlushers()
	if len(flushers) == 0 {
		log.Debug("No registered LogFlushers, no data to flush")
		return
	}

	done := make(chan struct{})

	// 在后台并行刷新所有logger
	go func() {
		var wg sync.WaitGroup

		for _, flusher := range flushers {
			wg.Add(1)
			go func(f logpkg.Flusher) {
				defer wg.Done()
				doSync(f)
			}(flusher)
		}

		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		log.Infof("Completed flushing all Loggers (%d)", len(flushers))
	case <-ctx.Done():
		log.Warnf("Log flush timeout")
	}
}

func doSync(f logpkg.Flusher) {
	if err := f.Sync(); err != nil {
		if !errors.Is(err, syscall.EBADF) && !errors.Is(err, syscall.ENOTTY) {
			log.Warnf("Error syncing logs: %v", err)
		}
	}
}
