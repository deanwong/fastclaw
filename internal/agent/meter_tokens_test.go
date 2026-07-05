package agent

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
)

// TestMeterTokensCachesFullPromptSize pins the fix for the "ring collapses
// every cached turn" bug: caching providers report only the UNCACHED input in
// InputTokens and move reused history into CacheReadTokens. meterTokens must
// cache the SUM (true prompt size), not InputTokens alone — otherwise the
// context budget drops to just this turn's new tokens whenever caching hits.
func TestMeterTokensCachesFullPromptSize(t *testing.T) {
	ag := &Agent{contextWindow: 200000}
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")

	// Cached turn: 1k new tokens, 120k reused from cache, 5k freshly cached.
	ag.meterTokens(context.Background(), sess, provider.Usage{
		InputTokens:         1000,
		CacheReadTokens:     120000,
		CacheCreationTokens: 5000,
		OutputTokens:        400,
	})

	if got, want := sess.LastInputTokens(), 126000; got != want {
		t.Errorf("LastInputTokens = %d, want %d (input+cacheRead+cacheCreation)", got, want)
	}
}

// TestMeterTokensAnthropicNoCache: Anthropic sends no cache_control, so cache
// fields are zero and the sum equals InputTokens — the fix is a no-op there.
func TestMeterTokensAnthropicNoCache(t *testing.T) {
	ag := &Agent{contextWindow: 200000}
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")

	ag.meterTokens(context.Background(), sess, provider.Usage{
		InputTokens:  85000,
		OutputTokens: 1200,
	})

	if got, want := sess.LastInputTokens(), 85000; got != want {
		t.Errorf("LastInputTokens = %d, want %d", got, want)
	}
}
