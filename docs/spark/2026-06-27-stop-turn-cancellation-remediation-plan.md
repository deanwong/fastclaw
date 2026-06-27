# FastClaw Stop / Turn Cancel / Sandbox 回收整改方案

日期：2026-06-27

## 结论

这个问题不能再靠前端 `AbortController` 打补丁了。最正确的整改方向是四件事一起做：

1. `Stop` 变成服务端 authoritative cancel。
2. 同一 session 任何时刻只允许一个 top-level turn 在跑。
3. 被取消/超时打断的 sandbox 要主动回收，不能继续复用。
4. IM channel 的 stop 不能走普通消息队列，必须走控制通道。

现有 `SSE + session_events + turn_terminated` 这套机制已经够用，不需要改成 WebSocket，也不需要重写 agent loop。

## 完整整改方案

### 1. 新增 session 级 active turn lease，作为唯一真相源

参考现有 `channel_leases` 的模式，在存储层新增一张类似 `session_turn_leases` 的表，主键建议是 `(user_id, agent_id, session_key)`。字段至少包含：
`turn_id`、`holder_id`、`status`、`stop_requested`、`stop_reason`、`started_at`、`updated_at`、`expires_at`。

这张表解决两个根问题：

- 多副本下 `/api/chat/stream`、`/api/chat/stop`、下一次发送可能落到不同实例。
- 页面刷新、网络断开、实例重启后，系统仍然知道“这个 session 现在有没有活跃 turn”。

存储接口建议新增：

- `AcquireSessionTurnLease(...)`
- `RenewSessionTurnLease(...)`
- `RequestSessionTurnStop(...)`
- `GetSessionTurnLease(...)`
- `ReleaseSessionTurnLease(...)`

直接落点：
[internal/store/store.go](/home/hoodee/fastclaw/internal/store/store.go), [internal/store/database.go](/home/hoodee/fastclaw/internal/store/database.go:1610)

### 2. 引入 Turn Controller，不再把 `turnDepth` 当 stop 机制用

当前 [internal/session/manager.go](/home/hoodee/fastclaw/internal/session/manager.go:52) 里的 `turnDepth` 只适合 steer 缓冲，不适合做“唯一活跃 turn + 可取消句柄”。

应该单独加一个 turn controller，职责是：

- `StartTurn`
- `RequestStop`
- `FinishTurn`
- `GetTurnStatus`

实现上建议两层：

- **DB lease** 是跨进程真相源。
- **进程内 map** 保存本实例持有的 `turn_id -> cancel func`，作为同实例 stop 的快速路径。

运行中的 turn 启动一个 heartbeat goroutine：

- 定期 `RenewSessionTurnLease`
- 同时检查 `stop_requested`
- 一旦看到 stop 标记，就调用本地 `cancel()`

这样 stop 请求即使打到别的副本，也能在 1 到 2 个 heartbeat 周期内生效。

### 3. 保留“浏览器断开不取消”，但显式 Stop 必须取消

现在 [internal/setup/handlers.go](/home/hoodee/fastclaw/internal/setup/handlers.go:1109) 的 `WithoutCancel` 逻辑本身没错，它解决的是刷新、关页、网络抖动不应白白浪费一次已付费 LLM 调用。

不要把这条逻辑删掉。正确做法是：

- 浏览器断开：继续保留 detached turn。
- 用户显式点 Stop：通过新的 stop 控制面触发服务端 cancel。

也就是说，“断连继续跑”和“显式 Stop 终止”要分开处理。

### 4. 给 turn termination 新增标准 reason：`user_cancelled`

不要再造一套 stop event。直接复用现有 `turn_terminated`。

在 [internal/agent/events.go](/home/hoodee/fastclaw/internal/agent/events.go:18) 增加：

- `TurnTerminationReasonUserCancelled = "user_cancelled"`

在终止路径里继续复用 [internal/agent/event_hub.go](/home/hoodee/fastclaw/internal/agent/event_hub.go:132) 的 `TryClaimTopLevelTurnTermination()`，避免 stop、timeout、panic recovery 竞争时重复写 terminal event。

