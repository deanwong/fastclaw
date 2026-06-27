# Turn Progress Activity Indicator Design

## 背景

在 session `s-1782537913138-qvmsw1` 中，用户观察到两个体验问题：

1. 每次工具调用看起来很慢。
2. assistant 消息输出完、开始等待大模型调用工具时，没有 typing dots 或其他活动反馈，页面像卡住。

对 `/home/hoodee/.fastclaw/fastclaw.db` 中的 `session_messages`、`session_events`，以及 `logs/app.log` 的分析显示：

- 工具本身并不慢。前半段 `exec` 多数在 `0.4s - 1.1s` 内完成，`write_file` 失败也只用了 `0.3ms - 7ms`。
- 慢的是工具结果返回后的下一轮模型调用。后半段模型为了生成大尺寸 HTML `write_file` 参数，分别耗时约 `61.6s`、`58.3s`、`53.0s`、`55.4s`。
- 当前前端 dots 条件是 `sending && !streamingMsgId`。当模型先输出一句 assistant 文本、随后长时间生成不可见的 tool-call arguments 时，`streamingMsgId` 已经非空，因此 dots 被隐藏；但此时还没有 `tool_call` 事件，UI 就静止了。

本方案只修“第二类问题”：活动状态和 dots 反馈。大工具参数、非法 JSON、工具参数截断等性能与可靠性问题应另起方案处理。

## 目标

- 用户发送消息后，到 turn 完成前，界面始终有可解释的活动反馈。
- 模型调用期间，即使没有可见 token，也显示“正在思考”。
- 模型准备工具调用期间，尤其是生成大尺寸 tool-call arguments 时，显示“正在准备工具调用”。
- 工具运行期间显示工具状态，而不是等工具结果出来后才更新。
- 工具结果返回后进入下一轮模型调用时，不能出现静默空窗。
- 支持 POST stream 与 `/api/chat/subscribe` 双通道去重，不重复渲染。
- 支持刷新、SSE 重连、切换 session、中断、错误、连续工具失败。

## 非目标

- 不在本方案内解决大尺寸 `write_file` 参数截断。
- 不在本方案内优化 Docker sandbox 冷启动。
- 不在本方案内改工具执行语义。
- 第一版不新增 DB 表。
- 第一版不强制改所有 provider 的 tool-call delta 输出，但会预留协议。

## 当前事件模型的问题

现有事件大多是结果型事件：

- `content_delta`
- `content`
- `tool_call`
- `tool_result`
- `done`
- `error`
- `turn_terminated`
- `subagent_progress`

缺少状态型事件：

- 已进入模型调用，但模型还没产生可见内容。
- 模型正在生成 tool-call arguments。
- 工具已经开始执行，但结果还没回来。
- 工具失败后，系统正在恢复或禁用工具。
- 最终回答正在整理。

因此前端只能用 `sending`、`streamingMsgId` 和已有消息推断状态。这个推断在工具调用场景下不够准确。

## 新事件协议

新增事件类型：`turn_progress`。

它不表示 assistant 文本，不进入 `session_messages`，只表示当前 turn 的可见运行状态。

示例：

```json
{
  "type": "turn_progress",
  "data": {
    "turnId": "38d86e6e-68cb-45e4-8ade-5bd4002f0ae4",
    "iteration": 7,
    "phase": "model_waiting",
    "detail": "model_call_started",
    "toolName": "",
    "toolCallId": "",
    "toolCount": 0,
    "message": "正在思考",
    "ts": "2026-06-27T13:25:51.120+08:00"
  }
}
```

### Phase 枚举

```ts
type TurnProgressPhase =
  | "queued"
  | "model_waiting"
  | "streaming_text"
  | "preparing_tool_call"
  | "tool_running"
  | "tool_completed"
  | "recovering"
  | "finalizing"
  | "done"
  | "error"
  | "cancelled";
```

语义：

