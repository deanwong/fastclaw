# FastClaw 接入 Langfuse Agent Runtime 可观测设计

作者：GitHub Copilot  
日期：2026-06-11  
状态：设计草案

## 1. 背景

FastClaw 当前已经具备较完整的 agent runtime 骨架：

- `internal/agent/loop.go` 负责主 ReAct 循环、流式输出、tool round、iteration cap、post-turn 行为。
- `internal/agent/events.go` + `internal/agent/event_hub.go` 负责 ChatEvent 扇出、SSE 实时推送、`session_events` 持久化。
- `internal/agent/hooks.go` 提供 `BeforeSystemPrompt`、`BeforeModelCall`、`AfterModelCall`、`BeforeToolCall`、`AfterToolCall`、`PostTurn` 等生命周期钩子。
- `internal/agent/sdkbridge.go` 统一承接 tool 调用并发执行。
- `internal/agent/subagent.go` 已有独立 subagent loop。
- `internal/usage/usage.go` 已有 token usage 计量能力。

这意味着 FastClaw 已经具备“可观测埋点的天然锚点”，但目前这些信息主要停留在：

- 本地日志
- 前端 SSE 实时事件
- `session_events` / `session_messages` / `token_usage_daily` 等内部存储

这些能力对本地调试足够，但对后续的持续运营、跨 agent 观测、错误定位、成本分析、慢链路识别、复杂 subagent 行为审计还不够。项目需要一套标准 Langfuse 可观测方案，把整个 agent runtime 的运行过程投影到 Langfuse 中，并且保持架构上可扩展，而不是在入口文件里堆叠供应商耦合逻辑。

## 2. 目标与非目标

### 2.1 目标

本设计要达成以下目标：

1. 将一次 FastClaw agent turn 完整映射为 Langfuse trace，能够在 Langfuse 中查看从用户输入到最终回复的全过程。
2. 将 model call、tool call、subagent、context preparation、post-turn 等关键阶段映射为 Langfuse observations。
3. 支持 Web UI、OpenAI 兼容 API、IM channel、cron/goal continuation 等多入口统一接入。
4. 保留 FastClaw 现有的 `session_events`、`usage.Meter`、SSE 体系，Langfuse 作为外部观测平面，而不是替代内部状态系统。
5. 设计上优先标准化，使用 Langfuse 官方推荐的 OpenTelemetry 方式接入，兼容 Langfuse v4 observations-first 数据模型。
6. 为后续评分、反馈、实验、成本治理、多租户运营面板预留扩展位。
7. 观测链路默认非阻塞、可降级、可采样、可脱敏，不因 Langfuse 异常影响主聊天路径。

### 2.2 非目标

本设计当前不包含以下范围：

1. 不在本阶段实现 Langfuse Prompt Management 接管 FastClaw 的 SOUL/IDENTITY/skill prompt 资产。
2. 不在本阶段实现 Langfuse Evals 自动打分流水线，但要预留 observation 级评分挂点。
3. 不在本阶段用 Langfuse 替代 FastClaw 本地计费、配额、审计存储。
4. 不在本阶段做历史会话全量回灌，优先覆盖增量实时链路。

## 3. 现状分析

### 3.1 现有 runtime 控制点

当前最关键的控制点如下：

- 用户入口
  - `internal/setup/handlers.go` 的 `/api/chat/stream`
  - `internal/api/openai.go` 的 `/v1/chat/completions`
  - `internal/gateway/gateway.go` 的 task queue worker，用于 IM、cron、bus 驱动 turn
- Agent 主循环
  - `HandleMessage`
  - `HandleMessageStream`
  - `HandleWebChatStream`
- Tool 执行
  - `sdkEngine.executeToolsConcurrently`
  - `toolAdapter.Call`
- Subagent 执行
  - `RunSubagent`
  - `runSubagentLoop`
- 事件分发
  - `emitEvent`
  - `EventHub`
  - `AppendSessionEvent`
- 计费/用量
  - `meterTokens`
  - `usage.Meter`

这些点说明 FastClaw 已经天然具备 trace root、generation、tool observation、subagent observation、event projection 所需的最小抽象面。

### 3.2 当前缺口

当前缺口主要有五类：

1. 没有统一 trace context。现有 Hook、ChatEvent、usage、tool 执行都能看到局部信息，但没有标准 trace/span 上下文把它们串起来。
2. 没有标准 Langfuse 属性映射。已有 `user_id`、`session_key`、`agent_id`、`channel`、`source` 等维度，但尚未投影为 `langfuse.user.id`、`langfuse.session.id`、`langfuse.trace.metadata.*` 等标准字段。
3. 没有统一的异步导出层。当前事件只进本地 DB 和 SSE，没有标准 OTLP 导出器。
4. 没有跨入口一致性。Web、API、IM、cron、goal continuation 都会触发 turn，但今天没有统一“一个 turn = 一个 trace”的定义。
5. 没有隐私与采样策略。thinking、tool args、tool results、附件信息、用户消息都可能涉及敏感信息，直接上报会有运营与合规风险。

