package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathsUsesFASTCLAWLogFile(t *testing.T) {
	t.Setenv("FASTCLAW_LOG_FILE", "/tmp/fastclaw/custom.log")

	_, logFile, logDir, err := Paths()
	if err != nil {
		t.Fatalf("Paths: %v", err)
	}
	if logFile != "/tmp/fastclaw/custom.log" {
		t.Fatalf("logFile = %q, want custom path", logFile)
	}
	if logDir != "/tmp/fastclaw" {
		t.Fatalf("logDir = %q, want /tmp/fastclaw", logDir)
	}
}

func TestPathsUsesFASTCLAWPIDFile(t *testing.T) {
	t.Setenv("FASTCLAW_PID_FILE", "/tmp/fastclaw/run/daemon.pid")

	pidFile, _, _, err := Paths()
	if err != nil {
		t.Fatalf("Paths: %v", err)
	}
	if pidFile != "/tmp/fastclaw/run/daemon.pid" {
		t.Fatalf("pidFile = %q, want custom path", pidFile)
	}
}

func TestRotatingFileWriterRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.log")

	w, err := newRotatingFileWriter(path, 10, 2)
	if err != nil {
		t.Fatalf("newRotatingFileWriter: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })

	if _, err := w.Write([]byte("12345\n")); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if _, err := w.Write([]byte("67890\n")); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if _, err := w.Write([]byte("abc\n")); err != nil {
		t.Fatalf("third write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read current: %v", err)
	}
	rotated, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("read rotated: %v", err)
	}
	if strings.TrimSpace(string(current)) != "67890\nabc" {
		t.Fatalf("current log = %q, want second and third writes", string(current))
	}
	if strings.TrimSpace(string(rotated)) != "12345" {
		t.Fatalf("rotated log = %q, want first write", string(rotated))
	}
}

func TestLoadLogRotationConfigUsesEnv(t *testing.T) {
	t.Setenv("FASTCLAW_LOG_MAX_SIZE_MB", "12")
	t.Setenv("FASTCLAW_LOG_MAX_BACKUPS", "7")

	maxBytes, maxBackups := loadLogRotationConfig()
	if maxBytes != 12*1024*1024 {
		t.Fatalf("maxBytes = %d, want %d", maxBytes, 12*1024*1024)
	}
	if maxBackups != 7 {
		t.Fatalf("maxBackups = %d, want 7", maxBackups)
	}
}

func TestLoadLogRotationConfigFallsBackOnInvalidEnv(t *testing.T) {
	t.Setenv("FASTCLAW_LOG_MAX_SIZE_MB", "0")
	t.Setenv("FASTCLAW_LOG_MAX_BACKUPS", "-1")

	maxBytes, maxBackups := loadLogRotationConfig()
	if maxBytes != defaultLogRotateMaxBytes {
		t.Fatalf("maxBytes = %d, want default %d", maxBytes, defaultLogRotateMaxBytes)
	}
	if maxBackups != defaultLogRotateBackups {
		t.Fatalf("maxBackups = %d, want default %d", maxBackups, defaultLogRotateBackups)
	}
}

func TestRotatingFileWriterTruncatesWhenBackupsDisabled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.log")

	w, err := newRotatingFileWriter(path, 10, 0)
	if err != nil {
		t.Fatalf("newRotatingFileWriter: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })

	if _, err := w.Write([]byte("12345\n")); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if _, err := w.Write([]byte("67890\n")); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read current: %v", err)
	}
	if strings.TrimSpace(string(current)) != "67890" {
		t.Fatalf("current log = %q, want second write only", string(current))
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("unexpected backup file: err=%v", err)
	}
}
