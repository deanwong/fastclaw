# WeCom Long Connection Channel Design

Date: 2026-06-20
Author: wwj

## Purpose

Add a native FastClaw channel for WeCom intelligent robots using the official
WebSocket long-connection protocol. Users should be able to bind a WeCom robot
to an agent by entering only `botId` and `secret` in FastClaw.

The first implementation must support:

- receiving user text messages from WeCom;
- receiving user image messages from WeCom and passing them to multimodal
  models;
- streaming text replies back to WeCom;
- active non-streaming messages for cron and other FastClaw-initiated turns;
- heartbeat, reconnect, and singleton connection ownership.

This design intentionally does not use the official Node.js/Python SDK as a
runtime dependency. FastClaw is a Go service and already depends on
`github.com/gorilla/websocket`; implementing the protocol directly keeps
process lifecycle, logging, deployment, and error handling inside the existing
runtime.

## Official API Surface

Primary WeCom documentation:

- Intelligent robot overview:
  <https://developer.work.weixin.qq.com/document/path/101039>
- Intelligent robot long connection:
  <https://developer.work.weixin.qq.com/document/path/101463>
- Receive messages:
  <https://developer.work.weixin.qq.com/document/path/100719>
- Receive events:
  <https://developer.work.weixin.qq.com/document/path/101027>
- Passive replies:
  <https://developer.work.weixin.qq.com/document/path/101031>
- Active replies:
  <https://developer.work.weixin.qq.com/document/path/101138>

Protocol commands used in v1:

- `aibot_subscribe`: subscribe after WebSocket connect using `botid` and
  `secret`.
- `aibot_msg_callback`: receive user messages.
- `aibot_event_callback`: receive robot events.
- `aibot_respond_msg`: reply to the current callback, including streaming
  updates.
- `aibot_send_msg`: actively push a message when there is no callback
  `req_id`.

The long-connection mode is preferred here because it does not require a public
callback URL and avoids webhook encryption/decryption at the FastClaw HTTP
boundary. It does require heartbeat and reconnect handling.

## Existing FastClaw Context

The current channel abstraction is `channels.Channel` in
`internal/channels/base.go`. Channel instances are registered from DB config
rows through `registerChannelInstance` in `internal/gateway/channels.go`.

The existing agent multimodal path already supports inbound image URLs:

- channel adapters can set `bus.InboundMessage.PhotoURL` or `PhotoURLs`;
- `agent.buildUserMessage` converts those URLs to provider `image_url`
  content parts;
- multimodal model behavior then depends on the selected model/provider.

The existing streaming path emits `agent.ChatEvent` events, especially
`content_delta`, through `agent.ContextWithStream`. Today this is primarily
wired for web chat. WeCom will reuse the same event source and translate it to
WeCom streaming frames.

## Architecture

### New Channel Adapter

Add `internal/channels/wecom.go`.

The adapter implements `channels.Channel`:

- `Name() string` returns `wecom`.
- `AccountID() string` returns the configured `botId`.
- `BotUsername() string` returns `botId`.
- `Start(ctx)` opens the WebSocket, subscribes, starts heartbeat, reads
  inbound frames, and reconnects on failure.
- `SendMessage(msg bus.OutboundMessage)` sends active non-streaming markdown
  messages with `aibot_send_msg`.
- `SendTyping(chatID string)` is a no-op in v1.

The adapter also implements a new optional interface:

```go
type StreamingReplyChannel interface {
    Channel
    SendStreamReply(ctx context.Context, reqID, streamID, chatID, text string, finish bool) error
}
```

`SendStreamReply` sends `aibot_respond_msg` using the callback `req_id` and a
stable `stream.id` generated per FastClaw turn.

### Channel Registration

Update `internal/gateway/channels.go`:

- add `case "wecom"` in `registerChannelInstance`;
- add `registerWeComChannels`;
- instantiate one adapter per configured `botId`;
- register via `registerSingleton`.

Singleton registration is required because multiple FastClaw replicas should
not concurrently hold the same WeCom robot long connection.

### Channel Config Storage

Reuse the existing `ChannelConfig` shape.