## 4. 方案比较

### 方案 A：在现有代码里直接散落调用 Langfuse API

做法：在 `HandleMessage`、`provider.Chat`、`toolAdapter.Call`、`RunSubagent` 等位置直接写 Langfuse 客户端调用。

优点：

- 初期见效快。
- 不需要先引入 OpenTelemetry。

缺点：

- 明显供应商耦合，Langfuse 侵入到 runtime 主逻辑。
- context 传播会快速碎片化，后续非常难维护。
- 多入口和异步 turn 难统一。
- 后续如果还要接 Datadog、Tempo、Collector，会出现重复埋点。

结论：不推荐。

### 方案 B：完全基于现有 ChatEvent 异步投影到 Langfuse

做法：复用 `session_events` / `emitEvent`，由后台 projector 把事件转换为 Langfuse trace/observation。

优点：

- 对现有主循环侵入小。
- 能利用现有持久化事件做补偿与回放。

缺点：

- 事件不是 span，父子关系、精确耗时、真实输入输出边界都不稳定。
- provider 和 tool 的 timing 很难只靠事件还原。
- `content_delta` 这类高频事件会造成高噪声。
- 无法自然兼容 Langfuse v4 observations-first 模式下的标准 OTel 语义。

结论：只能作为补充链路，不能作为主链路。

### 方案 C：OTel-first 的 runtime observability 层，Langfuse 作为标准 OTLP 后端

做法：新增独立 `internal/observability` 模块，统一负责：

- turn trace 的创建与结束
- span/generation/event 创建
- trace attributes 传播
- 脱敏与采样
- OTLP 导出到 Langfuse `/api/public/otel`

同时复用现有 Hook、ChatEvent、usage、tool adapter、subagent loop 作为埋点承载点。

优点：

- 标准化，符合 Langfuse 官方 Go/其他语言接入路径。
- 对 runtime 主逻辑侵入最小，可以通过 wrapper 和 helper 模块实现。
- 未来可同时对接 Collector、Tempo、Jaeger 等其他 OTel 后端。
- 可平滑扩展到评分、反馈、实验、release/version 观测。

缺点：

- 初期设计比直接 API 打点更重。
- 需要建立一套统一 attributes taxonomy。

结论：推荐采用。

## 5. 推荐方案

推荐采用：**方案 C 为主，方案 B 为辅**。

也就是：

1. 主链路使用 OTel-first 的标准 trace/span/generation 埋点。
2. ChatEvent 只做辅助 event projection 和 trace link 传播，不做主 span 来源。
3. FastClaw 内部现有 `session_events`、`usage`、`session_messages` 仍然保留，作为本地状态与回放系统。

核心判断依据：

- 用户要求是“标准 Langfuse 可观测”，而 Go 侧最标准的路径就是 OTel + Langfuse OTLP endpoint。
- Langfuse v4 已经明确走 observations-first 路线，要求 trace 级 attributes 传播到全部 observations，OTel 方案最匹配。
- FastClaw 已经有足够好的 runtime 锚点，可以用模块化 wrapper 实现，而不用把 Langfuse 逻辑散落到入口编排文件中。

## 6. 总体架构

### 6.1 新增模块分层

建议新增独立模块：

```text
internal/observability/
  config.go               # 观测配置解析与开关
  bootstrap.go            # OTel provider/exporter/resource 初始化
  context.go              # turn/trace 上下文、trace attrs 传播
  tracer.go               # RuntimeTracer 抽象
  turn.go                 # turn trace 生命周期
  provider.go             # provider.Provider 装饰器
  tool.go                 # tool span helper
  subagent.go             # subagent span helper
  events.go               # ChatEvent 到 Langfuse event 的投影
  redact.go               # 脱敏与 payload size cap
  attrs.go                # 统一属性命名
  noop.go                 # 无观测或降级时的空实现
```

设计原则：

- `internal/agent/loop.go` 只保留少量 helper 调用，不直接耦合 Langfuse 细节。
- `provider.Provider` 通过装饰器统一埋 generation，不在每个调用点复制逻辑。
- tool 通过 `toolAdapter.Call` 统一埋 span，不在每轮 tool result 处理处重复计时。
- subagent 通过单独 helper 包裹，不把观测语义揉进 subagent 业务流程。

### 6.2 架构图

```mermaid
flowchart LR
    A[Web/API/IM/Cron Entry] --> B[RuntimeTracer StartTurn]
    B --> C[agent.turn Root Span]
    C --> D[context.prepare Span]
  D --> D1[skill.catalog_refresh]
    C --> E[react.iteration Span]
    E --> F[llm.generation]
    E --> G[tool.exec spans]
  E --> G1[skill.load]
  E --> G2[skill.exec]
    E --> H[subagent.run span]
    C --> I[post_turn Span]
    C --> J[ChatEvent projector]
    J --> K[session_events]
  N[Skill Install or Sync Lifecycle] --> N1[skill.install_sync spans]
    C --> L[OTel Batch Exporter]
  N1 --> L
    L --> M[Langfuse OTLP Endpoint]
```

