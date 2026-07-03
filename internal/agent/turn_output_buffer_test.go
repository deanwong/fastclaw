package agent

import (
	"context"
	"testing"
)

func TestUserCancelledTerminationContentUsesPartialOutput(t *testing.T) {
	ctx := contextWithTurnOutputBuffer(context.Background(), 1024)
	appendTurnOutput(ctx, "partial answer")

	content, extra := userCancelledTerminationContentForTurn(ctx)

	if content != "partial answer" {
		t.Fatalf("content = %q, want partial answer", content)
	}
	if len(extra) != 0 {
		t.Fatalf("extra = %#v, want empty", extra)
	}
}

func TestUserCancelledTerminationContentFallsBackWithoutPartialOutput(t *testing.T) {
	ctx := contextWithTurnOutputBuffer(context.Background(), 1024)

	content, extra := userCancelledTerminationContentForTurn(ctx)

	if content != userCancelledTerminationContent() {
		t.Fatalf("content = %q, want fallback", content)
	}
	if len(extra) != 0 {
		t.Fatalf("extra = %#v, want empty", extra)
	}
}

func TestTurnOutputBufferBoundsAndKeepsValidUTF8(t *testing.T) {
	ctx := contextWithTurnOutputBuffer(context.Background(), 5)
	appendTurnOutput(ctx, "你好abc")

	content, truncated := userCancelledTerminationContentForTurn(ctx)

	if content != "你" {
		t.Fatalf("content = %q, want valid UTF-8 prefix", content)
	}
	if !truncated["partialOutputTruncated"].(bool) {
		t.Fatalf("extra = %#v, want partialOutputTruncated", truncated)
	}
}

func TestTurnOutputBufferDoesNotDuplicateFinalContentAfterDeltas(t *testing.T) {
	ctx := contextWithTurnOutputBuffer(context.Background(), 1024)
	appendTurnOutput(ctx, "partial ")
	appendTurnOutput(ctx, "answer")
	appendTurnOutputContent(ctx, "partial answer")

	content, _ := turnOutputSnapshot(ctx)

	if content != "partial answer" {
		t.Fatalf("content = %q, want partial answer", content)
	}
}