这会天然打通：

- SSE
- `session_events`
- 历史回放
- 前端 termination notice

### 5. `/api/chat/stream` 入口增加 active-turn 准入保护

在真正启动 agent goroutine 之前先尝试 acquire session turn lease。

语义建议：

- 成功 acquire：正常开始 turn
- 已有活跃 turn：返回 `409 turn_active`

这样可以彻底挡住“web 点了 Stop，但后台还没停，用户又发了第二条”的并发重入问题。

这一步非常关键，因为当前前端本地把 `sending=false` 后，实际上后端 turn 还在跑。

直接落点：
[internal/setup/handlers.go](/home/hoodee/fastclaw/internal/setup/handlers.go:1055), [internal/agent/loop.go](/home/hoodee/fastclaw/internal/agent/loop.go:1988)

### 6. 新增服务端 stop API，前端只调用它，不再把本地 abort 当“停止成功”

建议新增：

- `POST /api/chat/stop`

请求体：

- `agentId`
- `sessionId`

返回建议：

- `202 accepted`：已标记 stopping
- `409 no_active_turn`：当前没有活跃 turn
- `404/401`：沿用现有权限语义

前端改法：

- `handleStop` 不再只做 `abort?.abort()`，[chat-screen.tsx:1193](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx:1193)
- 改为先请求 `/api/chat/stop`
- 收到 `202` 后，把 UI 状态从 `sending` 切到 `stopping`
- 继续依赖 subscribe SSE 等待 `turn_terminated(user_cancelled)` / `done`
- **不要**本地追加 `(Stopped)`，也不要本地把 tool result 改成 `(stopped)`

这能消掉现在最误导人的 UI 假象。

### 7. 前端状态从布尔 `sending` 升级为小状态机

当前只有 `sending: boolean` 不够，至少应拆成：

- `idle`
- `running`
- `stopping`

规则建议：

- `running` 时显示 Stop
- `stopping` 时仍禁用输入框和发送按钮，但按钮呈“停止中”态
- 只有收到服务端 terminal event 后，才回到 `idle`

这样就不会再出现：

- UI 以为已经停了
- 实际后端还在跑
- 用户又发起新 turn

直接落点：
[web/src/components/chat-screen.tsx](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx:1100), [web/src/hooks/useChatStream.ts](/home/hoodee/fastclaw/web/src/hooks/useChatStream.ts:401), [web/src/lib/turn-termination.ts](/home/hoodee/fastclaw/web/src/lib/turn-termination.ts:26)

### 8. 刷新页面 / 重新进入 session 时，要能恢复 active-turn 状态

这是 web 端体验完整性的关键补丁。否则刷新后前端会丢掉“这个 turn 仍在运行”的上下文。

两种实现都可以，推荐二选一：

- 在 session list / history 接口里带 `hasActiveTurn`、`activeTurnStatus`
- 或新增一个 `GET /api/chat/turn-status`

当前 web 页面只有 `web` channel 可编辑，[chat-screen.tsx:189](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx:189)，所以这一步先服务于 web 即可；后端实现仍然按通用 session 做。

### 9. sandbox 取消后必须主动回收，不能继续复用

这是后端 correctness 的第二个核心点。

当前 [internal/sandbox/docker_executor.go](/home/hoodee/fastclaw/internal/sandbox/docker_executor.go:47) 已经能在 ctx cancel 时 best-effort 杀掉容器内前台进程组，但它刻意保留 container 继续复用，[docker_executor.go:56](/home/hoodee/fastclaw/internal/sandbox/docker_executor.go:56)。

对 `apt-get`/`dpkg`/`pip install` 这类场景，这个策略不够安全。最稳妥的整改是：

- 任何 sandboxed `Exec` 只要因为 `ctx cancel` 或 `ctx timeout` 结束，就给当前 turn 打 `sandboxInterrupted=true`
- turn 结束后，无论是 `user_cancelled` 还是 `context_timeout`，都执行 `sandboxPool.Release(agentID, projectID, sessionID)`

