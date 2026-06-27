package sandbox

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

const (
	envFastclawRuntimeGCEnabled  = "FASTCLAW_RUNTIME_GC_ENABLED"
	envFastclawRuntimeGCDryRun   = "FASTCLAW_RUNTIME_GC_DRY_RUN"
	envFastclawRuntimeGCInterval = "FASTCLAW_RUNTIME_GC_INTERVAL"
	envFastclawRuntimeGCIdleTTL  = "FASTCLAW_RUNTIME_GC_IDLE_TTL"
	envFastclawRuntimeGCMaxRun   = "FASTCLAW_RUNTIME_GC_MAX_PER_RUN"

	defaultRuntimeGCInterval = time.Hour
	defaultRuntimeGCIdleTTL  = 24 * time.Hour
	defaultRuntimeGCMaxRun   = 100
	defaultRuntimeGCRunTTL   = 5 * time.Minute
)

type dockerRuntimeGCConfig struct {
	Enabled      bool
	DryRun       bool
	Interval     time.Duration
	IdleTTL      time.Duration
	MaxPerRun    int
	activeMounts func(context.Context) (map[string]bool, error)
}

type dockerRuntimeGCWorker struct {
	manager   *dockerRuntimeManager
	cfg       dockerRuntimeGCConfig
	stopCh    chan struct{}
	done      chan struct{}
	started   chan struct{}
	startOnce sync.Once
	stopOnce  sync.Once
}

func runtimeGCConfigFromEnv() dockerRuntimeGCConfig {
	return dockerRuntimeGCConfig{
		Enabled:   envBool(envFastclawRuntimeGCEnabled, false),
		DryRun:    envBool(envFastclawRuntimeGCDryRun, true),
		Interval:  envDuration(envFastclawRuntimeGCInterval, defaultRuntimeGCInterval),
		IdleTTL:   envDuration(envFastclawRuntimeGCIdleTTL, defaultRuntimeGCIdleTTL),
		MaxPerRun: envInt(envFastclawRuntimeGCMaxRun, defaultRuntimeGCMaxRun),
	}
}

func (cfg dockerRuntimeGCConfig) scanActiveMounts(ctx context.Context) (map[string]bool, error) {
	if cfg.activeMounts != nil {
		return cfg.activeMounts(ctx)
	}
	return activeDockerWorkspaceMounts(ctx)
}

func newDockerRuntimeGCWorker(manager *dockerRuntimeManager) *dockerRuntimeGCWorker {
	cfg := runtimeGCConfigFromEnv()
	if manager == nil || !cfg.Enabled {
		return nil
	}
	if manager.usesDirectRuntimeViews(context.Background()) {
		logx.Warn(context.Background(), "docker runtime gc disabled for directfs workspace backend",
			"deprecated", true,
			"scope", "catalog_materialized_runtime")
		return nil
	}
	logx.Warn(context.Background(), "docker runtime gc is catalog materialized-runtime only and deprecated",
		"dry_run", cfg.DryRun,
		"idle_ttl", cfg.IdleTTL,
		"interval", cfg.Interval)
	if cfg.Interval <= 0 {
		cfg.Interval = defaultRuntimeGCInterval
	}
	if cfg.IdleTTL <= 0 {
		cfg.IdleTTL = defaultRuntimeGCIdleTTL
	}
	if cfg.MaxPerRun <= 0 {
		cfg.MaxPerRun = defaultRuntimeGCMaxRun
	}
	return &dockerRuntimeGCWorker{
		manager: manager,
		cfg:     cfg,
		stopCh:  make(chan struct{}),
		done:    make(chan struct{}),
		started: make(chan struct{}),
	}
}

func (w *dockerRuntimeGCWorker) Start() {
	if w == nil {
		return
	}
	w.startOnce.Do(func() {
		close(w.started)
		go w.loop()
	})
}

func (w *dockerRuntimeGCWorker) Stop() {
	if w == nil {
		return
	}
	select {
	case <-w.started:
	default:
		return
	}
	w.stopOnce.Do(func() {
		close(w.stopCh)
		<-w.done
	})
}

func (w *dockerRuntimeGCWorker) loop() {
	defer close(w.done)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-w.stopCh:
			return
		case <-timer.C:
			ctx, cancel := context.WithTimeout(context.Background(), defaultRuntimeGCRunTTL)
			result := w.manager.GC(ctx, w.cfg)
			cancel()
			logx.Debug(context.Background(), "docker runtime gc tick",
				"scanned", result.Scanned,
				"removed", result.Removed,
				"skipped", result.Skipped,
				"errors", result.Errors,
				"dry_run", result.DryRun)
			timer.Reset(w.cfg.Interval)
		}
	}
}

func envBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return v
}

func envDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return fallback
	}
	return d
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}
