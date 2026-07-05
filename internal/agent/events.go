package agent

import (
	"context"
	"encoding/json"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

// ChatEvent represents a real-time event emitted during the agent ReAct loop.
type ChatEvent struct {
	Type string         `json:"type"` // "content", "content_delta", "tool_call", "tool_result", "steer", "error", "done", "turn_pending", "subagent_progress", "context_status"
	Data map[string]any `json:"data,omitempty"`
}

// emitContextStatus fans out a live-only context_status event carrying the
// current context budget. Consumed by the frontend context meter (the
// header ring). compacted flags the event that follows an auto-compaction
// so the UI can show a one-time "compacted" note; before/after are message
// counts for that note (ignored when compacted is false).
//
// Live-only (not persisted): see emitEvent's context_status skip. On
// reconnect the ring just waits for the next turn's update — the value is
// ephemeral by nature.
func emitContextStatus(ctx context.Context, b ContextBudget, compacted bool, before, after int) {
	data := map[string]any{
		"used":      b.Used,
		"window":    b.Window,
		"percent":   b.Percent,
		"threshold": b.Threshold,
	}
	if compacted {
		data["compacted"] = true
		data["messagesBefore"] = before
		data["messagesAfter"] = after
	}
	emitEvent(ctx, ChatEvent{Type: "context_status", Data: data})
}

type TurnTerminationReason string

const (
	TurnTerminationReasonIterationCap    TurnTerminationReason = "iteration_cap"
	TurnTerminationReasonLoopDetected    TurnTerminationReason = "loop_detected"
	TurnTerminationReasonProviderMissing TurnTerminationReason = "provider_missing"
	TurnTerminationReasonLLMError        TurnTerminationReason = "llm_error"
	TurnTerminationReasonPanicRecovered  TurnTerminationReason = "panic_recovered"
	TurnTerminationReasonSubagentTimeout TurnTerminationReason = "subagent_timeout"
	TurnTerminationReasonContextTimeout  TurnTerminationReason = "context_timeout"
	TurnTerminationReasonUserCancelled   TurnTerminationReason = "user_cancelled"
	TurnTerminationReasonTerminalTool    TurnTerminationReason = "terminal_tool_error"
)

// terminationMetadata projects a terminal event onto the persisted
// assistant message so history-only rebuilds can still explain why a
// turn stopped after the live event stream is gone.
func terminationMetadata(reason TurnTerminationReason, message string, extra map[string]any) map[string]any {
	out := map[string]any{
		"turnTerminated":    true,
		"terminationReason": string(reason),
	}
	if message != "" {
		out["terminationMessage"] = message
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// TurnTerminationMetadata exposes the canonical assistant-side metadata
// shape so non-agent callers can persist the same semantics.
func TurnTerminationMetadata(reason TurnTerminationReason, message string, extra map[string]any) map[string]any {
	return terminationMetadata(reason, message, extra)
}

func turnTerminationEventData(reason TurnTerminationReason, message string, extra map[string]any) map[string]any {
	data := map[string]any{
		"reason": string(reason),
	}
	if message != "" {
		data["message"] = message
	}
	for k, v := range extra {
		data[k] = v
	}
	return data
}

// TurnTerminationEventData exposes the canonical turn_terminated event
// payload so server-side fallbacks don't drift from the agent loop.
func TurnTerminationEventData(reason TurnTerminationReason, message string, extra map[string]any) map[string]any {
	return turnTerminationEventData(reason, message, extra)
}

func emitTurnTerminated(ctx context.Context, reason TurnTerminationReason, message string, extra map[string]any) {
	if err := emitTurnEvent(ctx, TurnEvent{Type: "turn_terminated", Data: turnTerminationEventData(reason, message, extra)}); err != nil {
		logx.Warn(ctx, "emit turn termination event failed", "reason", reason, "error", err)
	}
}

type chatEventsKey struct{}

// ChatEventsFromContext retrieves the events channel from context, if present.
//
// Deprecated: prefer ContextWithStream which carries the persistence
// sink + hub alongside the legacy channel. Kept for callers that only
// need the channel (tests, simple non-persistent flows).
func ChatEventsFromContext(ctx context.Context) chan<- ChatEvent {
	ch, _ := ctx.Value(chatEventsKey{}).(chan<- ChatEvent)
	return ch
}

// ContextWithChatEvents returns a new context with the events channel attached.
//
// Deprecated: prefer ContextWithStream so events also persist + publish
// to the hub for resume-on-reconnect.
func ContextWithChatEvents(ctx context.Context, ch chan<- ChatEvent) context.Context {
	return context.WithValue(ctx, chatEventsKey{}, ch)
}

// emitEvent fans one event out to every consumer registered on ctx:
//   - the persistent sink (session_events table) — assigns a seq used by
//     reconnecting clients to dedup replayed events
//   - the in-process hub (live subscribers across tabs / handlers)
//   - the legacy channel (the synchronous SSE handler that's still
//     holding the request open)
//
// Persistence is best-effort and logged on failure — a DB hiccup
// shouldn't kill the turn. Hub publishes never block (full-buffer
// subscribers are skipped). The legacy channel send respects
// ctx.Done() so the agent goroutine doesn't leak when the channel
// consumer is gone but the agent ctx is cancelled.
func emitEvent(ctx context.Context, evt ChatEvent) {
	// Project high-value events to the active OTel span for Langfuse.
	switch evt.Type {
	case "error", "turn_pending", "subagent_progress", "trace_ref":
		if span := trace.SpanFromContext(ctx); span != nil && span.IsRecording() {
			attrs := make([]interface{}, 0, len(evt.Data)*2)
			for k, v := range evt.Data {
				attrs = append(attrs, k, v)
			}
			// Record as a span event (point-in-time log on the span).
			span.AddEvent("chatEvent:" + evt.Type)
		}
	}

	stream := streamFromContext(ctx)

	var seq int64 = -1
	// Skip persistence for high-volume live-only events. content_delta
	// streams ~one chunk per generated token (100+ rows per turn for a
	// modest answer), which would dwarf the rest of session_events for
	// no replay value: the trailing `content` event carries the full
	// final text, so a refresh in the middle of a turn just rejoins
	// the live hub and gets the final on completion.
	persist := evt.Type != "content_delta" && evt.Type != "context_status"

	if persist && stream != nil && stream.sink != nil && stream.userID != "" && stream.sessionKey != "" {
		blob, _ := json.Marshal(evt.Data)
		persistCtx := ctx
		var cancel context.CancelFunc
		if ctx.Err() != nil {
			persistCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
		}
		s, err := stream.sink.AppendSessionEvent(persistCtx, stream.userID, stream.agentID, stream.sessionKey, evt.Type, blob)
		if err != nil {
			logx.Warn(ctx, "persist chat event failed",
				"agent", stream.agentID, "session", stream.sessionKey,
				"type", evt.Type, "error", err)
		} else {
			seq = s
			if shouldLogTurnChainEvent(evt) {
				logx.Info(ctx, "chat event persisted",
					"agent", stream.agentID,
					"session", stream.sessionKey,
					"type", evt.Type,
					"seq", seq)
			}
		}
	}

	if stream != nil && stream.hub != nil && stream.userID != "" && stream.sessionKey != "" {
		stream.hub.Publish(stream.userID, stream.agentID, stream.sessionKey, EventEnvelope{Seq: seq, Event: evt})
	}

	// Legacy channel path: prefer the channel held on streamCtx (set by
	// the new SSE handler); fall back to the deprecated chatEventsKey
	// channel for callers that haven't migrated.
	var ch chan<- ChatEvent
	if stream != nil {
		ch = stream.channel
	}
	if ch == nil {
		ch = ChatEventsFromContext(ctx)
	}
	if ch == nil {
		return
	}
	select {
	case ch <- evt:
	case <-ctx.Done():
	}
}

func shouldLogTurnChainEvent(evt ChatEvent) bool {
	switch evt.Type {
	case "turn_terminated", "done", "error":
		return true
	case "content":
		return eventHasTerminationMetadata(evt.Data)
	default:
		return false
	}
}

func eventHasTerminationMetadata(data map[string]any) bool {
	if len(data) == 0 {
		return false
	}
	meta, _ := data["metadata"].(map[string]any)
	terminated, _ := meta["turnTerminated"].(bool)
	return terminated
}
