//go:build js && wasm
// +build js,wasm

package apm

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/internal/log"
)

func Init(apmConfig ...apmcore.ConfigProvider) {}

func IsInitialized() bool {
	return false
}

// SetSdkLogger 设置自定义logger组件，用于sdk自身打印
func SetSdkLogger(loggerInterface log.LoggerInterface) {}
