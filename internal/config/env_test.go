package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnvFileLoadsUnsetVarsOnly(t *testing.T) {
	t.Setenv("FASTCLAW_STORAGE_TYPE", "postgres")

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := []byte("" +
		"FASTCLAW_STORAGE_TYPE=sqlite\n" +
		"FASTCLAW_PORT=19001\n" +
		"FASTCLAW_BASE_PATH=\"/gru\"\n" +
		"FASTCLAW_LOG_LEVEL=debug # comment\n" +
		"FASTCLAW_STORAGE_DSN='postgres://demo:demo@127.0.0.1:5432/fastclaw?sslmode=disable'\n")
	if err := os.WriteFile(envPath, content, 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	t.Setenv("FASTCLAW_ENV_FILE", envPath)

	if err := loadDotEnvFile(); err != nil {
		t.Fatalf("loadDotEnvFile: %v", err)
	}

	if got := os.Getenv("FASTCLAW_STORAGE_TYPE"); got != "postgres" {
		t.Fatalf("FASTCLAW_STORAGE_TYPE overwritten: got %q", got)
	}
	if got := os.Getenv("FASTCLAW_PORT"); got != "19001" {
		t.Fatalf("FASTCLAW_PORT = %q, want 19001", got)
	}
	if got := os.Getenv("FASTCLAW_BASE_PATH"); got != "/gru" {
		t.Fatalf("FASTCLAW_BASE_PATH = %q, want /gru", got)
	}
	if got := os.Getenv("FASTCLAW_LOG_LEVEL"); got != "debug" {
		t.Fatalf("FASTCLAW_LOG_LEVEL = %q, want debug", got)
	}
	wantDSN := "postgres://demo:demo@127.0.0.1:5432/fastclaw?sslmode=disable"
	if got := os.Getenv("FASTCLAW_STORAGE_DSN"); got != wantDSN {
		t.Fatalf("FASTCLAW_STORAGE_DSN = %q, want %q", got, wantDSN)
	}
}

func TestParseDotEnvLine(t *testing.T) {
	tests := []struct {
		line string
		key  string
		val  string
		ok   bool
	}{
		{line: "FASTCLAW_PORT=18953", key: "FASTCLAW_PORT", val: "18953", ok: true},
		{line: "FASTCLAW_BASE_PATH=\"/gru\"", key: "FASTCLAW_BASE_PATH", val: "/gru", ok: true},
		{line: "FASTCLAW_LOG_LEVEL=debug # comment", key: "FASTCLAW_LOG_LEVEL", val: "debug", ok: true},
		{line: "FASTCLAW_STORAGE_DSN='postgres://u:p@127.0.0.1/db?sslmode=disable'", key: "FASTCLAW_STORAGE_DSN", val: "postgres://u:p@127.0.0.1/db?sslmode=disable", ok: true},
		{line: "export FASTCLAW_BIND=all", key: "export FASTCLAW_BIND", val: "all", ok: true},
		{line: "FASTCLAW_NOTE=\"a\\nb\"", key: "FASTCLAW_NOTE", val: "a\nb", ok: true},
		{line: "FASTCLAW_PORT", ok: false},
	}

	for _, tt := range tests {
		key, val, ok := parseDotEnvLine(tt.line)
		if key != tt.key || val != tt.val || ok != tt.ok {
			t.Fatalf("parseDotEnvLine(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.line, key, val, ok, tt.key, tt.val, tt.ok)
		}
	}
}
