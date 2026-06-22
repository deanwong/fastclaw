# Gateway Delivery Pipeline Refactor

Author: wwj

## Goal

Refactor outbound turn delivery so `internal/gateway/gateway.go` remains a turn orchestrator instead of becoming the place every channel-specific streaming, attachment, and fallback behavior is wired.

After this refactor, adding or changing a channel capability should usually require changes in the channel adapter and a small delivery component, not edits to the main gateway turn loop.

## Current Problem

`gateway.go` currently owns several responsibilities that change whenever IM delivery changes:

- Resolving the durable workspace session key for attachment lookup.
- Installing web stream context for web-channel async turns.
- Starting and finishing IM streams for WeCom and Feishu.
- Parsing final assistant markdown for local workspace file references.
- Scanning recent workspace files as a fallback for generated binary deliverables.
- Sending attachments after a streaming reply has already finished.
- Building and enqueueing the final `bus.OutboundMessage`.

The result is that adding WeCom media, Feishu card streaming, or future Enterprise WeChat-like channels tends to touch the same central file. That weakens the open/closed boundary and makes merge conflicts likely.

## Design Direction

Introduce a small gateway-owned delivery pipeline:

```text
internal/gateway/delivery/
  pipeline.go
  request.go
  streams.go
  media_refs.go
  workspace_fallback.go
  outbound.go
```

The gateway turn loop should only call the pipeline at two points:

1. Before `ag.HandleMessage`, to install any stream/event context.
2. After `ag.HandleMessage`, to transform and deliver the final reply.

Conceptually:

```go
ctx, deliverySession := g.delivery.Begin(ctx, delivery.Request{...})

reply := ag.HandleMessage(ctx, msg)

result, err := deliverySession.Complete(ctx, reply)
if result.Handled {
    return reply, nil
}

enqueueOutbound(result.Text, result.Media)
```

The exact API can be adjusted during implementation, but the direction is fixed: `gateway.go` coordinates the turn, while delivery owns final-message processing.

## Core Types

### Request

`delivery.Request` carries the minimal data required by delivery:

- `AgentID`
- `OwnerUserID`
- `Channel`
- `AccountID`
- `ChatID`
- `ProjectID`
- `MessageID`
- `ChannelData`
- `TurnStart`
- `WorkspaceSessionKey`
- `SplitReplies`

It also receives dependencies:

- `workspace.Store`
- `channels.Manager`
- optional web stream sink and hub dependencies currently used by `agent.ContextWithStream`

### Pipeline

`Pipeline.Begin(ctx, req)` returns a session object:

```go
type Pipeline interface {
    Begin(ctx context.Context, req Request) (context.Context, Session)
}

type Session interface {
    Complete(ctx context.Context, reply string) (Result, error)
}

type Result struct {
    Handled bool
    Text    string
    Media   []bus.MediaItem
}
```

`Handled=true` means the pipeline already delivered the final response, such as a WeCom stream final frame or a Feishu streaming card. `Handled=false` means gateway should enqueue a normal `bus.OutboundMessage`.

## Stream Capability Model

Move WeCom and Feishu branching out of `gateway.go` and into delivery stream adapters.

Channel adapters expose optional capabilities:

```go
type ReplyStreamingChannel interface {
    BeginReplyStream(ctx context.Context, req StreamRequest) (ReplyStream, error)
}

type ReplyStream interface {
    Update(ctx context.Context, text string) error
    Finish(ctx context.Context, text string) error
}
```

WeCom adapts its `req_id` long-connection reply protocol to this interface. Feishu adapts CardKit streaming updates to the same interface.

The delivery stream selector is capability-based:

1. Resolve channel instance from `channels.Manager`.
2. If it implements a stream capability and the request has enough metadata, begin stream.
3. Install `agent.ContextWithStream` with the stream event channel.
4. On completion, call `Finish`.
5. If media attachments exist, send them as follow-up media messages through the normal channel `SendMessage`.

No stream selector should switch on concrete channel names in the main gateway turn loop.

## Media Resolution

Move final-reply media extraction into `delivery/media_refs.go`.

Responsibilities:

- Parse local markdown image references, such as `![logo](/workspace/logo.png)`.
- Parse local markdown file references, such as `[report](/workspace/report.docx)`.
- Resolve workspace bytes through `workspace.Store`.
- Strip successfully attached local refs from the final text.
- Downgrade unresolved image refs into normal links so users can still see what was referenced.
- Keep remote protocol links as text links.

