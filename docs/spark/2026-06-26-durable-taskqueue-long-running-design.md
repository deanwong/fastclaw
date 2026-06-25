# FastClaw 可恢复长任务与持久化任务队列设计

日期：2026-06-26

本文基于当前 `internal/taskqueue.Queue`、`internal/gateway`、`internal/agent`、`session_events`、`workspace` 的现状，设计一套更优雅、更符合工程实践的长任务执行与恢复机制，并评估是否需要引入 Kafka、Redis、Temporal、Zeebe/Camunda 等中间件。

## 1. 背景与当前问题

当前 `internal/taskqueue.Queue` 是进程内内存队列：

- `tasks map[string]*Task`
- `chatQueues map[string]*chatQueue`
- 每个 `chatQueue` 使用 Go channel。
- 通过 `sem chan struct{}` 控制全局并发。
- 通过 `chatKey` 做同一会话串行化。
- `RecentTasks` 只是读取内存 map。

这套实现适合单进程、短任务和开发阶段，但不满足可靠长任务：

- 进程崩溃、机器重启、容器被 kill 后，pending/running task 全部丢失。
- running task 无法恢复。
- task 状态不可审计，重启后 `/api/tasks` 也无法看到历史。
- outbound reply 仍走内存 `bus.Outbound`，进程崩溃可能导致“Agent 已经生成回复但还没发出去”。
- 当前 graceful shutdown 只是在 Gateway 停机时调用 `Drain` 等待一段时间，默认 25 秒；超过 deadline 后仍可能中断。
- 没有跨副本任务分配能力，多实例部署时无法靠内存队列协调。

因此需要把 task 从“运行时调度对象”升级为“持久化业务对象”。

## 2. 目标

### 2.1 必须达成

- 任务提交后持久化，进程重启不丢 pending task。
- running task 在 worker crash 后可以被检测并恢复。
- 保留当前同 chat 串行化语义：同一个 `channel:accountID:chatID` 一次只跑一个 Agent turn。
- 保留全局并发限制。
- 支持 graceful shutdown：
  - 停止 claim 新任务。
  - running task 尽量完成。
  - 超时后明确标记 interrupted 或 lease 过期等待其他 worker 接手。
- 支持任务状态查询：
  - pending/running/succeeded/failed/cancelled/interrupted/dead_letter。
  - attempts、startedAt、heartbeatAt、leaseOwner、lastError。
- 支持 retry/backoff。
- 支持 cancellation。
- 支持幂等提交，避免 IM webhook 重试、cron 重放、HTTP retry 造成重复任务。
- 与现有 `session_events`、workspace、observability 尽量兼容，弱侵入演进。

### 2.2 应该达成

- outbound 消息也持久化，避免 Agent 已完成但发送回复前崩溃导致结果丢失。
- 支持 task progress/event log。
- 支持 stale running task 自动回收。
- 支持多 Gateway 实例共享同一个 DB 后共同消费任务。
- 支持按 agent/user/channel 做限流或暂停。
- 支持外部人工介入和输入，包括 approval、clarification、review、manual correction、human-in-the-loop resume。

### 2.3 暂不追求

- 对所有工具外部副作用的严格 exactly-once。
- 在任意 LLM token streaming 中间点精确恢复。
- 对不可幂等外部 API 调用的自动无损重放。
- 一步到位改成完整 workflow engine。

原因：这些能力需要更强的执行模型。仅靠队列表不足以保证“执行到一半精确接着跑”，尤其 Agent turn 涉及 LLM 非确定性输出、工具外部副作用、workspace 文件写入、IM 回复等。

## 3. 关键语义：队列可恢复 vs Agent turn 可恢复

需要先区分两类恢复。

### 3.1 队列任务可恢复

这是第一阶段必须做到的：

- task record 持久化。
- worker claim task 后持有 lease。
- worker 定期 heartbeat。
- worker crash 后 lease 过期。
- 其他 worker 可以重新 claim。

这能保证“任务不会因为进程重启而消失”。

### 3.2 Agent turn 精确恢复

这是更难的问题。

一次 Agent turn 中可能发生：

- 已经把用户消息 append 到 session。
- LLM 已返回部分内容。
- 已执行一个或多个工具。
- 工具已经写 workspace 文件。
- 工具已经调用外部 API。
- 已经向前端 SSE 推送部分 event。
- 已经通过 IM channel 发送部分 streaming reply。

如果此时进程死掉，重启后从哪里继续？

可选策略有三种：

1. **从头重跑**
   - 实现简单。
   - 需要强幂等，否则可能重复工具副作用、重复文件、重复外部请求。
   - 适合 read-only 工具或没有外部副作用的任务。

2. **标记 interrupted，等待用户手动 retry**
   - 安全。
   - 用户体验弱。
   - 适合副作用风险高的任务。

3. **checkpoint/journal 恢复**
   - 每个 LLM call、tool call、iteration 都持久化结果。
   - 重启后复用已完成 step 的结果，从最近安全边界继续。
   - 实现复杂，但这是“真正可恢复长任务”的方向。

本文建议：先实现持久化队列和安全 retry，再逐步引入 turn journal。不要第一阶段直接追求任意点精确恢复。

## 4. 中间件选择结论

### 4.1 推荐主路径：先不用新中间件，用现有 SQLite/Postgres 做持久化队列

当前 FastClaw 已经有 `store.Store`，支持 SQLite/Postgres，且 task 需要和 session、agent、workspace、channel、outbound 状态强关联。

最弱侵入、最符合现状的方案是：

- 新增 DB 表：`tasks`、`task_events`、`outbound_messages`、可选 `task_tool_calls`。
- 当前 `taskqueue.Queue` 演进为 DB-backed durable queue。
- Gateway worker 从 DB claim task。
- 继续用 Go goroutine 执行 Agent turn。
- 保留当前接口形态，尽量少动 routing/channel/cron/webhook。

