package tools

import (
	"context"
	"errors"
	"testing"
)

func TestClassifyToolErrorTextUnknownToolIsRecoverable(t *testing.T) {
	kind, terminal := ClassifyToolErrorText("Unknown tool: web_search")
	if kind != ToolErrorUnsupported {
		t.Fatalf("kind = %q, want %q", kind, ToolErrorUnsupported)
	}
	if terminal {
		t.Fatal("unknown tool should be recoverable")
	}
}

func TestClassifyToolErrorTextTerminalErrorsStayTerminal(t *testing.T) {
	tests := []struct {
		name string
		text string
		kind ToolErrorKind
	}{
		{name: "quota", text: "workspace: quota exceeded", kind: ToolErrorQuotaExceeded},
		{name: "policy", text: "dangerous command blocked", kind: ToolErrorPolicyDenied},
		{name: "unsupported", text: "unsupported provider", kind: ToolErrorUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, terminal := ClassifyToolErrorText(tt.text)
			if kind != tt.kind {
				t.Fatalf("kind = %q, want %q", kind, tt.kind)
			}
			if !terminal {
				t.Fatal("error should remain terminal")
			}
		})
	}
}

func TestRegistryExecuteUnknownToolIsRecoverable(t *testing.T) {
	r := NewRegistry("", "")
	_, err := r.Execute(context.Background(), "web_search", `{}`)
	if err == nil {
		t.Fatal("Execute succeeded, want error")
	}
	var toolErr *ToolError
	if !errors.As(err, &toolErr) {
		t.Fatalf("err = %T %v, want ToolError", err, err)
	}
	if toolErr.Kind != ToolErrorUnsupported {
		t.Fatalf("kind = %q, want %q", toolErr.Kind, ToolErrorUnsupported)
	}
	if toolErr.Terminal {
		t.Fatal("unknown tool should be recoverable")
	}
}