| Phase | 含义 |
| --- | --- |
| `queued` | 请求已进入后端，尚未开始模型调用 |
| `model_waiting` | 后端已发起模型请求，正在等待模型产出 |
| `streaming_text` | 模型正在输出可见文本 |
| `preparing_tool_call` | 模型正在准备工具调用，工具尚未开始执行 |
| `tool_running` | 工具已开始执行 |
| `tool_completed` | 工具已完成，通常即将进入下一轮模型调用 |
| `recovering` | 工具失败、参数异常、连续失败等恢复阶段 |
| `finalizing` | 正在整理最终回答或收尾 |
| `done` | turn 正常完成 |
| `error` | turn 出错 |
| `cancelled` | turn 被用户或运行时取消 |

### TypeScript 类型

```ts
export type TurnProgressPhase =
  | "queued"
  | "model_waiting"
  | "streaming_text"
  | "preparing_tool_call"
  | "tool_running"
  | "tool_completed"
  | "recovering"
  | "finalizing"
  | "done"
  | "error"
  | "cancelled";

export interface TurnProgressState {
  turnId?: string;
  iteration?: number;
  phase: TurnProgressPhase;
  detail?: string;
  toolName?: string;
  toolCallId?: string;
  toolCount?: number;
  completedToolCount?: number;
  message?: string;
  ts?: string;
  lastEventAt: number;
}
```

`ChatStreamEvent.type` 增加：

```ts
| "turn_progress"
```

`ChatStreamEvent.data` 增加：

```ts
turnId?: string;
iteration?: number;
phase?: TurnProgressPhase;
detail?: string;
toolName?: string;
toolCallId?: string;
toolCount?: number;
completedToolCount?: number;
ts?: string;
```

## 后端方案

### 1. 定义 progress helper

在 agent 事件层定义：

```go
type TurnProgressPhase string

const (
    TurnProgressQueued            TurnProgressPhase = "queued"
    TurnProgressModelWaiting      TurnProgressPhase = "model_waiting"
    TurnProgressStreamingText     TurnProgressPhase = "streaming_text"
    TurnProgressPreparingToolCall TurnProgressPhase = "preparing_tool_call"
    TurnProgressToolRunning       TurnProgressPhase = "tool_running"
    TurnProgressToolCompleted     TurnProgressPhase = "tool_completed"
    TurnProgressRecovering        TurnProgressPhase = "recovering"
    TurnProgressFinalizing        TurnProgressPhase = "finalizing"
    TurnProgressDone              TurnProgressPhase = "done"
    TurnProgressError             TurnProgressPhase = "error"
    TurnProgressCancelled         TurnProgressPhase = "cancelled"
)

type TurnProgressData struct {
    TurnID             string            `json:"turnId,omitempty"`
    Iteration          int               `json:"iteration,omitempty"`
    Phase              TurnProgressPhase `json:"phase"`
    Detail             string            `json:"detail,omitempty"`
    ToolName           string            `json:"toolName,omitempty"`
    ToolCallID         string            `json:"toolCallId,omitempty"`
    ToolCount          int               `json:"toolCount,omitempty"`
    CompletedToolCount int               `json:"completedToolCount,omitempty"`
    Message            string            `json:"message,omitempty"`
    Timestamp          string            `json:"ts,omitempty"`
}
```

提供 helper：

```go
func emitTurnProgress(ctx context.Context, phase TurnProgressPhase, data TurnProgressData) {
    data.Phase = phase
    if data.Timestamp == "" {
        data.Timestamp = time.Now().Format(time.RFC3339Nano)
    }
    emitEvent(ctx, ChatEvent{
        Type: "turn_progress",
        Data: data,
    })
}
```

### 2. 模型调用前后发状态

在每轮 ReAct 模型调用前发：

```go
emitTurnProgress(ctx, TurnProgressModelWaiting, TurnProgressData{
    TurnID: turnID,
    Iteration: i + 1,
    Detail: "model_call_started",
    Message: "正在思考",
})
```

模型返回后：

