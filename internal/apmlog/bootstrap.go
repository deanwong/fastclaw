package apmlog

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	apm "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	htapmlog "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log"
)

// NewLoggerFromEnv initializes the ht-apm logger when HTAPM config exists.
func NewLoggerFromEnv(level slog.Level) (*htapmlog.Logger, func(), error) {
	if !hasHTAPMEnv() {
		return nil, func() {}, nil
	}

	if _, err := apmcore.NewConfigManager(); err != nil {
		return nil, func() {}, fmt.Errorf("initialize ht-apm config: %w", err)
	}

	opts := []htapmlog.Option{}
	if !hasHTAPMLogEnv("LOG_LEVEL") {
		opts = append(opts, htapmlog.WithLogLevelOption(slogLevelName(level)))
	}
	if !hasHTAPMLogEnv("ENABLE_CONSOLE") {
		opts = append(opts, htapmlog.WithEnableConsoleOption(false))
	}
	if !hasHTAPMLogEnv("CALLER_SKIP") {
		opts = append(opts, htapmlog.WithCallerSkipOption(4))
	}

	logger, err := htapmlog.NewLogger(htapmlog.NewDefaultConfig(), opts...)
	if err != nil {
		return nil, func() {}, fmt.Errorf("create ht-apm logger: %w", err)
	}

	return logger, func() {
		apm.FlushAndShutdown()
	}, nil
}

func hasHTAPMEnv() bool {
	return strings.TrimSpace(os.Getenv("HTAPM_APOLLO_ENV")) != "" ||
		strings.TrimSpace(os.Getenv("HTAPM_SYSNO")) != ""
}

func hasHTAPMLogEnv(name string) bool {
	return strings.TrimSpace(os.Getenv("HTAPMLOG_"+name)) != ""
}

func slogLevelName(level slog.Level) string {
	switch {
	case level <= slog.LevelDebug:
		return "debug"
	case level >= slog.LevelError:
		return "error"
	case level >= slog.LevelWarn:
		return "warn"
	default:
		return "info"
	}
}
