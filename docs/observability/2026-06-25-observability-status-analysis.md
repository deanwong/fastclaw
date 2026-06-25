# internal/observability 现状分析与弱侵入演进报告

日期：2026-06-25

分析范围：

- 当前 `internal/observability` 代码。
- 当前与 observability 相关的接入点：`internal/gateway`、`internal/agent`、`internal/config`、`internal/provider`。
- 指定 commit：
  - `7517cd4e4d78f895e563ea882e7e8c138705cd50`
  - `d0376118fe3bc89fd3dc12c309bfa5988c6696a5`
  - `61563204d95d6bce7c22029614067e492752830a`

## 1. 结论摘要

当前可观测模块已经完成了「Agent runtime trace 主链路」的第一阶段：通过 `RuntimeTracer` 抽象、OpenTelemetry SDK、OTLP/HTTP exporter、Langfuse attribute conventions、provider decorator、tool span、turn span、subagent span，把核心 ReAct 执行路径接到了外部观测平面。

整体方向是对的，尤其有两个值得保留的设计原则：

- `internal/observability` 被做成基础设施层，业务侧只依赖 `RuntimeTracer`、`SpanHandle`、`TurnHandle`，没有直接散落 Langfuse SDK 调用。
- LLM generation 通过 `ObservedProvider` 装饰器统一埋点，这比在每个 Agent 调用点手写 generation span 更低侵入、更容易维护。

但当前还处在「可用但不完整」阶段，主要问题集中在四类：

- **安全默认值与实际配置合成存在冲突**：`DefaultConfig` 声明 payload capture 默认关闭，但 `gateway.buildObservabilityConfig` 在 tracing enabled 且 capture flags 全 false 时会自动打开 input/output/tool args/tool result。
- **配置表达能力不足**：`config.ObservabilityCfg` 不能区分「没有配置」和「显式配置 false」，也缺少 `CaptureToolResult`、`CaptureThinking`、`CaptureAttachments` 等字段，导致 opt-out/opt-in 语义不可靠。
- **历史设计文档的隔离目标尚未落地**：`6156320` 的文档提出 owner-centric / per-user Langfuse project 隔离，但当前实现仍是单 exporter、单 project 形态。
- **部分字段和开关未实际生效**：`TraceLink`、`Environment`、`Release`、`Capture.Thinking`、`Capture.Attachments`、`AttrLangfuseTraceID` 等已定义但没有完整接线；`emitEvent` 里准备 event attrs 后没有写到 OTel event。

建议后续采用「先修配置语义和安全边界，再补低侵入可见性，再考虑 per-owner routing」的路线。不要急着把 Langfuse provisioning、前端 trace UI、per-user exporter 一次性塞进主链路，否则会显著增加 Gateway/Store/Auth 的耦合。

## 2. 三个 commit 的演进脉络

### 2.1 `7517cd4`: 建立 OTel/Langfuse runtime observability 基础层

该提交是当前可观测能力的主体来源，做了以下几件关键事情：

- 新增 `internal/observability`：
  - `config.go`：配置、capture、redaction、exporter kind。
  - `attrs.go`：Langfuse、GenAI、FastClaw attribute 常量。
  - `context.go`：`TurnMeta` 上下文注入。
  - `noop.go`：noop tracer。
  - `bootstrap.go`：OTLP/HTTP exporter 和 OTel tracer provider 初始化。
  - `otel_tracer.go`：`RuntimeTracer` 的 OTel 实现。
  - `provider.go`：`ObservedProvider`，包装 LLM provider。
  - `redact.go`：文本/JSON 脱敏。
  - `skill.go`：skill span/event 相关辅助。

- 修改 Gateway：
  - boot 时 `observability.Bootstrap`。
  - `Gateway` 持有 runtime tracer。
  - shutdown 时 flush tracer。
  - UserSpace registry 把 tracer 注入新加载的 Agents。

- 修改 Agent：
  - `Agent` 持有 `runtimeTracer` 和 `obsCfg`。
  - turn 开始创建 `agent.turn` root span。
  - context prepare、react iteration、post turn、subagent、skill catalog refresh、tool span 等节点补观察点。
  - 通过 `trace_ref` chat event 把 trace/span id 发给客户端。

- 修改 Provider 接口附近：
  - 给 stream reader 增加 hook 包装能力，使 streaming generation span 能在最终 chunk 或 error 时关闭。