这个方案的优点：

- 不新增部署依赖。
- SQLite 本地部署仍可用。
- Postgres 生产部署可自然扩展到多 worker。
- task 状态和业务数据在同一个 DB，便于事务、查询和排障。
- 对当前代码侵入最小。

缺点：

- DB queue 吞吐不如 Kafka/Redis。
- 需要自己实现 lease、retry、backoff、dead-letter、claim query。
- 复杂 workflow 能力有限。

但 FastClaw 当前任务形态是 Agent turn，不是每秒几十万事件流；优先使用 DB-backed queue 是合理的。

### 4.2 不引入 Temporal 是否能支持 Human-in-the-loop

可以支持，但需要明确它的实现方式和能力边界。

Temporal 的优势是把 workflow history、signals、timers、activity retry、worker crash recovery 做成平台原语。没有 Temporal 时，FastClaw 仍然可以通过 DB 状态机实现 human-in-the-loop：

- task 可以进入 `waiting_input` / `waiting_approval` / `suspended` 状态。
- worker 在需要人工介入时持久化 wait request，然后释放 worker slot，不继续占用 goroutine。
- 前端、IM、Webhook 或外部系统通过 API 写入 human input/signal。
- scheduler/worker 看到 input 到达后，把 task 从 waiting 状态恢复为 pending。
- Agent turn 重新加载 task state、session、workspace、journal，从安全边界继续执行。

因此“不引入 Temporal”并不等于不能做人机协同；只是需要应用层自己实现等待态、signal、timeout、resume 和审计。

推荐的 DB-backed human-in-the-loop 能力：

| 能力 | 不引入 Temporal 的实现方式 |
| --- | --- |
| 等待人工确认 | task status 置为 `waiting_approval`，写 `human_requests` row |
| 等待用户补充输入 | task status 置为 `waiting_input`，向 web/IM 发送请求 |
| 外部系统回调 | `POST /api/tasks/{id}/signals` 写入 signal row |
| 超时处理 | `human_requests.expires_at` + scheduler 扫描 |
| 恢复执行 | input 到达后 task status 改为 `pending`，由 worker 重新 claim |
| 审计 | `task_events` 记录 requested/responded/resumed/expired |
| 多实例 | DB row 作为共享状态，任意 Gateway worker 可恢复 |

关键限制：

- 需要自己设计和维护 workflow 状态机。
- “从哪里继续”必须由 task journal/turn journal 定义，不能靠 goroutine 原地挂起。
- 如果 Agent 在等待前已经产生外部副作用，需要靠幂等 key、tool result cache、outbox 防重复。
- 复杂的多分支 workflow、长时间 timers、补偿事务、人工审批链会让自研状态机越来越复杂。

结论：

- **短中期：DB-backed queue 完全可以支持 human-in-the-loop。**
- **长期：如果 human-in-the-loop 发展成复杂 workflow 编排，再评估 Temporal。**

### 4.3 Temporal：最适合“真正 durable execution”，但侵入和运维成本高

Temporal 官方定位是 durable execution：服务端持久化应用状态，并内置 retries、task queues、signals、timers，使代码在失败后可以从持久化历史中继续执行。

如果 FastClaw 的目标升级为：

- 多小时/多天 Agent workflow。
- 任务中间可以等待用户信号。
- 需要 durable timer。
- 需要 activity result replay。
- 需要明确 workflow history。
- 需要强恢复语义，而不是简单重跑。
- human-in-the-loop 已经变成复杂多步骤审批/信号/补偿流程。

Temporal 是比 Kafka/Redis 更匹配的选择。

但 Temporal 的代价也明显：

- 需要部署 Temporal Server。
- 需要把 Agent turn 拆成 workflow + activities。
- Workflow 代码需要 deterministic discipline。
- LLM call、tool call、workspace write、outbound send 都要变成 activity 或 side effect。
- 当前 Agent loop 改造成本较高。

结论：

- **不建议 Phase 1 引入 Temporal。**
- **建议把 Phase 1/2 的 DB queue 和 turn journal 做好后，再评估 Temporal adapter。**
- 如果产品明确要做“多天、多步骤、可暂停/恢复/人工确认”的 agent workflow，则 Temporal 是中长期最值得考虑的中间件。

### 4.4 Redis Streams：可以做轻量队列，但不是当前最优主路径

Redis Streams 支持 consumer groups、pending entries list、ack、claim，可以在 consumer crash 后重新认领未 ack 消息。

适合：

- 已经有 Redis。
- 需要比 DB polling 更轻的消息队列。
- 任务 payload 不大。
- 可接受 Redis 持久化和内存运维模型。

不适合当前作为主路径的原因：

- task 最终仍要和 DB 中的 session/workspace/outbound 状态关联。
- 需要处理 Redis 和 DB 双写一致性。
- Redis Streams 解决消息投递，不解决 Agent turn checkpoint。
- SQLite 单机部署会因此多一个必选依赖。

结论：

- 可作为未来可选 backend。
- 不建议作为第一阶段必选依赖。

### 4.5 Kafka：适合事件流，不适合当前 Agent 长任务编排主问题

Kafka 强在高吞吐事件流、consumer groups、offset、日志保留、跨系统事件分发。Kafka 可以做到 at-least-once；exactly-once 也有事务/idempotent producer，但通常要把消费 offset 和业务状态更新放进同一套一致性设计。

当前问题不是高吞吐事件流，而是：

- Agent turn 状态持久化。
- 同 chat 串行化。
- 长任务 lease/heartbeat。
- retry/backoff/cancel。
- outbound exactly-once-ish。
- workflow checkpoint。

