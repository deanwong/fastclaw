package agent

import (
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func TestDefaultClientCapsForInboundMarksIMSplitReply(t *testing.T) {
	if !defaultClientCapsForInbound(bus.InboundMessage{Channel: "telegram"}).SupportsSplitReply {
		t.Fatal("telegram should support split replies")
	}
	if defaultClientCapsForInbound(bus.InboundMessage{Channel: "web"}).SupportsSplitReply {
		t.Fatal("web should not support split replies")
	}
}

func TestRenderChannelHintsUsesClientCaps(t *testing.T) {
	if got := renderChannelHints(bus.InboundMessage{Channel: "telegram"}, false); got != "" {
		t.Fatalf("disabled split hint = %q, want empty", got)
	}
	if got := renderChannelHints(bus.InboundMessage{Channel: "web"}, true); got != "" {
		t.Fatalf("web split hint = %q, want empty", got)
	}
	got := renderChannelHints(bus.InboundMessage{Channel: "telegram"}, true)
	if !strings.Contains(got, "## Reply Format") {
		t.Fatalf("missing reply format hint: %q", got)
	}
}