这一阶段的价值是把可观测「主干」搭起来了。弱侵入性上，`RuntimeTracer` 和 `ObservedProvider` 是好的；风险是 `agent/loop.go` 里开始散落较多观测逻辑，后续需要收敛。

### 2.2 `d037611`: 增强 payload capture 配置和脱敏

该提交把早期「只要 tracing 开启就把 generation input/output 和 tool args/result 写入 Langfuse」改成配置控制：

- `ObservedProvider.Chat/ChatStream` 只有在 `cfg.Capture.Input` 为 true 时才序列化并记录 prompt。
- generation output 只有在 `cfg.Capture.Output` 为 true 时才记录。
- tool args 只有在 `cfg.Capture.ToolArgs` 为 true 时才记录。
- tool result 只有在 `cfg.Capture.ToolResult` 为 true 时才记录。
- payload 写出前经过 `RedactText` / `RedactJSON`。
- 避免 capture 关闭时仍进行大 JSON marshal，降低性能开销。

这一步方向正确，属于安全性和性能的必要修正。

但它也引入了当前最值得警惕的策略问题：`gateway.buildObservabilityConfig` 在 tracing enabled 且 capture flags 全 false 时，会自动打开所有 payload capture。这个行为和 `DefaultConfig` 的注释「all defaults are conservative (false)」冲突，也导致管理员只配置 Langfuse credentials 时，默认会上报用户输入、模型输出、工具参数和工具结果。

### 2.3 `6156320`: 用户级 Langfuse 隔离设计文档

该提交新增了一份「Langfuse 用户监控重新设计版」文档。当前工作树里该文件不存在，说明它没有留在当前 HEAD 或已被后续移除；但它表达的设计方向仍有参考价值。

文档核心观点：

- Langfuse 的权限边界是 Project，不是 tag。
- 单 Project + tag filter 无法防止用户直接访问 Langfuse 后越权查看。
- 严格隔离需要 owner-centric 模型：每个 Agent Owner 一个 Langfuse Project。
- trace 写入 Agent Owner 的 project，chatter 通过 `langfuse.user.id` 标注。
- FastClaw 前端如果展示 trace，应走服务端代理，不暴露 project key。
- 后续可做 `LangfuseProvisioner` 和 `PerUserRoutingExporter`。

当前代码没有实现这套隔离：

- `observability.Bootstrap` 只创建一个固定 OTLP exporter。
- exporter endpoint 和 credentials 是进程级 config。
- root span 上有 `fastclaw.owner_user_id`，这为未来按 owner routing 留了基础字段，但 exporter 还没有使用它。

因此现状可以描述为：**runtime trace 已接入，用户级隔离仍停留在设计层。**

## 3. 当前 internal/observability 模块状态

### 3.1 已具备能力

#### RuntimeTracer 抽象

`RuntimeTracer` 是当前最重要的低侵入边界：

- `Enabled()`
- `StartTurn(ctx, meta)`
- `StartChild(ctx, name, attrs)`
- `RecordEvent(ctx, name, attrs)`
- `Shutdown(ctx)`

调用方不依赖 Langfuse SDK，也不直接依赖 OTel exporter。关闭观测时使用 noop tracer，调用方不用到处判空。

评价：这是正确方向，应该继续保持。

#### Root turn span

`Agent.HandleMessage` 和 streaming path 会创建 `agent.turn`：

- 写入 `langfuse.user.id`
- 写入 `langfuse.session.id`
- 写入 `langfuse.trace.name`
- 写入 FastClaw 元数据：
  - agent id/name
  - owner user id
  - channel/account/chat
  - project id
  - source
  - prompt mode
  - model
  - turn id

评价：元数据基本覆盖排障所需维度。后续要补的是 caller/API key/end-user 等身份字段。

#### LLM generation span

`ObservedProvider` 包装 provider：

- `Chat` 创建 `llm.generation` span。
- `ChatStream` 创建 `llm.generation` span，并用 stream reader hook 在 stream 结束时写 usage/output 并关闭。
- 写入 GenAI/Langfuse generation 相关字段：
  - observation type
  - model
  - provider/system
  - request model
  - streaming
  - token usage
  - cache read/write tokens
  - tools requested

评价：这是当前最值得保留的弱侵入设计。Provider 装饰器是观测 LLM 的最佳位置之一。