Kafka 不能直接解决这些，仍然需要业务 DB 状态机。

结论：

- 除非未来要做跨服务事件总线、高吞吐 channel ingestion、审计事件流，否则不建议为了长任务恢复引入 Kafka。

### 4.6 Zeebe/Camunda：适合 BPMN/业务流程编排，不适合作为 Agent turn 队列的第一选择

Zeebe 是 Camunda 8 的 workflow engine，job workers polling 某类 job，worker 完成后发送 complete/fail。它适合 BPMN、人工审批、跨系统业务流程、可视化流程治理。

如果 FastClaw 未来要把 agent workflow 产品化成：

- 可视化业务流程。
- 人工审批节点。
- SLA/incident 运维。
- 企业 BPMN 流程集成。

Zeebe/Camunda 可以考虑。

但对当前 Agent turn durable queue 来说：

- 引入 BPMN/process engine 过重。
- Agent loop 本身不是自然的 BPMN 模型。
- 仍需处理 LLM/tool 幂等和 workspace/outbound。

结论：

- 不建议作为当前任务队列/长任务恢复的核心中间件。
- 只在明确进入企业流程编排场景时评估。

## 5. 推荐架构

推荐采用三层模型：

```text
Ingress / Scheduler / Webhook / Channel
        |
        v
DurableTaskStore  <---- task_events / outbox / tool_call_journal
        |
        v
DurableTaskWorker(s)
        |
        v
Agent Turn Runner
        |
        +--> session_events
        +--> session_messages / sessions
        +--> workspace.Store
        +--> outbound_messages
        +--> observability spans
```

### 5.1 核心组件

#### DurableQueue

替代当前内存 `taskqueue.Queue` 的对外 facade。

职责：

- `Submit`
- `Claim`
- `Heartbeat`
- `Complete`
- `Fail`
- `Cancel`
- `RecentTasks`
- `Drain`
- `RecoverExpiredLeases`

建议保留当前 `Submit(ctx, agentID, chatKey, msg, accountID)` 的兼容入口，内部写 DB。

#### DurableTaskWorker

每个 Gateway 进程启动一个或多个 worker。

职责：

- 循环从 DB claim due task。
- 维护 lease 和 heartbeat。
- 执行 handler。
- 根据结果 complete/fail/retry。
- shutdown 时停止 claim 新任务，等待 running task。

#### AgentTurnRunner

把当前 Gateway 中 task handler 的 Agent 运行逻辑独立出来。

职责：

- 加载 UserSpace。
- 找到 Agent。
- materialize attachments。
- 绑定 stream/session events。
- 调用 `ag.HandleMessage`。
- 处理 media。
- 写 outbound outbox。

第一阶段可以先保留在 Gateway handler 里，但建议逐步抽出，避免 taskqueue 和 gateway 强耦合。

#### OutboxDispatcher

负责从 `outbound_messages` 表发送 channel outbound。

当前任务 handler 直接 `mb.Outbound <- out` 是内存路径。可靠设计中应该：

- Agent 完成后写 `outbound_messages`。
- dispatcher claim outbound row。
- 调用 channel adapter 发送。
- 成功后标记 sent。
- 失败后 retry/backoff。

这样可以避免：

- Agent 已完成但进程在发送前崩溃。
- channel adapter 发送超时后状态不明确。

## 6. 数据模型设计

### 6.1 `tasks`

```sql
CREATE TABLE tasks (
    id                  TEXT PRIMARY KEY,
    kind                TEXT NOT NULL,              -- agent_turn, cron_fire, webhook_turn...
    status              TEXT NOT NULL,              -- pending/running/succeeded/failed/cancelled/interrupted/dead_letter

    owner_user_id        TEXT NOT NULL,
    agent_id             TEXT NOT NULL,
    chat_key             TEXT NOT NULL,              -- channel:accountID:chatID
    account_id           TEXT,

    idempotency_key      TEXT NOT NULL,
    priority             INTEGER NOT NULL DEFAULT 0,
    payload_json         TEXT NOT NULL,              -- bus.InboundMessage + extra metadata

    attempt              INTEGER NOT NULL DEFAULT 0,
    max_attempts         INTEGER NOT NULL DEFAULT 3,
    run_after            TIMESTAMP NOT NULL,

    lease_owner          TEXT,
    lease_expires_at     TIMESTAMP,
    heartbeat_at         TIMESTAMP,

    timeout_seconds      INTEGER NOT NULL DEFAULT 300,
    started_at           TIMESTAMP,
    completed_at         TIMESTAMP,
    created_at           TIMESTAMP NOT NULL,
    updated_at           TIMESTAMP NOT NULL,

    result_json          TEXT,
    error_message        TEXT,
    error_type           TEXT,
    cancellation_requested BOOLEAN NOT NULL DEFAULT FALSE,

    version              INTEGER NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX tasks_idempotency_key_uq ON tasks(idempotency_key);
CREATE INDEX tasks_claim_idx ON tasks(status, run_after, priority, created_at);
CREATE INDEX tasks_chat_status_idx ON tasks(chat_key, status, lease_expires_at);
CREATE INDEX tasks_owner_idx ON tasks(owner_user_id, created_at);
```

字段说明：

- `idempotency_key`：防重复提交。
- `run_after`：支持 backoff retry 和 delay task。
- `lease_owner`：worker ID，例如 `hostname:pid:uuid`。
- `lease_expires_at`：worker crash 后的恢复判断。
- `heartbeat_at`：排障和 UI 展示。
- `version`：乐观锁。

### 6.2 `task_events`

