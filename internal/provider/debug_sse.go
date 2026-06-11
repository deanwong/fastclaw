package provider

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// dumpHTTPRequest appends the exact outbound HTTP request body plus a
// copy-pasteable curl skeleton when FASTCLAW_DUMP_LLM_REQUEST is set.
// Secrets are redacted to shell placeholders so the dump is useful for
// reproduction without leaking credentials into log files.
func dumpHTTPRequest(providerName, model string, req *http.Request, body []byte) {
	if os.Getenv("FASTCLAW_DUMP_LLM_REQUEST") == "" || req == nil {
		return
	}
	path := os.Getenv("FASTCLAW_DUMP_LLM_REQUEST_FILE")
	if path == "" {
		home := os.Getenv("FASTCLAW_HOME")
		if home == "" {
			if h, err := os.UserHomeDir(); err == nil {
				home = h + "/.fastclaw"
			}
		}
		if home == "" {
			return
		}
		path = home + "/logs/llm-request.log"
	}
	_ = os.MkdirAll(filepathDir(path), 0o755)

	var b strings.Builder
	fmt.Fprintf(&b, "\n=== LLM REQUEST HTTP  ts=%s  provider=%s  model=%s ===\n",
		time.Now().Format(time.RFC3339Nano), providerName, model)
	fmt.Fprintf(&b, "request=%s %s\n", req.Method, req.URL.String())
	if len(req.Header) > 0 {
		b.WriteString("--- request headers ---\n")
		for k, vals := range req.Header {
			fmt.Fprintf(&b, "%s: %s\n", k, strings.Join(redactHeaderValues(k, vals), ", "))
		}
	}
	if len(body) > 0 {
		b.WriteString("--- request body ---\n")
		b.Write(body)
		if body[len(body)-1] != '\n' {
			b.WriteString("\n")
		}
	}
	b.WriteString("--- curl ---\n")
	b.WriteString(curlForRequest(req, body))
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteString("\n")
	}
	b.WriteString("=== END LLM REQUEST HTTP ===\n")

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprint(os.Stderr, b.String())
		return
	}
	defer f.Close()
	_, _ = f.WriteString(b.String())
}

type llmBodyDumpWriter struct {
	file *os.File
}

func openLLMBodyDump(providerName, endpoint, model string) io.WriteCloser {
	if os.Getenv("FASTCLAW_DUMP_LLM_BODY") == "" {
		return nil
	}
	path := os.Getenv("FASTCLAW_DUMP_LLM_BODY_FILE")
	if path == "" {
		home := os.Getenv("FASTCLAW_HOME")
		if home == "" {
			if h, err := os.UserHomeDir(); err == nil {
				home = h + "/.fastclaw"
			}
		}
		if home == "" {
			return nil
		}
		path = home + "/logs/llm-body.log"
	}
	_ = os.MkdirAll(filepathDir(path), 0o755)

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil
	}
	fmt.Fprintf(f, "\n=== LLM BODY  ts=%s  provider=%s  model=%s  endpoint=%s ===\n",
		time.Now().Format(time.RFC3339Nano), providerName, model, endpoint)
	return &llmBodyDumpWriter{file: f}
}

func (w *llmBodyDumpWriter) Write(p []byte) (int, error) {
	if w == nil || w.file == nil {
		return len(p), nil
	}
	return w.file.Write(p)
}

func (w *llmBodyDumpWriter) Close() error {
	if w == nil || w.file == nil {
		return nil
	}
	_, _ = w.file.WriteString("\n=== END LLM BODY ===\n")
	return w.file.Close()
}

func filepathDir(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

func redactHeaderValues(key string, vals []string) []string {
	if len(vals) == 0 {
		return nil
	}
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = redactHeaderValue(key, v)
	}
	return out
}

func redactHeaderValue(key, val string) string {
	switch strings.ToLower(key) {
	case "authorization":
		return "Bearer $OPENAI_API_KEY"
	case "x-api-key":
		return "$ANTHROPIC_API_KEY"
	default:
		return val
	}
}

func curlForRequest(req *http.Request, body []byte) string {
	var b strings.Builder
	fmt.Fprintf(&b, "curl -sS -N %s \\\n", shellQuote(req.URL.String()))
	fmt.Fprintf(&b, "  -X %s", req.Method)
	if len(req.Header) > 0 {
		for k, vals := range req.Header {
			for _, v := range redactHeaderValues(k, vals) {
				fmt.Fprintf(&b, " \\\n  -H %s", shellQuote(k+": "+v))
			}
		}
	}
	if len(body) > 0 {
		fmt.Fprintf(&b, " \\\n  --data-binary @- <<'JSON'\n%s\nJSON\n", string(body))
	} else {
		b.WriteString("\n")
	}
	return b.String()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
