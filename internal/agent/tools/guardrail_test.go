package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRegistryExecuteAppliesGuardrail(t *testing.T) {
	r := NewRegistry("", "")
	_, err := r.Execute(context.Background(), "exec", `{"command":"rm -rf /"}`)
	if err == nil {
		t.Fatal("Execute succeeded, want guardrail error")
	}
	if !strings.Contains(err.Error(), "dangerous command blocked") {
		t.Fatalf("err = %v, want dangerous command blocked", err)
	}
	var toolErr *ToolError
	if !errors.As(err, &toolErr) || toolErr.Kind != ToolErrorPolicyDenied || !toolErr.Terminal {
		t.Fatalf("err = %#v, want terminal policy_denied", err)
	}
}

func TestRegistryExecuteTerminalErrorDoesNotAddRetryInstruction(t *testing.T) {
	r := NewRegistry("", "")
	r.Register("deny", "deny", map[string]any{"type": "object"}, func(context.Context, json.RawMessage) (string, error) {
		return "blocked", TerminalToolError(ToolErrorPolicyDenied, errors.New("blocked by policy"))
	})
	out, err := r.Execute(context.Background(), "deny", `{}`)
	if err == nil {
		t.Fatal("Execute succeeded, want error")
	}
	if strings.Contains(out, "try a different approach") {
		t.Fatalf("terminal output contains retry instruction: %q", out)
	}
}
