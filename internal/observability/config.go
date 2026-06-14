// Package observability provides OpenTelemetry-based runtime observability
// for the FastClaw agent runtime, targeting Langfuse as the backend.
package observability

// ExporterKind names the OTLP exporter backend.
type ExporterKind string

const (
	// ExporterNoop disables all tracing (default when Enabled=false).
	ExporterNoop ExporterKind = "noop"
	// ExporterLangfuseOTLPHTTP exports to a Langfuse OTLP/HTTP endpoint.
	// The OTLP path (/api/public/otel) and basic-auth headers are derived
	// from LangfuseBaseURL, LangfusePublicKey, LangfuseSecretKey.
	ExporterLangfuseOTLPHTTP ExporterKind = "langfuse_otlp_http"
	// ExporterOTLPHTTP exports to a generic OTLP/HTTP endpoint.
	ExporterOTLPHTTP ExporterKind = "otlp_http"
)

// CaptureConfig controls what payload content is attached to spans.
// All defaults are conservative (false) to avoid accidental PII export.
type CaptureConfig struct {
	// Input attaches the (redacted) user message text to agent.turn.
	Input bool
	// Output attaches the (redacted) final reply to agent.turn.
	Output bool
	// ToolArgs attaches tool argument JSON to tool spans.
	ToolArgs bool
	// ToolResult attaches tool result text to tool spans.
	ToolResult bool
	// Thinking attaches model thinking/CoT to llm.generation spans.
	Thinking bool
	// Attachments attaches attachment metadata (filename, mime-type, bytes)
	// to context.prepare spans.
	Attachments bool
}

// RedactionConfig controls content scrubbing before export.
type RedactionConfig struct {
	// Mode is "strict" (default), "balanced", or "off".
	// strict  — credential patterns removed, long text truncated.
	// balanced— credential patterns removed, no truncation.
	// off     — raw content, use only in dev environments.
	Mode string
	// MaxTextBytes is the byte limit applied to captured text fields
	// before export (0 = unlimited when Mode=="off").
	MaxTextBytes int
}

// Config is the resolved observability configuration for one process.
// Assembled from EnvConfig in bootstrap.go.
type Config struct {
	// Enabled globally gates all tracing. When false, Bootstrap returns
	// a no-op tracer and zero overhead is incurred.
	Enabled bool
	// Exporter selects the OTLP backend.
	Exporter ExporterKind
	// OTLPEndpoint is the OTLP/HTTP trace endpoint URL.
	// For Langfuse this is derived automatically from LangfuseBaseURL.
	// For generic OTLP endpoints (Grafana, Jaeger, …) set this directly.
	OTLPEndpoint string
	// ServiceName is stamped on every span as service.name.
	ServiceName string
	// Environment is stamped on every span as deployment.environment.
	Environment string
	// SampleRatio controls head-based sampling (0.0–1.0, default 1.0).
	SampleRatio float64
	// TraceLink, when true, embeds a Langfuse deep-link URL into the
	// agent.turn span attributes for quick navigation from logs.
	TraceLink bool
	// Capture controls which payload fields are included in exported spans.
	Capture CaptureConfig
	// Redaction controls scrubbing of captured content.
	Redaction RedactionConfig

	// Langfuse-specific credentials (used when Exporter == ExporterLangfuseOTLPHTTP).
	LangfuseBaseURL   string
	LangfusePublicKey string
	LangfuseSecretKey string
}

// DefaultConfig returns a safe Config with all capture options off and
// a 1.0 sample ratio (export every turn).
func DefaultConfig() Config {
	return Config{
		Enabled:     false,
		Exporter:    ExporterNoop,
		ServiceName: "fastclaw",
		SampleRatio: 1.0,
		Redaction: RedactionConfig{
			Mode:         "strict",
			MaxTextBytes: 4096,
		},
	}
}