```go
if err != nil {
    emitTurnProgress(ctx, TurnProgressError, TurnProgressData{
        TurnID: turnID,
        Iteration: i + 1,
        Detail: "model_call_failed",
        Message: "模型调用失败",
    })
} else if resp.HasToolCalls() {
    emitTurnProgress(ctx, TurnProgressPreparingToolCall, TurnProgressData{
        TurnID: turnID,
        Iteration: i + 1,
        Detail: "model_returned_tool_calls",
        ToolCount: len(resp.ToolCalls),
        Message: "正在准备工具调用",
    })
} else {
    emitTurnProgress(ctx, TurnProgressFinalizing, TurnProgressData{
        TurnID: turnID,
        Iteration: i + 1,
        Detail: "model_returned_final_content",
        Message: "正在整理回复",
    })
}
```

### 3. 工具执行前后发状态

工具执行前：

```go
emitTurnProgress(ctx, TurnProgressToolRunning, TurnProgressData{
    TurnID: turnID,
    Iteration: i + 1,
    ToolName: tc.Function.Name,
    ToolCallID: tc.ID,
    ToolCount: len(resp.ToolCalls),
    Message: "正在运行工具",
})
```

工具完成后：

```go
emitTurnProgress(ctx, TurnProgressToolCompleted, TurnProgressData{
    TurnID: turnID,
    Iteration: i + 1,
    ToolName: result.Name,
    ToolCallID: result.ID,
    Message: "工具已完成",
})
```

并发工具时建议：

- 工具批次开始时发一次 aggregate `tool_running`。
- 单个工具完成时更新 `completedToolCount`。
- 全部完成后发 `tool_completed`。

### 4. 连续失败和工具禁用

当触发连续失败、禁用工具逻辑时发：

```go
emitTurnProgress(ctx, TurnProgressRecovering, TurnProgressData{
    TurnID: turnID,
    Iteration: i + 1,
    Detail: "tools_disabled_after_failed_rounds",
    Message: "工具连续失败，正在改用直接回答",
})
```

进入最后一轮模型调用前发：

```go
emitTurnProgress(ctx, TurnProgressFinalizing, TurnProgressData{
    TurnID: turnID,
    Iteration: i + 1,
    Message: "正在整理最终回答",
})
```

### 5. Provider tool-call delta

第一阶段可以不做，但完整方案应实现。

扩展 provider stream chunk：

```go
type ToolCallDelta struct {
    Index          int
    ID             string
    Name           string
    ArgumentsDelta string
}

type StreamChunk struct {
    Content       string
    Thinking      string
    ToolCallDelta *ToolCallDelta
    Done          bool
    // existing fields...
}
```

当 OpenAI compatible provider 收到 `delta.tool_calls` 时，填充 `ToolCallDelta`。

`streamChatToResponse` 首次看到 tool-call delta 时：

```go
if chunk.ToolCallDelta != nil && !sawToolCallDelta {
    sawToolCallDelta = true
    emitTurnProgress(ctx, TurnProgressPreparingToolCall, TurnProgressData{
        TurnID: turnID,
        Iteration: iteration,
        ToolName: chunk.ToolCallDelta.Name,
        ToolCallID: chunk.ToolCallDelta.ID,
        Detail: "tool_call_delta_started",
        Message: "正在准备工具调用",
    })
}
```

这是解决本 session 里“模型生成 20KB 工具参数期间 UI 静止”的关键。

### 6. Heartbeat fallback

对于暂时不能暴露 tool-call delta 的 provider，模型调用期间发 live heartbeat：

```go
progressDone := make(chan struct{})
go func() {
    ticker := time.NewTicker(2 * time.Second)
    defer ticker.Stop()
    for {
        select {
        case <-progressDone:
            return
        case <-ticker.C:
            emitTurnProgress(ctx, TurnProgressModelWaiting, TurnProgressData{
                TurnID: turnID,
                Iteration: iteration,
                Detail: "model_call_heartbeat",
                Message: "仍在思考",
            })
        }
    }
}()

resp, err := a.streamChatToResponse(...)
close(progressDone)
```

