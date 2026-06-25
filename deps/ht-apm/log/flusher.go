package log

import (
	"sync"
)

var (
	loggerRegistry     = make([]Flusher, 0)
	loggerRegistryLock sync.RWMutex
)

// Flusher 定义可刷新的日志接口
type Flusher interface {
	Sync() error
}

// RegisterLogFlusher 注册日志刷新器到全局注册表
func RegisterLogFlusher(flusher Flusher) bool {
	if flusher == nil {
		return false
	}

	loggerRegistryLock.Lock()
	defer loggerRegistryLock.Unlock()

	// 检查是否已存在
	for _, f := range loggerRegistry {
		if f == flusher {
			return true
		}
	}

	// 添加到注册表
	loggerRegistry = append(loggerRegistry, flusher)
	return true
}

// UnregisterLogFlusher 从全局注册表中移除指定的日志刷新器
func UnregisterLogFlusher(flusher Flusher) bool {
	if flusher == nil {
		return false
	}

	loggerRegistryLock.Lock()
	defer loggerRegistryLock.Unlock()

	for i, f := range loggerRegistry {
		if f == flusher {
			// 使用切片操作移除元素
			loggerRegistry = append(loggerRegistry[:i], loggerRegistry[i+1:]...)
			return true
		}
	}

	return false
}

// GetAllLogFlushers 返回所有已注册的日志刷新器
func GetAllLogFlushers() []Flusher {
	loggerRegistryLock.RLock()
	defer loggerRegistryLock.RUnlock()

	// 创建一个副本，避免外部修改原切片
	flushers := make([]Flusher, len(loggerRegistry))
	copy(flushers, loggerRegistry)
	return flushers
}