```sql
CREATE TABLE task_events (
    id              TEXT PRIMARY KEY,
    task_id         TEXT NOT NULL,
    seq             INTEGER NOT NULL,
    type            TEXT NOT NULL,       -- submitted/claimed/heartbeat/progress/retry/failed/completed/cancelled
    data_json       TEXT,
    created_at      TIMESTAMP NOT NULL,
    UNIQUE(task_id, seq)
);

CREATE INDEX task_events_task_idx ON task_events(task_id, seq);
```

用途：

- 审计。
- UI 展示 task progress。
- 恢复诊断。
- 与 observability trace 互相定位。

### 6.3 `outbound_messages`

```sql
CREATE TABLE outbound_messages (
    id                  TEXT PRIMARY KEY,
    task_id             TEXT NOT NULL,
    status              TEXT NOT NULL,      -- pending/sending/sent/failed/dead_letter

    channel             TEXT NOT NULL,
    account_id          TEXT,
    agent_id            TEXT NOT NULL,
    chat_id             TEXT NOT NULL,
    reply_to_msg_id      TEXT,

    payload_json         TEXT NOT NULL,      -- bus.OutboundMessage
    idempotency_key      TEXT NOT NULL,

    attempt              INTEGER NOT NULL DEFAULT 0,
    max_attempts         INTEGER NOT NULL DEFAULT 5,
    run_after            TIMESTAMP NOT NULL,

    lease_owner          TEXT,
    lease_expires_at     TIMESTAMP,

    sent_at              TIMESTAMP,
    created_at           TIMESTAMP NOT NULL,
    updated_at           TIMESTAMP NOT NULL,
    error_message        TEXT
);

CREATE UNIQUE INDEX outbound_idempotency_uq ON outbound_messages(idempotency_key);
CREATE INDEX outbound_claim_idx ON outbound_messages(status, run_after, created_at);
```

用途：

- 避免 reply 生成后丢失。
- channel 发送失败可重试。
- 支持“至少发送一次”。如果 channel 平台支持 client message id，再进一步做发送端幂等。

### 6.4 可选：`task_tool_calls`

用于 Phase 2 的 turn journal。

```sql
CREATE TABLE task_tool_calls (
    task_id             TEXT NOT NULL,
    turn_id             TEXT NOT NULL,
    iteration           INTEGER NOT NULL,
    tool_call_id         TEXT NOT NULL,
    tool_name            TEXT NOT NULL,
    args_hash            TEXT NOT NULL,
    args_json            TEXT,
    status               TEXT NOT NULL,       -- running/succeeded/failed
    result_json          TEXT,
    error_message        TEXT,
    started_at           TIMESTAMP,
    completed_at         TIMESTAMP,
    PRIMARY KEY(task_id, tool_call_id)
);
```

用途：

- 避免 crash 后重复执行已完成 tool call。
- 为 checkpoint 恢复提供基础。
- 对 write/external side-effect 工具尤其重要。

### 6.5 可选：`human_requests`

用于支持 human-in-the-loop、approval、外部输入和暂停恢复。

```sql
CREATE TABLE human_requests (
    id                  TEXT PRIMARY KEY,
    task_id             TEXT NOT NULL,
    turn_id             TEXT,
    status              TEXT NOT NULL,       -- open/responded/expired/cancelled
    kind                TEXT NOT NULL,       -- approval/input/review/selection/manual_patch

    requested_by         TEXT,                -- agent/tool/system
    assigned_to_user_id  TEXT,                -- 指定人工处理人，可为空
    channel              TEXT,                -- web/slack/wechat/api...
    chat_id              TEXT,

    prompt_json          TEXT NOT NULL,       -- 给人的问题、表单、候选项、上下文摘要
    response_json        TEXT,                -- 人工输入/审批结果

    idempotency_key      TEXT NOT NULL,
    expires_at           TIMESTAMP,
    responded_at         TIMESTAMP,
    created_at           TIMESTAMP NOT NULL,
    updated_at           TIMESTAMP NOT NULL
);

CREATE UNIQUE INDEX human_requests_idempotency_uq ON human_requests(idempotency_key);
CREATE INDEX human_requests_task_idx ON human_requests(task_id, status);
CREATE INDEX human_requests_assignee_idx ON human_requests(assigned_to_user_id, status, created_at);
```

典型用途：

- Agent 需要用户确认是否执行高风险操作。
- 工具需要人工填写缺失参数。
- Subagent 产出需要人工 review。
- 外部审批系统回调 approval result。
- 用户通过 IM 回复补充信息后恢复原任务。

### 6.6 可选：`task_signals`

如果 human input 不一定对应一个显式 request，也可以用通用 signal 表。

```sql
CREATE TABLE task_signals (
    id              TEXT PRIMARY KEY,
    task_id         TEXT NOT NULL,
    type            TEXT NOT NULL,       -- user_message/approve/reject/cancel/resume/external_callback
    sender_user_id  TEXT,
    source          TEXT NOT NULL,       -- web/api/im/webhook/system
    data_json       TEXT NOT NULL,
    consumed_at     TIMESTAMP,
    created_at      TIMESTAMP NOT NULL
);

CREATE INDEX task_signals_task_idx ON task_signals(task_id, consumed_at, created_at);
```

`human_requests` 更适合“系统明确问人一个问题”；`task_signals` 更适合“外部异步事件驱动任务继续”。

## 7. Claim 和并发控制

### 7.1 Worker claim 逻辑

Worker 不应直接读取所有 pending task 后在进程内抢锁，而应由 DB 原子 claim。

#### Postgres 推荐

使用 `FOR UPDATE SKIP LOCKED`：

