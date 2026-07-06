# Cognee Memory 接入与改造适配方案索引

本方案已拆分为两个可分别交付的文档：

- [Cognee 核心改造需求](./cognee-core-memory-requirements.md)
- [Cognee Plugin 改造需求](./cognee-plugin-memory-requirements.md)

两个文档面向不同开发人员，但不能割裂推进。双方必须共享同一套命名规则、API 契约和 memory 分层模型。

## 共享背景

`gru_fs` 不是普通聊天应用，而是 agent runtime。它包含用户对话、模型调用、工具调用、skill 加载与执行、任务阶段推进、错误定位、总结沉淀等完整执行链路。

Cognee Memory 接入目标不是保存聊天记录，而是为 agent 提供跨 turn、跨任务、跨工具链路的外部状态层。

核心目标：

- 记录 agent runtime 的短期执行账本。
- 支持当前 session/task 的上下文召回。
- 支持用户明确要求的长期记忆。
- 支持任务边界上的阶段性长期记忆沉淀。
- 避免每 turn 直接写永久 graph 导致节点膨胀和召回噪声。

## 总体分工

| 模块 | 职责 |
|---|---|
| `cognee-plugin` | 自动采集 turn/session 级事件，写入 Cognee entry；负责可选 recall 注入 |
| `gru memory skills` | 处理 explicit remember 和 checkpoint memory，生成 curated long-term memory |
| Cognee | 接收 entry、召回 session/trace/graph、接收 curated memory、执行 dedupe/merge/graph persist |
| `gru_fs runtime` | 提供 hook/event 上下文：turn、tool call、task boundary、session/task id |

边界原则：

```text
plugin 做事件管道；
skills 做语义判断；
Cognee 做记忆存储、召回、治理和图谱化。
```

## Memory 分层模型

| 层级 | 内容 | 写入方式 | 是否直接进 graph |
|---|---|---|---|
| Session QA | 用户问题、助手回答 | `/api/v1/remember/entry` + `QAEntry` | 否 |
| Trace | 工具调用、agent step、gru skill 执行摘要 | `/api/v1/remember/entry` + `TraceEntry` | 否 |
| Feedback | 用户纠错、评价 | `/api/v1/remember/entry` + `FeedbackEntry` | 否，后续可影响 promotion |
| Curated Long-term Memory | 用户偏好、项目事实、决策、失败经验、任务总结 | 新增 `/api/v1/memory/curated` | 是 |
| Checkpoint Promotion | 从一段 session/trace 中提炼长期候选 | skills 触发，Cognee 执行治理 | 是 |

暂不使用：

```text
SkillRunEntry
Cognee skill registry
Cognee skill improvement
```

原因：`gru_fs skill` 与 Cognee skill 体系尚未打通，第一阶段只把 gru skill 执行视作 `TraceEntry`。

## 统一命名规则

Cognee 核心、plugin、skills 必须使用同一套命名规则：

```text
dataset_name = gru_{user_id}_{agent_id or agent_name}
session_id = {user_id}:{agent_id}:{chat_id or task_id}
```

| 字段 | 语义 |
|---|---|
| `dataset_name` | 长期知识空间。通常按 user + agent 隔离 |
| `session_id` | 当前 chat/task 的短期上下文定位器 |
| `task_id` | 可选。用于 checkpoint/promotion 的任务边界 |
| `turn_id` | 可选。用于 source evidence |
| `trace_id` | 可选。用于 source evidence |

## 联调契约

普通运行：

```text
plugin -> QAEntry / TraceEntry -> Cognee session/trace memory
```

需要历史：

```text
plugin/skill -> recall(session + trace + graph)
```

用户明确记住：

```text
explicit memory skill -> /memory/curated -> Cognee graph
```

任务阶段完成：

```text
checkpoint memory skill -> /memory/curated 或 improve promotion -> Cognee graph
```

双方必须保持一致：

| 信息 | Cognee 核心 | Plugin |
|---|---|---|
| `dataset_name` | 用于 graph dataset 和 curated memory persist | 用于 entry 写入和 recall |
| `session_id` | 用于 session/trace cache 和 recall | 基于 user/agent/chat 生成 |
| `scope` | 控制 recall source | 默认传 `auto` |
| entry schema | `/remember/entry` 校验 | 按 hook 构造 QAEntry/TraceEntry |
| curated schema | `/memory/curated` 校验和 persist | 不直接调用，由 skills 调用 |

## 总体实施顺序

```text
1. Plugin 修正 recall 参数。
2. Plugin after_model_call 改写 QAEntry。
3. Cognee 确认 /remember/entry + recall session/trace 能力。
4. Plugin 接入 after_tool_call -> TraceEntry。
5. Cognee 新增 /memory/curated。
6. explicit memory skill 调用 /memory/curated。
7. checkpoint memory skill 调用 /memory/curated。
8. Cognee 实现 dedupe/merge。
9. Cognee 改造 improve，使其支持 checkpoint batch promotion。
```

| 阶段 | 依赖 |
|---|---|
| Plugin QAEntry | Cognee `/remember/entry` 已可用 |
| Plugin TraceEntry | Cognee session trace 可用 |
| explicit skill | Cognee `/memory/curated` |
| checkpoint skill | Cognee `/memory/curated` + plugin 已写 session/trace |
| improve promotion | Cognee `MemoryPromotionPipeline` |