## 7. Trace 模型设计

### 7.1 根模型

定义：**一次 FastClaw turn = 一条 Langfuse trace**。

这里的 turn 指一次明确的 runtime 执行：

- Web `/api/chat/stream` 发起的一次用户消息处理
- `/v1/chat/completions` 发起的一次 API 请求
- IM channel 收到的一次消息处理
- cron/goal/heartbeat 触发的一次后台 continuation

注意：

- slash command 如果只返回本地文本且不进入 ReAct loop，也仍然可以形成一个轻量 trace。
- `turn_pending` 后续触发的 continuation 是新的 runtime turn，因此是新的 trace，但共享同一个 `session_id`。

### 7.2 Session 归属

Langfuse `session_id` 统一映射为 FastClaw 的 `session.SessionKey()`。

这样可以把同一会话中的多轮 turn 聚合到 Langfuse session 视图，符合 Langfuse 对多轮对话应用的建模方式。

### 7.3 Trace 级字段映射

建议采用如下标准字段：

| FastClaw 概念 | Langfuse 字段 | 说明 |
|---|---|---|
| chatter user id | `langfuse.user.id` | 最终触发本次 turn 的终端用户 |
| session key | `langfuse.session.id` | 统一会话维度 |
| turn 名称 | `langfuse.trace.name` | 固定为 `agent.turn` |
| 环境 | `langfuse.environment` | `dev/staging/prod` |
| 发布版本 | `langfuse.release` | 从 `buildinfo` 注入 |
| tags | `langfuse.trace.tags` | 用于运营筛选 |
| metadata | `langfuse.trace.metadata.*` | 挂运营字段与调试字段 |

推荐 tags：

- `agent:<agent_id>`
- `channel:<channel>`
- `entry:<web|api|im|cron|goal|subagent>`
- `source:<user|cron|goal_context|heartbeat|api>`
- `mode:<agent|chatbot|customize>`
- `sandbox:<on|off>`

推荐 trace metadata：

- `agent_id`
- `agent_name`
- `owner_user_id`
- `chatter_user_id`
- `account_id`
- `chat_id`
- `project_id`
- `turn_id`
- `source`
- `prompt_mode`
- `max_tool_iterations`
- `max_parallel_tool_calls`
- `split_replies`

说明：

- `owner_user_id` 用于运营后台按 bot owner 分析。
- `chatter_user_id` 用于按最终用户行为分析。
- `chat_id`、`account_id`、`project_id` 保留在 metadata，不建议做高基数 tags。

## 8. Observation 设计

### 8.1 推荐 observation 层级

```text
agent.turn
  ├─ context.prepare
  │    └─ skill.catalog_refresh
  ├─ react.iteration[1]
  │    ├─ llm.generation
  │    ├─ tool.read_file
  │    ├─ tool.web_fetch
  │    ├─ skill.load(name=find-skills)
  │    ├─ skill.exec(name=find-skills)   # 可选
  │    └─ subagent.run
  │         ├─ subagent.iteration[1]
  │         │    ├─ llm.generation
  │         │    └─ tool.web_search
  │         └─ ...
  ├─ react.iteration[2]
  │    ├─ llm.generation
  │    ├─ tool.exec
  │    ├─ skill.load(name=skill-creator)
  │    └─ skill.exec(name=skill-creator) # 可选
  └─ post_turn
```

说明：`skill.install_sync` 属于平台侧安装/同步生命周期，不一定发生在单次 turn 内，因此不放进这张 per-turn observation 层级图。

### 8.2 各 observation 类型定义

#### 1. `agent.turn` 根 span

负责承载：

- 整个 turn 总耗时
- 输入与最终输出摘要
- turn outcome
- 错误状态
- iteration 次数、tool 次数、subagent 次数等统计

建议字段：

- input：用户消息正文的脱敏版本
- output：最终回复的脱敏版本
- metadata：turn summary、cap reached、tool failure rounds、steer merged 次数

#### 2. `context.prepare` span

覆盖：

- skill refresh
- session 恢复
- prompt 组装
- memory/context compaction
- 附件 materialize

这部分目前散落在 `HandleMessage` / `HandleMessageStream` 前半段，建议收束为一个统一 span，方便排查“模型真正开始调用前为什么这么慢”。

#### 3. `react.iteration` span

每次主循环一层 span，字段包括：

- `iteration.index`
- `tool_defs.count`
- `all_failed_rounds`
- `deferred_tool_calls`
- `loop_detected`
- `forced_final_delivery`

价值在于：

