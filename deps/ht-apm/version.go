package apm

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
)

// AppVersion 返回App版本信息
func AppVersion() string {
	return apmcore.GetAppVersion()
}

// SdkVersion 返回SDK版本
func SdkVersion() string {
	return apmcore.GetSdkVersion()
}
