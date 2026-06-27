# FastClaw Stop / Turn Cancel / Session 一致性 / Sandbox 回收最终整改方案

日期：2026-06-27

## 1. 执行摘要

本次 session `s-1781273863009-h2tgsd` 的 400 报错：

`Messages with role 'tool' must be a response to a preceding message with 'tool_calls'`

不是 provider 兼容性问题，也不是单个 orphan tool 的局部问题，而是 **session 被跨 turn 交叉写坏**。根因是系统缺少 session 级 top-level turn 生命周期模型：没有统一 active-turn lease、没有持久化 `turn_id`、terminal 后旧 goroutine 仍可写 session、`sessions.messages` 同时承担 working set 和 replay truth。

最终整改方向是建立一套明确的 turn 架构：

1. `Stop` 变成服务端 authoritative cancel，而不是前端本地 abort。
2. 同一 `(user_id, agent_id, session_key)` 任一时刻最多只有一个 active top-level turn。
3. `turn_id` 成为 durable truth 的一等字段，每条 assistant / tool / event 都归属到 turn。
4. 所有写 session 的在线路径必须经过 `TurnWriter`，terminal 后拒绝晚到写入。
5. LLM replay 使用按 turn 校验后的 projection，不再盲目读取脏的 `sessions.messages`。
6. cancel / timeout 打断 sandbox 后必须回收，避免复用半脏容器。
7. web、OpenAI-compatible API、gateway、IM、goal continuation 等 top-level 入口统一走同一个 turn controller。
8. `delegate_task` / sub-agent 明确是 parent turn 内的子运行，不是新的 top-level turn。

现有 `SSE + session_events + turn_terminated` 机制可以继续使用，不需要改成 WebSocket，也不需要重写整个 agent loop。关键是补齐 turn lifecycle、写入边界、projection 和 rollout。

## 2. 事故事实与根因

### 2.1 事故现象

针对 sqlite 数据和代码路径复盘后，看到以下异常序列：

- assistant 刚发出 `tool_calls`，新的 user turn 已经进入，形成 `assistant(tool_calls) -> user` 的非法 interleave。
- terminal assistant / `turn_terminated` / `done` 已经发给前端后，旧 goroutine 仍继续 append `tool_result`。
- 后续 LLM replay 重放了被污染的历史消息，provider 侧报 400。

这说明系统不是“消息格式偶发错误”，而是 session 历史已经被持久化污染。

### 2.2 相关代码证据

关键代码路径如下：

- [internal/agent/loop.go](/home/hoodee/fastclaw/internal/agent/loop.go:2616) 的 `padOrphanToolResults` 会在 session 尾部直接补 synthetic `tool`，不能识别跨 turn 脏序列。
- [internal/provider/openai.go](/home/hoodee/fastclaw/internal/provider/openai.go:140) 的 provider sanitize 只能处理局部 orphan，无法修复 `assistant(tool_calls) -> user -> tool`。
- [internal/session/manager.go](/home/hoodee/fastclaw/internal/session/manager.go:493) 的 `turnDepth` 用于 steer 缓冲，不是 top-level turn 互斥锁。
- [internal/setup/handlers.go](/home/hoodee/fastclaw/internal/setup/handlers.go:1055) 只是 web stream 入口之一，不代表所有 top-level turn 入口。
- [internal/api/openai.go](/home/hoodee/fastclaw/internal/api/openai.go:330) 和 [internal/api/openai.go](/home/hoodee/fastclaw/internal/api/openai.go:344) 也会进入 agent。
- [internal/gateway/gateway.go](/home/hoodee/fastclaw/internal/gateway/gateway.go:439) 和 [internal/gateway/routing.go](/home/hoodee/fastclaw/internal/gateway/routing.go:200) 是 IM / gateway 入口。
- [internal/taskqueue/queue.go](/home/hoodee/fastclaw/internal/taskqueue/queue.go:99) 只是 per-chat in-process queue，不是跨实例 session-global truth。

### 2.3 根因链路

本次问题由五个缺口串联触发：

1. **没有 session 级 top-level turn 互斥。**
   前端停止后，后端旧 turn 仍在跑，新的 user turn 可以进入同一 session。