heartbeat 不应持久化，只用于当前 live UI。

### 7. Done / Error / Cancel 清理

正常完成：

```go
emitTurnProgress(ctx, TurnProgressDone, TurnProgressData{TurnID: turnID})
emitEvent(ctx, ChatEvent{Type: "done"})
```

错误：

```go
emitTurnProgress(ctx, TurnProgressError, TurnProgressData{
    TurnID: turnID,
    Message: "处理失败",
})
emitEvent(ctx, ChatEvent{Type: "error", Data: ...})
emitEvent(ctx, ChatEvent{Type: "done"})
```

取消：

```go
emitTurnProgress(ctx, TurnProgressCancelled, TurnProgressData{
    TurnID: turnID,
    Message: "已停止",
})
emitEvent(ctx, ChatEvent{Type: "turn_terminated", Data: ...})
emitEvent(ctx, ChatEvent{Type: "done"})
```

## 持久化策略

不要持久化高频 token 和 heartbeat。

建议：

- `content_delta` 不持久化，保持现状。
- `turn_progress` 阶段切换事件持久化。
- `turn_progress` heartbeat 不持久化，或使用独立 event type `turn_progress_heartbeat` 并不持久化。

简化规则：

```go
persist := evt.Type != "content_delta" && evt.Type != "turn_progress_heartbeat"
```

如果仍使用统一 `turn_progress`，则根据 `detail == "model_call_heartbeat"` 跳过持久化。

## 前端方案

### 1. Store 增加状态

在 `chat-session-store` 的 session state 中增加：

```ts
turnProgress: TurnProgressState | null;
lastContentDeltaAt: number | null;
```

提供方法：

```ts
setTurnProgress(sessionId: string, progress: TurnProgressState | null): void;
clearTurnProgress(sessionId: string): void;
setLastContentDeltaAt(sessionId: string, ts: number): void;
```

### 2. POST stream 处理

在 `ChatScreen` 的 `sendChatStream` switch 中新增：

```ts
case "turn_progress": {
  const phase = evt.data?.phase;
  if (!phase) break;

  if (phase === "done" || phase === "error" || phase === "cancelled") {
    chatSessionStore.patchSession(sid, { turnProgress: null });
  } else {
    chatSessionStore.patchSession(sid, {
      turnProgress: {
        turnId: evt.data?.turnId,
        iteration: evt.data?.iteration,
        phase,
        detail: evt.data?.detail,
        toolName: evt.data?.toolName,
        toolCallId: evt.data?.toolCallId,
        toolCount: evt.data?.toolCount,
        completedToolCount: evt.data?.completedToolCount,
        message: evt.data?.message,
        ts: evt.data?.ts,
        lastEventAt: Date.now(),
      },
    });
  }
  break;
}
```

`content_delta` 时更新：

```ts
chatSessionStore.patchSession(sid, { lastContentDeltaAt: Date.now() });
```

`done/error/cancelled` 时清理：

```ts
chatSessionStore.patchSession(sid, {
  turnProgress: null,
  streamingMsgId: null,
  lastContentDeltaAt: null,
});
```

### 3. Subscribe 处理

`/api/chat/subscribe` handler 也要处理 `turn_progress`。

要求：

- 走 seq dedupe。
- `turn_progress` 事件不能像 `content_delta` 一样丢弃。
- terminal phase 必须清理 session state。

### 4. 替换 dots 判断

当前：

```ts
const showTypingIndicator = sending && !streamingMsgId;
```

替换为显式状态判断：

