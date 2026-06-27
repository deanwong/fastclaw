package provider

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestProviderFilepathDir(t *testing.T) {
	if got := filepathDir("/tmp/a/b.log"); got != "/tmp/a" {
		t.Fatalf("filepathDir absolute = %q", got)
	}
	if got := filepathDir("b.log"); got != "." {
		t.Fatalf("filepathDir relative = %q", got)
	}
}

func TestOpenLLMBodyDumpWritesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "llm-body.log")
	t.Setenv("FASTCLAW_DUMP_LLM_BODY", "1")
	t.Setenv("FASTCLAW_DUMP_LLM_BODY_FILE", path)

	w := openLLMBodyDump("openai-chat", "https://example.invalid/v1", "gpt-test")
	if w == nil {
		t.Fatal("openLLMBodyDump returned nil")
	}
	if _, err := io.WriteString(w, "raw-body"); err != nil {
		t.Fatalf("write dump: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close dump: %v", err)
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	text := string(body)
	for _, want := range []string{
		"provider=openai-chat",
		"model=gpt-test",
		"endpoint=https://example.invalid/v1",
		"raw-body",
		"=== END LLM BODY ===",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("dump missing %q in:\n%s", want, text)
		}
	}
}

func TestDumpHTTPRequestWritesCurlAndRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "llm-request.log")
	t.Setenv("FASTCLAW_DUMP_LLM_REQUEST", "1")
	t.Setenv("FASTCLAW_DUMP_LLM_REQUEST_FILE", path)

	req, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1/chat/completions", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret-token")
	body := []byte(`{"model":"gpt-test","stream":true}`)

	dumpHTTPRequest("openai-chat", "gpt-test", req, body)

	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	text := string(out)
	for _, want := range []string{
		"provider=openai-chat",
		"request=POST https://example.invalid/v1/chat/completions",
		"Authorization: Bearer $OPENAI_API_KEY",
		`{"model":"gpt-test","stream":true}`,
		"curl -sS -N",
		"--data-binary @- <<'JSON'",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("dump missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "secret-token") {
		t.Fatalf("secret leaked in dump:\n%s", text)
	}
}

func TestDumpHTTPRequestDefaultsToRuntimeLogsDir(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	t.Setenv("FASTCLAW_RUNTIME_ROOT", runtimeRoot)
	t.Setenv("FASTCLAW_DUMP_LLM_REQUEST", "1")
	t.Setenv("FASTCLAW_DUMP_LLM_REQUEST_FILE", "")

	req, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1/chat/completions", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	dumpHTTPRequest("openai-chat", "gpt-test", req, nil)

	path := filepath.Join(runtimeRoot, "logs", "llm-request.log")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected dump at runtime logs dir: %v", err)
	}
}

func TestOpenLLMBodyDumpDefaultsToRuntimeLogsDir(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	t.Setenv("FASTCLAW_RUNTIME_ROOT", runtimeRoot)
	t.Setenv("FASTCLAW_DUMP_LLM_BODY", "1")
	t.Setenv("FASTCLAW_DUMP_LLM_BODY_FILE", "")

	w := openLLMBodyDump("openai-chat", "https://example.invalid/v1", "gpt-test")
	if w == nil {
		t.Fatal("openLLMBodyDump returned nil")
	}
	_ = w.Close()

	path := filepath.Join(runtimeRoot, "logs", "llm-body.log")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected dump at runtime logs dir: %v", err)
	}
}

func TestRuntimeLogsDirAvailableFromConfig(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	t.Setenv("FASTCLAW_RUNTIME_ROOT", runtimeRoot)

	got, err := config.RuntimeLogsDir()
	if err != nil {
		t.Fatalf("RuntimeLogsDir: %v", err)
	}
	want := filepath.Join(runtimeRoot, "logs")
	if got != want {
		t.Fatalf("RuntimeLogsDir = %q, want %q", got, want)
	}
}
