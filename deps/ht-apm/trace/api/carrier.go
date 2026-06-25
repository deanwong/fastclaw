package api

// Carrier 定义了在不同组件之间传递追踪信息的载体
type Carrier interface {
	// Get 获取指定键的值
	Get(key string) string

	// Set 设置指定键的值
	Set(key, value string)
}
