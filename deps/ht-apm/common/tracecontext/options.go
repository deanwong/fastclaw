package tracecontext

type Option func(*TraceContext)

func WithTraceID(traceID string) Option {
	return func(tc *TraceContext) {
		if len(traceID) > 0 {
			tc.TraceID = traceID
		}
	}
}

func WithSpanID(spanID string) Option {
	return func(tc *TraceContext) {
		if len(spanID) > 0 {
			tc.SpanID = spanID
		}
	}
}
