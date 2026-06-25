package apmcore

import (
	"fmt"
	"sync"
)

// 系统配置键
const (
	KeyAutoInit = "AutoInit" // 自动初始化配置键
	KeyNoopMode = "NoopMode" // 空操作模式配置键
)

// SystemConfig 系统级配置
type SystemConfig struct {
	NoopMode bool // 是否为空操作模式
	AutoInit bool // 是否自动初始化
}

var (
	sysConfig     *SystemConfig
	sysConfigOnce sync.Once
)

// initSystemConfig 初始化系统配置
func initSystemConfig() {
	sysConfigOnce.Do(func() {
		// 创建一个临时的ValueProvider来获取初始配置值
		tempProvider := NewValueProvider(nil)

		// 初始化所有配置值
		sysConfig = &SystemConfig{
			NoopMode: tempProvider.GetBool(KeyNoopMode, false),
			AutoInit: tempProvider.GetBool(KeyAutoInit, false),
		}
	})
}

// GetSystemConfig 返回系统配置实例
func GetSystemConfig() *SystemConfig {
	return sysConfig
}

// IsAutoInit 检查是否处于自动模式
func IsAutoInit() bool {
	return sysConfig.AutoInit
}

// IsNoopMode 判断是否为Noop模式
func IsNoopMode() bool {
	return GetRunMode() == NoopMode
}

// GetRunMode 根据环境变量和配置决定运行模式
func GetRunMode() RunMode {
	if sysConfig.NoopMode {
		return NoopMode
	}
	// 检查配置管理器是否已初始化
	if _, err := GetConfigManager(); err != nil {
		return NoopMode
	}
	return NormalMode
}

// String 返回系统配置的字符串表示
func (s *SystemConfig) String() string {
	return fmt.Sprintf("NoopMode: %v, AutoInit: %v", s.NoopMode, s.AutoInit)
}
