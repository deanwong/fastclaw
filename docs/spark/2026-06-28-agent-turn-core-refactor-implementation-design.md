# Agent Turn Core 重构实施方案

日期：2026-06-28

## 1. 背景

`internal/agent/loop.go` 当前同时承担 agent facade、Web chat helper、OpenAI-compatible API stream helper、session 处理、turn preparation、ReAct loop、tool 执行、stream persistence、channel hint 和 media dispatch 等职责。文件规模已经接近 4000 行，核心问题不是单纯行数，而是同一类 turn 行为散落在多条路径里维护。

目前至少存在三种用户可见入口：

- Web 普通聊天：`internal/setup/handlers.go` 调用 `Agent.HandleWebChat`，最终走 `Agent.HandleMessage`。
- Web 流式聊天：`internal/setup/handlers.go` 调用 `Agent.HandleWebChatStream`，它把 event stream 放进 context 后仍然走 `Agent.HandleMessage`。
- OpenAI-compatible API：`internal/api/openai.go` 非流式走 `Agent.HandleMessage`，流式走 `Agent.HandleMessageStream`。

这导致“外部协议独立”和“agent 执行路径独立”被混在一起。API key chat 接口独立是合理的，因为它要遵守 OpenAI Chat Completions 的请求和响应契约；但它不应该拥有一套独立的 agent turn 执行语义。

## 2. 当前问题

### 2.1 Stream 和 non-stream ReAct loop 重复

`HandleMessage` 和 `HandleMessageStream` 分别维护 turn setup 和 ReAct loop。重复内容包括：

- session lookup / archive restore
- chatter identity 绑定
- request log context / trace turn metadata
- slash command
- skills refresh
- `tools.TurnState` 构造
- system prompt assembly
- user message append
- context compaction
- tool definitions
- before / after model call hooks
- tool loop detection
- tool execution
- assistant / tool message persistence
- final delivery after iteration cap
- post-turn hooks

这些重复已经发生行为漂移：

- `HandleMessage` 有 plan mode，`HandleMessageStream` 没有同等处理。
- `HandleMessage` 有 PII scrub，stream path 对 tool iteration 的处理不一致。
- `HandleMessage` 有 consecutive all-failed tool rounds 后禁用工具的逻辑，stream path 没有。
- `HandleMessage` 支持 max parallel tool calls 和 deferred tool result，stream path 直接执行所有 tool calls。
- `HandleMessage` 有 live `tool_call` / `tool_result` event，stream path 事件行为不同。
- `HandleMessage` 有 steering drain，stream path 不具备同等能力。

### 2.2 Protocol 适配和 Core 执行边界不清

Web stream、OpenAI stream、IM channel 的输出协议不同：

- Web stream 需要 `content_delta`、`tool_call`、`tool_result`、`turn_terminated`、`done` 等内部事件。
- OpenAI stream 需要 `chat.completion.chunk` 和 `[DONE]`。
- IM channel 最终需要一条或多条 `bus.OutboundMessage`。

这些差异应该停留在 protocol adapter / formatter 层。但当前 agent loop 里直接处理 event emission、provider stream reader、reply accumulation、channel split marker 和 outbound media message，导致 core 很难被多个协议复用。

### 2.3 Channel-specific 逻辑进入 agent loop

`loop.go` 直接依赖 `internal/channels`，并在 agent 层硬编码 IM channel 名称来决定是否向 LLM 注入 split reply hint。典型例子：

- `isIMChannel` 硬编码 `wechat`、`telegram`、`discord`、`slack`、`line`、`feishu`。
- `renderChannelHints` 直接生成 channel UX 相关 prompt。
- `joinReplyParts` 使用 `channels.SplitMessageMarker` 拼接 assistant segments。
- `sendMediaFiles` 在 agent 层构造 `bus.OutboundMessage`。

短期可以保留兼容，但长期应该把“channel 能力”作为 request capability 传入 core，而不是让 core 认识具体 channel 名称。

## 3. 目标

本次重构的目标是：