- 能在 Langfuse UI 里直接看出某个 turn 卡在哪一轮。
- 方便筛选“iteration cap 打满”的异常对话。

#### 4. `llm.generation`

这是最关键的一类 observation，建议统一由 `provider.Provider` 装饰器生成，而不是在每个调用点手动埋。

覆盖范围：

- `HandleMessage` 中的 `streamChatToResponse`
- `HandleMessageStream` 中的 `Chat` / `ChatStream`
- `subagent.runSubagentLoop`
- `CompactMessages` 的 summarizer 调用
- `SkillsLearner` 的提取调用

标准字段建议：

- `langfuse.observation.type = generation`
- `langfuse.observation.model.name`
- `langfuse.observation.model.parameters`
- `langfuse.observation.input`
- `langfuse.observation.output`
- `langfuse.observation.usage_details`
- `langfuse.observation.cost_details`（如果本地有价格表）

generation metadata 建议包括：

- `provider_key`
- `prompt_mode`
- `tool_count_requested`
- `streaming`
- `thinking_present`
- `raw_assistant_present`
- `completion_start_ms`（流式首 token 时间）

#### 5. `tool.<name>` span

建议每个 tool call 都生成一个独立 span，由 `toolAdapter.Call` 统一承接。这样可以拿到真实执行耗时，并自动覆盖主 agent 与 subagent。

建议字段：

- observation name：`tool.<tool_name>`
- input：tool arguments 的脱敏版本
- output：tool result 的脱敏版本
- metadata：
  - `tool_use_id`
  - `read_only`
  - `concurrency_safe`
  - `workspace`
  - `session_id`
  - `project_id`
  - `sandbox_required`
  - `sandbox_bound`
  - `deferred`
  - `media_outputs_count`

失败时：

- span status 标记 error
- `langfuse.observation.level = ERROR`
- metadata 记录错误类别：`tool_error_kind = executor|http|validation|timeout|missing_response`

#### 6. `subagent.run` span

建议每次 `RunSubagent` 生成一个父 span。subagent 内部继续共享当前 trace context，在其下创建自己的 `subagent.iteration`、`llm.generation`、`tool.*`。

这样比“每个 subagent 开一条独立 trace”更适合 end-to-end 排障，因为用户最关心的是：一次父 turn 内部为什么调了 subagent、subagent 花了多久、subagent 在哪里失败。

建议 metadata：

- `task_hash`
- `max_iterations`
- `timeout_sec`
- `result_length`
- `final_status = success|error|timeout|cap_reached`

#### 7. `post_turn` span

覆盖：

- goal token accounting
- memory auto persist
- skills learner extraction
- trace link 写回

这样能观察尾部处理是否拖慢 turn 收尾。

### 8.3 Skill 观测设计

可以，而且建议明确区分三类 skill 相关行为，因为它们在 FastClaw 当前 runtime 里不是一回事：

1. **skill catalog refresh**：每轮 turn 开始时，runtime 会执行 `refreshSkillsFromStore`，把对象存储和本地技能目录重新扫描、合并，并重建 skills summary 注入 system prompt。
2. **skill instruction load**：模型在执行过程中显式调用 `load_skill`，按名称读取某个 skill 的完整 `SKILL.md`。
3. **skill install/sync lifecycle**：平台启动或技能变更时发生的 bundled skill install、对象存储 hydrate、mirror-up、upgrade、skip。

这三类行为都可以观测，但建议建模不同：

#### 1. `skill.catalog_refresh` span

推荐挂点：

- `refreshSkillsFromStore`
- `ReloadWorkspaceFiles`

这是“本轮 turn 最终看到了哪些 skill”的权威时刻，适合回答：

- 本次对话开始前 runtime 可见 skill 集合是什么
- 某个 chatter 是否看到了自己的 personal skill
- 某个 agent-scope skill 是否成功从 OSS hydrate 到本 pod

建议字段：

- metadata:
  - `skill_count`
  - `summary_bytes`
  - `skill_names`
  - `skill_layers`
  - `user_id`
  - `agent_id`
  - `workspace_store_enabled`
  - `refresh_reason = turn_start|reload_workspace`

建议补充一个稳定 hash：

- `skill_set_hash`

这样后续可以直接筛选“哪些 turn 的 skill 集合发生了变化”。

#### 2. `skill.load` observation

推荐挂点：

- `internal/agent/tools/load_skill.go`

这是“模型在执行过程中什么时间加载了什么 skill”的最精确锚点，因为 `load_skill` 已经是显式工具调用。只要在该工具执行时追加一个专门 observation，Langfuse 里就能看到：

- 第几轮 iteration 加载了 skill
- 加载的是哪个 skill
- 命中了哪个目录层级
- 加载是否成功
- 加载的 SKILL.md 大小和耗时

建议字段：

