# Compact / 上下文管理机制完善方案

> 目的：把当前"和模型无关、拍脑袋估算、无用户感知"的 compact 机制，升级为**模型感知的 token 计量 + 可恢复的超限处理 + 可见的用量指示**。
> 结论先行：数据源（`ModelEntry.ContextWindow` 配置 + provider 回传的真实 `Usage.InputTokens`）**都已在手边**，缺的只是把它们接起来、喂回决策、暴露给 UI。本方案分四层递进，A 层是其余各层的地基。

---

## 0. 现状盘点（基于实际代码，不是假设）

### 0.1 Token 计算：与模型无关，且系统性偏低

- 唯一估算函数 `EstimateTokens`（[compaction.go:24](/home/hoodee/fastclaw/internal/agent/compaction.go)）= `字符数 / 4`。只统计 `m.Content` + `ToolCalls[].Function.Arguments/Name`，**漏掉** 多模态 `ContentParts` 文本、`Thinking`、system prompt、tool 定义——这些在真实请求里都算 token。估算**系统性偏低**。
- 触发阈值 `DefaultTokenThreshold = 80000`（[compaction.go:16](/home/hoodee/fastclaw/internal/agent/compaction.go)）是写死常量，**与当前模型无关**。

### 0.2 模型真实 context window 已采集，但完全没用

- `ModelEntry.ContextWindow`（[config.go:377](/home/hoodee/fastclaw/internal/config/config.go)）字段存在，前端 Models 页有默认值 `200000`（[web/src/app/models/page.tsx:93](/home/hoodee/fastclaw/web/src/app/models/page.tsx)）且用户可编辑。
- 但全局 `grep .ContextWindow` 结果为空——**Go 代码里没有任何一处读取它**。
- `ResolvedAgent` 结构（[config.go](/home/hoodee/fastclaw/internal/config/config.go)）也不携带 `ContextWindow`，只有 `Model` / `MaxTokens`。从"配置里的模型 context window"到"agent 运行时"这条链路是**断的**。

### 0.3 真实 token 数拿得到，只是没喂回来

- 每次响应都带 `Usage.InputTokens`（[provider.go:200](/home/hoodee/fastclaw/internal/provider/provider.go)）——这是当前上下文真实成本的 ground truth。
- 它被 `meterTokens`（[loop.go:712](/home/hoodee/fastclaw/internal/agent/loop.go)）写进 `token_usage_daily` 表，**只用于 admin 后台按天计费**，既没回喂 compaction 决策，也没暴露给聊天 UI。

### 0.4 Compact 机制：两个触发点，但都有缺陷

- **自动**：`finishPrepareTurn`（[turn_exec.go:145](/home/hoodee/fastclaw/internal/agent/turn_exec.go)）每个 turn 发送前调 `CompactMessages`，低于阈值早返回。
- **手动**：`/compact` slash（[slash.go:265](/home/hoodee/fastclaw/internal/agent/slash.go)）。未超阈值直接回 "within limits, no compaction needed"——**用户无法强制压缩**。
- `CompactMessages`（[compaction.go:47](/home/hoodee/fastclaw/internal/agent/compaction.go)）两步：① 剪枝（`PruneTurnAge=20` 之前的 tool 结果 >200 字符换成占位符）② 压缩（超阈值时让 LLM 总结旧消息）。压缩摘要 `compressOlderMessages`（[compaction.go:148](/home/hoodee/fastclaw/internal/agent/compaction.go)）只取 `m.Content` 拼文本，丢掉 tool_call 参数 / thinking，且 `prov.Chat(nil, ...)` 传 nil context（无取消 / 无 tracing）。

### 0.5 超限处理：完全没有 human-in-the-loop

- 没有"接近上限"探测，没有"继续 / 压缩"交互。
- 若估算偏低导致真实请求溢出，provider 返回 `APIError`（[provider.go:43](/home/hoodee/fastclaw/internal/provider/provider.go)，如 400 context_length_exceeded），以 `error` 事件抛给 UI（[turn_exec.go:184](/home/hoodee/fastclaw/internal/agent/turn_exec.go)）——**没有捕获该特定错误、没有"压缩后重试"、没有降级提示**。

### 0.6 UX：几乎为零

- 前端**没有任何 context 用量指示**。`done` 事件不带 usage（[useChatStream.ts:439](/home/hoodee/fastclaw/web/src/hooks/useChatStream.ts)）。
- `/status` / `/usage`（[slash.go:284](/home/hoodee/fastclaw/internal/agent/slash.go)）只给纯文本消息数 / 成本，不含 context 占比。
- 自动压缩发生时无任何视觉信号，用户只会突然发现 tool 结果变成 `[Result truncated]`。

---

## 1. 目标