For a bound robot:

```json
{
  "enabled": true,
  "accounts": {
    "BOT_ID": {
      "botToken": "SECRET"
    }
  }
}
```

Config row:

- `kind = channel`
- `name = wecom`
- `credential_key = botId`
- `enabled = true`

`credential_key` must equal the inbound `AccountID`, so
`LookupChannelByCredential` can resolve the owning FastClaw user and agent.

If a future deployment needs a custom WebSocket endpoint, store it in
`AccountConfig.BaseURL`. The UI v1 does not expose this field.

### Request Context Metadata

Add platform metadata to bus messages:

```go
type InboundMessage struct {
    // existing fields...
    ChannelData map[string]string
}

type OutboundMessage struct {
    // existing fields...
    ChannelData map[string]string
}
```

WeCom uses this metadata for:

- `wecom.req_id`: callback request ID from `headers.req_id`;
- `wecom.stream_id`: generated FastClaw stream ID, when useful for logging;
- future media metadata if needed.

Do not overload `MessageID` with `req_id`. `MessageID` should remain the
platform message ID used for dedupe and transcript identity.

## Inbound Text Flow

1. WeCom sends `aibot_msg_callback` over the WebSocket.
2. The adapter parses the frame and extracts:
   - `headers.req_id`;
   - message ID;
   - chat ID;
   - chat type;
   - sender user ID/name;
   - text content.
3. The adapter enqueues `bus.InboundMessage`:
   - `Channel = "wecom"`;
   - `AccountID = botId`;
   - `ChatID = chatid`;
   - `MessageID = message id`;
   - `Text = text`;
   - `PeerKind = "dm"` or `"group"`;
   - `ChannelData["wecom.req_id"] = req_id`.
4. Gateway resolves the channel binding and dispatches to the target agent.

## Inbound Image Flow

WeCom user image messages must be supported in v1 because users may bind a
multimodal model.

The adapter should parse image message payloads and resolve them into
FastClaw-readable image URLs before enqueueing the inbound message. The exact
WeCom media fields must be mapped from the official message schema during
implementation, but the output contract to the agent is fixed:

```go
bus.InboundMessage{
    Channel: "wecom",
    AccountID: botID,
    ChatID: chatID,
    MessageID: messageID,
    Text: optionalCaptionOrEmpty,
    PhotoURLs: []string{resolvedImageURL},
    ChannelData: map[string]string{"wecom.req_id": reqID},
}
```

Resolution strategy:

1. Prefer a short-lived HTTPS URL from the WeCom payload if the model provider
   can fetch it directly.
2. If WeCom provides encrypted or authenticated media, the adapter downloads
   and decrypts the bytes, validates that the content type is an image, then
   converts it to a `data:image/...;base64,...` URL for `PhotoURLs`.
3. Enforce size limits before base64 encoding. Initial cap: 10 MB per image.
4. Reject non-image media in v1 with a concise user-visible text response.

The agent side already converts `PhotoURLs` into multimodal `image_url` parts,
so no model-provider-specific change is expected.

## Streaming Reply Flow

For regular WeCom user messages with a callback `req_id`, v1 must stream.

1. Gateway detects `msg.Channel == "wecom"` and finds
   `msg.ChannelData["wecom.req_id"]`.
2. Gateway retrieves the registered channel from `channels.Manager`.
3. If the channel implements `StreamingReplyChannel`, gateway creates an
   `events chan agent.ChatEvent`.
4. Gateway attaches `agent.ContextWithStream(ctx, events, nil, nil, "", "", "")`
   before calling `ag.HandleMessage`.
5. A goroutine consumes `content_delta` events, accumulates text, and sends
   throttled `aibot_respond_msg` updates:
   - same `req_id`;
   - same generated `stream.id`;
   - `finish = false`.
6. When `HandleMessage` returns, gateway sends one final
   `aibot_respond_msg`:
   - full final text;
   - `finish = true`.
7. Gateway skips the existing normal outbound text for this turn to avoid
   duplicate messages.

### Streaming Throttle

Do not send every token to WeCom.

Rules:

- generate `streamID` once per inbound turn;
- send at most once every 2 seconds per turn;
- send accumulated full content, not only the latest delta;
- always send the final update even if it violates the interval;
- if no content arrives within 1 second, send `正在处理...` with
  `finish = false`.

This prevents excessive WeCom calls and keeps the user informed during tool
calls or slow model startup.

## Active Message Flow

For cron, goal continuation, heartbeat, or other FastClaw-originated messages,
there is no callback `req_id`. These messages use `aibot_send_msg`.

Scope in v1:

- active push is markdown text only;
- active push is non-streaming;
- `chatid` comes from the existing session/channel routing fields;
- `chat_type` should be inferred from stored peer kind when available, or sent
  in compatibility mode if WeCom permits it.

## Error Handling

Connection errors:

- log connect/subscribe/read/write failures with `botId`;
- reconnect with exponential backoff and jitter;
- stop immediately when `ctx` is cancelled;
- use existing channel lease to prevent duplicate long connections.

Protocol errors:

- unknown frame command: log at debug or warn depending on severity;
- malformed callback: log and ignore, do not crash the adapter;
- missing `req_id` on user message: process inbound but fall back to
  non-streaming active send only if WeCom permits it; otherwise send a clear
  error log and skip reply.

Image errors:

- unsupported media type: respond with text explaining only image input is
  supported in v1;
- image too large: respond with text asking the user to send a smaller image;
- download/decrypt failure: respond with text indicating the image could not
  be read;
- never pass unvalidated arbitrary file bytes into `PhotoURLs`.

Streaming errors:

- if an intermediate stream update fails, log and continue until final unless
  the connection is closed;
- if final update fails, allow the reconnect loop to recover the connection,
  but do not re-run the agent turn.

## UI And API

Backend route:

```http
POST /api/agents/{id}/channels/wecom
Content-Type: application/json

{
  "botId": "xxx",
  "secret": "xxx"
}
```

Response:

```json
{
  "ok": true,
  "botId": "xxx"
}
```

Frontend:

- add WeCom to the agent channel catalog;
- add a connect dialog with only two fields:
  - `Bot ID`;
  - `Secret`;
- show masked secret after binding;
- reuse existing disconnect flow.

## Tests

Backend tests:

- WeCom frame parsing for text callbacks;
- WeCom frame parsing for image callbacks;
- media resolution converts image bytes to valid `data:image/...` URLs;
- oversized/non-image media is rejected;
- `registerChannelInstance` registers `wecom` as singleton;
- gateway streaming bridge sends intermediate and final frames;
- gateway does not enqueue duplicate normal outbound text after streamed
  WeCom replies;
- active message path uses `aibot_send_msg` when no `req_id` exists.

Frontend tests, if the project has a practical harness available:

- WeCom appears in the channel catalog;
- connect form posts `{botId, secret}`;
- saved channel displays masked credentials.

Manual validation:

- bind a real WeCom robot;
- send text and verify streaming updates;
- send an image to a multimodal model and verify the model can describe it;
- restart FastClaw and verify reconnect/resubscribe;
- run two replicas and verify only one holds the bot lease.

## Out Of Scope For V1

- Official SDK sidecar runtime.
- Webhook mode.
- Template cards.
- User feedback buttons.
- Outbound image/file upload from FastClaw to WeCom.
- Voice/video input.
- Multiple WeCom robots in one UI dialog beyond the existing accounts map
  storage model.

## Open Decisions Resolved

- Runtime SDK: implement protocol directly in Go.
- Channel name: use `wecom`.
- User-facing config: only `botId` and `secret`.
- Streaming: included in v1 for user-triggered replies.
- Images: included in v1 for inbound user images to multimodal models.
- Active push streaming: excluded from v1.

## Implementation Update - 2026-06-20

This section summarizes the implementation work recorded under `.codex/tasks`
after the original design was written.

### WeCom Long Connection Channel

Status: implemented.

The native `wecom` channel follows the original design: it uses the official
intelligent robot WebSocket long-connection protocol directly from Go, without
adding a Node.js or Python SDK sidecar runtime.

Implemented scope:

- channel registration for `wecom`;
- per-agent connect API and UI using `botId` and `secret`;
- inbound text message parsing and dispatch;
- inbound image message support for multimodal models;
- callback `req_id` propagation through channel metadata;
- streamed reply frames for user-triggered WeCom callbacks;
- heartbeat, reconnect, and singleton channel ownership.

Voice and video messages remain outside v1.

### WeCom File Inbound

Status: implemented.

WeCom `file` messages are now accepted as inbound attachments so the target
agent can read the downloaded file from the current `/workspace` during the
turn.

Implemented scope:

- parse WeCom `file` callbacks;
- download and decrypt WeCom file media through the existing media helper;
- carry resolved file bytes through the inbound bus attachment model;
- materialize inbound files into the matched agent session workspace before
  the agent turn starts;
- decode percent-encoded UTF-8 filenames from `Content-Disposition`, including
  Chinese filenames, before writing files to workspace;
- add focused tests for callback parsing and attachment context injection.

### Workspace Session Scope

Status: implemented.

Workspace and sandbox state now uses the canonical `sessions.session_key`
rather than the external channel `chat_id`.

Design outcome:

- channel routing and outbound replies still use `chat_id`;
- tool workspace, sandbox binding, and inbound attachment materialization use
  `session_key`;
- workspace HTTP file APIs validate session ownership and then use
  `session_key`;
- legacy `chat_id`-scoped workspace files are not migrated or returned through
  compatibility fallback.

This avoids conflicts when the same external chat ID can be involved in
different FastClaw session identities or agent bindings.

### Inbound Images In Workspace

Status: implemented.

Channel-sent inbound images are now written into the session workspace while
preserving model-facing vision input.

Implemented behavior:

- include `PhotoURL` and `PhotoURLs` in inbound media materialization;
- keep original `PhotoURL` / `PhotoURLs` fields available for multimodal model
  input;
- promote image-like file attachments to `PhotoURLs` so file-typed image
  uploads are still visible to vision-capable models;
- write original image bytes to workspace/catalog/blob through
  `Agent.WriteSessionAttachments`;
- generate compressed JPEG previews for model-facing data URLs, with bounded
  max edge and quality, while keeping the original file bytes in workspace;
- keep Docker bind mount hydration and live E2B workspace writes aligned with
  catalog/blob state.

The important split is: workspace stores the original bytes; the model receives
a bounded image preview when the input is represented as a data URL.

### Sandbox File Inspection

Status: implemented.

The default Docker sandbox image now includes the `file` command so agents can
inspect hydrated image and file attachments without hitting
`sh: eval: file: not found`.

Implemented scope:

- add the Debian `file` package to `deploy/docker/sandbox/Dockerfile`;
- update the agent runtime capability prompt to mention the command;
- leave sandbox hydration and workspace catalog behavior unchanged.

### Unsupported Multimodal Model Error

Status: implemented.

When a provider rejects an image request because the selected model does not
support image input, FastClaw now surfaces a clearer user-facing termination
message instead of the generic error bubble.

Implemented behavior:

- preserve provider HTTP status codes in a structured provider API error type;
- use HTTP 400 as the broad request-error signal;
- classify unsupported image input from the provider response body text;
- keep the termination reason as `llm_error`;
- preserve the raw provider error in logs and termination metadata;
- replace only the assistant-facing fallback text with a clearer message;
- add focused tests for the classifier.

Current limitation: the message text is produced by the backend. A future web
UI internationalization pass should localize termination display from the
stable `terminationReason` rather than relying on backend prose.

### Related Sandbox Environment Work

Status: implemented separately.

A related sandbox provisioning change added configurable `getUnitToken`
support before Docker/E2B sandbox creation:

- system-level enable switch;
- configurable endpoint base URL;
- configurable permission-set ID;
- configurable scenario key;
- configurable sandbox env key, defaulting to `AGENTOS_UNIT_TOKEN`;
- use chatter enterprise workcode as `X-External-User-Id`;
- inject returned `data.token` into sandbox environment variables.

This is not part of the WeCom protocol contract, but it affects runtime
environment preparation for channel-originated turns.
