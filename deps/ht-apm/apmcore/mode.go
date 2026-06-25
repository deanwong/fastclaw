package apmcore

// RunMode 定义运行模式
type RunMode int

const (
	// NormalMode 正常模式，使用实际的Reporter和Writer
	NormalMode RunMode = iota
	// NoopMode 空操作模式，用于测试场景
	NoopMode
)