- observation name：`skill.load`
- input：`{ "name": "<skill-name>" }`
- metadata:
  - `skill_name`
  - `skill_layer`
  - `resolved_dir`
  - `skill_bytes`
  - `load_mode = on_demand`
  - `iteration_index`

说明：

- `load_skill` 本质上已经是工具调用，所以最低成本的做法是直接复用 `tool.load_skill` span，并在 metadata 中补齐 `skill_name` 等字段。
- 如果后续希望在 Langfuse UI 里单独筛 skill 相关行为，可以把它提升成更语义化的 `skill.load` observation，而不是仅保留 generic tool span。

#### 3. `skill.install_sync` span

推荐挂点：

- `InstallBundledSkills`
- `SkillsLoader.LoadSkills` 内部的 hydrate / mirror-up
- 后续 skill 安装 API / CLI 入口

这是平台运维视角下的观测，适合回答：

- 某个 bundled skill 是 fresh install、upgrade、adopt sidecar 还是 skip user-modified
- 某个 OSS skill 是否成功 hydrate 到当前 pod
- 某个 user skill 是否成功 mirror-up 到共享存储

建议字段：

- metadata:
  - `skill_name`
  - `operation = install|upgrade|hydrate|mirror_up|skip`
  - `reason`
  - `owner_scope = bundled|global|agent|user|team|personal`
  - `path`

#### 4. 可选的 `skill.exec` observation

如果你不仅想看“什么时候加载了 skill”，还想看“skill 真正执行了没有”，建议追加一层 `skill.exec` 观测。

当前 FastClaw 的 skill 运行大多通过 `exec` 工具执行 `/skills/<name>/main.py` 或等价入口，因此有两种做法：

1. **低侵入方案**：在 `exec` span 内解析命令行，识别 `/skills/<name>/`，将其标记为 `skill_name=<name>`。
2. **更稳方案**：后续引入专门的 skill runner 抽象，由 runner 负责创建 `skill.exec` observation，再调用底层 `exec`。

推荐先做方案 1，因为它足够回答绝大多数运营问题。

#### 5. 推荐的完整 skill 生命周期视图

如果按上面的方式接入，Langfuse 中一个完整 skill 生命周期会长成这样：

```text
agent.turn
  ├─ skill.catalog_refresh
  ├─ react.iteration[1]
  │    ├─ llm.generation
  │    ├─ skill.load(name=find-skills)
  │    └─ skill.exec(name=find-skills)   # 可选
  ├─ react.iteration[2]
  │    ├─ llm.generation
  │    ├─ skill.load(name=skill-creator)
  │    └─ skill.exec(name=skill-creator) # 可选
  └─ post_turn
```

这样既能回答“本轮一开始有哪些 skill 在上下文里”，也能回答“模型在第几轮显式加载了哪个 skill”，还能继续扩展到“这个 skill 后面到底执行没执行”。

## 9. ChatEvent 与 Langfuse 的关系

### 9.1 原则

ChatEvent 继续保留，但不作为主 span 来源。

原因：

- 它更适合 UI replay 和轻量事件通知。
- 它不适合承载全部 timing 和 parent-child 语义。

### 9.2 建议投影策略

建议只将少量高价值 ChatEvent 投影为 Langfuse event：

- `error`
- `turn_pending`
- `subagent_progress` 的阶段切换
- `trace_ref`（新增）

不建议直接投影：

- `content_delta`：频率过高，成本和噪声都太大。
- `content`：最终内容已经会出现在 generation/root span output 中。
- `tool_call` / `tool_result`：已经由 tool span 覆盖。

### 9.3 新增 `trace_ref` 事件

建议新增一个内部事件类型 `trace_ref`，用于把本次 turn 的 `trace_id`、`turn_id`、可选 `langfuse_project_url` 回写到：

- `session_events`
- SSE
- API response header

用途：

- 前端 debug 面板可以直接跳转 Langfuse。
- 运维人员可以从 FastClaw 会话界面快速定位 Langfuse trace。
- 后续 admin dashboard 可以加“Open in Langfuse”按钮。

## 10. 标准 Langfuse / OTel 接入方式

### 10.1 为什么不用 Langfuse Go SDK

截至当前，Langfuse 官方 SDK 主推 Python 和 JS/TS；Go 侧推荐标准方式是 OpenTelemetry 直连 Langfuse OTLP endpoint。

因此 FastClaw 的标准接入方式应该是：

- 在 Go 进程内初始化 OpenTelemetry TracerProvider
- 使用 OTLP/HTTP exporter 导出到 Langfuse
- 使用 Langfuse 官方 `langfuse.*` 属性命名进行 observation/trace 映射

### 10.2 导出目标

默认推荐：

- endpoint：`<LANGFUSE_BASE_URL>/api/public/otel`
- headers：
  - `Authorization: Basic base64(public_key:secret_key)`
  - `x-langfuse-ingestion-version: 4`

这与 Langfuse v4 observations-first 模型一致。

### 10.3 资源属性

