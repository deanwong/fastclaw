# Cognee Plugin 改造需求

本文档面向 Cognee Plugin 开发人员，关注 `gru_fs` plugin 如何写 entry、如何 recall、如何与 memory skills 协作。

关联文档：

- [Cognee Memory 接入与改造适配方案索引](./cognee-curated-remember-requirements.md)
- [Cognee 核心改造需求](./cognee-core-memory-requirements.md)

## 1. 目标

Cognee plugin 只负责低语义、自动化、turn/session 级写入和 recall 注入，不负责长期记忆治理。

plugin 不做：

```text
explicit memory 判断
checkpoint 总结
UserPreference / ProjectFact / DecisionRecord 分类
长期 graph 写入策略
```

这些由 `gru memory skills` 直接调用 Cognee API 完成。

## 2. 当前问题

当前 plugin 的问题：

```text
after_model_call -> /api/v1/remember
无 session_id
每 turn 直接 add + cognify
导致永久 graph 膨胀
```

目标：

```text
after_model_call -> /api/v1/remember/entry -> QAEntry
after_tool_call -> /api/v1/remember/entry -> TraceEntry
before_model_call -> /api/v1/recall，带 session_id + datasets + scope
```

## 3. 与 Cognee 核心共享的命名规则

plugin、skills、Cognee 核心必须使用同一套命名规则：

```text
dataset_name = gru_{user_id}_{agent_id or agent_name}
session_id = {user_id}:{agent_id}:{chat_id or task_id}
```

字段语义：

| 字段 | 语义 |
|---|---|
| `dataset_name` | 长期知识空间。通常按 user + agent 隔离 |
| `session_id` | 当前 chat/task 的短期上下文定位器 |
| `task_id` | 可选。用于 checkpoint/promotion 的任务边界 |
| `turn_id` | 可选。用于 source evidence |
| `trace_id` | 可选。用于 source evidence |

## 4. Hook 到 entry_type 映射

| Hook/Event | Entry | 说明 |
|---|---|---|
| `after_model_call` 且无 tool calls | `QAEntry` | 保存当前 turn 的用户问题和助手最终回答 |
| `after_tool_call` | `TraceEntry` | 保存工具调用结果、错误、摘要 |
| `before_tool_call` | 可选 `TraceEntry` | 第一阶段先不写，避免重复 |
| `post_turn` | 不直接写 entry | 可作为 checkpoint skill 触发信号 |
| 用户反馈 | 不由 plugin 自动写 | 交给 memory skill |
| gru skill 执行 | `TraceEntry` | 不使用 Cognee `SkillRunEntry` |

第一阶段使用：

```text
QAEntry
TraceEntry
```

暂缓使用：

```text
FeedbackEntry
SkillRunEntry
```

## 5. QAEntry 写入

请求：

```http
POST /api/v1/remember/entry
```

示例：

```json
{
  "dataset_name": "gru_user_agent",
  "session_id": "user:agent:chat",
  "entry": {
    "type": "qa",
    "question": "用户当前问题",
    "answer": "助手最终回答",
    "context": "本轮 recall 注入内容，可选"
  }
}
```

写入时机：

```text
after_model_call
response.content 非空
response.hasTools = false
last_user_message 非空
```

注意：

- `QAEntry` 只进入 session cache，不直接进入长期 graph。
- 应保存返回的 `entry_id`，后续可作为 feedback 的 `qa_id`。
- entry 写入失败时不要静默 fallback 到 permanent `/remember`。

## 6. TraceEntry 写入

请求：

```http
POST /api/v1/remember/entry
```

示例：

```json
{
  "dataset_name": "gru_user_agent",
  "session_id": "user:agent:chat",
  "entry": {
    "type": "trace",
    "origin_function": "exec_command",
    "status": "success",
    "method_params": {"raw": "..."},
    "method_return_value": "工具结果摘要或原始结果",
    "memory_query": "",
    "memory_context": "",
    "error_message": "",
    "generate_feedback_with_llm": false
  }
}
```

写入时机：

```text
after_tool_call
```

注意：

- 第一阶段不用 `SkillRunEntry`。
- gru skill 执行也先映射为 `TraceEntry`。
- `method_return_value` 可先保留摘要，避免把超大工具输出塞入 session cache。

