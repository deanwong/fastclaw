package trace

import (
	"strings"
	"sync"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/internal/log"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core/exporters"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core/processors"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core/samplers"
)

type providerType int

const (
	prodProvider providerType = iota
	devProvider
)

var (
	globalProvider       api.Provider
	initProviderErr      error
	providerOnce         sync.Once
	providerRegistry     = make([]api.Provider, 0)
	providerRegistryLock sync.RWMutex
)

func registerTracerProvider(provider api.Provider) {
	if provider == nil {
		return
	}
	providerRegistryLock.Lock()
	defer providerRegistryLock.Unlock()

	// 检查是否已存在相同的Provider实例
	for _, p := range providerRegistry {
		if p == provider {
			return
		}
	}

	// 添加到注册表
	providerRegistry = append(providerRegistry, provider)
}

func GetAllTracerProviders() []api.Provider {
	providerRegistryLock.RLock()
	defer providerRegistryLock.RUnlock()

	// 创建一个副本，避免外部修改原切片
	providers := make([]api.Provider, len(providerRegistry))
	copy(providers, providerRegistry)
	return providers
}

func RegisterTracerProvider(provider api.Provider) bool {
	if provider == nil {
		return false
	}

	registerTracerProvider(provider)
	return true
}

func UnregisterTracerProvider(provider api.Provider) bool {
	if provider == nil {
		return false
	}

	providerRegistryLock.Lock()
	defer providerRegistryLock.Unlock()

	for i, p := range providerRegistry {
		if p == provider {
			providerRegistry = append(providerRegistry[:i], providerRegistry[i+1:]...)
			return true
		}
	}

	return false
}

func buildProvider(t providerType) (api.Provider, error) {
	m, err := apmcore.GetConfigManager()
	if err != nil {
		log.Errorf("Failed to get config manager: %v", err)
		return nil, err
	}
	cfg := m.Get()

	var exporter api.SpanExporter
	var processor api.SpanProcessor
	var sampler api.Sampler

	switch t {
	case prodProvider:
		// Kafka exporter
		exporter, err = exporters.NewKafkaExporter(
			strings.Split(cfg.TraceKafkaAddress, ","),
			exporters.WithKafkaTopic(cfg.TraceKafkaTopic),
			exporters.WithKafkaVersion(cfg.TraceKafkaVersion),
		)
		if err != nil {
			return nil, err
		}
		processor = processors.NewBatchSpanProcessor(exporter)
		sampler = samplers.NewRatioSampler(float64(cfg.TraceSamplePercentage) / 100.0)

	case devProvider:
		// Console exporter
		exporter = exporters.NewConsoleExporter(exporters.WithPrettyPrint(true))
		processor = processors.NewBatchSpanProcessor(exporter,
			api.WithBatchSize(50),
			api.WithScheduleDelay(1000), // 1秒
		)
		sampler = samplers.NewAlwaysSampler()
	}

	provider := core.NewProvider(
		api.WithAppName(cfg.UnitName),
		api.WithSampler(sampler),
		api.WithProcessor(processor),
	)
	registerTracerProvider(provider)
	return provider, nil
}

func NewProdProvider() (api.Provider, error) { return buildProvider(prodProvider) }
func NewDevProvider() (api.Provider, error)  { return buildProvider(devProvider) }

func GetProvider() (api.Provider, error) {
	providerOnce.Do(func() {
		p, err := NewProdProvider()
		if err != nil {
			initProviderErr = err
			log.Errorf("Failed to create Provider: %v", err)
			return
		}
		globalProvider = p
	})
	if initProviderErr != nil {
		return nil, initProviderErr
	}
	return globalProvider, nil
}

func GetTracer(name ...string) (api.Tracer, error) {
	p, err := GetProvider()
	if err != nil {
		return nil, err
	}
	tracerName := apmcore.GetAppName()
	if len(name) > 0 && name[0] != "" {
		tracerName = name[0]
	}
	return p.Tracer(tracerName), nil
}