建议全局 resource attributes：

- `service.name = fastclaw`
- `service.version = <buildinfo version>`
- `deployment.environment = <env>`
- `service.instance.id = <hostname/pod>`

## 11. Trace Attributes 传播策略

### 11.1 问题

Langfuse v4 要求像 `user_id`、`session_id`、`tags`、`metadata` 这类 trace 级属性出现在所有 observations 上，否则筛选和聚合会不稳定。

### 11.2 设计选择

**FastClaw 不默认依赖 OTel baggage 做全量传播，而是通过内部 RuntimeTracer 显式复制 trace attrs 到所有子 span。**

原因：

- Langfuse 官方文档推荐 baggage，但也明确提醒 baggage 可能穿过服务边界传播到第三方服务。
- FastClaw 会访问大量外部系统：LLM provider、web_fetch、MCP、插件、sandbox、第三方 HTTP API。
- 如果把过多 trace metadata 放进 baggage，存在泄露隐私和高基数字段外传的风险。

### 11.3 传播规则

内部 `RuntimeTracer` 在每次 `StartTurn` / `StartChildSpan` 时显式附加：

- `langfuse.user.id`
- `langfuse.session.id`
- `langfuse.trace.name`
- `langfuse.trace.tags`
- `langfuse.release`
- `langfuse.environment`
- 允许传播的 `langfuse.trace.metadata.*`

未来如果 FastClaw 拆成多服务，再增加一个可选开关：

- `baggage.enabled = false` 默认关闭
- 只允许白名单字段进入 baggage，例如 `user.id`、`session.id`、`trace.name`

## 12. 配置设计

### 12.1 配置分层

延续 FastClaw 当前配置哲学：

- **部署级、敏感信息**：走环境变量
- **运行时行为**：走 DB/system settings
- **agent 级覆盖**：走 agent config override

### 12.2 建议新增配置结构

建议在 `internal/config` 增加：

```go
type ObservabilityCfg struct {
    Enabled       bool
    Exporter      string
    OTLPEndpoint  string
    Environment   string
    ServiceName   string
    SampleRatio   float64
    Capture       ObservabilityCaptureCfg
    Redaction     ObservabilityRedactionCfg
    TraceLink     bool
    Baggage       ObservabilityBaggageCfg
}
```

其中：

- `Exporter` 初期支持 `noop`、`langfuse_otlp_http`、`otlp_http`
- `Capture` 控制 input/output/tool/thinking/attachments 是否上报
- `Redaction` 控制 strict/balanced/off
- `TraceLink` 控制是否生成 `trace_ref`

### 12.3 环境变量建议

建议新增以下环境变量：

- `FASTCLAW_OBSERVABILITY_ENABLED`
- `FASTCLAW_OBSERVABILITY_EXPORTER`
- `FASTCLAW_OBSERVABILITY_OTLP_ENDPOINT`
- `FASTCLAW_OBSERVABILITY_SERVICE_NAME`
- `FASTCLAW_OBSERVABILITY_ENVIRONMENT`
- `FASTCLAW_OBSERVABILITY_SAMPLE_RATIO`
- `FASTCLAW_OBSERVABILITY_FLUSH_TIMEOUT_SEC`
- `FASTCLAW_LANGFUSE_PUBLIC_KEY`
- `FASTCLAW_LANGFUSE_SECRET_KEY`
- `FASTCLAW_LANGFUSE_BASE_URL`

说明：

- 如果 `FASTCLAW_OBSERVABILITY_OTLP_ENDPOINT` 指向 Collector，则应用侧无需知道 Langfuse key。
- 如果直接指向 Langfuse，则用 `FASTCLAW_LANGFUSE_*` 生成 OTLP header。

### 12.4 Agent 级覆盖

建议后续支持 agent 级 override：

- `inherit`：继承系统设置
- `on`：强制开启
- `off`：强制关闭
- `sampleRatio`
- `captureThinking`
- `captureToolArgs`

这样某些高价值 agent 可以全量采样，低价值 agent 可以低采样运行。

## 13. 隐私与脱敏设计

### 13.1 原则

1. 默认“可运营”优先，而不是“全量原文导出”。
2. secrets 永不上报。
3. thinking 不默认导出。
4. 附件默认只上报元信息，不上报原始二进制。

### 13.2 默认脱敏策略

推荐默认 `balanced`：

- 用户消息、assistant 回复：保留正文，但做长度截断。
- tool args/result：做字段级脱敏。
- URL：移除 query 中已知敏感参数。
- headers：移除 `Authorization`、`Cookie`、`X-API-Key` 等。
- `thinking`：默认不上报。
- 图片/附件：只上报文件名、MIME、大小、hash，不上报 data URL 内容。

### 13.3 与现有隐私模块协同

FastClaw 已有 `privacy.ScrubMessages`。建议在 observability 层新增统一 `redact.go`：