2. **turn 不是持久化实体。**
   `session_messages` 和 `session_events` 没有可靠 `turn_id`，无法判断 late write 属于哪个 turn。
3. **terminal 不冻结写入。**
   一旦发出 terminal event，旧 goroutine 仍然能 append assistant/tool/event。
4. **working set 和 replay truth 混用。**
   `sessions.messages` 被同时当作当前上下文和下轮 replay source，一旦污染会持续传播。
5. **局部 sanitize 替代了生命周期控制。**
   orphan padding 和 provider sanitize 是 guardrail，不是状态机，不能解决跨 turn interleave。

## 3. 设计目标与不可违反约束

### 3.1 设计目标

整改后的系统要同时解决四类问题：

- **Stop correctness**：用户显式 Stop 必须取消服务端 turn，而不是只中断浏览器请求。
- **Session consistency**：同一 session 不再出现跨 top-level turn 的 assistant/tool/user 交叉写入。
- **Replay safety**：发给 LLM 的 messages 来自 validated projection，不包含 dangling tool。
- **Sandbox hygiene**：cancel / timeout 打断工具执行后，下一个 turn 不复用可能半脏的 sandbox。

### 3.2 不可违反约束

1. 同一 `(user_id, agent_id, session_key)` 任一时刻最多只有一个 active top-level turn。
2. 所有 top-level inbound source 必须经过同一个 active-turn lease。
3. 每条 assistant / tool / session event 新写入都必须有非空 `turn_id`。
4. top-level turn 一旦 terminal，任何晚到写入必须被拒绝。
5. `sessions.messages` 是 projection/cache，不是 durable truth。
6. LLM replay 必须从 durable truth 构造 validated projection。
7. `user_cancelled` / `context_timeout` 默认触发 sandbox 回收。
8. sub-agent terminal 不允许关闭 parent top-level turn。
9. 历史脏 session 必须可检测、repair 或 quarantine。

## 4. 最终架构

### 4.1 核心模型

整改后的核心对象如下：

| 对象 | 职责 | 真相级别 |
| --- | --- | --- |
| `session_turn_leases` | 记录某 session 当前 active top-level turn | 跨实例准入真相 |
| `TurnController` | start / stop / finish / heartbeat / status | 生命周期编排 |
| `TurnHandle` | 当前 turn 的本地句柄，携带 `turn_id` 和 cancel func | 进程内执行上下文 |
| `TurnWriter` | 统一写 assistant/tool/event，terminal 后拒写 | 在线写入边界 |
| `session_messages` | 按 `turn_id` 持久化消息事实 | durable truth |
| `session_events` | SSE / UI / replay 事件日志 | UI replay log |
| `sessions.messages` | 可重建 projection/cache | cache |
| `ProjectionBuilder` | 从 durable truth 构造 provider-safe messages | replay 安全层 |

### 4.2 Top-level turn 生命周期

标准生命周期如下：

1. 入口收到 top-level turn 请求。
2. `TurnController.StartTurn` 尝试 acquire `session_turn_leases`。
3. acquire 成功后生成 `turn_id`，创建 `TurnHandle` 和 `TurnWriter`。
4. agent loop 所有 session 写入通过 `TurnWriter`。
5. heartbeat 持续 renew lease，并轮询 `stop_requested`。
6. stop / timeout / panic / iteration cap 进入统一 termination path。
7. `TryClaimTopLevelTurnTermination` 保证只有一个 terminal。
8. terminal claim 成功后 `TurnWriter` immutable，后续 late write 返回 `ErrTurnClosed`。
9. 根据 termination reason 处理 sandbox recycle。
10. release lease，前端或 gateway 收到 terminal / done。

### 4.3 Top-level 入口统一准入

active-turn gate 不能只放在 `/api/chat/stream`。任何会创建 top-level turn 的入口，在进入 `HandleMessage` / `HandleMessageStream` 前，都必须经过同一个 turn controller。

必须覆盖：

- web `/api/chat/stream`
- OpenAI-compatible non-stream API
- OpenAI-compatible stream API
- gateway task queue 普通消息
- gateway routing / steer 后进入 agent 的路径
- future webhook / scheduled / goal continuation

入口语义：

