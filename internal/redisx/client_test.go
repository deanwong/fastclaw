package redisx

import "testing"

func TestParseRedisURLStandalone(t *testing.T) {
	cfg, err := ParseRedisURL("redis://user:pass@127.0.0.1:6379/2?clientName=fastclaw&poolSize=8")
	if err != nil {
		t.Fatalf("ParseRedisURL returned error: %v", err)
	}
	if cfg.Mode != ModeStandalone {
		t.Fatalf("Mode = %q, want %q", cfg.Mode, ModeStandalone)
	}
	if cfg.Addr != "127.0.0.1:6379" || len(cfg.Addrs) != 1 || cfg.Addrs[0] != cfg.Addr {
		t.Fatalf("addr parse mismatch: addr=%q addrs=%v", cfg.Addr, cfg.Addrs)
	}
	if cfg.Username != "user" || cfg.Password != "pass" {
		t.Fatalf("auth parse mismatch: username=%q password=%q", cfg.Username, cfg.Password)
	}
	if cfg.DB != 2 || cfg.ClientName != "fastclaw" || cfg.PoolSize != 8 {
		t.Fatalf("option parse mismatch: db=%d clientName=%q poolSize=%d", cfg.DB, cfg.ClientName, cfg.PoolSize)
	}
}

func TestParseRedisURLCluster(t *testing.T) {
	cfg, err := ParseRedisURL("redis://127.0.0.1:6379?mode=cluster&addrs=10.0.0.1:6379,10.0.0.2:6379")
	if err != nil {
		t.Fatalf("ParseRedisURL returned error: %v", err)
	}
	if cfg.Mode != ModeCluster {
		t.Fatalf("Mode = %q, want %q", cfg.Mode, ModeCluster)
	}
	if len(cfg.Addrs) != 2 || cfg.Addrs[0] != "10.0.0.1:6379" || cfg.Addrs[1] != "10.0.0.2:6379" {
		t.Fatalf("cluster addrs mismatch: %v", cfg.Addrs)
	}
}

func TestParseRedisURLSentinel(t *testing.T) {
	cfg, err := ParseRedisURL("redis://127.0.0.1:26379/1?mode=sentinel&master=mymaster&addrs=10.0.0.1:26379,10.0.0.2:26379")
	if err != nil {
		t.Fatalf("ParseRedisURL returned error: %v", err)
	}
	if cfg.Mode != ModeSentinel || cfg.MasterName != "mymaster" || cfg.DB != 1 {
		t.Fatalf("sentinel parse mismatch: mode=%q master=%q db=%d", cfg.Mode, cfg.MasterName, cfg.DB)
	}
	if len(cfg.Addrs) != 2 {
		t.Fatalf("sentinel addrs length = %d, want 2", len(cfg.Addrs))
	}
}

func TestParseRedisURLRequiresURL(t *testing.T) {
	if _, err := ParseRedisURL(""); err == nil {
		t.Fatal("ParseRedisURL empty url returned nil error")
	}
}

func TestNewUniversalClientRejectsClusterDB(t *testing.T) {
	_, err := NewUniversalClient(Config{
		Mode:  ModeCluster,
		Addrs: []string{"127.0.0.1:6379"},
		DB:    1,
	})
	if err == nil {
		t.Fatal("NewUniversalClient accepted DB in cluster mode")
	}
}