- LLM input/output 上报前优先复用 `privacy.ScrubMessages`
- 对 tool payload 再补一层 `scrubToolIO`
- 对 metadata 再补一层 `allowlistMetadata`

这样不会把隐私逻辑散落到 provider/tool/span 各层。

## 14. 成本与运营维度设计

### 14.1 与现有 usage.Meter 的关系

`usage.Meter` 继续是 FastClaw 本地的计量/计费来源；Langfuse 中的 token/cost 主要用于运营观测，不作为平台内 authoritative billing source。

原因：

- FastClaw 现有 usage 体系已经与用户、agent、session 聚合逻辑绑定。
- Langfuse 更适合做分析、比较、异常检测，不适合作为唯一账单来源。

### 14.2 Cost 计算建议

若 `config.ProviderConfig.Models[].Cost` 可用，则 generation 结束时同步计算：

- input cost
- output cost
- cache read cost
- cache write cost

并填充到 `langfuse.observation.cost_details`。

如果本地没有价格表，则至少上报 `usage_details`。

### 14.3 运营筛选建议

Langfuse 中优先支持以下常用筛选维度：

- agent
- channel
- source
- environment
- model
- prompt mode
- error level
- cap reached

不建议把以下高基数字段做 tags：

- raw chat_id
- raw account_id
- raw project_id
- tool arguments

这些应保留在 metadata 或 input/output 中。

## 15. 入口与埋点接入点设计

### 15.1 根 trace 创建点

建议统一在入口层创建 `turn trace`：

1. `internal/setup/handlers.go`
   - `handleChatStream`
2. `internal/api/openai.go`
   - `HandleChatCompletions`
3. `internal/gateway/gateway.go`
   - taskqueue worker 调用 `ag.HandleMessage` 前

原则：

- 入口层负责补齐 `TurnMeta`
- `HandleMessage` / `HandleMessageStream` 只消费已经携带 trace 的 ctx
- 没有 trace 的旧调用方由 `StartTurnIfAbsent` 补底

### 15.2 provider 装饰器

建议在 `Manager.buildAgent` 阶段包装 provider：

```go
wrapped := observability.WrapProvider(rawProvider, tracer, agentMeta)
```

这样所有 `provider.Chat` / `ChatStream` 调用自动进入 generation 埋点，无需改动 compaction、skills learner、subagent 等调用方。

### 15.3 tool 埋点

建议在 `toolAdapter.Call` 内统一创建 tool span，而不是在 `HandleMessage` 的 tool result 循环里计时。

理由：

- `toolAdapter.Call` 是每个工具的真实执行边界。
- 这里天然拿到 input、output、error、ctx。
- 自动覆盖主 agent 和 subagent。

### 15.4 subagent 埋点

建议在 `RunSubagent` 开头创建 `subagent.run` span，并把 span context 继续向下传递到 `runSubagentLoop`。这样 subagent 内部的 generation/tool spans 都能自然嵌套在该 span 下。

### 15.5 ChatEvent projector

建议在 `emitEvent` 附近增加一个轻量 projector：

- 接收当前 trace context
- 对高价值事件追加 Langfuse event
- 对 `trace_ref` 回写 `session_events`

## 16. 流式输出设计

### 16.1 为什么不能直接上报 `content_delta`

`content_delta` 在 FastClaw 中是 token 级高频事件，当前就已经有“只实时、不持久化”的设计。把它直接投影为 Langfuse event 会带来三个问题：

1. observation 数量爆炸
2. 导出成本显著上升
3. Langfuse UI 噪声过大，运营价值不高

### 16.2 推荐方式

流式 generation 只记录：

- generation start time
- first token time
- final output
- final usage
- tool calls（若有）

也就是 Langfuse 看“完整结果 + latency + usage”，FastClaw 本地 SSE 看“逐 token 实时感受”。两者职责分离。

## 17. 失败与降级策略

### 17.1 基本原则

观测系统不能影响主业务路径。

具体要求：

1. exporter 初始化失败时，自动降级为 noop tracer。
2. 导出失败只记日志和内部健康指标，不影响 agent reply。
3. 采样、脱敏、截断都在本地执行，避免生成巨大的 span payload。
4. shutdown 时显式 flush，但设置超时上限。

### 17.2 降级层次

按优先级降级：

1. Langfuse direct exporter 不可用 -> 切到 noop 或 collector exporter
2. payload 过大 -> 截断 input/output/tool result
3. 高噪声事件 -> 直接跳过
4. trace link 生成失败 -> 不影响主 trace 导出

### 17.3 可恢复性

本阶段不做 span 级本地持久化 outbox，但保留两条恢复基础：

1. `session_events` / `session_messages` 仍然完整保留业务侧信息
2. 后续可追加“从本地状态重建关键 trace summary”的 replay worker

这意味着 Phase 1 的定位是“高质量实时观测”，不是“100% 审计级永不丢失”。

## 18. 性能与采样设计