- acquire 成功：启动 turn。
- 已有 active top-level turn：web/API 返回 `409 turn_active`，IM 返回 channel 等价 ack。
- stop 控制命令不走普通消息队列，直接进入 stop control plane。

### 4.4 Stop 控制面

Stop 必须是服务端 authoritative cancel。

新增接口：

- `POST /api/chat/stop`

请求字段：

- `agentId`
- `sessionId`

返回语义：

- `202 accepted`：已标记 stopping。
- `409 no_active_turn`：当前没有 active turn。
- `401/404`：沿用现有鉴权和资源语义。

实现路径：

1. handler 调用 `TurnController.RequestStop`。
2. store 标记 `stop_requested=true` 和 `stop_reason=user_cancelled`。
3. 如果 stop 打到持有实例，直接调用本地 cancel func。
4. 如果 stop 打到非持有实例，由 heartbeat 在 1 到 2 个周期内感知并 cancel。
5. agent loop 走标准 `turn_terminated(user_cancelled)` 和 `done`。

### 4.5 浏览器断连语义

保留 web 侧 `WithoutCancel` 的方向：浏览器刷新、断网、关页不应自动取消后端 turn。

必须区分两件事：

- 浏览器断连：detached turn 继续跑。
- 用户显式 Stop：服务端 cancel 当前 turn。

前端不能把 `AbortController.abort()` 当作停止成功。Abort 只代表浏览器不再消费当前 stream，不代表后端 turn 停止。

## 5. 数据模型与存储设计

### 5.1 `session_turn_leases`

建议新增表 `session_turn_leases`，主键为 `(user_id, agent_id, session_key)`。

字段建议：

| 字段 | 说明 |
| --- | --- |
| `user_id` | 用户 ID |
| `agent_id` | agent ID |
| `session_key` | session 标识 |
| `turn_id` | 当前 active top-level turn |
| `holder_id` | 持有实例 ID |
| `status` | `active` / `stopping` / `finished` |
| `stop_requested` | 是否请求停止 |
| `stop_reason` | 停止原因 |
| `started_at` | turn 开始时间 |
| `updated_at` | lease 更新时间 |
| `expires_at` | 过期时间 |

存储接口：

- `AcquireSessionTurnLease(...)`
- `RenewSessionTurnLease(...)`
- `RequestSessionTurnStop(...)`
- `GetSessionTurnLease(...)`
- `ReleaseSessionTurnLease(...)`

### 5.2 `turn_id` 持久化

`turn_id` 必须成为 durable data 的一等字段：

- `session_messages` 增加 `turn_id TEXT NOT NULL DEFAULT ''`
- `session_events` 增加 `turn_id TEXT NOT NULL DEFAULT ''`
- 新写路径强制非空 `turn_id`
- 空 `turn_id` 只允许历史兼容和 repair/backfill 读取
- 增加索引 `(user_id, agent_id, session_key, turn_id, seq)`

这一步解决：

- late write 能识别是否属于旧 turn。
- repair / projection 能按 turn 分组校验。
- observability 能定位一个 turn 的完整生命周期。

### 5.3 `session_events` 作用域与可靠性

`session_events` 继续服务 SSE、UI replay 和历史状态恢复，但不应在没有额外保障时被当作唯一 durable truth。

新增或等价表达以下字段：

- `turn_id`
- `event_scope`: `top_level` / `subagent`
- `parent_turn_id`
- `subagent_run_id`
- `event_id` 或幂等 key

可靠性要求：

- durable truth 以 `session_messages + turn_id` 为核心。
- `session_events` 是 UI/replay log。
- 如果 append 仍使用 `MAX(seq)+1`，必须增加冲突 retry。
- 更稳妥方案是增加 per-session sequence table 或数据库原子 sequence。
- 如果未来要从 events 完整重建 turn state，需要补缺口检测和 replay 校验。

### 5.4 `sessions.messages` 降级为 projection

`sessions.messages` 不再作为 truth，只作为可重建 cache。

规则：

- `session_messages + turn_id` 是 durable truth。
- `sessions.messages` 由 `ProjectionBuilder` 重建。
- compaction / `ReplaceMessages` 只能更新 projection cache，不能删除或改写 durable `session_messages`。
- projection rebuild 必须支持 shadow-run，与现有 `sessions.messages` 做差异比较后再切读路径。

