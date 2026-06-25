package apmcore

import "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/internal/log"

func init() {
	// 初始化系统信息
	initSystemInfo()

	// 初始化系统配置
	initSystemConfig()

	// 检查自动初始化
	if IsAutoInit() {
		if _, err := NewConfigManager(); err != nil {
			log.Errorf("Failed to load configuration: %v", err)
			return
		}
	}
}
