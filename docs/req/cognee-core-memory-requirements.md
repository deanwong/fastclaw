# Cognee 核心改造需求

本文档面向 Cognee 核心开发人员，关注 Cognee API、数据模型、长期记忆治理、`improve`/promotion pipeline。

关联文档：

- [Cognee Memory 接入与改造适配方案索引](./cognee-curated-remember-requirements.md)
- [Cognee Plugin 改造需求](./cognee-plugin-memory-requirements.md)

## 1. 目标

Cognee 核心需要提供长期记忆的一等公民能力，使 `gru_fs` memory skills 可以提交已经提炼好的长期记忆候选，并由 Cognee 负责治理：

```text
validate
normalize
scope
source evidence
dedupe
merge
persist graph
return stored/merged/skipped
```

Cognee 已有 `/api/v1/remember/entry` 可继续承担 session/trace 账本写入，无需为 entry 接收重做接口。

## 2. 已有能力与不需要改造部分

以下能力当前可直接复用：

```text
/api/v1/remember/entry
QAEntry
TraceEntry
FeedbackEntry
recall session/trace/graph scope
```

`QAEntry`、`TraceEntry`、`FeedbackEntry` 均为 session-cache-backed，要求 `session_id` 和 `CACHING=true`。

`SkillRunEntry` 是 graph-backed，但本阶段不接入。`gru_fs skill` 与 Cognee skill 体系尚未打通，第一阶段只把 gru skill 执行视作 `TraceEntry`。

## 3. 新增 API：`/api/v1/memory/curated`

新增：

```http
POST /api/v1/memory/curated
```

用途：

```text
接收由 gru memory skills 生成的 curated long-term memory。
```

请求示例：

```json
{
  "dataset_name": "gru_user_agent",
  "session_id": "user:agent:chat",
  "task_id": "task_123",
  "source": {
    "mode": "explicit",
    "turn_ids": ["turn_1"],
    "trace_ids": []
  },
  "memories": [
    {
      "type": "UserPreference",
      "scope": "project:gru_fs",
      "content": "用户希望在 gru_fs 项目中，涉及代码改造时先分析，不要直接实施。",
      "confidence": 1.0,
      "evidence": ["用户明确要求"]
    }
  ]
}
```

响应示例：

```json
{
  "status": "completed",
  "stored": [{"type": "UserPreference", "id": "..."}],
  "merged": [],
  "skipped": []
}
```

## 4. Long-term memory type

第一阶段建议支持：

```text
UserPreference
ProjectFact
DecisionRecord
TaskSummary
FailurePattern
ProcedureLearning
OpenQuestion
```

| 类型 | 用途 |
|---|---|
| `UserPreference` | 用户偏好、交互习惯、长期要求 |
| `ProjectFact` | 项目路径、配置、架构事实、稳定约定 |
| `DecisionRecord` | 已确认的设计决策及理由 |
| `TaskSummary` | 阶段性任务状态、已完成/未完成事项 |
| `FailurePattern` | bug 根因、排障经验、失败模式 |
| `ProcedureLearning` | 工具/流程/验证方式的可复用经验 |
| `OpenQuestion` | 尚未解决但后续需要延续的问题 |

## 5. Curated memory 内部处理流程

`/memory/curated` 内部应执行：

```text
1. validate schema
2. normalize content
3. assign scope
4. attach source evidence
5. dedupe existing graph memories
6. merge or update existing nodes
7. persist curated graph node
8. return stored / merged / skipped
```

推荐返回动作：

```text
stored
merged
duplicate
skipped
failed
```

推荐 skipped reason：

```text
too_transient
low_confidence
duplicate
sensitive_content
invalid_scope
unsupported_type
```

## 6. Dedupe / merge 要求

Cognee 侧需要避免同一偏好、事实、决策被重复写入大量 graph 节点。

建议 dedupe key 由以下信息组合：

```text
memory.type
memory.scope
normalized content
dataset_name
```

merge 规则：

- 同 type + 同 scope + 语义高度相似：更新已有 memory。
- 新 evidence 可追加到已有 memory。
- 新 confidence 更高时可更新 confidence。
- 新 content 与旧 content 冲突时不要静默覆盖，应返回 conflict 或生成新版本。

## 7. Source evidence 要求

长期记忆必须能追溯来源。

至少保留：

```text
dataset_name
session_id
task_id
turn_ids
trace_ids
source.mode = explicit | checkpoint | manual
evidence[]
created_at
updated_at
```

## 8. `improve` 接口定位

`improve` 可以承载 checkpoint batch promotion 的后台能力，但不建议作为唯一 curated memory 写入口。

建议分工：

```text
/api/v1/memory/curated
  接收 skill 已经提炼好的长期记忆候选。

/api/v1/improve
  从已有 session/trace 中做后台治理、promotion、sync graph_context。
```

两者内部可复用同一个 `MemoryPromotionPipeline`：

```text
classify
scope
dedupe
merge
persist
evidence
```

## 9. Cognee 核心实施步骤

### A-Phase 0：确认现有 entry 能力

任务：

- 确认 `CACHING=true` 下 `/remember/entry` 可写 `QAEntry`。
- 确认 `TraceEntry` 可被 session trace 保存。
- 确认 recall 可用 `scope=session|trace|graph`。

验收：

- `QAEntry` 返回 `status=session_stored` 和 `entry_id`。
- `scope=session` 可检索刚写入的 QA。
- `scope=trace` 可检索刚写入的 trace。

### A-Phase 1：新增 `/memory/curated`

任务：

- 新增 API router。
- 定义 request/response schema。
- 支持 `type`、`scope`、`source`、`evidence`、`confidence`。
- 实现基础 graph persist。

验收：

- explicit memory skill 可提交一条 `UserPreference`。
- Cognee 返回 `stored`。
- graph recall 可召回该长期记忆。

### A-Phase 2：实现 dedupe / merge

任务：

- 实现 curated memory semantic dedupe。
- 对同 scope/type 的相似记忆执行 merge/update。
- 保留 source evidence。
- 返回 `stored/merged/skipped`。

验收：

- 同一用户偏好重复写入时更新已有节点，而不是新增多个节点。
- 同一项目事实多次 checkpoint 时能 merge。

### A-Phase 3：实现 MemoryPromotionPipeline

任务：

- 抽象内部 promotion pipeline。
- `/memory/curated` 和 `improve` 复用同一套治理逻辑。
- 支持 checkpoint batch promotion。

验收：

- batch memories 可一次提交。
- 每条 memory 独立返回 stored/merged/skipped。

### A-Phase 4：改造 `improve(session_ids=...)`

任务：

- 避免直接把完整 session Q&A 原文 `add+cognify`。
- 增加 session/trace summarization。
- 增加 candidate extraction。
- 复用 `MemoryPromotionPipeline`。
- sync graph_context 回 session。

验收：

- `improve` 写入的是 curated candidates，而不是原始 session 日志。
- session 后续 recall 可使用同步回来的 graph_context。

## 10. 与 Plugin 侧的联调依赖

Cognee 核心需要与 plugin 侧保持一致：

| 信息 | Cognee 核心 | Plugin |
|---|---|---|
| `dataset_name` | 用于 graph dataset 和 curated memory persist | 用于 entry 写入和 recall |
| `session_id` | 用于 session/trace cache 和 recall | 基于 user/agent/chat 生成 |
| `scope` | 控制 recall source | 默认传 `auto` |
| entry schema | `/remember/entry` 校验 | 按 hook 构造 QAEntry/TraceEntry |
| curated schema | `/memory/curated` 校验和 persist | 不直接调用，由 skills 调用 |

