package http

import (
	"net/http"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core/carriers"
)

// Transport 是一个实现了 http.RoundTripper 接口的追踪传输层
type Transport struct {
	base       http.RoundTripper
	tracer     api.Tracer
	propagator api.Propagator
}

// NewTransport 创建一个新的追踪传输层
func NewTransport(base http.RoundTripper, tracer api.Tracer, propagator api.Propagator) *Transport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &Transport{
		base:       base,
		tracer:     tracer,
		propagator: propagator,
	}
}

// RoundTrip 实现 http.RoundTripper 接口
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	// 从请求上下文中获取追踪信息
	ctx := req.Context()

	// 创建span名称
	spanName := req.Method + " " + req.URL.Path

	// 开始一个新的span
	ctx, span := t.tracer.Start(ctx, spanName,
		api.WithSpanKind(api.SpanKindConsumer),
		api.WithAttribute(core.ProtocolKey, req.Proto),
		api.WithAttribute(core.HttpMethodKey, req.Method),
		api.WithAttribute(core.HttpUrlKey, req.URL.String()),
		api.WithAttribute(core.HttpPathKey, req.URL.Path),
		api.WithAttribute(core.ServiceNameKey, req.URL.Path),
		api.WithAttribute("httpHost", req.Host),
	)

	// 创建HTTP头部载体
	carrier := carriers.NewHTTPHeaderCarrier(req.Header)

	// 如果设置了传播器，则将追踪上下文注入到请求头
	if t.propagator != nil {
		t.propagator.Inject(ctx, carrier)
	}

	// 更新请求上下文
	req = req.WithContext(ctx)

	// 发送请求
	resp, err := t.base.RoundTrip(req)

	if err != nil {
		// 记录错误信息
		span.SetAttribute("errorType", "http.error")
		span.SetAttribute("errorMessage", err.Error())
		span.End(api.WithFail("HTTP_ERROR"))
		return resp, err
	}

	// 记录响应信息
	span.SetAttribute("httpStatusCode", resp.StatusCode)

	if resp.StatusCode < 400 {
		span.End(api.WithSuccess())
	} else {
		code := http.StatusText(resp.StatusCode)
		span.End(api.WithFail(code))
	}

	return resp, nil
}

// WrapClient 包装现有的 http.Client 以添加追踪功能
func WrapClient(client *http.Client, tracer api.Tracer, propagator api.Propagator) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}

	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}

	client.Transport = NewTransport(transport, tracer, propagator)
	return client
}