### 18.1 性能控制点

建议启用 OTel batch exporter，控制参数：

- batch size
- queue size
- export timeout
- flush timeout

同时做以下限制：

- 默认不导出 `content_delta`
- 对 messages/tool result 做长度上限
- 对 metadata 做 allowlist

### 18.2 采样策略

建议分阶段：

- Phase 1：默认 `sampleRatio = 1.0`
- Phase 2：支持按 agent/source/error 强制保留

推荐后续规则：

- error trace：100%
- subagent trace：100%
- cron/goal continuation：100%
- 正常用户聊天：按比例采样

## 19. 推荐 saved views / 运营看板

接入完成后，建议在 Langfuse 内建立以下运营视图：

1. `agent.turn errors by agent`
2. `slow llm generations (>30s)`
3. `tool failures by tool name`
4. `iteration cap reached turns`
5. `subagent timeout turns`
6. `cost by agent / user / session`
7. `sandbox unavailable / executor failure turns`

这样 Langfuse 不只是“能看 trace”，而是能直接支撑日常运营排障。

## 20. 分阶段落地计划

### Phase 1：标准 trace 主链路

目标：让主要运行过程能在 Langfuse 中稳定看到。

范围：

- 新增 `internal/observability` 模块
- OTel exporter 初始化
- 入口层 root trace
- provider 装饰器 generation
- tool span
- subagent span
- root/output/usage/tags/metadata
- trace link 回写

验收标准：

- Web/API/IM/cron 四类入口至少各完成一条完整 trace
- Langfuse 中能看见 generation、tool、subagent
- `session_id`、`user_id`、`agent_id` 可筛选
- exporter 异常不影响聊天功能

### Phase 2：事件增强与治理能力

范围：

- ChatEvent projector
- redaction profile
- per-agent override
- saved views / dashboard 方案
- trace health metrics

验收标准：

- 运营能按 agent/source/error 快速筛选
- thinking/tool args 等敏感数据可配置开关
- trace_ref 可从 FastClaw UI 跳转 Langfuse

### Phase 3：运营闭环扩展

范围：

- Langfuse observation 级 score 接入
- prompt/release/version 对比
- replay/backfill worker
- 多服务分布式 trace 传播

## 21. 测试与验证设计

### 21.1 单元测试

- attributes mapping 是否正确
- redaction 是否覆盖 secrets
- provider wrapper 是否正确记录 usage / output / error
- tool span 是否覆盖 success/error/cancel
- subagent span 是否正确嵌套

### 21.2 集成测试

- 用 OTLP mock server 校验 span 树结构
- 校验 Langfuse 关键字段是否出现在 payload 中
- 校验 `x-langfuse-ingestion-version=4` header 是否存在

### 21.3 运行时验证清单

至少手工验证以下场景：

1. 普通 Web 对话
2. `/v1/chat/completions` 非流式调用
3. `/v1/chat/completions` 流式调用
4. 带 tool call 的 ReAct turn
5. 带 subagent 的 turn
6. cron/goal continuation
7. LLM provider error
8. tool executor missing response
9. iteration cap reached

## 22. 实施建议

### 22.1 优先实现顺序

推荐严格按下面顺序做：

1. `internal/observability` noop + config + bootstrap
2. 入口层 root trace
3. provider 装饰器 generation
4. tool span
5. subagent span
6. trace link
7. ChatEvent projector
8. per-agent override / redaction profile

这样每一步都能单独验证，避免一次性在 `loop.go` 里塞入大量埋点逻辑。

### 22.2 关键设计决定总结

本设计最终选择了以下关键决策：

1. **标准接入方式**：Go + OpenTelemetry + Langfuse OTLP endpoint。
2. **建模单位**：一次 FastClaw turn = 一条 Langfuse trace。
3. **主埋点方式**：OTel span/generation 为主，ChatEvent 为辅。
4. **扩展方式**：新增独立 observability 模块，不把 Langfuse 逻辑散落到 runtime 主文件。
5. **属性传播策略**：默认显式复制 trace attrs，不默认全量 baggage。
6. **隐私策略**：balanced redaction 默认开启，thinking 默认不上报。
7. **运营目标**：先打通可观测主链路，再逐步扩展到评分、反馈、成本治理。

## 23. 结论

对 FastClaw 来说，最合理的 Langfuse 接入路径不是“在现有逻辑里补几处日志”，而是新增一层独立的 runtime observability 基础设施：

- 对上，保持 Web/API/IM/Cron 等入口统一为 turn trace
- 对内，把 provider、tool、subagent、post-turn 全部投影为标准 observation
- 对外，用 OpenTelemetry 标准协议对接 Langfuse v4

这样既能尽快获得完整可观测能力，又不会把 FastClaw 的 runtime 主链路和某个观测产品硬耦合，为后续持续运营、成本分析、质量评估、灰度比较保留足够扩展空间。