#### Tool / skill / subagent 观测

当前代码覆盖：

- `react.iteration`
- `tool.<name>`
- `skill.load(name)`
- `skill.exec(name)`
- `subagent.run`
- `subagent.iteration`
- `skill.catalog_refresh`
- `post_turn`

评价：覆盖面比较完整，但 tool 和 skill 的部分逻辑混在 `agent/sdkbridge.go`，后续可以轻量抽 helper，不需要大改架构。

#### Log correlation

`LogContextHandler` 会把以下字段补到 slog record：

- trace id / span id
- request id
- turn id
- agent id/name
- channel/chat
- chatter
- project/session

评价：这是低侵入且很实用的能力，建议作为稳定能力保留，并在 Gateway/logger 初始化处确认已统一启用。

#### Redaction

`RedactText` / `RedactJSON` 目前能识别常见：

- `sk-...`
- `pk-...`
- `Bearer ...`
- `api_key=...`
- `secret=...`
- `token=...`
- `password=...`

并可按字节数截断。

评价：够作为第一层防线，但不能替代 capture 默认关闭和明确授权。

### 3.2 当前测试覆盖

已存在并通过的窄测试：

- `internal/observability/config_test.go`
- `internal/observability/tracer_test.go`
- `internal/observability/redact_test.go`
- `internal/observability/log_handler_test.go`

已验证：

```bash
go test ./internal/observability
```

结果：通过。

缺少的测试：

- `ObservedProvider` capture on/off 行为。
- `buildObservabilityConfig` 对 DB/env overlay、capture default、sample ratio、exporter fallback 的行为。
- `emitEvent` 投影到 OTel event 的属性行为。
- Agent turn span 的关键 attr 是否存在。
- tool args/result capture 是否确实受配置 gate。

## 4. 当前接入点和侵入性评价

### 4.1 低侵入的部分

这些设计建议保留：

- `RuntimeTracer` 接口隔离 OTel/Langfuse 实现。
- noop tracer 保证关闭时业务路径不用分支。
- `ObservedProvider` 装饰器统一 generation spans。
- `LogContextHandler` 通过 context 自动补 correlation fields。
- Gateway boot/shutdown 负责 tracer 生命周期，业务模块不管理 exporter。

这些点是「可观测作为横切能力」比较健康的实现方式。

### 4.2 侵入开始变重的部分

主要集中在 `internal/agent/loop.go`：

- 非流式和流式路径都手写 turn meta、trace_ref、output capture、iteration span。
- 多个路径需要手动 `SetOutput`。
- panic/fallback/iteration cap/final delivery 都需要关心 span end 和 output capture。
- `trace_ref` 事件不受 `TraceLink` 配置控制。

这不代表现在必须大改，但后续新增 observability feature 时不应继续直接往 `loop.go` 堆逻辑。

建议下一步只做弱抽取：

- 新增 `agent/observability_turn.go`，把 turn meta 构造、input/output redaction、trace_ref emission、span defer 统一成 helper。
- 不改变 Agent loop 主流程，不改变 public behavior。
- 先用 helper 包住现有逻辑，避免继续扩散。

### 4.3 配置合成侵入 Gateway

`buildObservabilityConfig` 现在在 `internal/gateway/gateway.go` 里，且已经带了较多策略判断。

短期可以接受，但随着 per-owner routing、provisioning、proxy UI 加入，Gateway 会变成配置策略泥潭。

建议：

- 把 config assembly 移到 `internal/observability/config_resolver.go` 或 `internal/gateway/observability_config.go`。
- 暴露窄函数：`observability.ResolveConfig(systemCfg, envCfg, opts)`。
- Gateway 只负责调用，不承载策略细节。

## 5. 主要问题与风险

### 5.1 P0：payload capture 默认打开的策略风险

当前行为：

```go
if cfg.Enabled && !cfg.Capture.Input && !cfg.Capture.Output &&
    !cfg.Capture.ToolArgs && !cfg.Capture.ToolResult {
    cfg.Capture.Input = true
    cfg.Capture.Output = true
    cfg.Capture.ToolArgs = true
    cfg.Capture.ToolResult = true
}
```

问题：

