package carriers

import (
	"net/http"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

// HTTPHeaderCarrier 实现了用于HTTP头的载体
type HTTPHeaderCarrier struct {
	Header http.Header
}

// 确保 HTTPHeaderCarrier 实现了 api.Carrier 接口
var _ api.Carrier = (*HTTPHeaderCarrier)(nil)

// Get 从HTTP头中获取值
func (c *HTTPHeaderCarrier) Get(key string) string {
	return c.Header.Get(key)
}

// Set 设置HTTP头
func (c *HTTPHeaderCarrier) Set(key, value string) {
	c.Header.Set(key, value)
}

// NewHTTPHeaderCarrier 创建一个新的HTTP头载体
func NewHTTPHeaderCarrier(header http.Header) *HTTPHeaderCarrier {
	return &HTTPHeaderCarrier{Header: header}
}
