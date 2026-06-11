package provider

import "testing"

func TestParseSSEDataLine(t *testing.T) {
	tests := []struct {
		line string
		want string
		ok   bool
	}{
		{line: `data: {"x":1}`, want: `{"x":1}`, ok: true},
		{line: `data:{"x":1}`, want: `{"x":1}`, ok: true},
		{line: `data:[DONE]`, want: `[DONE]`, ok: true},
		{line: `event: message`, want: ``, ok: false},
	}
	for _, tt := range tests {
		got, ok := parseSSEDataLine(tt.line)
		if ok != tt.ok || got != tt.want {
			t.Fatalf("parseSSEDataLine(%q) = (%q, %v), want (%q, %v)", tt.line, got, ok, tt.want, tt.ok)
		}
	}
}