## 6. 写入与 Replay 设计

### 6.1 `TurnWriter`

所有在线写入必须收口到 `TurnWriter`。

`TurnWriter` 写入前检查：

- 当前 lease 仍由本 turn 持有。
- `turn_id` 与当前 handle 匹配。
- 当前 top-level turn 尚未 terminal。
- ctx 未因 stop / timeout 取消。

terminal claim 成功后：

- writer 进入 immutable 状态。
- assistant/tool/event late write 返回 `ErrTurnClosed`。
- 记录 `stale_turn_write_rejected_total` 和结构化日志。

### 6.2 必须迁移的写路径

迁移范围不能只覆盖 happy path。以下路径都必须纳入 audit：

- user append：non-stream、stream start、gateway/API 入口。
- assistant append：普通最终回复、stream 收口、forced final delivery。
- tool append：正常 tool result、tool error、synthetic/orphan padding。
- terminal append：stop、timeout、panic recovery、iteration cap、forced final failure。
- event emit：`turn_terminated`、`done`、tool progress、sub-agent progress。
- buffer flush：`flushLeftoverSteer`。
- post-turn cleanup：defer/finalizer、panic helper、清理 goroutine。

验收要求：

- 新在线主路径不再直接绕过 `TurnWriter` 调用 `sess.Append`、`AppendSessionMessage` 或 `AppendSessionEvent`。
- repair job 可以直接写 store，但必须标记来源，不复用在线 turn writer。

### 6.3 ProjectionBuilder

LLM replay 必须从 durable truth 构造 validated projection。

projection 至少保证：

- 不允许 projection fragment 以 `tool` 开头。
- `assistant.tool_calls` 只接受同一 `turn_id` 内对应 tool result。
- terminal 后 stale rows 不进入 projection。
- malformed turn 可以截断、repair 或整 turn quarantine。
- provider sanitize 保留为最后 guardrail，而不是主修复器。

## 7. Sub-agent / `delegate_task` 设计

### 7.1 边界定义

`delegate_task` / sub-agent 是 parent top-level turn 内的子运行，不是新的 top-level turn。

语义：

- sub-agent 不 acquire `session_turn_leases`。
- sub-agent 不直接写 `session_messages`。
- sub-agent 私有 messages 只存在于 sub-agent loop 内。
- sub-agent 可以 emit parent session event，但必须带 scope。
- sub-agent terminal 不 claim parent top-level terminal。

### 7.2 Event scope

sub-agent event 写入建议：

- `turn_id = parent_turn_id`
- `event_scope = "subagent"`
- `parent_turn_id`
- `subagent_run_id`

前端和 replay 规则：

- `event_scope=top_level` 的 terminal 才能驱动主输入框进入 `idle`。
- `event_scope=subagent` 的 terminal 只能更新子任务状态。
- sub-agent timeout/error/loop/cap 不能 release parent lease。

### 7.3 Sandbox interrupted 传播

sub-agent 继承 parent 的 workspace/session/sandbox scope。若 sub-agent 内 sandbox tool 因 cancel/timeout 被打断：

- 设置 parent turn 的 `sandboxInterrupted=true`。
- sub-agent run 可以结束为 failure/timeout。
- parent top-level turn 最终 terminal 后统一执行 sandbox recycle。

## 8. Termination 与 Sandbox 回收

### 8.1 标准 termination reason

建议扩展并统一使用：

- `user_cancelled`
- `context_timeout`
- `iteration_cap`
- `panic_recovered`
- `model_error`
- `completed`

`user_cancelled` 直接复用现有 `turn_terminated` 事件模型，不另造 stop event。

### 8.2 Stop / timeout / cap 的区别

`user_cancelled`：

- 用户显式 Stop。
- 服务端 cancel 当前 turn。
- 默认回收 sandbox。

`context_timeout`：

- 服务端 timeout 触发。
- 如果发生在 sandbox exec 中，可能留下半安装、锁文件或后台残留。
- 默认回收 sandbox。

`iteration_cap`：

- 达到 tool call 轮次上限。
- 当前行为是停止继续工具调用，进入 forced final delivery。
- 通常不是打断正在执行的工具。
- 默认不强制回收 sandbox，除非产品决定“所有非 completed 都冷启动”。

