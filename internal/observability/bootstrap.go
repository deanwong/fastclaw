package observability

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// otelTracer is the live RuntimeTracer backed by the OTel SDK.
type otelTracer struct {
	provider *sdktrace.TracerProvider
	tracer   interface {
		Start(ctx context.Context, spanName string, opts ...interface{}) (context.Context, interface{})
	}
	cfg Config
}

// Bootstrap initialises the observability layer. Returns a noopTracer
// when cfg.Enabled==false so callers never need to nil-check.
func Bootstrap(cfg Config, version string) (RuntimeTracer, error) {
	if !cfg.Enabled {
		return NewNoopTracer(), nil
	}
	if cfg.Exporter == ExporterNoop || cfg.Exporter == "" {
		return NewNoopTracer(), nil
	}

	endpoint, headers, err := resolveExporterEndpoint(cfg)
	if err != nil {
		return nil, fmt.Errorf("observability: resolve exporter endpoint: %w", err)
	}

	parsedURL, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("observability: parse OTLP endpoint %q: %w", endpoint, err)
	}

	exporterOpts := []otlptracehttp.Option{
		otlptracehttp.WithEndpoint(parsedURL.Host),
		otlptracehttp.WithURLPath(parsedURL.Path),
		otlptracehttp.WithHeaders(headers),
	}
	if parsedURL.Scheme == "http" {
		exporterOpts = append(exporterOpts, otlptracehttp.WithInsecure())
	}

	exporter, err := otlptracehttp.New(context.Background(), exporterOpts...)
	if err != nil {
		return nil, fmt.Errorf("observability: create OTLP exporter: %w", err)
	}

	// Build resource with service.name + deployment.environment + version.
	svcName := cfg.ServiceName
	if svcName == "" {
		svcName = "fastclaw"
	}
	res, err := resource.New(context.Background(),
		resource.WithAttributes(
			semconv.ServiceName(svcName),
			semconv.ServiceVersion(version),
		),
		resource.WithProcess(),
		resource.WithOS(),
	)
	if err != nil {
		// Resource failure is non-fatal; continue with a minimal resource.
		res = resource.Default()
	}

	// Build sampler.
	var sampler sdktrace.Sampler
	ratio := cfg.SampleRatio
	if ratio <= 0 || ratio > 1.0 {
		ratio = 1.0
	}
	if ratio == 1.0 {
		sampler = sdktrace.AlwaysSample()
	} else {
		sampler = sdktrace.TraceIDRatioBased(ratio)
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sampler),
	)
	otel.SetTracerProvider(tp)

	return newOTelTracer(tp, cfg), nil
}

// resolveExporterEndpoint returns the full OTLP trace endpoint URL and
// any required auth headers for the configured exporter kind.
func resolveExporterEndpoint(cfg Config) (endpoint string, headers map[string]string, err error) {
	headers = make(map[string]string)
	switch cfg.Exporter {
	case ExporterLangfuseOTLPHTTP:
		if cfg.LangfuseBaseURL == "" {
			return "", nil, fmt.Errorf("LangfuseBaseURL is required for exporter %q", cfg.Exporter)
		}
		if cfg.LangfusePublicKey == "" || cfg.LangfuseSecretKey == "" {
			return "", nil, fmt.Errorf("LangfusePublicKey and LangfuseSecretKey are required")
		}
		base := cfg.LangfuseBaseURL
		endpoint = base + "/api/public/otel/v1/traces"
		// Langfuse v3 uses HTTP Basic auth: base64(public:secret)
		creds := base64.StdEncoding.EncodeToString([]byte(cfg.LangfusePublicKey + ":" + cfg.LangfuseSecretKey))
		headers["Authorization"] = "Basic " + creds
	case ExporterOTLPHTTP:
		if cfg.OTLPEndpoint == "" {
			return "", nil, fmt.Errorf("OTLPEndpoint is required for exporter %q", cfg.Exporter)
		}
		endpoint = cfg.OTLPEndpoint
	default:
		return "", nil, fmt.Errorf("unsupported exporter kind: %q", cfg.Exporter)
	}
	return endpoint, headers, nil
}