```sql
WITH candidate AS (
    SELECT id
    FROM tasks t
    WHERE
        t.status = 'pending'
        AND t.run_after <= now()
        AND NOT EXISTS (
            SELECT 1 FROM tasks r
            WHERE r.chat_key = t.chat_key
              AND r.status = 'running'
              AND r.lease_expires_at > now()
        )
    ORDER BY t.priority DESC, t.created_at ASC
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE tasks
SET status = 'running',
    lease_owner = $worker_id,
    lease_expires_at = now() + interval '60 seconds',
    heartbeat_at = now(),
    started_at = COALESCE(started_at, now()),
    attempt = attempt + 1,
    updated_at = now(),
    version = version + 1
WHERE id = (SELECT id FROM candidate)
RETURNING *;
```

#### SQLite 推荐

SQLite 没有 `SKIP LOCKED`，用短事务 + optimistic update：

1. `BEGIN IMMEDIATE`
2. select candidate
3. update `WHERE id=? AND status='pending'`
4. commit

SQLite 单进程/低并发足够；多副本生产建议 Postgres。

### 7.2 running task 恢复

定期扫描：

```sql
UPDATE tasks
SET status = 'pending',
    lease_owner = NULL,
    lease_expires_at = NULL,
    run_after = now(),
    updated_at = now(),
    error_message = 'worker lease expired'
WHERE status = 'running'
  AND lease_expires_at < now()
  AND attempt < max_attempts;
```

超过 `max_attempts`：

```sql
UPDATE tasks
SET status = 'dead_letter',
    updated_at = now()
WHERE status = 'running'
  AND lease_expires_at < now()
  AND attempt >= max_attempts;
```

### 7.3 同 chat 串行化

当前内存队列按 `chatKey` 串行。持久化后也必须保留。

第一阶段建议用 claim query 排除同 chat running task：

```sql
NOT EXISTS (
  SELECT 1 FROM tasks r
  WHERE r.chat_key = t.chat_key
    AND r.status = 'running'
    AND r.lease_expires_at > now()
)
```

这能保证一个 chat 同时最多一个 running task。

如果后续性能不足，可以引入 `chat_locks` 表：

```sql
CREATE TABLE chat_locks (
    chat_key          TEXT PRIMARY KEY,
    lease_owner       TEXT NOT NULL,
    lease_expires_at  TIMESTAMP NOT NULL,
    task_id           TEXT NOT NULL
);
```

但第一阶段不建议增加额外 lock 表，先让 task claim query 保持简单。

## 8. Graceful Shutdown 设计

### 8.1 当前问题

当前 Gateway shutdown：

- 收到 ctx done。
- 调用 `taskQueue.Drain(drainCtx)`。
- 默认 25 秒。
- 超时后取消 queue context。

这对短任务可以，对长任务不够。

### 8.2 新行为

Gateway 收到 shutdown：

1. 标记 worker draining。
2. 停止 claim 新 task。
3. 对 running task 继续 heartbeat。
4. 等待 running task 自然完成，最多 `FASTCLAW_GATEWAY_DRAIN_TIMEOUT_SEC`。
5. 如果 deadline 到：
   - 对支持 cancellation/checkpoint 的 task，发 cancellation context。
   - 如果 handler 返回，标记 interrupted/retry。
   - 如果进程即将被强杀，依赖 lease 过期后其他 worker 恢复。

### 8.3 推荐配置

新增或复用：

- `FASTCLAW_GATEWAY_DRAIN_TIMEOUT_SEC`
- `FASTCLAW_TASK_LEASE_SEC`，默认 60。
- `FASTCLAW_TASK_HEARTBEAT_SEC`，默认 15。
- `FASTCLAW_TASK_DEFAULT_TIMEOUT_SEC`，默认 300。
- `FASTCLAW_TASK_MAX_ATTEMPTS`，默认 3。

长任务的原则：

- drain timeout 可以短于 task timeout。
- task timeout 是单次 attempt 最大运行时间。
- lease timeout 是 worker crash detection。
- heartbeat interval 必须小于 lease timeout。

## 9. Retry、Backoff、Dead Letter

### 9.1 错误分类

建议定义：

```go
type TaskErrorKind string

const (
    TaskErrRetryable     TaskErrorKind = "retryable"
    TaskErrPermanent     TaskErrorKind = "permanent"
    TaskErrCancelled     TaskErrorKind = "cancelled"
    TaskErrInterrupted   TaskErrorKind = "interrupted"
    TaskErrTimeout       TaskErrorKind = "timeout"
)
```

映射：

- context deadline：`timeout`，可 retry。
- provider 5xx / network：`retryable`。
- provider auth/config missing：`permanent`。
- agent not found：`permanent`。
- user cancellation：`cancelled`。
- process drain interruption：`interrupted`，按 policy retry 或人工处理。

### 9.2 Backoff

默认：

- 第 1 次 retry：30 秒。
- 第 2 次 retry：2 分钟。
- 第 3 次 retry：10 分钟。
- 加 jitter。

```go
nextRunAfter = now + min(base * 2^(attempt-1), maxBackoff) + jitter
```

### 9.3 Dead Letter

超过 max attempts 后：

- `status = dead_letter`
- 写 `task_events`
- 对 web session 写 `turn_terminated` event。
- 对 IM channel 可选发送失败通知，避免用户一直等待。

## 10. 幂等设计

### 10.1 Submit 幂等

每个入口生成稳定 `idempotency_key`。

建议：

- IM message：
  - `im:{channel}:{accountID}:{chatID}:{messageID}`
  - 如果没有 messageID，退化为 hash(channel/account/chat/user/text/timestamp bucket)，但可靠性较差。
- Web chat：
  - 前端生成 `clientMessageId`。
  - `web:{userID}:{agentID}:{sessionID}:{clientMessageId}`
