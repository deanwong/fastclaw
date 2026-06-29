package agent

import (
	"context"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"testing"
)

func TestNewBufferedTurnRequestSetsDefaults(t *testing.T) {
	req := newBufferedTurnRequest(bus.InboundMessage{Channel: "telegram"})

	if req.Output != TurnOutputBuffered {
		t.Fatalf("output = %q, want %q", req.Output, TurnOutputBuffered)
	}
	if req.Options.StreamModelOutput {
		t.Fatal("buffered request should not stream model output")
	}
	if !req.Options.EnableSteering {
		t.Fatal("steering should default enabled")
	}
	if !req.Options.ClientCaps.SupportsSplitReply {
		t.Fatal("telegram should support split replies")
	}
}

func TestNewStreamTurnRequestSetsStreamOptions(t *testing.T) {
	req := newStreamTurnRequest(bus.InboundMessage{Channel: "web"})

	if req.Output != TurnOutputStream {
		t.Fatalf("output = %q, want %q", req.Output, TurnOutputStream)
	}
	if !req.Options.StreamModelOutput {
		t.Fatal("stream request should stream model output")
	}
	if !req.Options.CaptureDeltas {
		t.Fatal("stream request should capture deltas")
	}
	if req.Options.ClientCaps.SupportsSplitReply {
		t.Fatal("web should not support split replies")
	}
}

func TestTurnRequestAttachDeliveryPreservesExistingSink(t *testing.T) {
	existing := NewBufferedTurnSink()
	ctx := ContextWithTurnSink(context.Background(), existing)
	req := newBufferedTurnRequest(bus.InboundMessage{Channel: "web"})

	ctx = req.AttachDelivery(ctx)
	if err := emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": "hello"}}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if got := existing.Content(); got != "hello" {
		t.Fatalf("existing sink content = %q, want hello", got)
	}
}