```ts
function isTerminalPhase(phase?: TurnProgressPhase) {
  return phase === "done" || phase === "error" || phase === "cancelled";
}

function shouldShowActivityIndicator(args: {
  sending: boolean;
  streamingMsgId: string | null;
  turnProgress: TurnProgressState | null;
  lastContentDeltaAt: number | null;
  now: number;
}) {
  const { sending, streamingMsgId, turnProgress, lastContentDeltaAt, now } = args;
  if (!sending) return false;
  if (isTerminalPhase(turnProgress?.phase)) return false;

  const staleStreaming =
    !!streamingMsgId &&
    !!lastContentDeltaAt &&
    now - lastContentDeltaAt > 1500;

  if (!streamingMsgId) return true;
  if (staleStreaming) return true;

  return (
    turnProgress?.phase === "model_waiting" ||
    turnProgress?.phase === "preparing_tool_call" ||
    turnProgress?.phase === "recovering" ||
    turnProgress?.phase === "finalizing"
  );
}
```

### 5. Activity Indicator 组件

提取组件：

```tsx
<TurnActivityIndicator
  sending={sending}
  streamingMsgId={streamingMsgId}
  turnProgress={turnProgress}
  lastContentDeltaAt={lastContentDeltaAt}
/>
```

职责：

- 显示 dots。
- 显示简短状态文案。
- 避免正常流式文本时重复 dots。
- 状态超时未更新时显示 fallback。
- 提供稳定 `aria-label`。

文案映射：

```ts
function progressLabel(p?: TurnProgressState | null): string {
  switch (p?.phase) {
    case "queued":
      return "正在排队";
    case "model_waiting":
      return "正在思考";
    case "preparing_tool_call":
      return p.toolName ? `正在准备 ${p.toolName}` : "正在准备工具调用";
    case "tool_running":
      if (p.toolCount && p.toolCount > 1) return `正在运行 ${p.toolCount} 个工具`;
      return p.toolName ? `正在运行 ${p.toolName}` : "正在运行工具";
    case "tool_completed":
      return "工具已完成，正在继续分析";
    case "recovering":
      return "正在处理工具错误";
    case "finalizing":
      return "正在整理回复";
    default:
      return "正在响应";
  }
}
```

### 6. Stale fallback

如果 `sending=true`，但 10 秒内没有任何 progress 更新：

```ts
const staleProgress =
  sending &&
  turnProgress &&
  Date.now() - turnProgress.lastEventAt > 10000;
```

显示：

```text
仍在处理
```

防止事件丢失时 UI 完全静止。

## UI 表现

推荐将 indicator 放在消息列表 footer，即现有 dots 位置。不同状态下：

| 状态 | UI |
| --- | --- |
| `model_waiting` | dots + “正在思考” |
| `preparing_tool_call` | dots + “正在准备工具调用” 或 “正在准备 write_file” |
| `tool_running` | 工具卡片 running 状态 + footer 可选简短状态 |
| `recovering` | dots + “正在处理工具错误” |
| `finalizing` | dots + “正在整理回复” |
| `streaming_text` | 正常文本流式输出，不重复显示 footer dots |

本 session 修复后的理想体验：

```text
13:25:51 工具结果出现
13:25:51 显示：正在思考...
13:26:xx 显示：正在准备 write_file...
13:26:52 工具卡片出现
13:26:52 工具失败
13:26:52 显示：正在处理工具错误 / 正在思考...
13:27:51 下一次工具卡片出现
13:28:44 显示：工具连续失败，正在整理回复...
13:29:39 最终内容出现，状态清理
```

## 事件序列

### 普通文本回答

```text
turn_progress model_waiting
content_delta...
turn_progress streaming_text
content
turn_progress done
done
```

### 工具调用，无前置文本

```text
turn_progress model_waiting
turn_progress preparing_tool_call
tool_call
turn_progress tool_running
tool_result
turn_progress tool_completed
turn_progress model_waiting
...
turn_progress done
done
```

### 工具调用，有前置文本

```text
turn_progress model_waiting
content_delta "数据齐全了..."
turn_progress preparing_tool_call
tool_call
turn_progress tool_running
tool_result
turn_progress tool_completed
```

### 连续工具失败

```text
tool_result error
turn_progress recovering
turn_progress model_waiting
tool_result error
turn_progress recovering
turn_progress finalizing
content_delta final answer
turn_progress done
done
```

## 测试计划

### 后端单测

- 模型调用前 emit `turn_progress:model_waiting`。
- 有 tool calls 时事件顺序正确：

