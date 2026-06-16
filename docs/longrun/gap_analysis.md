## 现状分析

### FastClaw 已有的"持续任务"机制

**1. Session / Message 持久化** (manager.go)
每条消息通过 `store.SessionMessage` 写入 DB（Postgres/SQLite）。服务重启后，历史对话完整保留，这是所有持续任务的基础。

**2. Goal 系统** (goal) — 最接近 LangGraph checkpoint 的部分

```
/goal <objective>
    ↓
goals 表持久化 (status: active | paused | budget_limited | complete)
    ↓ PostTurn hook
TryFireContinuation()
    ↓ 重新发到 bus.Inbound
下一个 turn（携带 <goal_context> 系统块）
    ↓ 模型调用 update_goal(status="complete") 或预算耗尽
结束
```

每轮 Agent 完成后，`goalTriggerHook` → `TryFireContinuation` 自动向 bus 注入下一轮的 continuation prompt，形成自驱动循环。模型通过 `<goal_context>` 块始终知道目标是什么。

**3. 子 Agent 委托** (subagent.go) — `delegate_task` 工具，可以并行派发子任务

**4. 后台 Bash Session** (bash_session.go) — 真正的后台长时进程，通过 `bash_id` 轮询

---

## 与 LangGraph Checkpoint 的核心差距

| 能力 | LangGraph | FastClaw 现状 |
|---|---|---|
| Turn 内每个节点后存档 | ✅ 每步 checkpoint | ❌ 仅 turn 完成后写消息 |
| 服务重启恢复 in-flight 任务 | ✅ 从 DB 重放 | ⚠️ Goal 留在 active 但无人触发 |
| 从任意历史 checkpoint 分叉 | ✅ | ❌ |
| 工具调用粒度恢复 | ✅ | ❌ 整个 turn 重跑 |
| 任务队列持久化 | ✅ | ❌ 内存队列，重启丢失 |
| 细粒度进度状态 | ✅ 每节点状态快照 | ⚠️ 仅 tokens_used |

---

## 最关键的缺口：Goal 不能在重启后自动恢复

这是目前最严重的问题。Goal 的 status=active 保存在 DB，但依赖 `PostTurn` hook 驱动下一轮。服务重启后，没有任何机制会重新触发这些 active goals。

### 最小可行修复（加在 gateway.go 或 `daemon` 启动时）

```go
// internal/agent/goal/resume.go  （新增）

// ResumeActiveGoals 在服务启动时扫描所有 active goals，
// 向 bus 重新注入 continuation，让循环重新开转。
// 应在所有 agent 完成 WireGoals 之后、开始处理 inbound 之前调用一次。
func ResumeActiveGoals(ctx context.Context, st Store, mb *bus.MessageBus, agentID string) error {
    goals, err := st.ListActiveGoals(ctx, agentID)
    if err != nil {
        return err
    }
    for _, g := range goals {
        if g.Channel == "" && g.ChatID == "" {
            continue // 无路由信息，跳过
        }
        slog.Info("goal: resuming active goal after restart",
            "goal_id", g.ID, "agent_id", agentID)
        Publish(mb, g, ContinuationPrompt(g))
    }
    return nil
}
```

需要给 `Store` 接口增加 `ListActiveGoals`：

```go
// 在 goal/store.go 的 Store 接口增加：
ListActiveGoals(ctx context.Context, agentID string) ([]*Goal, error)
```

---

## 完整的 Checkpoint 设计方案

### 架构分层

```
Layer 3: Goal（已有）—— 跨多 turn 的目标循环，粗粒度
Layer 2: Turn Checkpoint（待建）—— 单 turn 内每个工具调用后快照
Layer 1: Message 持久化（已有）—— 完成的 turn 写入 session_messages
```

### Layer 2：Turn-Level Checkpoint

**目标**：单个 turn 内，每个工具调用完成后，将中间状态写入 DB。服务重启或 turn 被中断时，可以从最后一个成功的工具调用处继续，而不是重跑整个 turn。

**DB Schema**（新增 `turn_checkpoints` 表）：

```sql
CREATE TABLE turn_checkpoints (
    id           TEXT PRIMARY KEY,
    agent_id     TEXT NOT NULL,
    session_key  TEXT NOT NULL,
    turn_seq     INTEGER NOT NULL,        -- 单调递增，每个 turn 一个值
    step_index   INTEGER NOT NULL,        -- 该 turn 内第几个工具调用
    tool_name    TEXT NOT NULL,
    tool_args    JSONB,
    tool_result  TEXT,
    status       TEXT DEFAULT 'complete', -- complete | failed
    created_at   TIMESTAMPTZ DEFAULT now(),
    UNIQUE (agent_id, session_key, turn_seq, step_index)
);
-- 重启恢复时只查最新 turn
CREATE INDEX ON turn_checkpoints (agent_id, session_key, turn_seq DESC, step_index DESC);
```

**写入时机**（在 loop.go 的 `AfterToolCall` hook 中）：

```go
// 现有的 AfterToolCall hook 位置注入：
a.hooks.Register(AfterToolCall, func(ctx context.Context, hc *HookContext) {
    if a.checkpointStore == nil { return }
    _ = a.checkpointStore.SaveToolStep(ctx, &TurnCheckpoint{
        AgentID:    a.agentID,
        SessionKey: hc.SessionKey,
        TurnSeq:    hc.TurnSeq,
        StepIndex:  hc.StepIndex,
        ToolName:   hc.ToolName,
        ToolArgs:   hc.ToolArgs,
        ToolResult: hc.ToolResult,
    })
})
```

**恢复时机**（`HandleMessage` 开始时）：

```go
func (a *Agent) HandleMessage(ctx context.Context, msg bus.InboundMessage) {
    // 查询是否有未完成的 turn checkpoint
    steps, err := a.checkpointStore.LoadTurnCheckpoints(ctx, agentID, sessionKey, latestTurnSeq)
    if err == nil && len(steps) > 0 {
        // 将已完成的工具调用结果注入上下文，跳过重跑
        reconstructedCalls = replayFromCheckpoint(steps)
    }
    // ... 继续未完成的工具调用
}
```

---

## 实施优先级建议

```
P0（1-2天，解决最痛问题）
└── ResumeActiveGoals on startup
    → store.ListActiveGoals() SQL + 接口
    → gateway/daemon 启动时调用

P1（3-5天，生产可用的长任务）  
└── 持久化 Task Queue
    → turn_tasks 表 (pending/running/done/failed)
    → gateway 启动时将 pending tasks 重新入队

P2（1-2周，真正的 checkpoint）
└── Turn-Level Checkpoint
    → turn_checkpoints 表
    → AfterToolCall hook 写快照
    → HandleMessage 开始时检测 + 跳过已完成 steps
    → 清理策略：turn 完成后删除对应 checkpoints

P3（可选，按需）
└── 分叉 / 回滚
    → 基于 turn_checkpoints 提供 rewind API
    → 前端 "从第N步分叉" UI
```

---

## 总结

FastClaw 的 **Goal 系统** 已经是一个实用的 LangGraph-lite 实现——持续任务、跨 turn 目标追踪、预算限制、暂停/恢复全都有。主要缺口是：

1. **服务重启后 active goals 不自动续跑**（P0，1天可修）
2. **turn 内无工具调用粒度的 checkpoint**（中断后整轮重跑）
3. **任务队列内存化**（重启丢失 pending 任务）

如果你的场景是"几小时的深度研究任务、期间可以重启服务"，P0 + P1 就够用了。如果需要"工具调用粒度的中断恢复"（类似 LangGraph 的完整 checkpoint），则需要 P2。