1. 保留 Web、OpenAI-compatible API、IM 等多个 protocol entrypoint。
2. 将 agent turn 执行语义收敛到一套 core。
3. 让 stream 和 non-stream 只在输出 sink / formatter 上不同，不在 ReAct loop 上不同。
4. 给后续 Stop / TurnController / TurnWriter 设计留下清晰接入点。
5. 在迁移期间保持外部 API contract 不变。
6. 缩小 `loop.go` 的职责，使后续文件拆分可以分阶段完成。

## 4. 非目标

本方案不在第一阶段完成以下事项：

- 不重做认证体系。
- 不改变 `/api/chat`、`/api/chat/stream`、`/v1/chat/completions` 的外部响应结构。
- 不一次性实现 durable turn lease / Stop controller / TurnWriter。
- 不重写 provider 层。
- 不重写 session store schema。
- 不强制一次性移除所有 channel-specific 逻辑。
- 不把所有 agent 子模块一次性拆包。

这些事项可以在 core 统一之后继续推进，但不应该和第一轮 core 收敛混在一个大变更里。

## 5. 目标架构

目标结构是：

```text
Web Chat API          OpenAI-compatible API          IM / Gateway
     │                         │                         │
     ▼                         ▼                         ▼
Protocol Adapter       Protocol Adapter          Protocol Adapter
     │                         │                         │
     └──────────────► TurnRequest / TurnOptions ◄────────┘
                               │
                               ▼
                         Agent Turn Core
                               │
                               ▼
                            TurnSink
                               │
           ┌───────────────────┼───────────────────┐
           ▼                   ▼                   ▼
      Web Event Sink     OpenAI SSE Sink      Buffered Sink
```

### 5.1 Protocol Adapter

Protocol adapter 负责外部契约：

- HTTP request decode。
- auth identity 解析。
- agent resolution / ACL。
- session key / project ID / channel / account ID 解析。
- attachments materialization。
- request 参数映射为内部 `TurnRequest`。
- 将内部 events 格式化成对应协议响应。

Protocol adapter 不应该决定 ReAct loop 的行为。

### 5.2 Agent Turn Core

Turn core 负责一次 top-level turn 的统一语义：

- prepare turn。
- append user message。
- build prompt。
- run ReAct iterations。
- call model。
- execute tools。
- persist assistant / tool messages。
- emit normalized turn events。
- handle termination。
- run post-turn hooks。

Core 不应该知道 OpenAI chunk schema，也不应该知道 Web SSE wire format。

### 5.3 TurnSink

`TurnSink` 是 core 和协议输出之间的边界。建议初始接口保持小而明确：

```go
type TurnSink interface {
    Emit(ctx context.Context, event TurnEvent) error
}

type TurnEvent struct {
    Type string
    Data map[string]any
}
```

第一轮可以沿用现有 event type，避免同时重写前端消费逻辑。后续再将 event type 收敛为 typed struct。

`Emit` 返回 `error`，用于把输出失败显式传回 core。典型场景包括 OpenAI SSE 写入失败、客户端断开、Web event hub 发布失败或 buffer 状态异常。第一阶段如果某些 sink 沿用现有 best-effort 行为，可以返回 `nil`，但 runner 内部必须有统一处理点，避免输出失败被散落吞掉。

典型 sink：

- `WebEventSink`：写入 `chat_events` / event hub。
- `BufferedSink`：累积最终 content，用于普通 JSON 响应和 IM final reply。
- `OpenAIStreamSink`：只把 assistant content delta 转成 OpenAI SSE chunk，忽略或内部记录 tool events。
- `CompositeSink`：同时写 Web event 和 buffered result，用于过渡期。

### 5.4 Go interface 边界原则

本次重构应该充分利用 Go interface，但只放在“多实现边界”和“测试替身边界”，避免把每个阶段对象都接口化。

推荐第一阶段明确以下接口：

```go
type TurnSink interface {
    Emit(ctx context.Context, event TurnEvent) error
}

type ToolExecutor interface {
    Execute(ctx context.Context, calls []provider.ToolCall, workingDir string) []toolCallResult
}

type ModelCaller interface {
    Complete(ctx context.Context, req ModelCallRequest, sink TurnSink) (*provider.Response, error)
}
```