1. **模型感知**：根据当前 agent 所用模型的 `ContextWindow`，计算"已用 / 剩余 / 百分比"。
2. **真实用量优先**：以 provider 回传的真实 `InputTokens` 为准，估算仅作兜底。
3. **超限可恢复**：接近上限软提示；真溢出时自动压缩后重试，而非硬报错。
4. **用户可感知**：Copilot 式圆环常驻顶部，随占比变色；压缩时轻提示。

---

## 2. A 层 — 模型感知的真实 Token 计量（地基）

### 2.1 把 ContextWindow 接到 agent 运行时

链路：`ModelEntry.ContextWindow` →（按 model id 查 Provider.Models）→ `ResolvedAgent.ContextWindow` → `Agent.contextWindow`。

1. `ResolvedAgent` 加 `ContextWindow int` 字段。
2. `MergedAgentConfig`（[config.go:830](/home/hoodee/fastclaw/internal/config/config.go)）解析 `resolved.Model` 后，用 `SplitProviderModel` 拆出 provider+modelId，在对应 `Providers[prov].Models` 里按 `ID` 匹配，取其 `ContextWindow` 填入 `resolved.ContextWindow`。找不到则留 0。
3. `Agent.UpdateConfig`（[agent_config.go:137](/home/hoodee/fastclaw/internal/agent/agent_config.go)）加 `a.contextWindow = rc.ContextWindow`，`Agent` 结构加 `contextWindow int` 字段（[loop.go:513](/home/hoodee/fastclaw/internal/agent/loop.go) 附近的构造处同步）。
4. **兜底常量** `DefaultContextWindow = 200000`：当 `a.contextWindow == 0`（未配置）时用它，保证老 agent / 未填 context window 的模型仍可工作。

### 2.2 以真实 InputTokens 为准

- `Session` 缓存 `lastInputTokens int`（最近一次响应 `Usage.InputTokens`）。在 `meterTokens`（[loop.go:712](/home/hoodee/fastclaw/internal/agent/loop.go)）旁写入（或新增 `sess.SetLastInputTokens`）。这是"上一轮实际送进模型的完整上下文大小"，含 system + history + tools，比 chars/4 精确得多。
- 新增 `func contextUsedTokens(sess, messages) int`：优先返回 `lastInputTokens`；为 0（首轮未响应）时退回 `EstimateTokens`。
- 顺手修 `EstimateTokens`：补计 `ContentParts` 文本 + `Thinking`（system/tools 由真实 InputTokens 覆盖，估算路径可粗略加个固定 overhead）。

### 2.3 统一的用量视图

新增纯函数（放 compaction.go 或新文件 `context_budget.go`）：

```go
type ContextBudget struct {
    Used      int     // 当前已用 token（真实优先）
    Window    int     // 模型 context window（含兜底）
    Percent   float64 // Used / Window
    Threshold int     // 触发压缩的阈值（Window * ratio）
}
func ComputeBudget(used, window int) ContextBudget
```

`window` 为 0 时用 `DefaultContextWindow`。`ratio` 默认 0.8（可配）。

---

## 3. B 层 — 阈值与压缩机制改造

### 3.1 阈值改为模型感知

- `CompactMessages` 签名加 `contextWindow int` 参数（或传入 `ContextBudget`）。触发条件从 `tokens < DefaultTokenThreshold` 改为 `used < budget.Threshold`。
- 两个调用点（[turn_exec.go:145](/home/hoodee/fastclaw/internal/agent/turn_exec.go)、[slash.go:273](/home/hoodee/fastclaw/internal/agent/slash.go)）传入 `a.contextWindow` 和真实 used。
- 效果：200K 模型不再过早压缩（省下大量可用空间）；小窗口模型不再压缩太晚。

### 3.2 /compact 支持强制压缩

- `slashCompact`（[slash.go:265](/home/hoodee/fastclaw/internal/agent/slash.go)）在未超阈值时，改为仍执行"剪枝"（至少 prune 旧 tool 结果），而非直接拒绝；或支持 `/compact force`。回执里带上前后 token 估算。

### 3.3 压缩质量小修（可选，低优先）

- `compressOlderMessages` 传入真实 ctx（用于取消 / tracing），并把 assistant 的 tool_call 摘要纳入总结文本。

---

## 4. C 层 — Human-in-the-loop：超限探测与恢复

### 4.1 软提示：新增 context_status 事件

- 新增 SSE 事件类型 `context_status`（events.go 的类型注释 + 前端 chat-stream.ts 类型）。在每个 turn `done` 前 emit：`{used, window, percent, threshold, compacted?}`。
- 前端据此驱动圆环（见第 5 节）。达到阈值时圆环变色 + 可选一次性 toast「上下文已用 80%」。

