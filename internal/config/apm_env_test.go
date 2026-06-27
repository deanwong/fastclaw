package config

import "testing"

func TestLoadEnvDefaultsAPMIntegrationsOff(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_APM_LOGGER_ENABLED")
	unsetEnvForTest(t, "FASTCLAW_APM_HTTP_TRACE_ENABLED")

	cfg := LoadEnv()

	if cfg.APM.LoggerEnabled {
		t.Fatal("APM logger should default to disabled")
	}
	if cfg.APM.HTTPTraceEnabled {
		t.Fatal("APM HTTP tracing should default to disabled")
	}
}

func TestLoadEnvReadsAPMIntegrationSwitches(t *testing.T) {
	t.Setenv("FASTCLAW_APM_LOGGER_ENABLED", "true")
	t.Setenv("FASTCLAW_APM_HTTP_TRACE_ENABLED", "1")

	cfg := LoadEnv()

	if !cfg.APM.LoggerEnabled {
		t.Fatal("APM logger should be enabled")
	}
	if !cfg.APM.HTTPTraceEnabled {
		t.Fatal("APM HTTP tracing should be enabled")
	}
}