这样有三个好处：

- 清掉包管理器锁和半安装状态
- 清掉通过 `tmux`/daemon 化残留的后台进程
- 下一个 turn 一定拿到干净 sandbox

这一步比做命令黑名单/包管理器特判更正确，也更容易保证边界完整。

### 9.1 补充：turn 超时 / tool call 轮次上限的当前行为

这两类终止路径需要和“用户点击 Stop”分开看。它们当前都会让 turn 结束，但 sandbox 回收语义并不完整。

#### A. turn 超时

当前代码里有几层 timeout：

- web `/api/chat/stream` 的 detached turn 上限是 45 分钟。
- IM / gateway `taskQueue` 默认是 5 分钟。
- `exec` 工具本身默认还有 120 秒工具级 timeout。

现状结论：

- **会正常 stop 吗？**
  - 大体上会。turn ctx 到期后，会进入 `context_timeout` 终止路径，写入 `turn_terminated` 和 `done`。
  - 如果超时发生在 sandbox `exec` 期间，sandbox 执行链会收到 ctx cancel，Docker executor 会 best-effort 杀掉容器内当前前台进程组。
  - 如果超时发生在 LLM 调用、流式输出或非 exec 阶段，则不会有容器内进程需要 kill，但 turn 仍会以 `context_timeout` 结束。

- **sandbox 会回收吗？**
  - **不会立即回收。**
  - 当前没有“turn 因 timeout 结束就 `sandboxPool.Release(...)`”的逻辑。
  - sandbox 只会在会话迁移/删除，或者后续 idle eviction 时被动回收。

- **会有和 Stop 一样的问题吗？**
  - **不会有 web Stop 的“前端假停、后端继续跑”问题。** timeout 是服务端真实取消。
  - **会有“中断中的安装/变更把 sandbox 留脏”的问题。**
    - 如果 timeout 打在 `apt-get` / `dpkg` / `pip install` / `npm install` 这类命令执行中，虽然前台进程会被杀，但 container 继续复用，仍可能留下锁文件、半安装状态、损坏 cache、后台残留进程。
  - 如果 timeout 发生时没有正在跑 exec，则不会产生“中断中的包管理器脏状态”，但 sandbox 仍不会被立即回收。

#### B. 超出 tool call 轮次上限（`maxToolIterations`）

当前不是“硬取消”，而是“停止继续调用工具，并强制做最后一次无工具总结”。

现状结论：

- **会正常 stop 吗？**
  - 会。达到 `maxToolIterations` 后，主循环不会再进入下一轮工具调用，而是转入 forced final delivery：
    - 追加一个禁止继续调工具的 nudge
    - 再做一次纯总结型 LLM 调用
    - 最终写入 `iteration_cap` 的 termination metadata / event
  - 这是一条**正常收口路径**，不是中途打断执行中的工具。

- **sandbox 会回收吗？**
  - **不会立即回收。**
  - 当前这条路径也没有显式 `sandboxPool.Release(...)`。
  - sandbox 仍然保留给后续 turn 复用，或者等待 idle eviction。

- **会有和 Stop / timeout 一样的问题吗？**
  - **不会有“前端假停、后端继续跑”的问题。**
  - **通常不会有“中断中的安装导致半脏状态”的问题。**
    - 因为 iteration cap 发生在一个完整 tool round 结束之后，不是在某个 exec 还跑着的时候把它掐断。
  - 但它仍然会保留之前轮次中**已经成功执行**的环境变更。例如前几轮已经成功 `apt-get install`，这些变更会继续留在 sandbox 里供后续 turn 复用。这是当前设计的既有行为，不是 timeout/cancel 特有问题。

#### C. 一个需要特别说明的边界

如果 turn 先达到 `maxToolIterations`，然后进入 forced final delivery，但**最后这次总结型 LLM 调用本身又超时了**，那么终止原因会落到 `context_timeout`，而不是 `iteration_cap`。