特殊边界：

- 如果达到 `iteration_cap` 后 forced final delivery 又超时，最终 reason 应是 `context_timeout`。
- `iteration_cap` 表示工具预算耗尽后成功收口。
- `context_timeout` 表示连收口也未在时限内完成。

### 8.3 Sandbox recycle policy

最低策略：

- `user_cancelled` 后 release sandbox。
- `context_timeout` 后 release sandbox。
- sub-agent interrupted 后，在 parent terminal 时 release sandbox。
- `iteration_cap` 默认不 release，除非 `sandboxInterrupted=true`。

落点：

- [internal/sandbox/docker_executor.go](/home/hoodee/fastclaw/internal/sandbox/docker_executor.go:47)
- [internal/sandbox/docker_executor.go](/home/hoodee/fastclaw/internal/sandbox/docker_executor.go:56)

## 9. 前端与 IM 行为

### 9.1 Web 前端状态机

前端不能继续只用 `sending: boolean`。建议改为：

- `idle`
- `running`
- `stopping`

状态规则：

- `running` 显示 Stop。
- 点击 Stop 后调用 `POST /api/chat/stop`。
- 收到 `202 accepted` 后进入 `stopping`。
- `stopping` 期间禁用输入和发送。
- 只有收到 top-level `turn_terminated` / `done` 后回到 `idle`。
- 不再本地插入 `(Stopped)`，也不本地伪造 tool result。

### 9.2 页面刷新与恢复

刷新页面或重新进入 session 时，前端要能恢复 active-turn 状态。

可选实现：

- session list / history 接口返回 `hasActiveTurn` 和 `activeTurnStatus`。
- 或新增 `GET /api/chat/turn-status`。

### 9.3 IM `/stop`

IM channel 的 stop 不能走普通消息队列。

正确路径：

1. 在 gateway routing 层识别 `/stop`。
2. 在 `trySteer` 和 `taskQueue.Submit` 之前拦截。
3. 调用同一个 stop service。
4. active turn 时立即 ack，例如 “Stopping current turn...”
5. 无 active turn 时返回 noop ack，例如 “No running turn.”

不要依赖 agent 内部 slash 分发，因为 slash 只有进入新 turn 后才会执行，那时已经太晚。

## 10. 历史数据修复

新代码上线不能自动修复已中毒 session。必须提供 repair / backfill。

### 10.1 检测规则

检测以下坏形态：

- `assistant(tool_calls) -> user`
- `assistant(error/terminal) -> tool`
- terminal 后继续 append
- duplicate terminal
- tool 找不到同 turn parent assistant
- projection 以 `tool` 开头

### 10.2 修复策略

策略：

- 新 schema 数据按 `turn_id` 重建合法 projection。
- 旧 schema 数据按启发式回填 `turn_id`。
- 可修复 session 重建 projection。
- 不可修复 session 标记 `corrupted/quarantined`。
- repair 首先 dry-run，确认样本后再 mutating repair。

这一步对 session `s-1781273863009-h2tgsd` 这类历史脏数据是必要收尾。否则即使新代码正确，旧 session 仍可能继续 400。

## 11. Rollout 与 Feature Flags

### 11.1 灰度顺序

1. Additive schema migration：新增 lease 表、`turn_id`、event scope、索引。
2. Dual-write：新 turn 写 `turn_id`，读路径仍使用旧 projection。
3. Shadow projection：后台构造 validated projection，与 `sessions.messages` 做 diff。
4. Repair dry-run：只输出统计和样本，不改数据。
5. Gate warn-only：接入所有 top-level 入口，但先只记录 would-block。
6. Enforce turn lease：开启 active-turn 阻断。
7. Enforce writer：terminal 后拒绝 late write。
8. Projection read switch：LLM replay 切到 validated projection。
9. Repair mutation：开启可控修复和 quarantine。
10. Strict turn_id：新写路径强制非空 `turn_id`。

### 11.2 Feature flags

建议 flags：

- `chat.stop_v2_enabled`
- `chat.turn_lease_enabled`
- `chat.turn_lease_enforce`
- `chat.turn_writer_enforce`
- `chat.projection_shadow_enabled`
- `chat.projection_read_enabled`
- `chat.repair_dry_run_enabled`
- `chat.repair_mutation_enabled`
- `chat.subagent_event_scope_enabled`