- Cron：
  - `cron:{jobID}:{scheduledFireTime}`
- Webhook：
  - 使用 webhook delivery id；没有则要求调用方传 idempotency key。

`tasks.idempotency_key` unique。重复 submit 返回已有 task id。

### 10.2 Session 写入幂等

建议后续给 session archive 增加 turn/task origin：

- `task_id`
- `turn_id`
- `origin_message_id`

并建立必要唯一约束，例如：

- 同一 user/agent/session 下，同一个 `task_id` 的 terminal assistant message 只能有一条。

如果短期不改 schema，则至少在 Agent turn 开始前检查 `task_id` 是否已经 terminal，避免重复写最终回复。

### 10.3 Outbound 幂等

`outbound_messages.idempotency_key`：

```text
out:{taskID}:{channel}:{accountID}:{chatID}:final
```

如果一条任务拆成多条 outbound：

```text
out:{taskID}:{index}
```

发送侧语义：

- DB 保证同一 outbound 不重复创建。
- Dispatcher crash 后可能重发 pending/sending 超时 row。
- 如果 channel 平台支持 idempotency/client message id，传入 `outbound.id`。
- 如果平台不支持，系统只能做到 at-least-once，可能重复发送。UI/IM 文本可带隐藏/元数据 marker 时再去重。

## 11. Agent Turn Journal 设计

Phase 1 只做 task durability，Agent turn crash 后默认重跑或 interrupted。

Phase 2 引入 turn journal，提高恢复质量。

### 11.1 Journal 粒度

建议持久化这些 checkpoint：

- `turn_started`
- `context_prepared`
- `iteration_started`
- `llm_call_started`
- `llm_call_completed`
- `tool_call_started`
- `tool_call_completed`
- `iteration_completed`
- `final_reply_completed`
- `post_turn_completed`

表可以统一用 `task_events`，也可以单独建 `task_steps`。

### 11.2 Tool result cache

对每个 tool call：

- `tool_call_id`
- `tool_name`
- `args_hash`
- `result`
- `error`
- `completed_at`

恢复时：

- 如果同 task、同 tool_call_id 已 succeeded，则不再执行工具，直接回放 result。
- 如果 tool 是不可幂等工具，则必须有 result cache 才能自动恢复。
- 如果没有 cache 且工具可能产生副作用，任务转 interrupted，等待人工 retry。

### 11.3 LLM call cache

如果要做到更强恢复，也需要缓存 LLM response：

- request hash。
- response content/tool_calls/thinking/usage/raw assistant。

恢复时如果 request hash 一致，直接复用 response。

这会显著增加存储和隐私压力。建议只在 capture/journal 明确开启时做，且遵守 redaction/privacy 策略。

### 11.4 Human-in-the-loop checkpoint

为了不引入 Temporal 也能支持人工介入，Agent loop 需要把“等待人”视为一个可持久化 checkpoint，而不是阻塞 goroutine。

推荐模式：

1. Agent/tool 判断需要人工输入。
2. 写入 `human_requests` 或 `task_signals` wait record。
3. 写入 `task_events`：
   - `human_request_created`
   - `task_suspended`
4. 当前 task attempt 返回特殊错误或结果：`TaskErrWaitingInput`。
5. task 状态变为 `waiting_input` / `waiting_approval`。
6. worker 释放 lease，不占用执行槽。
7. 人工通过 UI/IM/API 提交 response。
8. 服务端写入 response，追加 `task_events: human_request_responded`。
9. task 状态改回 `pending`。
10. worker 重新 claim task。
11. Agent turn runner 从 journal/session/workspace 加载已有状态，把人工 response 作为下一步输入继续。

这套模型的关键点是：**等待期间没有内存 goroutine 存活要求**。所有恢复依据都在 DB 和 workspace 中。

对 Agent 的实现建议：

- 第一阶段可以把 human-in-the-loop 当作一个新的 terminal-ish 状态：本轮回复“等待人工输入”，人工回复后创建一个新的 continuation task。
- 第二阶段再把它纳入同一个 task 的 journal resume。

两种模式对比：

| 模式 | 实现难度 | 恢复效果 | 适用场景 |
| --- | --- | --- | --- |
| continuation task | 低 | 人工输入后启动后续 turn，不要求恢复同一个 call stack | 当前最推荐 |
| same task resume | 中高 | 同一个 task 从等待 checkpoint 继续 | 需要完整 journal 后再做 |

因此，短期 human-in-the-loop 不必等待完整 turn journal；可以先通过 continuation task 达成可用能力。

## 12. 对现有代码的改造计划

### Phase 1：DB-backed Durable Queue

目标：pending/running task 重启可恢复，替换内存 queue。

改动：

- 新增 Store 接口窄依赖：

```go
type DurableTaskStore interface {
    CreateTask(ctx context.Context, rec *TaskRecord) error
    GetTaskByIdempotencyKey(ctx context.Context, key string) (*TaskRecord, error)
    ClaimNextTask(ctx context.Context, workerID string, now time.Time, lease time.Duration) (*TaskRecord, error)
    HeartbeatTask(ctx context.Context, taskID, workerID string, lease time.Duration) error
    CompleteTask(ctx context.Context, taskID, workerID string, result any) error
    FailTask(ctx context.Context, taskID, workerID string, failure TaskFailure) error
    RequestCancelTask(ctx context.Context, taskID string) error
    ListRecentTasks(ctx context.Context, limit int) ([]TaskRecord, error)
}
```

- 新增 `internal/taskqueue/durable_queue.go`。
- 保留 `Queue` facade，使 Gateway 改动最小。
- `Submit` 从写内存 map 改成写 DB。
- 新增 worker loop 从 DB claim。
- `RecentTasks` 改查 DB。
- `/api/tasks` 不再因重启丢历史。