```text
turn_progress model_waiting
turn_progress preparing_tool_call
tool_call
turn_progress tool_running
tool_result
turn_progress tool_completed
```

- 无 tool calls 时事件顺序正确：

```text
model_waiting
content/content_delta
finalizing
done
```

- 连续工具失败时 emit `recovering` 和 `finalizing`。
- 错误路径 emit `error` 并清理。
- 取消路径 emit `cancelled` 并清理。
- heartbeat 不持久化，phase transition 持久化。

### 前端单测

- `sending=true` 且 `phase=model_waiting` 时显示 dots。
- `streamingMsgId != null` 且最近有 `content_delta` 时不显示 footer dots。
- `streamingMsgId != null` 且 `phase=preparing_tool_call` 时显示 dots。
- `phase=tool_running` 时显示工具运行状态。
- `done/error/cancelled` 清理状态。
- POST stream 和 subscribe 双路收到同一 `turn_progress` 时不重复。
- 切换 session 后旧 session progress 不污染新 session。

### 集成测试

- mock provider：先输出一句文本，30 秒后返回 tool_call。期间应显示“正在准备工具调用”。
- mock provider：完全不输出 content_delta，30 秒后返回文本。期间应显示 dots。
- mock provider：工具结果后下一轮模型等待 30 秒。期间应显示 dots。
- mock provider：连续三次 tool error。期间应显示 recovering/finalizing。
- 浏览器刷新中途重连，不出现永久空白或永久 dots。

## 可观测性

后端日志增加：

```text
turn_progress phase=model_waiting iteration=7 turn_id=...
turn_progress phase=preparing_tool_call tool=write_file
turn_progress phase=tool_running tool=exec count=3
turn_progress phase=tool_completed completed=3 count=3
```

建议指标：

```text
fastclaw.turn.model_waiting.duration
fastclaw.turn.preparing_tool_call.duration
fastclaw.turn.tool_running.duration
fastclaw.turn.silent_gap.max_duration
```

`silent_gap` 定义为最后一个用户可见事件到下一个用户可见事件之间的间隔，用来监控“看起来卡住”的体验。

## 实施顺序

### PR 1：基础协议和后端状态事件

- 新增 `turn_progress` event type。
- 在 ReAct loop 关键点 emit phase transition。
- 模型调用前 emit `model_waiting`。
- 工具调用前后 emit `tool_running/tool_completed`。
- 连续失败 emit `recovering/finalizing`。
- done/error/cancelled 清理。

### PR 2：前端状态机和 Activity Indicator

- `ChatStreamEvent` 增加 `turn_progress`。
- `chat-session-store` 增加 `turnProgress`、`lastContentDeltaAt`。
- POST stream 和 subscribe 都处理 `turn_progress`。
- `ChatMessageList` 使用 `TurnActivityIndicator` 替代 `sending && !streamingMsgId`。
- 增加 stale fallback。

### PR 3：Provider tool-call delta

- 扩展 `provider.StreamChunk`。
- OpenAI compatible provider 暴露 `delta.tool_calls`。
- Anthropic provider 对 tool_use/input_json_delta 做等价暴露。
- 首次 tool-call delta 时 emit `preparing_tool_call`。

### PR 4：Heartbeat 和可观测性

- 模型调用期间发 live heartbeat。
- heartbeat 不持久化。
- 增加日志和指标。
- 增加 silent gap 统计。

## 验收标准

对 `s-1782537913138-qvmsw1` 这类场景，修复后不应再出现：

```text
assistant 说完一句话
页面 50-60 秒没有 dots、没有状态、没有变化
```

应看到：

```text
正在思考...
正在准备工具调用...
正在运行工具...
正在处理工具错误...
正在整理回复...
```

并且：

- 普通流式文本回答不会额外显示重复 dots。
- 工具卡片和 footer 状态不互相冲突。
- done/error/cancelled 后状态必定清理。
- 多 tab 和重连不会重复渲染。