- `DefaultConfig` 的注释说 capture 默认保守关闭。
- Langfuse credentials 可能只是表示「我要 trace metadata/latency/token usage」，不一定表示同意上报 prompt/tool payload。
- tool result 可能包含网页内容、文件内容、用户上传内容、内部业务数据。
- tool args 可能包含 URL、查询词、文件路径、用户输入片段、credential-like 字符串。
- redaction 是正则兜底，不能保证覆盖所有敏感信息。

弱侵入建议：

- 移除「tracing enabled 时自动开启 payload capture」逻辑。
- 如果确实需要开箱 UI 体验，可以增加一个显式 env：
  - `FASTCLAW_OBSERVABILITY_CAPTURE_PRESET=metadata|debug_payload`
  - 默认 `metadata`
- 或者只自动开启 `Output`，但不建议；更推荐全部 payload 明确 opt-in。

### 5.2 P0：bool 配置无法表达 unset 与 explicit false

`config.ObservabilityCfg` 使用 bool：

```go
CaptureInput bool
CaptureOutput bool
CaptureToolArgs bool
```

这导致无法区分：

- 用户没有配置，零值 false。
- 用户明确关闭，false。

这也是 `buildObservabilityConfig` 只能通过「全 false」猜测未配置的根因。

弱侵入建议：

- 不立刻改 DB schema。
- 在 JSON config 层新增一个显式字段：
  - `capturePreset string`，如 `metadata` / `debug_payload` / `custom`
- 或新增 `captureConfigured bool`。
- 更 Go 原生但改动稍大的是把字段改为 `*bool`，但要评估前端和 JSON 兼容。

推荐最小改法：

```go
type ObservabilityCfg struct {
    CapturePreset string `json:"capturePreset,omitempty"` // metadata|debug_payload|custom
    CaptureInput bool `json:"captureInput,omitempty"`
    CaptureOutput bool `json:"captureOutput,omitempty"`
    CaptureToolArgs bool `json:"captureToolArgs,omitempty"`
    CaptureToolResult bool `json:"captureToolResult,omitempty"`
}
```

语义：

- 空 preset：保持 conservative default，不自动开 payload。
- `debug_payload`：打开 input/output/tool args/tool result。
- `custom`：使用各 bool 字段。

### 5.3 P1：`CaptureToolResult` 没有进入外部配置结构

`observability.CaptureConfig` 有 `ToolResult`，`sdkbridge` 也读取 `cfg.Capture.ToolResult`，但 `config.ObservabilityCfg` 当前没有 `CaptureToolResult` 字段，`buildObservabilityConfig` 也不会从 DB/env 读入它。

结果：

- 除了 Gateway 的自动开启逻辑外，用户很难显式配置 tool result capture。
- 如果移除自动开启逻辑，tool result capture 基本无法通过系统设置打开。

弱侵入建议：

- 给 `config.ObservabilityCfg` 增加 `CaptureToolResult bool`。
- `buildObservabilityConfig` 读取该字段。
- 前端设置页如已有 observability UI，也补该字段；若没有 UI，先支持 config/API 即可。

### 5.4 P1：`TraceLink` 配置未生效

配置里有：

- `observability.Config.TraceLink`
- `config.ObservabilityCfg.TraceLink`
- 设计文档写了 `TraceLink` 控制是否生成 `trace_ref`

但当前 `Agent.HandleMessage` / streaming path 的 `trace_ref` emission 只判断 `tracer.Enabled()`，不判断 `TraceLink`。

影响：

- 配置项语义失真。
- 即使不想把 trace id 暴露给客户端，只要 tracing enabled 就会发 `trace_ref` event。

弱侵入建议：

- 把判断改成 `tracer.Enabled() && a.obsCfg.TraceLink`。
- 默认 false。
- 如果需要兼容现有行为，可以在迁移期默认 true，但这与弱暴露原则冲突。

### 5.5 P1：Environment/Release/TraceID 等 Langfuse 字段未完整写入

`attrs.go` 定义了：

- `langfuse.trace.id`
- `langfuse.release`
- `langfuse.environment`

`config.go` 也有：

- `Environment`
- `ServiceName`

但当前 `Bootstrap` 只把 `service.name` 和 `service.version` 写入 OTel resource，没有把 `deployment.environment` 写入 resource，也没有把 `langfuse.environment` / `langfuse.release` 写入 root span。

影响：

- Langfuse UI 按环境/版本筛选可能不可用或不稳定。
- 配置项存在但用户看不到效果。