接口职责：

- `TurnSink`：隔离 core 和输出协议。
- `ToolExecutor`：隔离 runner 和 SDK tool engine，让 runner 单测可以注入 fake executor。
- `ModelCaller`：统一 non-stream / stream 的模型调用入口，让 runner 不直接分叉到 `provider.Chat`、`provider.ChatStream` 或 `streamChatToResponse`。

不建议第一阶段接口化的对象：

- `TurnPreparer`：先用具体 `prepareTurn` helper 或具体 struct。当前只有一个实现，接口化会增加跳转和导出面。
- `TurnRunner`：先用具体 struct + `Run` 方法。只有当 handler、测试或后续 TurnController 明确需要替换 runner 时，再由调用方定义窄接口。
- `ProtocolAdapter`：HTTP/Web/IM adapter 可以先是普通函数或方法，负责构造 `TurnRequest` 和 sink，不需要提前统一成 adapter interface。

这个取舍符合 Go 的常见实践：接口由消费者侧定义，优先保持小接口，等真实替换点出现后再抽象。

## 6. 核心数据结构草案

### 6.1 TurnRequest

```go
type TurnRequest struct {
    Inbound bus.InboundMessage
    Output  TurnOutputMode
    Options TurnOptions
}
```

`Inbound` 保留现有 `bus.InboundMessage`，减少迁移成本。后续如果发现 `bus.InboundMessage` 携带了过多 channel detail，再拆成更窄的 core request。

### 6.2 TurnOptions

```go
type TurnOptions struct {
    StreamModelOutput bool
    CaptureDeltas     bool
    EnableSteering    bool
    ChannelCaps       ChannelCaps
}
```

第一阶段可以只落地必要字段，避免过度抽象。

### 6.3 ChannelCaps

```go
type ChannelCaps struct {
    SupportsSplitReply bool
    SupportsMedia      bool
}
```

该结构用于逐步替代 `isIMChannel(channel string)`。短期 adapter 可以根据 channel 名称填充 capability；长期 channel manager 应提供 capability。

### 6.4 TurnResult

```go
type TurnResult struct {
    Reply             string
    TerminationReason TurnTerminationReason
    ToolCallCount     int
    IterationCount    int
}
```

普通响应、IM outbound 和测试断言可以读取 `TurnResult`；streaming 响应主要通过 sink 实时输出。

## 7. 分阶段实施

### Phase 0：补齐行为清单和保护测试

目标：先明确哪些行为必须迁移，不在重构中静默丢失。

任务：

- 列出 `HandleMessage` 和 `HandleMessageStream` 的行为差异。
- 将差异拆成“必须统一”“可保持 protocol 差异”“历史遗留待删除”三类。
- 给关键行为补 regression tests：
  - plan mode。
  - repeated failed tool rounds。
  - max parallel tool calls。
  - streaming final response persistence。
  - OpenAI stream 兼容输出。
  - Web stream event emission。
  - tool loop termination。
  - attachment + image input。

验收：

- 不改 runtime 行为。
- 测试能证明当前行为基线。

### Phase 1：引入 TurnSink 和 BufferedSink

目标：先把输出从 core 中抽出来，但不立刻迁移整个 loop。

任务：

- 新增 `TurnEvent` / `TurnSink`。
- 将 `emitEvent(ctx, ChatEvent)` 的调用包装成 sink emit。
- 实现 `BufferedSink`，累积 assistant content 和 metadata。
- 实现 `ContextEventSink`，兼容现有 context-based chat events。
- 实现 `CompositeSink`，按顺序 fan-out 到多个 sink，并定义错误处理策略：默认返回第一个错误；对标记为 best-effort 的 sink 只记录日志。
- `HandleMessage` 先使用 composite sink，但保持返回值不变。

验收：

