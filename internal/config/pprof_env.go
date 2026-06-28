package config

import "os"

// EnvPProf controls the optional net/http/pprof debug endpoint.
// It is disabled by default because pprof can expose goroutine stacks,
// command-line arguments, heap data, and file paths.
type EnvPProf struct {
	Enabled bool
	Addr    string
}

func loadPProfEnv(cfg *EnvConfig) {
	if v := os.Getenv("FASTCLAW_PPROF_ENABLED"); v != "" {
		cfg.PProf.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_PPROF_ADDR"); v != "" {
		cfg.PProf.Addr = v
	}
}
