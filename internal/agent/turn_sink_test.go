package agent

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestBufferedTurnSinkRecordsEventsAndContent(t *testing.T) {
	sink := NewBufferedTurnSink()
	ctx := context.Background()

	if err := sink.Emit(ctx, TurnEvent{Type: "content_delta", Data: map[string]any{"delta": "hel"}}); err != nil {
		t.Fatalf("emit delta: %v", err)
	}
	if err := sink.Emit(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": "lo"}}); err != nil {
		t.Fatalf("emit content: %v", err)
	}
	if err := sink.Emit(ctx, TurnEvent{Type: "tool_call", Data: map[string]any{"name": "exec"}}); err != nil {
		t.Fatalf("emit tool: %v", err)
	}

	if got := sink.Content(); got != "hello" {
		t.Fatalf("content = %q, want hello", got)
	}
	events := sink.Events()
	if len(events) != 3 {
		t.Fatalf("events len = %d, want 3", len(events))
	}
	if events[0].Type != "content_delta" || events[1].Type != "content" || events[2].Type != "tool_call" {
		t.Fatalf("events = %#v", events)
	}
}

func TestBufferedTurnSinkReturnsDefensiveEventCopies(t *testing.T) {
	sink := NewBufferedTurnSink()
	evt := TurnEvent{Type: "content", Data: map[string]any{"content": "original"}}
	if err := sink.Emit(context.Background(), evt); err != nil {
		t.Fatalf("emit: %v", err)
	}
	evt.Data["content"] = "mutated"

	events := sink.Events()
	events[0].Data["content"] = "mutated again"

	got := sink.Events()[0].Data["content"]
	if got != "original" {
		t.Fatalf("stored content = %q, want original", got)
	}
}

func TestCompositeTurnSinkEmitsInOrderAndReturnsFirstStrictError(t *testing.T) {
	errA := errors.New("a")
	errB := errors.New("b")
	var calls []string
	sink := NewCompositeTurnSink(
		TurnSinkFunc(func(context.Context, TurnEvent) error {
			calls = append(calls, "first")
			return errA
		}),
		TurnSinkFunc(func(context.Context, TurnEvent) error {
			calls = append(calls, "second")
			return errB
		}),
		TurnSinkFunc(func(context.Context, TurnEvent) error {
			calls = append(calls, "third")
			return nil
		}),
	)

	err := sink.Emit(context.Background(), TurnEvent{Type: "done"})
	if !errors.Is(err, errA) {
		t.Fatalf("err = %v, want first strict error %v", err, errA)
	}
	if want := []string{"first", "second", "third"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestCompositeTurnSinkIgnoresBestEffortErrors(t *testing.T) {
	errBestEffort := errors.New("best effort")
	errStrict := errors.New("strict")
	var calls []string
	sink := &CompositeTurnSink{}
	sink.AddBestEffort(TurnSinkFunc(func(context.Context, TurnEvent) error {
		calls = append(calls, "best")
		return errBestEffort
	}))
	sink.Add(TurnSinkFunc(func(context.Context, TurnEvent) error {
		calls = append(calls, "strict")
		return errStrict
	}))

	err := sink.Emit(context.Background(), TurnEvent{Type: "done"})
	if !errors.Is(err, errStrict) {
		t.Fatalf("err = %v, want strict error %v", err, errStrict)
	}
	if want := []string{"best", "strict"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestTurnEventChatEventConversions(t *testing.T) {
	turn := TurnEvent{Type: "content", Data: map[string]any{"content": "hello"}}
	chat := chatEventFromTurnEvent(turn)
	if chat.Type != turn.Type || chat.Data["content"] != "hello" {
		t.Fatalf("chat event = %#v", chat)
	}
	back := turnEventFromChatEvent(chat)
	if back.Type != turn.Type || back.Data["content"] != "hello" {
		t.Fatalf("turn event = %#v", back)
	}
}

func TestContextWithTurnSinkAndEmitTurnEvent(t *testing.T) {
	buffer := NewBufferedTurnSink()
	ctx := ContextWithTurnSink(context.Background(), buffer)

	if got := TurnSinkFromContext(ctx); got == nil {
		t.Fatal("turn sink missing from context")
	}
	if err := emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": "hello"}}); err != nil {
		t.Fatalf("emitTurnEvent: %v", err)
	}
	if got := buffer.Content(); got != "hello" {
		t.Fatalf("content = %q, want hello", got)
	}
}

func TestEmitTurnEventFallsBackToLegacyChatEvents(t *testing.T) {
	ch := make(chan ChatEvent, 1)
	ctx := ContextWithChatEvents(context.Background(), ch)

	if err := emitTurnEvent(ctx, TurnEvent{Type: "done"}); err != nil {
		t.Fatalf("emitTurnEvent: %v", err)
	}
	got := <-ch
	if got.Type != "done" {
		t.Fatalf("event type = %q, want done", got.Type)
	}
}

func TestContextTurnSinkForwardsToLegacyChatEvents(t *testing.T) {
	ch := make(chan ChatEvent, 1)
	ctx := ContextWithChatEvents(context.Background(), ch)

	if err := (ContextTurnSink{}).Emit(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": "hello"}}); err != nil {
		t.Fatalf("context sink emit: %v", err)
	}
	got := <-ch
	if got.Type != "content" || got.Data["content"] != "hello" {
		t.Fatalf("event = %#v", got)
	}
}

func TestEmitTurnTerminatedUsesTurnSinkWhenPresent(t *testing.T) {
	buffer := NewBufferedTurnSink()
	ctx := ContextWithTurnSink(context.Background(), buffer)

	emitTurnTerminated(ctx, TurnTerminationReasonLoopDetected, "loop", map[string]any{"maxIterations": 3})

	events := buffer.Events()
	if len(events) != 1 {
		t.Fatalf("events len = %d, want 1", len(events))
	}
	got := events[0]
	if got.Type != "turn_terminated" {
		t.Fatalf("event type = %q, want turn_terminated", got.Type)
	}
	if got.Data["reason"] != string(TurnTerminationReasonLoopDetected) {
		t.Fatalf("reason = %#v", got.Data["reason"])
	}
	if got.Data["message"] != "loop" {
		t.Fatalf("message = %#v", got.Data["message"])
	}
	if got.Data["maxIterations"] != 3 {
		t.Fatalf("maxIterations = %#v", got.Data["maxIterations"])
	}
}