- Web stream 和普通 Web chat 响应不变。
- 现有 `ChatEvent` 相关测试不回归。
- sink 写入失败有统一测试，不再依赖调用点各自吞错。

### Phase 2：抽 prepareTurn

目标：消除 stream / non-stream setup 重复。

任务：

- 新增具体 `prepareTurn` 内部 helper 或未导出的 `turnPreparer` struct；第一阶段不定义 `TurnPreparer` interface。
- 从 `HandleMessage` 抽出：
  - session lookup / load error。
  - chatter UID。
  - request log context。
  - sandbox user binding。
  - skill refresh。
  - `tools.TurnState`。
  - hook before / after system prompt。
  - system prompt。
  - user message append。
  - compaction。
  - message list。
  - tool definitions。
- `HandleMessageStream` 改用同一个 prepare helper。

验收：

- 两条路径生成同等 prompt、tool definitions 和 initial messages。
- `loop_stream_recovery_test` 继续通过。
- Web chat 和 OpenAI non-stream 基础对话通过。

### Phase 3：抽 ReAct runner

目标：将 tool iteration loop 收敛为一套。

任务：

- 新增具体 `turnRunner.Run(ctx, prepared, sink) TurnResult`。
- 新增 `ModelCaller` 和 `ToolExecutor` 小接口，作为 runner 的依赖注入点。
- 以 `HandleMessage` 的行为作为 canonical baseline。
- 将以下能力放进 runner：
  - provider nil handling。
  - before / after model call hooks。
  - PII scrub。
  - 通过 `ModelCaller` 统一 `streamChatToResponse`、`provider.Chat` 和 `provider.ChatStream` 的调用差异。
  - tool loop detection。
  - max parallel tool calls。
  - missing result padding。
  - failed-round detection。
  - tool failure cache。
  - FTS indexing。
  - media extraction event。
  - steering drain。
  - forced final delivery。
  - runPostTurn。
- `HandleMessage` 变成 facade：prepare -> runner -> return result.

验收：

- `HandleMessage` 对外行为不变。
- runner 可以通过 fake provider / fake registry 单测。
- runner 单测优先 fake `ModelCaller` / `ToolExecutor` / `TurnSink`，不直接依赖真实 provider 或 SDK engine。
- 现有 non-stream 测试通过。

### Phase 4：OpenAI stream 接入同一 runner

目标：移除 OpenAI stream 独立 ReAct loop。

任务：

- 新增 `OpenAIStreamSink` 或 provider `StreamReader` adapter。
- `/v1/chat/completions?stream=true` 不再调用旧 `HandleMessageStream` loop，而是调用统一 runner。
- OpenAI adapter 只输出 assistant content delta 和 final `[DONE]`。
- tool events 可内部记录，不暴露到 OpenAI wire response。
- runner 通过 `ModelCaller` 拿到 content delta 时，OpenAI sink 直接转发 delta；如果当前 provider 不支持 delta，则必须保留现有 fallback 语义并由 contract test 固定。

验收：

- OpenAI stream response schema 不变。
- API key stream 和 non-stream 的 tool behavior 一致。
- API key ACL、end-user rebinding、session key 语义不变。

### Phase 5：按 OCP 收敛 protocol / channel / delivery 边界

目标：所有 top-level chat entrypoint 都只调用一个 core，并让新增 protocol、channel 或输出模式时主要新增 adapter / sink / policy，而不是修改 runner。

任务：

- `HandleWebChat`、`HandleWebChatStream`、OpenAI-compatible API 和 IM / gateway path 只负责构造统一 `TurnRequest`、`TurnOptions` 和 sink。
- 普通 Web chat 使用 buffered delivery。
- Web stream 使用 event delivery + buffered delivery。
- OpenAI stream 使用 OpenAI SSE delivery。
- IM / gateway path 使用 buffered delivery，并由 channel policy / channel manager 处理 split reply 和 media dispatch。
- channel-specific 判断进入 `ChannelPolicy` 或 `ChannelCaps`，core 不再硬编码具体 channel 名称。
- 保留旧方法名作为 facade，降低调用方改动。

验收：

