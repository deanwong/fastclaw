package agent

import (
	"context"
	"testing"
)

func TestBufferedTurnDeliveryAttachesSink(t *testing.T) {
	delivery := NewBufferedTurnDelivery()
	ctx := delivery.Attach(context.Background())

	if TurnSinkFromContext(ctx) == nil {
		t.Fatal("missing turn sink")
	}
	if err := emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": "hello"}}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if got := delivery.Buffer.Content(); got != "hello" {
		t.Fatalf("buffer content = %q, want hello", got)
	}
}

func TestCompositeTurnDeliveryFansOut(t *testing.T) {
	buffer := NewBufferedTurnDelivery()
	var sawEvent bool
	custom := TurnDeliveryFunc(func(ctx context.Context) TurnSink {
		return TurnSinkFunc(func(context.Context, TurnEvent) error {
			sawEvent = true
			return nil
		})
	})
	ctx := NewCompositeTurnDelivery(buffer, custom).Attach(context.Background())

	if err := emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": "hello"}}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if got := buffer.Buffer.Content(); got != "hello" {
		t.Fatalf("buffer content = %q, want hello", got)
	}
	if !sawEvent {
		t.Fatal("custom delivery did not receive event")
	}
}
