package carriers

type MapCarrier map[string]string

func (h MapCarrier) Get(key string) string {
	return h[key]
}

func (h MapCarrier) Set(key, value string) {
	h[key] = value
}

func NewMapCarrier(m map[string]string) MapCarrier {
	return MapCarrier(m)
}
