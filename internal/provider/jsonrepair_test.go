package provider

import (
	"encoding/json"
	"testing"
)

func TestJSONRepairToolArgs(t *testing.T) {
	tests := []struct {
		name      string
		args      string
		truncated bool
		wantOK    bool
	}{
		{
			name:      "valid json not touched even when truncated flag set",
			args:      `{"path":"a","old_string":"b","new_string":"c"}`,
			truncated: true,
			wantOK:    false,
		},
		{
			name:      "valid json not repaired when not truncated",
			args:      `{"path":"a"}`,
			truncated: false,
			wantOK:    false,
		},
		{
			name:      "truncated missing closing brace repaired",
			args:      `{"path":"a","old_string":"b","new_string":"c"`,
			truncated: true,
			wantOK:    true,
		},
		{
			name:      "truncated mid-string value repaired",
			args:      `{"path":"a","old_string":"b","new_string":"line1\nline`,
			truncated: true,
			wantOK:    true,
		},
		{
			name:      "truncated but not flagged stays unmodified",
			args:      `{"path":"a","new_string":"c"`,
			truncated: false,
			wantOK:    false,
		},
		{
			name:      "empty args never repaired",
			args:      ``,
			truncated: true,
			wantOK:    false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := JSONRepairToolArgs(tt.args, tt.truncated)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v (repaired=%q)", ok, tt.wantOK, got)
			}
			if ok {
				if !json.Valid([]byte(got)) {
					t.Fatalf("repaired output not valid JSON: %q", got)
				}
				if got == tt.args {
					t.Fatalf("ok=true but output unchanged")
				}
			} else if got != tt.args {
				t.Fatalf("ok=false but output changed: in=%q out=%q", tt.args, got)
			}
		})
	}
}

func TestRepairTruncatedToolCallsOnlyOnLength(t *testing.T) {
	calls := []ToolCall{
		{ID: "t1", Type: "function", Function: FunctionCall{Name: "edit_file", Arguments: `{"path":"a","old_string":"b","new_string":"c"`}},
		{ID: "t2", Type: "function", Function: FunctionCall{Name: "edit_file", Arguments: `{"path":"d","old_string":"e","new_string":"f"`}},
	}
	// "length" → both repaired.
	n := repairTruncatedToolCalls(calls, "length", "openai-chat", "test/model")
	if n != 2 {
		t.Fatalf("repaired count = %d, want 2", n)
	}
	for i, c := range calls {
		if !json.Valid([]byte(c.Function.Arguments)) {
			t.Fatalf("call %d args not valid JSON after repair: %q", i, c.Function.Arguments)
		}
		if !c.Function.Truncated {
			t.Fatalf("call %d Truncated flag not set after repair", i)
		}
	}

	// "stop" → no repair pass, args stay malformed and Truncated stays false.
	calls2 := []ToolCall{
		{ID: "t1", Function: FunctionCall{Arguments: `{"a":"b"`}},
	}
	n2 := repairTruncatedToolCalls(calls2, "stop", "openai-chat", "test/model")
	if n2 != 0 {
		t.Fatalf("repaired count = %d, want 0 for non-length reason", n2)
	}
	if calls2[0].Function.Arguments != `{"a":"b"` {
		t.Fatalf("args mutated under non-length reason")
	}
	if calls2[0].Function.Truncated {
		t.Fatalf("Truncated flag set under non-length reason")
	}
}