### 4.2 交互模式（已定：auto）

**决策（2026-07-05）：默认 `auto` —— 到阈值自动压缩 + 通知，不打断聊天流。** 不做双模式开关（ask 模式暂不实现，避免过度设计；圆环提前可见已给足掌控感，用户如需干预可主动点 Compact / 开新会话）。

- 到阈值：自动执行 `CompactMessages`，聊天流内插一条可折叠轻提示「已压缩上下文 (120→40 条)，可查看日志」（见 5.4）。
- 无需暂停 / 等待用户选择的 pending 状态。

### 4.3 硬溢出恢复

- 在 turn 执行处（[turn_exec.go](/home/hoodee/fastclaw/internal/agent/turn_exec.go) 调 provider 的地方）捕获 `*provider.APIError`，识别 context-overflow 特征（status 400 + body/message 含 `context_length` / `maximum context` / `too many tokens` 等，做一个 `isContextOverflow(err)` 归一化判断）。
- 命中则：强制 `CompactMessages` → 重试一次。仍失败才把 error 抛给 UI，并给出可读提示「上下文超出模型上限，已尝试压缩仍过大，请开新会话或精简附件」。
- 只重试一次，避免死循环。

---

## 5. D 层 — 前端 UX：Copilot 式圆环（不放输入框上方）

### 5.1 落点：顶部 sticky header 右侧

- 聊天页有全局 sticky header，经 `usePageHeader(headerSlot)` 注入（[chat-screen.tsx:584-610](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx)）。当前 `flex justify-between`：左标题，右侧仅一个工作区开关按钮。
- 在工作区开关**左侧**加一个小圆环组件 `<ContextMeter percent used window />`。**完全不占输入框上方**（用户已用上下箭头调历史，见 [chat-screen.tsx:1476](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx)）。

### 5.2 圆环视觉

**决策（2026-07-05）：始终常驻**（即便占比低）——用户随时可见用量，符合 Copilot 习惯。

- SVG 环形进度（`stroke-dasharray`），~20px，中心可留白或显示百分数。
- 配色随占比：`<70%` 静默灰 / `70–85%` 琥珀 / `>85%` 红。低占比时低调、不喧宾夺主。
- Hover / 点击弹 popover：`{used} / {window} tokens ({percent}%)` + 「Compact now」按钮（触发 `/compact force`）+ 「查看压缩日志」链接。

### 5.3 数据来源

- 优先从 `context_status` SSE 事件更新（实时，turn 结束刷新）。
- 前端 model 类型已带 `contextWindow`（[models/page.tsx:93](/home/hoodee/fastclaw/web/src/app/models/page.tsx)），可作 window 兜底显示。

### 5.4 压缩通知

- 收到 `context_status.compacted=true` 时，聊天流内插一条轻量系统提示「已压缩上下文（N→M 条），点击查看日志」，可折叠，不打断阅读。

---

## 6. 落地顺序与任务拆解

**阶段 A（地基，必做）**
1. `ResolvedAgent.ContextWindow` 字段 + `MergedAgentConfig` 按 model id 解析填充 + 兜底常量。
2. `Agent.contextWindow` 字段 + `UpdateConfig` 传递 + 构造处初始化。
3. `Session.lastInputTokens` 缓存 + 在 meterTokens 处写入 + `contextUsedTokens` 取值函数。
4. `ContextBudget` + `ComputeBudget` 纯函数；修 `EstimateTokens` 遗漏项。

**阶段 B（阈值与压缩）**
5. `CompactMessages` 阈值改模型感知；两个调用点传参。
6. `/compact` 支持强制压缩 + 回执带 token 数。

**阶段 C（human-in-the-loop，已定 auto）**
7. 新增 `context_status` SSE 事件（后端 emit + 前端类型/解析）。
8. 硬溢出捕获 + 自动压缩重试一次 + 可读降级提示。
   （ask 模式暂不做——见 4.2 决策。）

**阶段 D（前端体验）**
10. `<ContextMeter>` 圆环组件 + 接入 header slot。
11. Hover popover（用量明细 + Compact now + 日志链接）。
12. 压缩轻提示气泡。

**测试**
13. `ComputeBudget` / `contextUsedTokens` / `isContextOverflow` 单测；阈值触发路径单测；前端圆环渲染快照。

---

## 7. 一句话总结

> 真实用量（`Usage.InputTokens`）和模型上限（`ModelEntry.ContextWindow`）都已在手边，只是没接起来。把它们打通成 `ContextBudget`，让阈值随模型走、让 UI 用一个顶部圆环把占比亮出来、让溢出走"自动压缩重试"而非硬报错——就能同时解决"算不准、压得盲、用户无感、超限即崩"四个问题。