也就是说：

- `iteration_cap` 表示“工具轮次预算耗尽后，最终总结成功收口”。
- `context_timeout` 表示“连最后的总结收口也没在时限内完成”。

#### D. 对整改方案的影响

这部分会直接影响回收策略设计：

- `user_cancelled` 和 `context_timeout` 都应视为**异常终止**，默认回收当前 session sandbox。
- 纯 `iteration_cap` 不一定要强制回收，因为它本身不是中断中的工具执行；但如果产品目标是“所有非成功收口 turn 一律冷启动下个 sandbox”，也可以把它纳入统一回收策略。
- 最低限度，必须先保证：
  - timeout / cancel 后立即回收
  - iteration cap 至少不会再继续发新 tool call
  - web / IM / 多副本下终止语义一致

### 10. IM channel 的 stop 必须在 gateway 路由层拦截，不能走普通 slash / queue

这是 Feishu / WeChat 侧最容易做错的地方。

现在线路是：

- 先 `trySteer`
- 否则 `taskQueue.Submit`

如果用户发 `/stop` 也走这条路，它要么被 steer 成普通用户消息，要么排队等当前 turn 结束，完全起不到停止作用。

正确做法是：

- 在 [internal/gateway/routing.go](/home/hoodee/fastclaw/internal/gateway/routing.go:200) 这层识别保留控制命令，比如 `/stop`
- **在 `trySteer` 和 `taskQueue.Submit` 之前** 直接调用同一个 stop service
- 成功时立刻回一条 ack，例如 “Stopping current turn…”
- 没有活跃 turn 时回 “No running turn.”

不要指望现有 [internal/agent/slash.go](/home/hoodee/fastclaw/internal/agent/slash.go:26) 里的 slash 分发，因为它只有在新 turn 真正进入 `HandleMessage` 之后才会执行，那时已经太晚了。

### 11. IM channel 的能力边界要明确

对 Feishu / WeChat / Telegram / Discord 这类直接 IM 入站：

- 它们不会有 web 那种“浏览器 abort 但后端继续跑”的假停问题
- 但它们会有“如何提供真正 stop 控制”的问题
- 还会共享“被中断的 sandbox 可能污染后续 turn”的问题

所以建议分两层做：

- **P0**：统一支持文本控制命令 `/stop`
- **P1**：对支持 callback/button 的平台再补 UI 按钮，Telegram/Discord 可以后加，WeChat/Feishu 不强求

### 12. 观测与告警必须补齐

至少加这些指标/日志：

- `active_turn_count`
- `stop_request_total`
- `stop_request_accepted_total`
- `stop_request_noop_total`
- `turn_cancel_latency_ms`
- `sandbox_recycle_after_cancel_total`
- `turn_active_409_total`
- `stale_turn_lease_takeover_total`

否则上线后你很难判断 stop 是否真的生效，还是只是 UI 看起来没问题。

## 建议的实施顺序

1. 先做存储层 `session_turn_leases` + turn controller。
2. 再做 `/api/chat/stream` 准入保护和 `/api/chat/stop`。
3. 接着改 web 前端状态机，去掉本地假 `(Stopped)`。
4. 然后做 sandbox interrupted 后的 `Release()` 回收。
5. 最后做 gateway 层 `/stop` 拦截，覆盖 Feishu / WeChat / Telegram 等 direct IM。

## 验收标准

1. web 点击 Stop 时，当前 turn 一定收到服务端 `user_cancelled`，而不是只有前端中断。
2. Stop 后直到收到 terminal event 前，同一 session 不能再发第二个 top-level turn。
3. `apt-get` 被 stop/timeout 打断后，下一轮一定是全新 sandbox，不会继承 `dpkg` 锁或半安装状态。
4. `/stop` 在 Feishu/WeChat 等 direct IM 中不会排队到当前 turn 后面，而是能立即触发取消。
5. 多副本部署下，stop 请求打到非执行副本也能在 lease heartbeat 周期内生效。
6. 同一 turn 不会同时出现 `user_cancelled` 和 `context_timeout` 两个 terminal event。

