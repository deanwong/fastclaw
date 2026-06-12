package provider

import "strings"

// parseSSEDataLine accepts both `data:foo` and `data: foo`.
// RFC 8895 / common SSE emitters allow the optional single space after
// the colon, and several OpenAI-compatible gateways omit it.
func parseSSEDataLine(line string) (string, bool) {
	if !strings.HasPrefix(line, "data:") {
		return "", false
	}
	data := strings.TrimPrefix(line, "data:")
	if strings.HasPrefix(data, " ") {
		data = data[1:]
	}
	return data, true
}