- 外部 handler 不需要理解 runner 细节。
- 新增 channel 不需要修改 runner。
- 新增 stream / non-stream 输出形式不需要修改工具循环。
- `HandleMessageStream` 不再承载独立 ReAct loop，可以标记 deprecated 或删除。

### Phase 6：Channel capability 下沉

目标：把 channel-specific 判断移出 core。

任务：

- 在 protocol adapter 或 channel manager 侧生成 `ChannelCaps`。
- `renderChannelHints` 改为基于 `ChannelCaps.SupportsSplitReply`。
- `joinReplyParts` 的 marker 处理转移到 output formatter 或 channel manager。
- `sendMediaFiles` 改为 sink event，例如 `TurnEvent{Type: "media", ...}`，由 channel adapter 决定如何发送。
- 删除 agent core 中的 `isIMChannel` 硬编码。

验收：

- 新增 channel 不需要修改 agent core。
- split reply 行为和当前 IM 渠道保持一致。

## 8. 文件组织建议

第一轮不建议直接大拆 package。可以先在 `internal/agent` 下拆文件：

- `turn_types.go`：`TurnRequest`、`TurnOptions`、`TurnEvent`、`TurnResult`。
- `turn_sink.go`：sink interfaces 和基础 sink。
- `turn_model.go`：`ModelCaller`、`ModelCallRequest` 和 provider 调用适配。
- `turn_tools.go`：`ToolExecutor` adapter 和 tool result 归一化。
- `turn_prepare.go`：prepare phase。
- `turn_runner.go`：ReAct runner。
- `turn_stream.go`：stream model response helper。
- `turn_channel_caps.go`：短期 channel capability adapter。

等边界稳定后，再考虑拆成 `internal/agent/turn` 子包。先拆文件、后拆包，风险更低，因为当前 `Agent` 依赖很多未导出 helper 和字段，过早拆包会引入大量导出符号。

## 9. 测试策略

### 9.1 Unit tests

新增或调整：

- `turn_prepare_test.go`
  - 同一 inbound 生成稳定 TurnState。
  - prompt 包含 skills summary / channel hints / sender / client params。
  - attachment/image message shape 不变。

- `turn_runner_test.go`
  - no-tool final response。
  - tool call + tool result + final response。
  - loop detection。
  - max parallel tool call deferred result。
  - all-failed rounds disable tools。
  - forced final delivery。
  - provider error termination。
  - `ModelCaller` error / delta / non-delta fallback。
  - `ToolExecutor` missing result padding。
  - `TurnSink.Emit` 返回错误时的 runner 行为。

- `turn_sink_test.go`
  - buffered content aggregation。
  - content delta forwarding。
  - composite sink fan-out order。
  - best-effort sink error logging。
  - OpenAI SSE formatting。

### 9.2 Existing regression tests

必须跑：

- `go test ./internal/agent`
- `go test ./internal/api`
- `go test ./internal/setup`
- `go test ./internal/session`

如果改到 gateway 或 channels，再补：

- `go test ./internal/gateway`
- `go test ./internal/channels`

### 9.3 Contract tests

需要固定以下响应契约：

- Web non-stream：`{"reply": "..."}`
- Web stream：现有 event type 和字段。
- OpenAI non-stream：`chat.completion` response shape。
- OpenAI stream：`chat.completion.chunk` + `[DONE]`。
- API key ACL：out-of-scope agent 返回 404。
- API key `user`：end-user identity 能隔离 session/files。

## 10. 迁移风险

### 10.1 Streaming 语义变化

风险：OpenAI stream 和 Web stream 对 chunk timing 的预期不同。统一 core 后，如果 sink 抽象过粗，可能导致 OpenAI stream 等到 final content 才输出。

控制：

- sink 必须支持 content delta。
- OpenAI stream contract test 检查多 chunk 输出。
- Web stream 保留现有 event hub 路径。

### 10.2 Session 写入顺序变化

风险：抽 runner 时改变 assistant/tool/user append 顺序，引发 provider replay 400。

控制：

