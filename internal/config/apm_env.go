package config

import "os"

// EnvAPM holds switches for the ht-apm integration. ht-apm itself activates
// when HTAPM_APOLLO_ENV / HTAPM_SYSNO are set (read by the ht-apm SDK), so
// these flags only choose which adapters FastClaw installs on top.
type EnvAPM struct {
	// LoggerEnabled controls whether FastClaw mirrors slog records into
	// ht-apm/log. Off by default: set FASTCLAW_APM_LOGGER_ENABLED=true to opt in.
	LoggerEnabled bool

	// HTTPTraceEnabled controls whether the inbound HTTP middleware is
	// installed. Off by default: starting a span per request rewrites
	// request.Context and adds a small per-request allocation cost, and
	// SSE / WS routes need careful skip-listing to avoid breaking
	// streaming. Set FASTCLAW_APM_HTTP_TRACE_ENABLED=true to opt in.
	HTTPTraceEnabled bool
}

func loadAPMEnv(cfg *EnvConfig) {
	if v := os.Getenv("FASTCLAW_APM_LOGGER_ENABLED"); v != "" {
		cfg.APM.LoggerEnabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_APM_HTTP_TRACE_ENABLED"); v != "" {
		cfg.APM.HTTPTraceEnabled = v == "true" || v == "1"
	}
}
