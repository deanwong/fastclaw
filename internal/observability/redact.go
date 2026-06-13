package observability

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// credentialPattern matches common API key / secret patterns so they are
// never accidentally exported to Langfuse.
var credentialPattern = regexp.MustCompile(
	`(?i)(sk-[A-Za-z0-9]{20,}|` +
		`pk-[A-Za-z0-9]{20,}|` +
		`Bearer\s+[A-Za-z0-9._\-]{20,}|` +
		`(?:api_?key|secret|token|password)\s*[=:]\s*["']?[A-Za-z0-9._\-]{10,}["']?)`,
)

// RedactText applies scrubbing rules according to cfg and returns a safe
// string suitable for export to Langfuse. Returns "" when the mode is
// "strict" or "balanced" and the text could not be safely truncated.
func RedactText(text string, cfg RedactionConfig) string {
	if cfg.Mode == "off" {
		return text
	}
	// Remove credential-like patterns.
	text = credentialPattern.ReplaceAllString(text, "[REDACTED]")
	// Cap by byte length.
	if cfg.MaxTextBytes > 0 && len(text) > cfg.MaxTextBytes {
		// Trim to a rune boundary.
		b := []byte(text)[:cfg.MaxTextBytes]
		for !utf8.Valid(b) && len(b) > 0 {
			b = b[:len(b)-1]
		}
		text = string(b) + "…[truncated]"
	}
	return strings.TrimSpace(text)
}

// RedactJSON redacts credential-like values inside a JSON string.
// Used for tool argument / result capture.
func RedactJSON(raw string, cfg RedactionConfig) string {
	if cfg.Mode == "off" {
		return raw
	}
	result := credentialPattern.ReplaceAllString(raw, `"[REDACTED]"`)
	if cfg.MaxTextBytes > 0 && len(result) > cfg.MaxTextBytes {
		result = result[:cfg.MaxTextBytes] + "…[truncated]"
	}
	return result
}
