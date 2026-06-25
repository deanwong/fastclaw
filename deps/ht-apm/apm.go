//go:build !js && !wasm
// +build !js,!wasm

package apm

import (
	"sync"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/internal/log"
	logpkg "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log"
)

var (
	initOnce               sync.Once
	shutdownHookRegistered bool
	shutdownHookMutex      sync.Mutex
)

func Init(apmConfig ...apmcore.ConfigProvider) {
	initOnce.Do(func() {
		// 加载配置
		if _, err := apmcore.NewConfigManager(apmConfig...); err != nil {
			log.Warnf("Failed to load APM configuration, SDK will not be initialized: %v", err)
			return
		}
		printBanner()
		RegisterShutdownHook()
	})
}

func IsInitialized() bool {
	_, err := apmcore.GetConfigManager()
	return err == nil
}

// SetSdkLogger 设置自定义logger组件，用于sdk自身打印
func SetSdkLogger(loggerInterface log.LoggerInterface) {
	if loggerInterface != nil {
		log.InitLogger(loggerInterface)
		logpkg.RegisterLogFlusher(loggerInterface)
	}
}