### 11.3 回滚原则

- store migration 只新增表/列，避免破坏旧路径。
- projection read switch 独立开关，出问题可退回旧读路径。
- repair mutation 独立开关，误修风险出现时立即关闭。
- IM `/stop` 独立开关，不影响 web P0。
- turn lease enforce 可短期退回 warn-only，但保留指标。

## 12. 观测与告警

至少增加以下指标：

- `active_turn_count`
- `stop_request_total`
- `stop_request_accepted_total`
- `stop_request_noop_total`
- `turn_cancel_latency_ms`
- `turn_active_409_total`
- `stale_turn_lease_takeover_total`
- `stale_turn_write_rejected_total`
- `sandbox_recycle_after_cancel_total`
- `projection_rebuild_total`
- `projection_shadow_diff_total`
- `orphan_tool_fragment_detected_total`
- `dirty_session_repaired_total`
- `dirty_session_quarantined_total`
- `event_append_retry_total`
- `event_append_failed_total`
- `subagent_terminal_seen_total`
- `subagent_terminal_misclassified_total`

没有这些指标，上线后无法判断 stop 是真正生效，还是 UI 看起来正常但后端仍在污染 session。

## 13. 验收标准

### 13.1 Backend

- web/API/gateway 任一入口都不能绕过 active-turn lease。
- 同一 session 并发创建 top-level turn 时，只有一个成功。
- stop 请求打到非持有实例，也能在 heartbeat 周期内 cancel。
- terminal 后 late `tool_result` 被拒绝，不污染 `session_messages`。
- `TurnWriter` 覆盖 user/assistant/tool/terminal/orphan/steer/forced-final/post-turn 写路径。
- projection 不包含 dangling tool。
- compaction / `ReplaceMessages` 只更新 cache，不改 durable truth。
- `session_events` 并发 append 有 retry 或明确降级错误。
- sub-agent terminal 不关闭 parent top-level turn。
- sub-agent cancel/timeout 能让 parent turn 标记 `sandboxInterrupted=true`。
- `user_cancelled` / `context_timeout` 后 sandbox 被 release。
- repair/backfill 能修复已知脏 session，无法修复的 session 被 quarantine。

### 13.2 Frontend

- 点击 Stop 后进入 `stopping`。
- `stopping` 期间不能发送新消息。
- 只有 top-level terminal / done 能让主输入框回到 `idle`。
- 刷新页面后能恢复 active-turn 状态。
- 不再本地插入 `(Stopped)` 伪消息。
- sub-agent terminal 不会让主输入框错误进入 `idle`。

### 13.3 IM

- direct IM `/stop` 不进入普通消息队列。
- active turn 时 `/stop` 立即触发 cancel。
- 无 active turn 时返回 noop ack。
- IM 普通消息不能绕过 session-level active-turn lease。

## 14. WBS 与推进计划

### 14.1 规划前提

- 人力：`2 Backend + 1 Frontend + 1 QA/测试兼职 + 1 产品/架构 reviewer`
- 发布策略：P0 先覆盖 web stop + turn 一致性 + sandbox 回收；P1 覆盖 IM `/stop`
- 技术策略：复用现有 `channel_leases` 思路、`turn_terminated`、`LifecyclePool.Release()`
- 数据策略：允许旧数据短期空 `turn_id`，但必须提供 repair/backfill
- 风险策略：优先 correctness，再优化交互体验

### 14.2 工作包

