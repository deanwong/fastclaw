package main

import (
	"log/slog"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestInitializeAPMLoggerSkipsWhenSwitchDisabled(t *testing.T) {
	t.Setenv("HTAPM_APOLLO_ENV", "sit")
	t.Setenv("HTAPM_SYSNO", "000229@fastclaw")

	logger, flush, err := initializeAPMLogger(&config.EnvConfig{}, slog.LevelInfo)
	if err != nil {
		t.Fatalf("initializeAPMLogger returned error: %v", err)
	}
	if logger != nil {
		t.Fatal("logger should be nil when FASTCLAW_APM_LOGGER_ENABLED is disabled")
	}
	if flush == nil {
		t.Fatal("flush should be a no-op function, not nil")
	}
	flush()
}
