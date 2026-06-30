package tools

import (
	"context"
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
}