The current policy remains:

- Binary/image/document files may be attached when explicitly referenced.
- Text/data files such as `.md`, `.txt`, `.csv`, `.json`, `.jsonl`, and `.html` are attached only when explicitly referenced.
- Text/data files are not auto-attached by workspace fallback.

## Workspace Fallback

Move recent-file fallback into `delivery/workspace_fallback.go`.

Fallback still applies only to shippable deliverables whose extension is safe to auto-send:

- images
- common media files
- common document containers such as `.pdf`, `.docx`, `.xlsx`, `.pptx`, `.zip`

Fallback intentionally excludes scratch-like text/data files. This prevents `todo.md`, `plan.md`, `debug.json`, and intermediate analysis files from being sent to IM users unless the final reply explicitly links them.

The fallback should retain the improved diagnostic logging:

- total files
- candidate files
- recent files
- skipped extension samples
- stale samples
- attached samples
- oversize count

## Web Stream Handling

Web-channel stream context should also move behind the delivery pipeline, but it remains a separate delivery component from IM streams.

Behavior should stay the same:

- If the web event hub and session are available, install `agent.ContextWithStream` so browser subscribers receive streamed events.
- If web streaming handled the text and no media exists, skip the final outbound bus push.
- If media exists, enqueue an outbound message with empty text and the media items so the chat panel does not double-render text.

This preserves current web behavior while removing web-specific stream setup from the main turn body.

## Normal Outbound Path

Gateway remains responsible for bounded enqueue into `MessageBus.Outbound`, but message construction should be centralized:

```go
func BuildOutbound(req Request, result Result) bus.OutboundMessage
```

This keeps fields such as `ParseMode`, `ReplyToMsgID`, `AllowSplit`, `MediaItems`, and `ChannelData` consistent across channels.

## Migration Plan

### Phase 1: Extract Without Behavior Change

- Add `internal/gateway/delivery`.
- Move markdown media parsing into delivery.
- Move workspace fallback into delivery.
- Move stream session orchestration into delivery while preserving current WeCom and Feishu behavior.
- Keep existing public channel interfaces unchanged unless a tiny adapter interface is required.
- Keep all current tests passing.

Expected result: `gateway.go` still owns turn setup and task queue handling, but no longer contains media parsing, fallback scanning, or channel-specific stream branching.

### Phase 2: Normalize Stream Capability

- Introduce the generic `ReplyStreamingChannel` / `ReplyStream` capability.
- Adapt WeCom stream and Feishu CardKit stream to the shared interface.
- Remove gateway-level structs that explicitly hold `weComStreamTurn` or `feishuCardStreamTurn`.
- Add tests for selecting stream capability by interface rather than channel name.

Expected result: adding another streaming IM channel requires implementing a capability, not editing `gateway.go`.

### Phase 3: Tighten Adapter Error Semantics

- Ensure channel `SendMessage` returns an error when media upload/send fails.
- Keep per-item logging inside adapters, but let delivery decide whether to notify users.
- Add delivery-level tests for media send failure notices.

Expected result: stream follow-up attachments do not fail silently.

## Testing Strategy

Tests should focus on delivery boundaries:

- `media_refs` attaches explicit workspace file links and strips successful references.
- `media_refs` leaves unresolved refs visible as links.
- `workspace_fallback` auto-attaches only shippable recent files.
- `workspace_fallback` does not auto-attach `.md`, `.txt`, `.json`, or `todo.md`.
- stream delivery finishes text before sending follow-up attachments.
- web delivery avoids duplicate final text when stream already published it.
- normal outbound result preserves `ReplyToMsgID`, `ParseMode`, `AllowSplit`, and media items.

Existing channel tests remain in `internal/channels`.

## Non-Goals

- Do not redesign inbound routing.
- Do not change workspace storage semantics.
- Do not add a plugin system for channel delivery in this iteration.
- Do not change which file extensions are auto-attached by fallback.
- Do not change user-visible reply behavior in Phase 1.

## Open/Closed Boundary

After this refactor:

- `gateway.go` is closed for normal channel delivery feature additions.
- Channel adapters are open for new capabilities through interface implementation.
- Delivery components are open for new generic policies such as new media reference forms or fallback policies.
- Main turn orchestration remains stable and easier to review.
