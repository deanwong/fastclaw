package api

type TracerConfig struct {
	Version  string
	Protocol string
}

type TracerOption func(*TracerConfig)

func WithVersion(version string) TracerOption {
	return func(config *TracerConfig) {
		config.Version = version
	}
}

func WithProtocol(protocol string) TracerOption {
	return func(config *TracerConfig) {
		config.Protocol = protocol
	}
}

type ProviderConfig struct {
	AppName string

	Sampler Sampler

	Processors []SpanProcessor

	PropagationType string
}

type ProviderOption func(*ProviderConfig)

func WithAppName(appName string) ProviderOption {
	return func(config *ProviderConfig) {
		config.AppName = appName
	}
}

func WithSampler(sampler Sampler) ProviderOption {
	return func(config *ProviderConfig) {
		config.Sampler = sampler
	}
}

func WithProcessor(processor SpanProcessor) ProviderOption {
	return func(config *ProviderConfig) {
		config.Processors = append(config.Processors, processor)
	}
}

func WithPropagationType(propagationType string) ProviderOption {
	return func(config *ProviderConfig) {
		config.PropagationType = propagationType
	}
}

type BatchProcessorConfig struct {
	MaxQueueSize int

	BatchSize int

	// ScheduleDelay 是调度延迟，单位毫秒
	ScheduleDelay int

	MaxExportBatchSize int

	Exporter SpanExporter
}

type BatchProcessorOption func(*BatchProcessorConfig)

func WithMaxQueueSize(size int) BatchProcessorOption {
	return func(config *BatchProcessorConfig) {
		config.MaxQueueSize = size
	}
}

func WithBatchSize(size int) BatchProcessorOption {
	return func(config *BatchProcessorConfig) {
		config.BatchSize = size
	}
}

func WithScheduleDelay(delay int) BatchProcessorOption {
	return func(config *BatchProcessorConfig) {
		config.ScheduleDelay = delay
	}
}

func WithMaxExportBatchSize(size int) BatchProcessorOption {
	return func(config *BatchProcessorConfig) {
		config.MaxExportBatchSize = size
	}
}

func WithExporter(exporter SpanExporter) BatchProcessorOption {
	return func(config *BatchProcessorConfig) {
		config.Exporter = exporter
	}
}