| WBS ID | 工作包 | 关键任务 | 交付物 | Owner | 估算 |
| --- | --- | --- | --- | --- | --- |
| W0.1 | 范围冻结 | 确认 P0/P1、回收策略、API 语义 | 设计冻结记录 | Backend Lead | 0.5d |
| W0.2 | 技术决策 | `holder_id`、实例 ID、TTL、heartbeat、turn taxonomy | 决策清单 | Backend Lead | 0.5d |
| W1.1 | Store Schema | `session_turn_leases`、`turn_id`、event scope、索引 | DB migration | Backend | 1d |
| W1.2 | Store Interface | acquire/renew/request_stop/get/release | store interface | Backend | 0.5d |
| W1.3 | DB 实现 | SQLite/Postgres 冲突语义、TTL、stop 标记 | DB implementation | Backend | 1.5d |
| W1.4 | Event Sequence | event seq retry 或 sequence table | event reliability | Backend | 0.5d |
| W1.5 | Store Tests | acquire 竞争、stop、lease 过期、event seq | store tests | Backend | 1d |
| W2.1 | Turn Controller | start/stop/finish/status、cancel registry | controller | Backend | 1d |
| W2.2 | Heartbeat | renew lease、poll stop、掉租处理 | heartbeat | Backend | 1d |
| W2.3 | TurnWriter | 写入收口、terminal 后拒写 | writer | Backend | 1d |
| W2.4 | Direct Write Audit | 清理直接 `sess.Append` 和 event append | migration audit | Backend | 0.5d |
| W2.5 | ProjectionBuilder | durable truth 到 validated projection | projection | Backend | 1d |
| W2.6 | Sub-agent Scope | `delegate_task` event scope、parent boundary | sub-agent boundary | Backend | 1d |
| W3.1 | Top-level Gate | web/API/gateway/goal continuation 统一准入 | entrance gate | Backend | 1.5d |
| W3.2 | Stop API | `POST /api/chat/stop`、鉴权、返回码 | stop handler | Backend | 1d |
| W3.3 | Turn Status | status API 或扩展 history/session | status API | Backend | 0.5d |
| W3.4 | Repair Job | dry-run、backfill、repair、quarantine | repair job | Backend | 1d |
| W3.5 | Rollout Flags | lease/writer/projection/repair/subagent flags | flags | Backend | 0.5d |
| W4.1 | Loop Integration | start/finish hooks、ctx cancel、done 对齐 | loop integration | Backend | 1d |
| W4.2 | Termination | `user_cancelled`、timeout/cap/panic 统一收口 | termination | Backend | 1d |
| W4.3 | Loop Tests | stop、timeout、cap、late write、sub-agent | loop tests | Backend | 1.5d |
| W5.1 | Sandbox Interrupted | exec cancel/timeout 标记 interrupted | interrupted signal | Backend | 0.5d |
| W5.2 | Recycle Policy | cancel/timeout/sub-agent interrupted 后 release | recycle hook | Backend | 1d |
| W5.3 | Sandbox Tests | 包管理器锁、半安装、release 后重建 | sandbox tests | Backend | 1d |
| W6.1 | Frontend API | stop/status API client | web client | Frontend | 0.5d |
| W6.2 | 状态机 | `idle/running/stopping` | chat state | Frontend | 1d |
| W6.3 | Stop UX | 去掉本地 `(Stopped)`，等待 terminal | UX fix | Frontend | 0.5d |
| W6.4 | 恢复态 | 刷新/重进 session 恢复 active turn | hydration | Frontend | 1d |
| W6.5 | FE Tests | 状态跳转、SSE terminal、sub-agent scope | FE tests | Frontend | 1d |
| W7.1 | Metrics | stop、lease、writer、projection、sandbox 指标 | metrics | Backend | 0.5d |
| W7.2 | Runbook | 灰度、回滚、排障、flag 依赖 | runbook | Backend + QA | 0.5d |
| W8.1 | P0 联调 | web stop、timeout、cap、刷新、repair | 联调记录 | Team | 1d |
| W8.2 | P0 验收 | 冒烟、回归、灰度 checklist | 验收报告 | QA | 1d |
| W9.1 | IM Stop Routing | gateway `/stop` 拦截 | routing patch | Backend | 1d |
| W9.2 | IM Ack | Feishu/WeChat/Telegram/Discord ack | IM ack | Backend | 0.5d |
| W9.3 | IM Tests | active/noop/竞争/queue bypass | IM tests | Backend + QA | 1d |

### 14.3 依赖关系

- `W1.*` 是基础，没有 schema 和 store interface 就没有 authoritative stop。
- `W2.*` 依赖 `W1.*`，因为 controller、writer、projection 都依赖 `turn_id`。
- `W3.*` 依赖 `W2.*`，入口和 stop API 要复用 controller。
- `W4.*` 依赖 `W2.* + W3.*`，agent loop 需要接入生命周期和写入边界。
- `W5.*` 依赖 `W4.*`，sandbox 回收需要标准 termination reason。
- `W6.*` 依赖 `W3.* + W4.*`，前端依赖 stop/status API 和 terminal event。
- `W8.*` 依赖 `W3.* ~ W7.*`，且必须包含 repair/backfill。
- `W9.*` 依赖 `W2.* + W4.*`，IM stop 复用同一控制面。