- 以现有 `HandleMessage` 作为 canonical baseline。
- 增加 message sequence test。
- 每次 append assistant with tool_calls 后，必须保证后续 tool result 配对。

### 10.3 Hook 调用时机变化

风险：插件、goal、observability 依赖 hook 顺序。

控制：

- 为 `BeforeModelCall`、`AfterModelCall`、`BeforeToolCall`、`AfterToolCall`、`PostTurn` 建测试。
- runner 迁移时保留 HookContext 字段。

### 10.4 Protocol field 丢失

风险：OpenAI API 的 `agent_id`、`params`、`images`、`imageUrls`、`attachments`、`user`、`x-fastclaw-session-key` 在 adapter 改造中丢失。

控制：

- adapter 层 contract tests。
- 不让 core 直接 decode HTTP request。

### 10.5 和 TurnController 设计冲突

风险：后续 Stop / durable turn lifecycle 需要 writer 和 lease，如果本次 core 抽象没有入口，会再次重构。

控制：

- `TurnRequest` 预留 turn metadata。
- runner 内所有 session append 先集中到少数 helper。
- 后续 `TurnWriter` 可以替换这些 helper。

## 11. 回滚策略

采用逐入口切换，避免一次性替换所有路径：

1. Phase 1 和 Phase 2 只抽 helper，不改变入口。
2. Phase 3 先只让 `HandleMessage` 使用 runner。
3. Phase 4 单独切 OpenAI stream。
4. Phase 5 再统一 Web / IM facade。

每个 phase 都应能独立合并。如果某一阶段出现问题，回滚该阶段对应入口即可，不需要撤销前面纯 helper 化的工作。

如果需要更保守，可以临时保留双路径开关：

- default 使用旧路径。
- staging 打开新 runner。
- 对同一 fake provider 场景做 golden event 对比。

生产开启前至少完成：

- Web stream smoke test。
- OpenAI stream smoke test。
- tool call smoke test。
- attachment smoke test。
- iteration cap smoke test。

## 12. 推荐实施顺序

建议按以下 PR 拆分：

1. **PR 1：行为清单 + 测试补强**
   - 不改生产路径。
   - 固定当前 Web/API contract。

2. **PR 2：TurnSink 抽象**
   - 包装现有 `emitEvent`。
   - 引入 `BufferedSink`。

3. **PR 3：prepareTurn helper**
   - 消除 setup 重复。
   - `HandleMessage` / `HandleMessageStream` 共用 preparation。

4. **PR 4：turnRunner for HandleMessage**
   - 以 `HandleMessage` 为 baseline 抽出 core。

5. **PR 5：OpenAI stream 切到 turnRunner**
   - `HandleMessageStream` 不再是独立 ReAct loop。

6. **PR 6：Web/IM facade 收口**
   - 所有 top-level chat 入口都通过 runner。

7. **PR 7：ChannelCaps**
   - 移除 agent core 的具体 channel 名称判断。

## 13. 验收标准

重构完成后应满足：

- `HandleMessage` 和 OpenAI stream 不再有两套 ReAct loop。
- API key stream 和 non-stream 的 tool behavior 一致。
- Web stream 和 non-stream 的 session persistence 一致。
- 新增 output protocol 不需要复制 ReAct loop。
- 新增 IM channel 不需要修改 agent core 的 channel name switch。
- `loop.go` 至少可以明显缩小，并且 turn 相关逻辑可在独立文件中测试。
- 现有 Web/OpenAI/IM 外部协议保持兼容。

## 14. 结论

API key chat 接口保持独立是正确的，因为它承担 OpenAI-compatible protocol contract、API key ACL、end-user rebinding 和 session key 语义。需要修正的是 agent 执行层的重复：协议可以多套，core 只能一套。

推荐以 `TurnSink -> prepareTurn -> turnRunner -> Protocol Adapter` 的顺序渐进迁移。这样可以先消除最危险的 stream/non-stream 行为漂移，再逐步降低 `loop.go` 的耦合度，并为后续 durable TurnController 和 Stop 机制铺好边界。
