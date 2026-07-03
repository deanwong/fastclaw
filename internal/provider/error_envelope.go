package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

// handlePossibleErrorEnvelope checks whether an HTTP-200 response is actually
// a JSON error envelope from a MaaS-style provider. If so, it returns an
// APIError with a user-facing Message extracted from the envelope and closes
// the response body. If not, it leaves the response body open for normal SSE
// parsing.
func (p *OpenAIProvider) handlePossibleErrorEnvelope(resp *http.Response) error {
	if p.errorEnvelope == nil || !p.errorEnvelope.Enabled {
		return nil
	}
	if !isJSONContentType(resp.Header.Get("Content-Type")) {
		return nil
	}

	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return fmt.Errorf("read response body: %w", err)
	}

	env, ok := parseErrorEnvelope(body, p.errorEnvelope)
	if !ok {
		// Body is JSON but not a recognized error envelope. Treat it as an
		// error anyway because we expected SSE for a successful stream.
		return &APIError{StatusCode: resp.StatusCode, Body: string(body)}
	}

	return &APIError{
		StatusCode: resp.StatusCode,
		Body:       string(body),
		Message:    resolveErrorMessage(env, p.errorEnvelope),
	}
}

func isJSONContentType(ct string) bool {
	ct = strings.TrimSpace(strings.ToLower(ct))
	return ct == "application/json" || strings.HasPrefix(ct, "application/json;")
}

// errorEnvelope is the minimal shape shared by MaaS-style providers.
type errorEnvelope struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

func parseErrorEnvelope(body []byte, cfg *config.ErrorEnvelopeConfig) (*errorEnvelope, bool) {
	codeField := "code"
	msgField := "msg"
	if cfg != nil {
		if cfg.CodeField != "" {
			codeField = cfg.CodeField
		}
		if cfg.MsgField != "" {
			msgField = cfg.MsgField
		}
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, false
	}

	codeRaw, codeOK := raw[codeField]
	msgRaw, msgOK := raw[msgField]
	if !codeOK || !msgOK {
		return nil, false
	}

	var code int
	if err := json.Unmarshal(codeRaw, &code); err != nil {
		// Some providers send code as a string.
		var codeStr string
		if err := json.Unmarshal(codeRaw, &codeStr); err != nil || codeStr == "" {
			return nil, false
		}
		if _, err := fmt.Sscanf(codeStr, "%d", &code); err != nil {
			return nil, false
		}
	}

	// 0 and 200 are treated as success codes; do not interpret them as errors.
	if code == 0 || code == http.StatusOK {
		return nil, false
	}

	var msg string
	if err := json.Unmarshal(msgRaw, &msg); err != nil {
		return nil, false
	}

	return &errorEnvelope{Code: code, Msg: msg}, true
}

func resolveErrorMessage(env *errorEnvelope, cfg *config.ErrorEnvelopeConfig) string {
	if cfg != nil {
		if tmpl, ok := cfg.Handlers[env.Code]; ok {
			if msg := applyErrorTemplate(tmpl, env.Msg); msg != "" {
				return msg
			}
		}
	}

	// Fallback: if Msg is itself a JSON object with error.message, extract it.
	if nested := extractNestedErrorMessage(env.Msg); nested != "" {
		return nested
	}

	if env.Msg != "" {
		return env.Msg
	}

	return fmt.Sprintf("provider error (code %d)", env.Code)
}

func applyErrorTemplate(tmpl, msg string) string {
	out := tmpl
	if strings.Contains(out, "{{.msg}}") {
		out = strings.ReplaceAll(out, "{{.msg}}", msg)
	}
	if strings.Contains(out, "{{.error.message}}") {
		nested := extractNestedErrorMessage(msg)
		if nested == "" {
			nested = msg
		}
		out = strings.ReplaceAll(out, "{{.error.message}}", nested)
	}
	return strings.TrimSpace(out)
}

func extractNestedErrorMessage(raw string) string {
	var wrapper struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &wrapper); err != nil {
		return ""
	}
	return wrapper.Error.Message
}