## 7. Recall 改造

当前 recall 应修正为使用 `datasets`，并带 `session_id` 和 `scope`。

推荐请求：

```json
{
  "query": "用户当前问题",
  "datasets": ["gru_user_agent"],
  "session_id": "user:agent:chat",
  "scope": "auto",
  "top_k": 3
}
```

默认：

```text
scope=auto
```

可配置：

```text
scope=session
scope=trace
scope=graph
scope=all
```

## 8. Plugin 与 memory skills 的关系

plugin 不负责长期记忆。长期记忆由两个 skills 直接调用 Cognee API：

```text
cognee-explicit-memory
cognee-checkpoint-memory
```

plugin 需要确保：

- `dataset_name` 与 skills 使用一致。
- `session_id` 与 skills 使用一致。
- session/trace entry 已经被写入，供 checkpoint skill 使用。

## 9. Plugin 配置建议

建议新增或调整配置：

```json
{
  "memoryWriteMode": "session_entry",
  "autoRecall": true,
  "recallScope": "auto",
  "autoRemember": true,
  "captureToolTrace": true,
  "fallbackToPermanentRemember": false
}
```

配置语义：

| 配置 | 说明 |
|---|---|
| `memoryWriteMode=session_entry` | 默认写 `/remember/entry` |
| `recallScope=auto` | 默认召回 session + graph 相关上下文 |
| `captureToolTrace=true` | 注册 `after_tool_call` 并写 `TraceEntry` |
| `fallbackToPermanentRemember=false` | entry 写入失败时不要静默写永久 graph |

## 10. Plugin 实施步骤

### B-Phase 0：修正 recall 请求

任务：

- 将 `dataset_name` 字段改为 `datasets: [dataset_name]`。
- 增加 `session_id`。
- 增加 `scope`，默认 `auto`。

验收：

- `scope=session` 可召回 session QA。
- `scope=graph` 可召回长期 graph。
- `scope=auto` 可组合当前 session 与长期 graph。

### B-Phase 1：after_model_call 写 QAEntry

任务：

- 将 `after_model_call` 的 `/remember` 改为 `/remember/entry`。
- 构造 `QAEntry`。
- 保存返回的 `entry_id`，后续可作为 feedback 的 `qa_id`。
- 默认关闭每 turn permanent raw remember。

验收：

- 每个无 tool 的最终回答写入 `QAEntry`。
- Cognee graph 不再因每 turn 自动 `add+cognify` 膨胀。

### B-Phase 2：after_tool_call 写 TraceEntry

任务：

- plugin 注册 `after_tool_call`。
- 读取 `toolName`、`toolArgs`、`toolResult`、错误状态。
- 写入 `TraceEntry`。

验收：

- 工具调用后 Cognee session trace 中出现对应 trace。
- recall 使用 `scope=trace` 可检索工具调用摘要。

### B-Phase 3：与 memory skills 联调

任务：

- 确认 explicit/checkpoint skills 使用同一 `dataset_name` 和 `session_id`。
- 确认 checkpoint skill 能基于 session/trace 生成 curated memories。
- 确认 skills 直接调用 `/memory/curated`。

验收：

- 用户明确说“记住”后，graph 中出现 curated memory。
- 任务完成后，checkpoint skill 可写入 `TaskSummary`/`DecisionRecord` 等。

## 11. 与 Cognee 核心的联调依赖

| 阶段 | 依赖 |
|---|---|
| Plugin QAEntry | Cognee `/remember/entry` 已可用 |
| Plugin TraceEntry | Cognee session trace 可用 |
| explicit skill | Cognee `/memory/curated` |
| checkpoint skill | Cognee `/memory/curated` + plugin 已写 session/trace |
| improve promotion | Cognee `MemoryPromotionPipeline` |

## 12. 风险与约束

- 不要把每个 turn 当长期记忆。
- 不要让 plugin 做复杂语义判断。
- 不要让长期 graph 吃原始运行日志。
- 不要在第一阶段使用 Cognee `SkillRunEntry`。
- entry 写入失败时不要静默 fallback 到 permanent `/remember`。
- 长期记忆必须由 skills 生成 curated candidate，并由 Cognee 核心治理。

