package agent

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

// TestEstimateTokensIncludesOverhead pins that the estimate starts from the
// flat system+tools allowance even for an empty message list — so first-turn
// budgets don't badly under-count.
func TestEstimateTokensIncludesOverhead(t *testing.T) {
	if got := EstimateTokens(nil); got != estimateOverheadTokens {
		t.Errorf("EstimateTokens(nil) = %d, want %d (flat overhead)", got, estimateOverheadTokens)
	}
}

// TestEstimateTokensCountsAllFields checks that Content, Thinking,
// text ContentParts, and tool-call name+arguments all contribute.
func TestEstimateTokensCountsAllFields(t *testing.T) {
	base := EstimateTokens(nil)

	content := EstimateTokens([]provider.Message{{Role: "user", Content: string(make([]byte, 400))}})
	if content != base+100 {
		t.Errorf("content: got %d, want %d", content, base+100)
	}

	thinking := EstimateTokens([]provider.Message{{Role: "assistant", Thinking: string(make([]byte, 400))}})
	if thinking != base+100 {
		t.Errorf("thinking: got %d, want %d", thinking, base+100)
	}

	parts := EstimateTokens([]provider.Message{{
		Role:         "user",
		ContentParts: []provider.ContentPart{{Type: "text", Text: string(make([]byte, 400))}},
	}})
	if parts != base+100 {
		t.Errorf("content parts: got %d, want %d", parts, base+100)
	}

	tools := EstimateTokens([]provider.Message{{
		Role: "assistant",
		ToolCalls: []provider.ToolCall{{
			Function: provider.FunctionCall{Name: string(make([]byte, 40)), Arguments: string(make([]byte, 360))},
		}},
	}})
	if tools != base+100 {
		t.Errorf("tool calls: got %d, want %d", tools, base+100)
	}
}

// TestEstimateTokensSkipsImageParts pins that non-text content parts don't
// contribute (their cost can't be derived from a URL).
func TestEstimateTokensSkipsImageParts(t *testing.T) {
	base := EstimateTokens(nil)
	got := EstimateTokens([]provider.Message{{
		Role:         "user",
		ContentParts: []provider.ContentPart{{Type: "image_url", Text: string(make([]byte, 4000))}},
	}})
	if got != base {
		t.Errorf("image part counted: got %d, want %d", got, base)
	}
}

// TestCompactMessagesUnderThresholdNoOp: below threshold and not forced,
// CompactMessages returns the input untouched and un-pruned.
func TestCompactMessagesUnderThresholdNoOp(t *testing.T) {
	msgs := []provider.Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "hello"},
	}
	res, err := CompactMessages(msgs, 1000, 80000, t.TempDir(), nil, "m", false)
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	if res.Pruned {
		t.Error("should not prune below threshold")
	}
	if len(res.Messages) != len(msgs) {
		t.Errorf("messages mutated: got %d, want %d", len(res.Messages), len(msgs))
	}
}

// TestCompactMessagesForceBelowThreshold: force=true bypasses the threshold
// gate. With a short history (<= PruneTurnAge) there's nothing to prune, so it
// still no-ops on content but doesn't short-circuit on the threshold check.
func TestCompactMessagesForceBelowThreshold(t *testing.T) {
	msgs := []provider.Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "hello"},
	}
	res, err := CompactMessages(msgs, 10, 80000, t.TempDir(), nil, "m", true)
	if err != nil {
		t.Fatalf("compact force: %v", err)
	}
	// Nothing older than PruneTurnAge, so message list is unchanged, but the
	// force path still ran pruning (Pruned reflects "we attempted", content
	// identical).
	if len(res.Messages) != len(msgs) {
		t.Errorf("short forced history changed: got %d, want %d", len(res.Messages), len(msgs))
	}
}

// TestCompactMessagesPrunesLongToolResults: over threshold with old bulky tool
// results, pruning replaces their content with the placeholder and reports
// Pruned=true — without needing the summarizer (stays under threshold after
// pruning via the delta accounting).
func TestCompactMessagesPrunesLongToolResults(t *testing.T) {
	var msgs []provider.Message
	// One old, bulky tool result that pruning will strip.
	bulky := string(make([]byte, 8000))
	msgs = append(msgs,
		provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{{ID: "t1"}}},
		provider.Message{Role: "tool", ToolCallID: "t1", Content: bulky},
	)
	// Pad past PruneTurnAge so the bulky tool msg is "old".
	for i := 0; i < PruneTurnAge; i++ {
		msgs = append(msgs, provider.Message{Role: "user", Content: "x"})
	}

	// used just over threshold so the gate opens; pruning removes the bulky
	// tool result's ~2000 tokens, dropping under threshold → no summarize.
	used := 81000
	res, err := CompactMessages(msgs, used, 80000, t.TempDir(), nil, "m", false)
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	if !res.Pruned {
		t.Fatal("expected Pruned=true when over threshold with old tool results")
	}
	if res.Messages[1].Content != truncatedPlaceholder {
		t.Errorf("old tool result not pruned: %q", res.Messages[1].Content)
	}
}

// TestCompactMessagesCompressesWhenPruningInsufficient: over threshold and
// still over after pruning → summarizer runs and the output is [summary, tail].
func TestCompactMessagesCompressesWhenPruningInsufficient(t *testing.T) {
	var msgs []provider.Message
	for i := 0; i < PruneTurnAge+10; i++ {
		msgs = append(msgs,
			provider.Message{Role: "user", Content: "real question", Origin: provider.OriginUser},
			provider.Message{Role: "assistant", Content: "real answer", Origin: provider.OriginUser},
		)
	}

	f := &fakeSummarizer{}
	// used stays high even after pruning (no bulky tool results to strip),
	// so compression path runs.
	res, err := CompactMessages(msgs, 200000, 80000, t.TempDir(), f, "m", false)
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	if !res.Pruned {
		t.Error("expected Pruned=true")
	}
	if len(res.Messages) == 0 || res.Messages[0].Role != "user" {
		t.Fatalf("expected summary as first message, got %+v", res.Messages)
	}
	if f.gotSummaryRequest == "" {
		t.Error("summarizer was never called")
	}
}
