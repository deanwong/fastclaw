package model

type SpanReport struct {
	SpanData

	// Attributes 是新版本的详细信息
	Attributes *Attrs `json:"attributes,omitempty"`
}