弱侵入建议：

- 在 resource attributes 中增加 `semconv.DeploymentEnvironmentName(cfg.Environment)` 或当前 OTel 版本对应的 deployment env attribute。
- 在 `StartTurn` root span 写：
  - `langfuse.environment`
  - `langfuse.release`
- release 可来自 `buildinfo.Version`，需要在 `Config` 或 tracer 实现里保留 version。

### 5.6 P1：`emitEvent` 投影到 OTel event 时丢失 attrs

当前 `emitEvent`：

```go
attrs := make([]interface{}, 0, len(evt.Data)*2)
for k, v := range evt.Data {
    attrs = append(attrs, k, v)
}
span.AddEvent("chatEvent:" + evt.Type)
```

`attrs` 被构造但没有传给 `AddEvent`。这意味着 Langfuse/OTel 里只能看到 event name，看不到 event payload。

弱侵入建议：

- 不直接依赖 OTel attr conversion 散落在 agent 包。
- 使用 `RuntimeTracer.RecordEvent(ctx, "chatEvent:"+evt.Type, evt.Data)`。
- 让 `observability.mapToAttrs` 统一转换。

这会把 Agent 对 OTel 的直接依赖移除，也更符合弱侵入目标。

### 5.7 P1：用户级隔离设计未实现

根据 `6156320` 的设计，严格隔离需要 per-owner Langfuse Project。当前实现还没有：

- `user_langfuse_config` 或等价存储。
- `LangfuseProvisioner`。
- `PerUserRoutingExporter`。
- `/api/observability/traces` 服务端代理。
- API key/caller/end-user 的 trace 字段。

当前只有：

- root span 上有 `fastclaw.owner_user_id`。
- root span 上有 `langfuse.user.id = chatterUserID`。
- exporter 使用单一进程级 Langfuse credentials。

现状风险：

- 如果多个用户共用一个 Langfuse Project，直接访问 Langfuse UI 时无法做强隔离。
- tag/session/user filter 只能作为查询辅助，不能作为权限边界。

弱侵入建议：

- 不要马上实现完整 provisioning。
- 先补 trace 字段和服务端代理查询的权限模型。
- 再实现 per-owner exporter routing。
- 最后才做自动 provisioning。

### 5.8 P2：`Capture.Thinking` 和 `Capture.Attachments` 未接线

`CaptureConfig` 有：

- `Thinking`
- `Attachments`

当前代码主要只写 `fastclaw.generation.thinking_present`，并不 capture thinking 内容。attachments metadata 也没有在 context.prepare 上看到完整接线。

建议：

- 如果暂不支持，就从对外配置/文档中标注为 reserved。
- 如果要支持，必须单独 opt-in，尤其 thinking/CoT 不应默认上报。

### 5.9 P2：ObservedProvider 测试不足

`ObservedProvider` 是核心路径，但当前缺少针对它的测试。建议补：

- capture input false 时不序列化 prompt。
- capture output false 时不写 output。
- capture true 时会 redact。
- stream hook 在 final/error 时关闭 span。
- usage tokens 写入 attrs。

可以用 fake RuntimeTracer 记录 span attrs，不需要起真实 OTel exporter。

## 6. 推荐的弱侵入演进路线

### Phase 0：先收紧策略，不扩功能

目标：修正安全默认值和配置语义，不动主链路。

建议改动：

- 移除 Gateway 中「enabled 且 capture 全 false 就自动全开」逻辑。
- 增加 `CaptureToolResult` 配置字段。
- 增加 `CapturePreset` 或 `CaptureConfigured`，避免 unset/false 混淆。
- `TraceLink` 真正 gate `trace_ref`。
- `emitEvent` 改用 `RuntimeTracer.RecordEvent`，并携带 attrs。
- 补 `go test ./internal/observability` 和 `buildObservabilityConfig` 的窄测试。

侵入性：低。

风险：可能改变现有启用 Langfuse 后默认显示 prompt/tool payload 的行为。建议在 release note 明确说明，或提供 `debug_payload` preset 快速恢复。

### Phase 1：把 Agent loop 里的观测样板抽薄

目标：降低未来维护成本，不改变 span 结构。

建议新增：

- `internal/agent/observability_turn.go`

放置 helper：