关键路径：

`W1 -> W2 -> W3 -> W4 -> W5 -> W6 -> W8`

### 14.4 推荐排期

Week 1：

- Backend A：完成 `W1.1 ~ W1.5`
- Backend B：完成 `W2.1 ~ W2.2`
- Frontend：完成 API 契约和状态机设计
- 里程碑：schema + store + controller skeleton 跑通

Week 2：

- Backend A：完成 `W2.3 ~ W2.6` 和 `W3.1 ~ W3.3`
- Backend B：完成 `W3.4 ~ W4.3`
- Frontend：完成 `W6.1 ~ W6.3`
- 里程碑：web stop + turn 一致性主链路打通

Week 3 上半周：

- Backend：完成 `W5.*`、`W7.*`
- Frontend：完成 `W6.4 ~ W6.5`
- QA：开始 `W8.1`
- 里程碑：P0 可提测

Week 3 下半周：

- QA：完成 `W8.2`
- Backend/Frontend：修复提测问题
- 可选并行：启动 `W9.*`
- 里程碑：P0 灰度上线

Week 4：

- 完成 IM `/stop`
- 里程碑：P1 覆盖 direct IM stop

## 15. PR 拆分建议

1. `PR-1`: schema + store interface + DB implementation + event seq reliability
2. `PR-2`: turn controller + heartbeat + cancel registry
3. `PR-3`: `TurnWriter` + direct write audit + late-write rejection
4. `PR-4`: projection builder + `sessions.messages` cache rewrite
5. `PR-5`: web/API/gateway top-level active-turn gate + stop/status API
6. `PR-6`: termination reason + agent loop integration + loop tests
7. `PR-7`: sub-agent event scope + parent turn boundary + interrupted propagation
8. `PR-8`: repair/backfill + quarantine + metrics
9. `PR-9`: sandbox recycle policy
10. `PR-10`: web frontend stop state machine
11. `PR-11`: gateway `/stop` for IM + runbook

## 16. 风险与待决策项

### 16.1 高风险

- active-turn gate 只覆盖 web，漏掉 API / gateway / goal continuation。
- lease 语义实现不严谨，导致多副本双活 turn。
- `TurnWriter` 漏掉 direct write path，late write 仍污染 session。
- sub-agent terminal 被误判为 parent terminal。
- projection builder 与旧 working-set 行为差异过大。
- repair/backfill 误修历史 session。
- sandbox recycle 误伤正常 completed turn。

### 16.2 中风险

- `session_events` seq 冲突只在高并发下暴露。
- rollout flag 过多，需要 runbook 明确依赖关系。
- IM `/stop` 命令与未来 slash/机器人命令体系冲突。
- Boxlite / E2B / Docker recycle 语义不完全一致。
- 少量 quarantined session 需要 UI 告知策略。

### 16.3 待决策项

1. `turn_kind` taxonomy 是否固定为 `top_level`、`subagent`、`goal_continuation`。
2. `iteration_cap` 是否默认 recycle sandbox。
3. `turn-status` 独立接口还是并入 session/history。
4. 旧 session 回填失败时 quarantine 还是只读降级。
5. `session_events` 是否需要强 durable sequencing。
6. web Stop 后是否允许立即 Retry。
7. IM `/stop` 是否需要本地化别名。
8. feature flag 命名和默认值。

## 17. 推荐下一步

第一步不应该先改前端，也不应该继续加强 provider sanitize。应该先启动五个后端基础 issue：

1. `session_turn_leases` + `turn_id` + event scope schema。
2. turn controller + heartbeat + cancel registry。
3. `TurnWriter` + direct write audit。
4. validated projection builder + shadow diff。
5. web/API/gateway top-level gate + stop API。

这五项完成后，系统才具备真正的 turn lifecycle 骨架。之后再接入前端状态机、sandbox recycle、repair job 和 IM `/stop`，风险会更可控。
