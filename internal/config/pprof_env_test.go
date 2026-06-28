package config

import "testing"

func TestLoadEnvDefaultsPProfOff(t *testing.T) {
	unsetEnvForTest(t, "FASTCLAW_PPROF_ENABLED")
	unsetEnvForTest(t, "FASTCLAW_PPROF_ADDR")

	cfg := LoadEnv()

	if cfg.PProf.Enabled {
		t.Fatal("pprof should default to disabled")
	}
	if cfg.PProf.Addr != "" {
		t.Fatalf("pprof addr = %q, want empty", cfg.PProf.Addr)
	}
}

func TestLoadEnvReadsPProfConfig(t *testing.T) {
	t.Setenv("FASTCLAW_PPROF_ENABLED", "1")
	t.Setenv("FASTCLAW_PPROF_ADDR", "127.0.0.1:6061")

	cfg := LoadEnv()

	if !cfg.PProf.Enabled {
		t.Fatal("pprof should be enabled")
	}
	if got := cfg.PProf.Addr; got != "127.0.0.1:6061" {
		t.Fatalf("pprof addr = %q", got)
	}
}