### Phase 2：Outbound Outbox

目标：Agent 完成后 reply 不因进程崩溃丢失。

改动：

- 新增 `outbound_messages` 表。
- task handler 不直接写 `mb.Outbound`，而是写 outbox。
- 新增 outbox dispatcher。
- 对 `webStreamed && len(items)==0` 这种无需 outbound 的场景，仍可跳过 outbox。
- 对 IM/media 必须 outbox。

### Phase 3：Cancellation 和 Progress

目标：UI/运维可控。

改动：

- `/api/tasks/{id}/cancel`
- `/api/tasks/{id}` detail
- `task_events` progress。
- worker 定期检查 cancellation flag。
- Agent/tool context 支持 cancellation。
- `human_requests` / `task_signals`。
- `/api/tasks/{id}/signals`。
- `/api/tasks/{id}/human-requests/{requestID}/respond`。
- 支持 `waiting_input` / `waiting_approval` / `suspended` 状态。
- 人工响应后 task 重新入队或创建 continuation task。

### Phase 4：Turn Journal

目标：Agent turn 从“重跑”升级到“checkpoint 恢复”。

改动：

- task event/step journal。
- tool result cache。
- 可选 LLM response cache。
- Agent loop 在 iteration/tool/LLM 边界写 checkpoint。

### Phase 5：可选 Temporal Backend

目标：真正 workflow-grade durable execution。

改动：

- 定义 `TaskBackend` 接口。
- DB backend 为默认。
- Temporal backend 为可选。
- 把 Agent turn 拆成 workflow + activities。

## 13. API 和 UI 设计

### 13.1 Task API

新增或调整：

- `GET /api/tasks`
- `GET /api/tasks/{id}`
- `POST /api/tasks/{id}/cancel`
- `POST /api/tasks/{id}/retry`
- `POST /api/tasks/{id}/signals`
- `GET /api/tasks/{id}/human-requests`
- `POST /api/tasks/{id}/human-requests/{requestID}/respond`

返回示例：

```json
{
  "id": "task_...",
  "kind": "agent_turn",
  "status": "running",
  "agentId": "agt_...",
  "chatKey": "web:default:s_...",
  "attempt": 1,
  "maxAttempts": 3,
  "createdAt": "...",
  "startedAt": "...",
  "heartbeatAt": "...",
  "leaseOwner": "host:pid:uuid",
  "progress": {
    "phase": "tool_call",
    "tool": "web_fetch"
  },
  "lastError": null
}
```

### 13.2 Chat UI

Web chat 可以分两种模式：

1. **保持当前同步 streaming**
   - 用户体验最好。
   - 进程断开时当前 HTTP stream 断。
   - 可通过 session_events 恢复已产生 events。

2. **durable async chat**
   - `POST /api/chat/stream` 提交 durable task。
   - 返回 task id。
   - 前端只通过 `/api/chat/subscribe` 看事件。
   - 页面刷新/进程重启后仍能看到 task 状态。

建议：

- 第一阶段不强制改 Web chat 主路径。
- IM/cron/webhook 先走 durable queue。
- 后续给 Web chat 增加 async durable mode。

### 13.3 Human-in-the-loop UI/API

Human-in-the-loop 应支持多种入口：

- Web Chat 内联确认卡片。
- Agent task detail 页面。
- IM channel 回复。
- 外部系统 webhook/API。

典型 approval response：

```json
{
  "decision": "approved",
  "comment": "可以继续执行，但不要发送外部邮件",
  "patch": {
    "maxSpend": 100,
    "dryRun": true
  }
}
```

典型补充输入 response：

```json
{
  "text": "请使用 2026 Q2 的财务数据，排除测试账号。",
  "attachments": [
    {
      "workspacePath": "inputs/q2-finance.xlsx"
    }
  ]
}
```

权限原则：

- 只有 task owner、agent owner、被 assign 的 user 或 super_admin 可以响应。
- API key 调用场景下，需要根据 key type 和 agent scope 判断是否允许 signal。
- 所有 human response 必须写 `task_events`，便于审计。
- 人工 response 不应直接拼到 LLM prompt；应先变成结构化 event，再由 Agent context builder 或 continuation message 消费。

## 14. Observability

每个 task/attempt 都要写入 trace/log：

Root span attrs：

- `fastclaw.task.id`
- `fastclaw.task.kind`
- `fastclaw.task.attempt`
- `fastclaw.task.idempotency_key`
- `fastclaw.task.lease_owner`
- `fastclaw.chat_key`

Task worker spans：

- `task.claim`
- `task.execute`
- `task.heartbeat`
- `task.complete`
- `task.fail`
- `outbox.dispatch`

Log correlation：

- request_id
- task_id
- turn_id
- agent_id
- chat_key
- attempt

Metrics：

- pending task count。
- running task count。
- dead_letter count。
- claim latency。
- execution duration。
- retry count。
- lease expired count。
- outbox pending/sent/failed count。

## 15. Delivery Semantics

### 15.1 默认语义

建议明确声明：

- Task queue：at-least-once execution。
- Outbox：at-least-once delivery。
- Session final message：通过 `task_id/turn_id` 尽量实现 exactly-once append。
- External tools：取决于工具自身幂等能力。

### 15.2 为什么不是全局 exactly-once

全局 exactly-once 在这里不现实：

- LLM 调用不可天然幂等。
- 外部工具/API 不受我们控制。
- IM 平台发送接口不一定支持 idempotency key。
- workspace 文件写入可能覆盖或产生新文件。

工程上应该追求：

- durable state。
- idempotent submit。
- dedup append。
- outbox retry。
- tool result cache。
- 清晰的 interrupted/dead-letter 状态。