- `startObservedTurn(ctx, msg, sess) (...)`
- `emitTraceRefIfEnabled(ctx, cfg)`
- `captureTurnOutput(handle, cfg, text)`
- `observedInput(cfg, text)`

保持：

- `RuntimeTracer` 不变。
- span names 不变。
- event schema 不变。

侵入性：中低。主要是搬运重复代码，避免继续污染 `loop.go`。

### Phase 2：补完整 metadata，不碰 payload

目标：提升观测可用性，同时不增加敏感数据暴露。

建议补 root span 字段：

- `fastclaw.caller_user_id`
- `fastclaw.api_key_id`
- `fastclaw.api_key_type`
- `fastclaw.end_user_id`
- `fastclaw.auth_method`
- `langfuse.environment`
- `langfuse.release`

这里需要从 auth/request context 把 caller 信息带到 Agent turn。为了弱侵入，不建议让 Agent 直接依赖 `auth.Identity`，可以通过 `requestctx.Meta` 或新增轻量 `observability.CallerMeta` context value。

侵入性：中。

收益：为后续 trace proxy 和 per-owner routing 打基础。

### Phase 3：先做服务端代理查询，不急着 per-user exporter

目标：让 FastClaw 内部能安全查看 traces，并验证权限模型。

建议新增后端 API：

- `GET /api/observability/traces`
- `GET /api/observability/trace/{id}`
- `GET /api/observability/langfuse-url` 只返回非凭据 URL，且仅 owner/admin 可用。

原则：

- 浏览器不暴露 Langfuse keys。
- 普通 chatter 只能按自己的 `langfuse.user.id` / session 查询。
- owner 可看自己 agents 的 traces。
- super_admin 可按管理权限查看。

这一步可以继续使用单 Langfuse Project，但明确声明它不是强隔离，只是 FastClaw 代理层的过滤。

侵入性：中。

### Phase 4：实现 per-owner routing exporter

目标：对齐 `6156320` 的强隔离目标。

建议拆分为两个阶段：

1. 手动配置 owner project credentials
   - 先支持 DB 中保存每个 owner 的 Langfuse project public/secret。
   - `PerOwnerRoutingExporter` 根据 root span 的 `fastclaw.owner_user_id` 分组导出。
   - 无 owner 或缺失配置 fallback 到 system exporter。

2. 自动 provisioning
   - 后续再接 Langfuse org-scoped key。
   - 用户创建时异步 provision project/key/member。
   - 失败不阻塞用户创建，后台重试。

侵入性：高，但可以隔离在 `internal/observability` + 少量 store 接口里，不应污染 Agent loop。

## 7. 建议的优先级列表

### 必须优先处理

1. 关闭 payload capture 自动全开行为。
2. 让 `TraceLink` 配置生效。
3. 补 `CaptureToolResult` 配置字段。
4. 修复 `emitEvent` event attrs 丢失。
5. 补 `buildObservabilityConfig` 测试。

### 短期增强

1. root span 写 environment/release。
2. 增加 caller/api key/end-user metadata。
3. 给 `ObservedProvider` 增加 fake tracer 单测。
4. 把 Agent loop 里的 observability helper 弱抽取。

### 中期规划

1. FastClaw 服务端 trace proxy。
2. owner/chatter/admin 查询权限模型。
3. per-owner Langfuse project routing。
4. Langfuse provisioning。

## 8. 建议保留的架构边界

为了保持弱侵入性，后续建议坚持以下边界：

- Agent 只知道 `RuntimeTracer`，不直接知道 Langfuse project、Langfuse API、exporter routing。
- Provider instrumentation 继续通过 decorator 做。
- Tool instrumentation 继续在 SDK bridge 层做，不进入每个工具实现。
- 用户级 Langfuse routing 放在 exporter 层，不要让 Agent 根据 owner 选择 exporter。
- 权限查询和 trace UI 走 setup/API handler，不要让前端接触 Langfuse credentials。
- Redaction 是最后防线，不是授权机制；capture 必须显式 opt-in。

## 9. 当前状态一句话

当前可观测工作已经完成了 Agent runtime tracing 的核心骨架和主链路接入，但仍处于单 project、metadata+可选 payload capture 的基础阶段；在继续做 Langfuse 用户监控或 trace UI 之前，应先用小改动收紧 capture 默认值、补齐配置语义、修复 trace_ref/event attrs 等低成本缺口，再逐步推进 owner-centric 隔离。