## 涉及文件范围

主要会落在这些位置：
[internal/store/database.go](/home/hoodee/fastclaw/internal/store/database.go), [internal/store/store.go](/home/hoodee/fastclaw/internal/store/store.go), [internal/setup/server.go](/home/hoodee/fastclaw/internal/setup/server.go), [internal/setup/handlers.go](/home/hoodee/fastclaw/internal/setup/handlers.go), [internal/agent/loop.go](/home/hoodee/fastclaw/internal/agent/loop.go), [internal/agent/events.go](/home/hoodee/fastclaw/internal/agent/events.go), [internal/session/manager.go](/home/hoodee/fastclaw/internal/session/manager.go), [internal/sandbox/docker_executor.go](/home/hoodee/fastclaw/internal/sandbox/docker_executor.go), [internal/gateway/routing.go](/home/hoodee/fastclaw/internal/gateway/routing.go), [web/src/components/chat-screen.tsx](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx), [web/src/hooks/useChatStream.ts](/home/hoodee/fastclaw/web/src/hooks/useChatStream.ts), [web/src/lib/turn-termination.ts](/home/hoodee/fastclaw/web/src/lib/turn-termination.ts)

## 13. WBS 与推进计划

### 13.1 规划前提

以下 WBS 和排期基于这组假设：

- 人力配置：`2 Backend + 1 Frontend + 1 QA/测试兼职 + 1 产品/架构 reviewer`
- 发布策略：先交付 **Web P0**，再补 **IM P1**
- 风险偏好：优先保证 stop/cancel 的 correctness，其次才是交互细节
- 代码组织：尽量复用现有 `channel_leases`、`turn_terminated`、`LifecyclePool.Release()` 机制，不引入新中间件

如果实际人力少于上述配置，建议保持 WBS 不变，只拉长排期，不要压缩测试和灰度环节。

### 13.2 分阶段交付策略

建议拆成两个可上线阶段：

- **P0: Web 真正 Stop + 后端真取消 + sandbox 及时回收**
  - 解决当前最严重的 correctness 问题
  - 覆盖 web channel
  - 建立 stop 的统一控制面
- **P1: IM `/stop` + 跨 channel 统一终止控制**
  - 覆盖 Feishu / WeChat / Telegram / Discord 等 direct IM
  - 在 gateway 路由层补控制命令拦截

这样做的原因很直接：web 的 Stop 问题当前最紧迫，而 IM 的 stop 入口是增量能力，不应阻塞 P0 上线。

### 13.3 WBS 详细拆解