## 16. 与 Temporal 的关系

如果后续引入 Temporal，当前 DB queue 设计也不是浪费。

保留的能力：

- task 状态 UI。
- outbox。
- session/event/workspace 幂等。
- idempotency key。
- observability metadata。

Temporal 可以替换的是：

- claim/lease/heartbeat/retry/timer。
- workflow history。
- signal/query/cancel。
- activity result replay。

DB-backed queue 自己也可以支持 signal/query/cancel，只是这些能力由 FastClaw 应用层实现：

- signal：`task_signals` / `human_requests.response_json`。
- query：`tasks` + `task_events` + `human_requests`。
- cancel：`tasks.cancellation_requested`。
- timer：`run_after` / `expires_at` + scheduler scan。
- history：`task_events` / turn journal。

区别在于 Temporal 把这些能力做成经过验证的平台原语，而 DB-backed queue 需要 FastClaw 自己维护状态机一致性。

建议设计接口时预留：

```go
type TaskBackend interface {
    Submit(ctx context.Context, spec TaskSpec) (TaskHandle, error)
    Cancel(ctx context.Context, id string) error
    Retry(ctx context.Context, id string) error
    Get(ctx context.Context, id string) (*TaskView, error)
    List(ctx context.Context, filter TaskFilter) ([]TaskView, error)
}
```

DB backend 是默认实现。Temporal backend 后续可选实现。

## 17. 风险与取舍

### 17.1 DB queue 的风险

- 高频 polling 增加 DB 压力。
- SQLite 多 worker 能力有限。
- claim query 需要认真写 dialect-specific 实现。
- 大 payload 存 DB 可能膨胀。

缓解：

- 默认 small deployment 使用 SQLite + 单 worker。
- 生产多副本建议 Postgres。
- payload 大对象放 workspace/blob store，task payload 只存引用。
- poll interval + notify/backoff。

### 17.2 自动 retry 的风险

- 重复工具副作用。
- 重复 outbound。
- 重复 session message。

缓解：

- 先保守：running crash 后对有副作用风险的 task 标 interrupted。
- 逐步引入 tool result cache 和 outbox idempotency。
- 对 read-only task 才自动 retry。

### 17.3 Long streaming 的风险

- HTTP SSE 连接断开不等于 task 失败。
- 进程重启后 live stream 消失，但 session_events 可恢复已持久化事件。

缓解：

- Web chat async durable mode。
- subscribe endpoint 以 session_events 为主。
- task status UI 展示 interrupted/running/retrying。

## 18. 推荐落地顺序

### 第一阶段：最小可靠队列

- `tasks` 表。
- DB-backed `Submit/Claim/Heartbeat/Complete/Fail/List`。
- worker lease。
- retry/backoff。
- 保留 per-chat serialization。
- `/api/tasks` 查 DB。
- Gateway graceful shutdown 停止 claim + 等待 running。

### 第二阶段：可靠 outbound

- `outbound_messages` 表。
- outbox dispatcher。
- IM/channel outbound retry。
- outbound dead letter。

### 第三阶段：运维可控

- cancel/retry API。
- task detail/events。
- human-in-the-loop request/response API。
- waiting/suspended 状态。
- metrics/observability。
- admin UI 展示。

### 第四阶段：恢复质量增强

- task journal。
- tool result cache。
- LLM response cache 可选。
- interrupted recovery policy。

### 第五阶段：评估 Temporal

评估条件：

- 是否出现多小时/多天 workflow。
- 是否需要等待用户信号。
- 是否需要 durable timers。
- human-in-the-loop 是否从简单审批/补充输入演变成多步骤、多角色、可补偿的流程。
- 是否需要复杂人工审批/补偿。
- 是否愿意部署和运维 Temporal。
- 是否能接受 Agent loop workflow/activity 化改造。

## 19. 参考资料

- Temporal 官方说明：Temporal Service 会持久化应用状态，并提供 retries、task queues、signals、timers，使代码能在失败后继续执行。
  - https://temporal.io/
  - https://docs.temporal.io/handling-messages
- Redis Streams 官方文档：Streams 有 entry ID、consumer groups、pending entries list，可 ack/claim 未完成消息。
  - https://redis.io/docs/latest/develop/data-types/streams/
  - https://redis.io/docs/latest/commands/xpending/
- Apache Kafka 官方文档：Kafka 提供 consumer groups、offset、事件日志和 exactly-once 相关能力，但业务状态一致性仍需应用设计。
  - https://kafka.apache.org/documentation/
- Camunda 8 / Zeebe 官方文档：Zeebe job workers poll job，完成后发送 complete/fail，适合 workflow/process orchestration。
  - https://docs.camunda.io/docs/components/concepts/job-workers/

## 20. 最终建议

当前阶段不建议直接引入 Kafka、Redis、Temporal 或 Zeebe 作为必选组件。

最合适的路径是：

1. 用现有 SQLite/Postgres 做 DB-backed durable queue。
2. 加 lease/heartbeat/retry/backoff/dead-letter。
3. 加 outbound outbox。
4. 加 task events、可取消/可查询状态。
5. 加 `human_requests` / `task_signals` 支持外部人工介入、approval、补充输入和 human-in-the-loop continuation。
6. 再逐步引入 turn journal 和 tool result cache，提高 same-task resume 的恢复质量。
7. 当产品需求明确进入多日 workflow、复杂等待信号、多角色人工审批、复杂补偿时，再认真评估 Temporal；如果进入企业 BPMN 流程编排，再评估 Zeebe/Camunda。

这样既能解决当前“进程重启任务丢失”的核心问题，又不会过早引入重型中间件，符合 FastClaw 当前单二进制 + Store + Workspace 的架构形态。
