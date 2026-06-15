package agent

import "testing"

func TestToolFailureSummaryAllowsNilErrorForContentFailures(t *testing.T) {
	content := "HTTP 500: upstream unavailable\nretry later"
	if !isFailedToolResult(nil, content) {
		t.Fatal("expected HTTP 5xx content to be classified as failed")
	}
	if got := toolFailureSummary(nil, content); got != "HTTP 500: upstream unavailable" {
		t.Fatalf("summary = %q, want first content line", got)
	}
}
