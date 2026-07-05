package agent

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
)

func TestComputeBudget(t *testing.T) {
	b := ComputeBudget(100000, 200000)
	if b.Used != 100000 || b.Window != 200000 {
		t.Errorf("used/window = %d/%d, want 100000/200000", b.Used, b.Window)
	}
	if b.Percent != 0.5 {
		t.Errorf("percent = %v, want 0.5", b.Percent)
	}
	if b.Threshold != int(200000*CompactionThresholdRatio) {
		t.Errorf("threshold = %d, want %d", b.Threshold, int(200000*CompactionThresholdRatio))
	}
	if b.OverThreshold() {
		t.Error("50%% usage should not be over threshold")
	}
}

func TestComputeBudgetOverThreshold(t *testing.T) {
	b := ComputeBudget(170000, 200000) // 85% > 80% threshold
	if !b.OverThreshold() {
		t.Errorf("used %d >= threshold %d should be over", b.Used, b.Threshold)
	}
}

func TestComputeBudgetZeroWindowFallsBack(t *testing.T) {
	b := ComputeBudget(1000, 0)
	if b.Window != config.DefaultContextWindow {
		t.Errorf("window = %d, want fallback %d", b.Window, config.DefaultContextWindow)
	}
	if b.Percent == 0 && b.Used > 0 {
		// guard against divide-by-zero producing NaN/Inf
		t.Error("percent should be a finite non-zero value")
	}
}

func TestComputeBudgetNegativeUsedClamped(t *testing.T) {
	b := ComputeBudget(-500, 200000)
	if b.Used != 0 {
		t.Errorf("used = %d, want 0 (negative clamped)", b.Used)
	}
}

func TestComputeBudgetOverflowPercentCanExceedOne(t *testing.T) {
	b := ComputeBudget(220000, 200000)
	if b.Percent <= 1.0 {
		t.Errorf("percent = %v, want > 1.0 for an overflowed request", b.Percent)
	}
}

// contextUsedTokens prefers the provider-reported InputTokens when present,
// and falls back to a chars/4 estimate over the message list otherwise.
func TestContextUsedTokensPrefersProviderCount(t *testing.T) {
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	sess.SetLastInputTokens(42000)

	msgs := []provider.Message{{Role: "user", Content: "hello"}}
	if got := contextUsedTokens(sess, msgs); got != 42000 {
		t.Errorf("used = %d, want 42000 (provider count preferred)", got)
	}
}

func TestContextUsedTokensFallsBackToEstimate(t *testing.T) {
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	// No SetLastInputTokens call → LastInputTokens() == 0 → estimate path.
	msgs := []provider.Message{{Role: "user", Content: "hello world"}}
	want := EstimateTokens(msgs)
	if got := contextUsedTokens(sess, msgs); got != want {
		t.Errorf("used = %d, want estimate %d", got, want)
	}
}

func TestContextUsedTokensNilSession(t *testing.T) {
	msgs := []provider.Message{{Role: "user", Content: "hi"}}
	want := EstimateTokens(msgs)
	if got := contextUsedTokens(nil, msgs); got != want {
		t.Errorf("used = %d, want estimate %d for nil session", got, want)
	}
}