| WBS ID | 工作包 | 关键任务 | 主要交付物 | Owner | 估算 |
| --- | --- | --- | --- | --- | --- |
| W0.1 | 范围冻结 | 确认 P0/P1 范围、回收策略、API 语义 | 设计冻结记录 | Backend Lead | 0.5d |
| W0.2 | 技术对齐 | 明确 `holder_id` 复用方式、实例 ID 来源、lease TTL/heartbeat 周期 | 技术决策清单 | Backend Lead | 0.5d |
| W1.1 | Store Schema | 新增 `session_turn_leases` 表、索引、迁移脚本 | DB migration | Backend | 1d |
| W1.2 | Store Interface | 新增 acquire/renew/request_stop/get/release 接口 | store interface 变更 | Backend | 0.5d |
| W1.3 | DB 实现 | Postgres/SQLite 双实现、冲突语义与 TTL 续租 | DBStore implementation | Backend | 1.5d |
| W1.4 | Store Tests | 竞争 acquire、stop 标记、lease 过期接管测试 | store 单测 | Backend | 1d |
| W2.1 | Turn Controller Core | turn 生命周期、in-memory cancel registry、turn_id 管理 | turn controller | Backend | 1d |
| W2.2 | Heartbeat & Poll | 续租 goroutine、stop_requested 轮询、掉租处理 | heartbeat module | Backend | 1d |
| W2.3 | Termination Guard | 统一 finish/release，接 `TryClaimTopLevelTurnTermination` | 终止收口逻辑 | Backend | 0.5d |
| W2.4 | Controller Tests | 本实例 stop、跨实例 stop、掉租、重复 finish | controller 单测 | Backend | 1d |
| W3.1 | Stream Acquire Gate | `/api/chat/stream` 开始前 acquire lease，活跃 turn 返回 `409` | stream handler 改造 | Backend | 1d |
| W3.2 | Stop API | 新增 `POST /api/chat/stop`，鉴权、请求体验证、返回码约定 | stop handler | Backend | 1d |
| W3.3 | Turn Status API | 新增 `GET /api/chat/turn-status` 或扩展 history/session list | status API | Backend | 0.5d |
| W3.4 | Handler Tests | 409、202、无活跃 turn、跨实例 stop 模拟 | handler 单测 | Backend | 1d |
| W4.1 | 终止原因扩展 | 新增 `user_cancelled`，前后端 termination metadata 对齐 | reason 扩展 | Backend + Frontend | 0.5d |
| W4.2 | Agent Loop 接入 | turn start/finish 钩子、ctx cancel 传播、done 事件对齐 | loop integration | Backend | 1d |
| W4.3 | Timeout/Cap 归一 | timeout、iteration cap、panic recovery 和 stop 的统一终止语义 | 终止语义收敛 | Backend | 1d |
| W4.4 | Loop Tests | stop、timeout、iteration cap、双终止竞争测试 | loop 单测 | Backend | 1.5d |
| W5.1 | Interrupted 标记 | sandbox exec 因 ctx cancel/timeout 退出时打 `sandboxInterrupted` | interrupted signal | Backend | 0.5d |
| W5.2 | Recycle Policy | `user_cancelled` / `context_timeout` 后 `sandboxPool.Release(...)` | recycle hook | Backend | 1d |
| W5.3 | Backend-Specific Checks | Docker/E2B/Boxlite 的回收行为核验 | backend 校验记录 | Backend | 1d |
| W5.4 | Sandbox Tests | 中断中的 exec、包管理器脏状态、release 后重建 | sandbox 测试 | Backend | 1d |
| W6.1 | Frontend API Client | 新增 `stopChat`、`getTurnStatus` 调用 | web API client | Frontend | 0.5d |
| W6.2 | 状态机改造 | `idle/running/stopping`、按钮与输入框禁用规则 | chat store/state 更新 | Frontend | 1d |
| W6.3 | 停止 UI 收口 | 去掉本地 `(Stopped)` 伪消息，改为等待服务端 terminal event | stop UX 修正 | Frontend | 0.5d |
| W6.4 | Session 恢复态 | 页面刷新/重新进入 session 时恢复 active-turn 状态 | hydration/status 恢复 | Frontend | 1d |
| W6.5 | Frontend Tests | store、状态跳转、SSE stop 收口测试 | FE 单测 / 集成测 | Frontend | 1d |
| W7.1 | Metrics & Logs | active turn、stop latency、409、sandbox recycle 指标 | metrics/logging | Backend | 0.5d |
| W7.2 | Runbook | 排障手册、灰度观察项、回滚说明 | ops runbook | Backend + QA | 0.5d |
| W8.1 | P0 联调 | web 端到端联调：stop、timeout、cap、刷新恢复 | 联调记录 | Backend + Frontend | 1d |
| W8.2 | P0 验收 | 冒烟、回归、异常用例、灰度 checklist | 验收报告 | QA | 1d |
| W9.1 | IM Stop Routing | gateway 层 `/stop` 拦截，绕过 `trySteer/Submit` | routing patch | Backend | 1d |
| W9.2 | IM Ack | Feishu/WeChat 等 stop 回执文案与发送 | IM ack | Backend | 0.5d |
| W9.3 | IM Tests | direct IM stop、无活跃 turn、与 active turn 竞争 | IM 测试 | Backend + QA | 1d |
| W9.4 | Optional Buttons | Telegram/Discord callback/button 方案 | P1 optional UX | Backend | 1d |

