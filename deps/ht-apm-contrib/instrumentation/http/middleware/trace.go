package middleware

import (
	"fmt"
	"net/http"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core/carriers"
)

// Config 定义了中间件的配置项
type Config struct {
	Tracer       api.Tracer                                      // 必须的Tracer
	Propagator   api.Propagator                                  // 上下文传播器
	SkipPaths    []string                                        // 跳过的路径列表
	Filter       func(*http.Request) bool                        // 自定义请求过滤器
	ErrorHandler func(http.ResponseWriter, *http.Request, error) // 自定义错误处理器
}

//// defaultErrorHandler 默认的错误处理器
//func defaultErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
//	http.Error(w, err.Error(), http.StatusInternalServerError)
//}

// shouldSkip 检查是否应该跳过当前请求的追踪
func shouldSkip(path string, skipPaths []string) bool {
	for _, p := range skipPaths {
		if p == path {
			return true
		}
	}
	return false
}

// Trace 创建一个 HTTP 服务器中间件，用于提取和注入追踪信息
func Trace(cfg Config) func(http.Handler) http.Handler {
	// 参数验证
	if cfg.Tracer == nil {
		panic("tracer is required")
	}

	//// 设置默认值
	//if cfg.ErrorHandler == nil {
	//	cfg.ErrorHandler = defaultErrorHandler
	//}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 检查是否需要跳过当前请求
			if shouldSkip(r.URL.Path, cfg.SkipPaths) {
				next.ServeHTTP(w, r)
				return
			}

			// 如果设置了自定义过滤器，则检查是否需要跳过
			if cfg.Filter != nil && !cfg.Filter(r) {
				next.ServeHTTP(w, r)
				return
			}

			// 创建HTTP头部载体
			carrier := carriers.NewHTTPHeaderCarrier(r.Header)

			var ctx = r.Context()
			// 如果设置了传播器，则从请求中提取追踪上下文
			if cfg.Propagator != nil {
				ctx = cfg.Propagator.Extract(ctx, carrier)
			}

			// 创建span名称
			spanName := r.Method + " " + r.URL.Path

			// 开始一个新的span
			ctx, span := cfg.Tracer.Start(ctx, spanName,
				api.WithSpanKind(api.SpanKindProvider),
				api.WithAttribute(core.ProtocolKey, r.Proto),
				api.WithAttribute(core.HttpMethodKey, r.Method),
				api.WithAttribute(core.HttpUrlKey, r.URL.String()),
				api.WithAttribute(core.HttpPathKey, r.URL.Path),
				api.WithAttribute("httpHost", r.Host),
				api.WithAttribute("httpUserAgent", r.UserAgent()),
			)

			// 将追踪上下文设置到请求中
			r = r.WithContext(ctx)

			// 创建响应记录器
			rw := newResponseWriter(w)

			defer func() {
				// 记录响应信息
				span.SetAttribute("httpStatusCode", rw.statusCode)

				if rw.statusCode < 400 {
					span.End(api.WithSuccess())
				} else {
					code := http.StatusText(rw.statusCode)
					span.End(api.WithFail(code))
				}
			}()

			// 使用recover处理可能的panic
			defer func() {
				if err := recover(); err != nil {
					if cfg.ErrorHandler != nil {
						if e, ok := err.(error); ok {
							cfg.ErrorHandler(w, r, e)
						} else {
							cfg.ErrorHandler(w, r, fmt.Errorf("%v", err))
						}
					}
					// 记录panic信息到span
					span.SetAttribute("errorType", "panic")
					span.SetAttribute("errorMessage", fmt.Sprintf("%v", err))
					span.End(api.WithFail())
					panic(err) // 重新抛出panic，保持原有的错误处理行为
				}
			}()

			// 处理请求
			next.ServeHTTP(rw, r)
		})
	}
}

// responseWriter 是一个包装了 http.ResponseWriter 的结构体，用于记录响应状态码
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

// newResponseWriter 创建一个新的 responseWriter
func newResponseWriter(w http.ResponseWriter) *responseWriter {
	return &responseWriter{w, http.StatusOK}
}

// WriteHeader 实现 http.ResponseWriter 接口
func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}
