# HTTP 追踪

这个包提供了对标准库 `net/http` 的客户端和服务器追踪支持。

## 安装

```bash
go get gitlab.htzq.htsc.com.cn/pub/ht-apm-contrib/instrumentation/http
```

## 使用方法

### 客户端追踪

```go
import (
    "context"
    "net/http"
    hthttp "gitlab.htzq.htsc.com.cn/pub/ht-apm-contrib/instrumentation/http"
    "gitlab.htzq.htsc.com.cn/pub/ht-apm/trace"
)

func main() {
    // 初始化追踪器
    tracer := trace.NewTracer()

    // 包装 HTTP 客户端
    client := hthttp.WrapClient(http.DefaultClient, tracer)

    // 创建带有追踪上下文的请求
    ctx := trace.NewTraceContext().WithContext(context.Background())
    req, _ := http.NewRequestWithContext(ctx, "GET", "http://example.com", nil)

    // 发送请求
    resp, _ := client.Do(req)
    // ...
}
```

### 服务器追踪

```go
import (
    "net/http"
    hthttp "gitlab.htzq.htsc.com.cn/pub/ht-apm-contrib/instrumentation/http"
    "gitlab.htzq.htsc.com.cn/pub/ht-apm/trace"
)

func main() {
    // 初始化追踪器
    tracer := trace.NewTracer()

    // 创建处理函数
    handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        // 从上下文中获取追踪信息
        traceCtx := trace.FromContext(r.Context())
        // 使用追踪信息...
    })

    // 使用追踪中间件包装处理函数
    tracedHandler := hthttp.Middleware(tracer)(handler)

    // 启动服务器
    http.ListenAndServe(":8080", tracedHandler)
}
```

## 功能特性

- 客户端功能：
  - 自动在请求头中注入追踪信息
  - 支持子追踪上下文的创建
  - 完全兼容标准库的 `http.Client` 接口
  - 支持自定义 Transport

- 服务器功能：
  - 自动从请求头中提取追踪信息
  - 自动将追踪信息注入响应头
  - 支持中间件方式集成
  - 完全兼容标准库的 `http.Handler` 接口