### 13.4 WBS 依赖关系

关键依赖如下：

- `W1.*` 是整个方案的基础，没有 lease store 就没有 authoritative stop。
- `W2.*` 依赖 `W1.*`，因为 turn controller 需要基于 lease 接口实现。
- `W3.*` 依赖 `W2.*`，因为 stream/stop/status handler 都需要 controller。
- `W4.*` 依赖 `W2.* + W3.*`，因为 loop 需要接入 turn lifecycle 和 stop 语义。
- `W5.*` 依赖 `W4.*`，因为是否回收 sandbox 需要拿到标准化 termination reason。
- `W6.*` 依赖 `W3.* + W4.1`，因为前端要调用 stop/status API，并识别 `user_cancelled`。
- `W8.*` 依赖 `W3.* ~ W7.*` 完成。
- `W9.*` 依赖 `W2.* + W4.*`，因为 IM stop 应复用同一个 stop control plane。

关键路径：

`W1 -> W2 -> W3 -> W4 -> W5 -> W6 -> W8`

这条路径决定 P0 何时可以进入灰度。

### 13.5 推荐推进节奏

以下是按 `2 Backend + 1 Frontend + 1 QA` 配置给出的推荐排期。总工期按 **3 周** 估算，其中第 3 周后半段用于灰度和问题回补。

#### Week 1

- Backend A
  - 完成 `W1.1 ~ W1.4`
  - 输出 schema、store interface、DB 实现和单测
- Backend B
  - 并行完成 `W2.1 ~ W2.4`
  - 初版 turn controller、heartbeat、cancel registry
- Frontend
  - 不开大改，先完成 API 契约对齐和状态机设计稿
- 里程碑
  - **M1：lease store + turn controller 可本地跑通**

#### Week 2

- Backend A
  - 完成 `W3.1 ~ W3.4`
  - `/api/chat/stream` 409 gate
  - `/api/chat/stop`
  - `/api/chat/turn-status`
- Backend B
  - 完成 `W4.1 ~ W4.4`
  - 接 `user_cancelled`
  - 整理 timeout / iteration cap / panic recovery 的终止收口
- Frontend
  - 完成 `W6.1 ~ W6.3`
  - stop API client
  - `idle/running/stopping` 状态机
  - 去掉本地假 `(Stopped)`
- 里程碑
  - **M2：web Stop 真正打通，能让后端 turn 终止**

#### Week 3 上半周

- Backend A
  - 完成 `W5.1 ~ W5.4`
  - 中断 exec 后 recycle sandbox
- Backend B
  - 完成 `W7.1 ~ W7.2`
  - metrics、logs、runbook
- Frontend
  - 完成 `W6.4 ~ W6.5`
  - session 刷新恢复 active-turn 状态
- QA
  - 开始 `W8.1`
  - 联调 stop、timeout、iteration cap、刷新恢复、并发提交
- 里程碑
  - **M3：P0 可提测**

#### Week 3 下半周

- QA
  - 完成 `W8.2`
- Backend
  - 修复提测问题
- 可选并行
  - 开始 `W9.1 ~ W9.3` 的 IM `/stop`
- 里程碑
  - **M4：P0 灰度上线**

#### Week 4（P1，可并入下个迭代）

- Backend
  - 完成 `W9.1 ~ W9.3`
  - direct IM `/stop`
- 可选
  - `W9.4` Telegram/Discord callback/button
- 里程碑
  - **M5：P1 覆盖 IM stop**

### 13.6 Issue / PR 拆分建议

建议按下面的粒度拆 issue 和 PR，避免一个大分支同时改 store、loop、web、gateway：

