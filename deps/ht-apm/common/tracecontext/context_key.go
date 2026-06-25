package tracecontext

type ContextKey struct{}

func (k *ContextKey) String() string {
	return key
}
