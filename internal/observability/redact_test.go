package observability

import (
	"testing"
)

func TestRedactTextOffMode(t *testing.T) {
	cfg := RedactionConfig{Mode: "off", MaxTextBytes: 0}
	input := `sk-1234567890abcdefghijkl is here`
	out := RedactText(input, cfg)
	if out != input {
		t.Errorf("mode=off should not modify text, got %q", out)
	}
}

func TestRedactJSONStripsCredentials(t *testing.T) {
	cfg := RedactionConfig{Mode: "strict", MaxTextBytes: 0}
	raw := `{"apiKey": "sk-secretabcdefghijk123"}`
	out := RedactJSON(raw, cfg)
	if out == raw {
		t.Error("credential in JSON should have been redacted")
	}
}