1. `PR-1`：`session_turn_leases` schema + store 接口 + DB 实现
2. `PR-2`：turn controller + heartbeat + cancel registry
3. `PR-3`：`/api/chat/stream` active-turn gate + `/api/chat/stop`
4. `PR-4`：`user_cancelled` + agent loop termination integration
5. `PR-5`：sandbox interrupted recycle policy
6. `PR-6`：web frontend stop 状态机 + stop/status API 接入
7. `PR-7`：metrics/logs/runbook + 联调修复
8. `PR-8`：gateway `/stop` for IM

这样做的好处：

- review 面更清晰
- 回滚粒度更小
- 前后端能在中途并行

### 13.7 测试与验收矩阵

#### Backend 必测

- 同一 session 两次并发 `/api/chat/stream`
  - 第一次成功
  - 第二次 `409 turn_active`
- web `Stop`
  - 运行中 exec 被取消
  - 收到 `turn_terminated(user_cancelled)` 和 `done`
- turn timeout
  - 收到 `context_timeout`
  - sandbox 被 release
- iteration cap
  - 不再继续 tool loop
  - forced final delivery 生效
  - 默认不误判为 `user_cancelled`
- stop / timeout 竞争
  - 只允许一个 terminal event
- 多副本模拟
  - stop 请求打到非持有实例
  - heartbeat 周期内生效

#### Frontend 必测

- 点击 Stop 后按钮进入 `stopping`
- `stopping` 期间不能继续发新消息
- 刷新页面后能恢复 turn 状态
- session 切换回来后不会错误显示 `idle`
- 不再插入本地 `(Stopped)` 假消息

#### IM 必测

- direct IM `/stop` 不进入普通消息队列
- active turn 时 `/stop` 立即触发取消
- 无 active turn 时返回 noop ack

### 13.8 灰度与回滚计划

#### 灰度顺序

1. 本地 + CI 单测全部通过
2. dev 环境只开 web P0
3. 小流量灰度真实 web session
4. 观察 1 到 2 天后，再开全量 web
5. 再进入 IM P1 灰度

#### 重点观察项

- `turn_active_409_total`
- `stop_request_accepted_total / stop_request_noop_total`
- `turn_cancel_latency_ms`
- `sandbox_recycle_after_cancel_total`
- `context_timeout` 比例是否异常上升
- 是否出现 stuck active turn / orphan lease

#### 回滚策略

- 保留旧前端 UI 兼容：即使 stop API 暂时回滚，前端仍能退回只 abort 的兼容模式
- 后端 store migration 尽量只新增表，不动旧表主路径
- IM `/stop` 路由单独 feature flag，出现问题可只关闭 IM stop，不影响 web P0

### 13.9 风险与阻塞项

#### 高风险

- 多副本 lease 语义实现不严谨，导致双活 turn
- stop / timeout / panic recovery 竞争导致重复 terminal event
- sandbox recycle 触发太早，误伤非异常收口 turn
- 前端状态机切换不完整，出现 `stopping` 卡死

#### 中风险

- 历史 session/status 接口契约变更影响现有页面
- IM `/stop` 文本命令与未来 slash/机器人命令体系冲突
- Boxlite / E2B 的 recycle 行为与 Docker 不完全一致

#### 需要提前确认的决策

1. `iteration_cap` 是否也默认回收 sandbox
2. `turn-status` 独立接口还是并入现有 session/history 接口
3. web 前端是否允许“Stop 后立即 Retry”
4. IM `/stop` 的命令字是否统一为 `/stop`，是否需要本地化别名
5. 是否需要 feature flag：`chat.stop_v2_enabled`

### 13.10 推荐下一步

如果按这个 WBS 执行，第一步不应该先改前端，而是先起三个后端 issue：

1. `session_turn_leases` schema + store 接口
2. turn controller + heartbeat + cancel registry
3. `/api/chat/stream` 409 gate + `/api/chat/stop`

这三项完成后，整个方案的骨架就稳定了，前端、sandbox recycle、IM stop 都可以在这个控制面上继续推进。
