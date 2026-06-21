package gateway

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestResolveWeComWSURL(t *testing.T) {
	t.Setenv("FASTCLAW_WECOM_WS_URL", "wss://wecom.internal.example.com")

	if got := resolveWeComWSURL(config.AccountConfig{}); got != "wss://wecom.internal.example.com" {
		t.Fatalf("resolveWeComWSURL(env) = %q", got)
	}

	acct := config.AccountConfig{BaseURL: "  wss://account.example.com/ws  "}
	if got := resolveWeComWSURL(acct); got != "wss://account.example.com/ws" {
		t.Fatalf("resolveWeComWSURL(account) = %q", got)
	}
}
