## 用户

internal/agent/tools/delegate.go internal/agent/subagent.go  分析下这两个代码，整个的subagent或者delegate_task是怎样一个运行机制？

## 助手

我先读这两个文件和相关测试/注册点，梳理 `delegate_task` 从工具调用到 subagent 执行、返回、终止的完整链路。不会改代码，只做机制分析。

补充看完了注册和串行实现：`delegate_task` 被注册在 Agent 构造阶段，工具层用 per-tool mutex 保证多个 `delegate_task` 同轮发出时逐个执行，但不会阻塞其他不同工具。下面给你按运行链路分析。

下面只分析机制，不涉及修改建议。

**一句话概括**

`delegate_task` 的本质不是“派发给另一个长期存在的 Agent”，而是在当前 `Agent` 内部启动一个临时、私有、无会话持久化的 ReAct 子循环。父 agent 把它当成一个普通 tool call，子 agent 自己用同一个 provider、model、registry、sandbox/workspace 上下文跑若干轮工具调用，最后把最终文本作为 `delegate_task` 的 tool result 返回给父 agent。

相关入口：

- [delegate.go](/home/hoodee/fastclaw/internal/agent/tools/delegate.go:9)：定义 `delegate_task` 工具和 `SubagentRunner` 接口。
- [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:25)：`Agent.RunSubagent` 和实际子循环。
- [loop.go](/home/hoodee/fastclaw/internal/agent/loop.go:472)：Agent 构造时注册 `delegate_task`。
- [registry.go](/home/hoodee/fastclaw/internal/agent/tools/registry.go:513)：`RegisterSerial` 保证同名工具串行执行。

**整体调用链**

典型流程是：

```text
用户请求
  ↓
父 Agent.HandleMessage / HandleMessageStream
  ↓
父模型判断任务适合拆分
  ↓
父模型发出 tool_call: delegate_task({ task, expected_output, max_iterations })
  ↓
Agent 主循环执行工具
  ↓
tools.delegate_task handler
  ↓
runner.RunSubagent(ctx, taskPrompt, maxIterations)
  ↓
Agent.RunSubagent
  ↓
Agent.runSubagentLoop
  ↓
子 agent 私有 ReAct loop:
    Chat → tool calls → execute tools → append tool results → Chat ...
  ↓
子 agent 产出最终文本
  ↓
delegate_task 返回 tool_result 给父 agent
  ↓
父 agent 根据一个或多个 subagent 结果综合最终答复给用户
```

**delegate_task 工具层**

[delegate.go](/home/hoodee/fastclaw/internal/agent/tools/delegate.go:9) 放在 `tools` 包里，但它不能直接 import `agent` 包，否则会形成循环依赖。所以它定义了一个很小的接口：

```go
type SubagentRunner interface {
    RunSubagent(ctx context.Context, task string, maxIterations int) (string, error)
}
```

`Agent` 实现这个接口。注册时传入的是当前 agent 自己：

```go
tools.RegisterDelegateTask(registry, ag)
```

这发生在 [loop.go](/home/hoodee/fastclaw/internal/agent/loop.go:472)。

工具参数有三个：

```go
type delegateTaskArgs struct {
    Task           string `json:"task"`
    ExpectedOutput string `json:"expected_output,omitempty"`
    MaxIterations  int    `json:"max_iterations,omitempty"`
}
```

含义是：

- `task`：必须是完整、自包含的子任务描述。子 agent 看不到父 agent 的历史对话。
- `expected_output`：可选，拼到 task 后面，作为明确输出格式。
- `max_iterations`：可选，覆盖子 agent 工具迭代预算；不传则用父 agent 的 `maxToolIterations`，再不行默认 20。

工具 handler 的核心逻辑：

```text
解析 JSON args
检查 task 非空
如果有 expected_output，就拼到 taskPrompt 后面
调用 runner.RunSubagent(ctx, taskPrompt, maxIterations)
返回子 agent 输出
```

如果 `RunSubagent` 返回 error，`delegate_task` 会返回类似：

```text
[subagent failed: ...]
```

同时也返回 error。这样父 agent 会把它视为一次工具失败，后续由主 loop 的工具失败处理逻辑接管。

**为什么 delegate_task 是串行的**

`delegate_task` 通过 `RegisterSerial` 注册，而不是普通 `Register`：

```go
r.RegisterSerial("delegate_task", ...)
```

见 [delegate.go](/home/hoodee/fastclaw/internal/agent/tools/delegate.go:41)。

`RegisterSerial` 在 [registry.go](/home/hoodee/fastclaw/internal/agent/tools/registry.go:513) 里实现，本质是给这个工具函数包一层 `sync.Mutex`：

```go
mu := &sync.Mutex{}
wrapped := func(ctx context.Context, args json.RawMessage) (string, error) {
    mu.Lock()
    defer mu.Unlock()
    return fn(ctx, args)
}
```

这意味着：

- 如果父模型同一轮发出 5 个 `delegate_task`，主 loop 仍然会尝试并发执行这些 tool calls。
- 但进入 `delegate_task` 真正函数体时，会被同一个 mutex 排队。
- 所以同一个 agent 上同名 `delegate_task` 实际一次只跑一个。
- 这个锁只限制 `delegate_task` 自己，不会阻塞其他工具，比如 `web_search`。

这么做的原因在注释里说得很明确：多个 subagent 共享父 agent 的单个 sandbox、单个 browser/camoufox daemon。如果并发跑，浏览器状态会互相踩踏，例如 A 打开的页面被 B 导航覆盖，截图和 DOM 快照错乱，结果不可信。

所以当前设计是：牺牲 fan-out 的墙钟时间，换正确性。

**RunSubagent 做了什么**

[Agent.RunSubagent](/home/hoodee/fastclaw/internal/agent/subagent.go:34) 是很薄的一层包装。

它主要做三件事：

1. 注册一个 `defer`，无论成功、失败、panic 恢复路径如何，最后都会发：

```go
ChatEvent{Type: "subagent_progress", Data: {"phase": "done"}}
```

这用于前端清掉“正在委派”的状态。

2. 开 observability span：

```go
observability.SpanSubagentRun
```

并记录 `maxIterations`、agent id 等元数据。

3. 调用真正的：

```go
a.runSubagentLoop(ctx, task, maxIterations)
```

也就是说，真正的机制都在 `runSubagentLoop`。

**runSubagentLoop 的核心模型**

[runSubagentLoop](/home/hoodee/fastclaw/internal/agent/subagent.go:77) 是一个简化版、私有版的 ReAct loop。

它和父 agent 主循环类似：

```text
for i := 0; i < maxIterations; i++ {
    调 provider.Chat(messages, toolDefs)
    如果没有 tool calls：直接返回 resp.Content
    如果有 tool calls：
        append assistant message
        检查重复 tool loop
        execute tools
        append tool results
}
超过迭代上限后：
    再调一次 provider.Chat(..., tools=nil)
    强制最终交付
```

但它和 `HandleMessage` 有几个关键区别：

- 不写 session。
- 不写 `session_messages`。
- 不做 compaction。
- 不跑 `runPostTurn`。
- 不触发普通 hooks。
- 不刷新 skill store。
- 不处理 slash command。
- 不处理 plan mode。
- 中间过程不会作为普通聊天内容展示给用户。
- 它的消息历史只存在一个局部变量 `messages []provider.Message` 里。

所以它是“临时工作线程式 agent”，不是完整会话 agent。

**子 agent 继承了什么**

子 agent 不是完全隔离的。它复用父 agent 的很多运行资源：

- 同一个 `provider`。
- 同一个 `model`。
- 同一个 `maxTokens`。
- 同一个 `temperature`。
- 同一个 `registry`，也就是同一组工具。
- 同一个 `sdkEngine`，用来执行工具。
- 同一个 context builder。
- 同一个 sandbox executor / workspace 作用域，来自父 turn state。
- 同一个 observability tracer。
- 同一个 skills summary，来自父 turn state。

继承发生在这里：

```go
subTurn := a.registry.NewTurnState()
inheritSubagentTurnState(subTurn, tools.TurnStateFromContext(ctx))
ctx = tools.WithTurnState(ctx, subTurn)
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:96)。

`inheritSubagentTurnState` 会复制这些字段：

```go
SessionID
ProjectID
MessageChannel
MessageChatID
GoalSessionKey
ChatterUserID
EnterpriseIdentity
CallerIsAdmin
WorkingDir
Executor
SkillDirs
SkillsSummary
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:295)。

这个设计的效果是：

- 子 agent 可以在同一个 session/project workspace 里读写文件。
- 子 agent 的 exec/file/web 工具能拿到和父 turn 一致的上下文。
- 子 agent 的工具调用不会丢失企业身份、chatter user、sandbox executor 等运行态。
- 但子 agent 不继承父 agent 的对话历史。父 agent 必须把必要上下文写进 `task`。

**子 agent 的系统提示词**

子 agent 的 system prompt 是：

```go
a.ctxBuilder.
    WithWorkspace(subTurn.WorkingDir).
    WithSkillsSummary(subTurn.SkillsSummary).
    BuildSystemPrompt() + subagentSystemSuffix()
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:100)。

也就是说，它先拿正常 agent 的系统提示词，再追加 `subagentSystemSuffix()`。

后缀的核心约束是：

- 你是 parent agent 通过 `delegate_task` 调起的 sub-agent。
- 你的回复会作为 tool result 被父 agent 消费，不是直接给人类看。
- 只输出任务要求的 deliverable。
- 不要寒暄，不要 preamble，不要问后续问题。
- 如果有指定格式，严格按格式输出。
- 不能完成时，输出简短说明和部分结果。
- 你有父 agent 的工具集，但没有 `delegate_task`。
- 你看不到父 agent 的历史对话，所有上下文都在当前 user message。

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:318)。

这个后缀很重要。否则子 agent 可能输出“当然，我可以帮你……”这种聊天式内容，父 agent 再拼最终结果时会很脏。

**子 agent 为什么不能嵌套委派**

`runSubagentLoop` 会从工具定义中过滤掉 `delegate_task`：

```go
for _, t := range a.registry.Definitions() {
    if t.Function.Name == "delegate_task" {
        continue
    }
    toolDefs = append(toolDefs, t)
}
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:110)。

所以子 agent 不能再创建孙 agent。

这是一个明确的 v1 限制，主要避免：

- 无限递归委派。
- 指数级预算消耗。
- 多层 subagent 对同一 sandbox/browser 的状态踩踏。
- 父 agent 无法理解中间失败发生在哪一层。

当前模型是单层 fan-out：

```text
parent
  ├─ delegate_task A
  ├─ delegate_task B
  └─ delegate_task C
```

而不是：

```text
parent
  └─ subagent
       └─ subagent
            └─ subagent
```

**子 agent 的迭代预算**

预算来源：

```go
if maxIterations <= 0 {
    maxIterations = a.maxToolIterations
}
if maxIterations <= 0 {
    maxIterations = 20
}
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:84)。

所以优先级是：

1. `delegate_task.max_iterations`
2. 当前 agent 配置的 `maxToolIterations`
3. 默认 20

此外还有墙钟时间限制：

```go
const subagentDefaultTimeout = 15 * time.Minute
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:23)。

每个 subagent 都会用：

```go
context.WithTimeout(ctx, subagentDefaultTimeout)
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:93)。

这意味着：

- 即使 `max_iterations` 设置很大，也可能先撞 15 分钟超时。
- 父 context 取消会传递给子 agent。
- 子 agent 自己也有 15 分钟上限，避免一个委派任务拖死整个父 turn。

**子 agent 每轮怎么跑**

每一轮做这些事：

1. 记录日志：

```go
logx.Info(ctx, "subagent iteration", ...)
```

2. 开 `subagent.iteration` span。

3. 发前端进度事件：

```go
subagent_progress {
  iteration: i+1,
  max: maxIterations,
  phase: "thinking"
}
```

4. 调 LLM：

```go
resp, err := a.provider.Chat(iterCtx, llmMsgs, callTools, a.model, a.maxTokens, a.temperature)
```

5. 如果 LLM 没有 tool calls，说明子任务完成，直接返回：

```go
return resp.Content, nil
```

6. 如果有 tool calls，把 assistant 消息追加到私有 `messages`。

7. 检查重复工具循环。

8. 发运行工具的进度事件：

```go
subagent_progress {
  iteration,
  max,
  phase: "running",
  tools: [...]
}
```

9. 执行工具：

```go
a.engine.executeToolsConcurrently(ctx, a.registry, resp.ToolCalls, subTurn.WorkingDir, ...)
```

10. 把每个工具结果追加成 `provider.Message{Role: "tool"}`。

11. 进入下一轮。

这里的工具执行仍然是并发的，但因为 `delegate_task` 自身被过滤掉了，子 agent 内不会再发 `delegate_task`。其他工具是否安全并发，取决于工具自己的实现。对于注册成 serial 的工具，registry 自己会串行。

**工具失败处理**

子 agent 内有一个“连续失败轮次”机制。

每一轮工具结果都会判断：

```go
isFailedToolResult(r.err, resultContent)
```

如果这一轮所有工具都失败，`allFailedRounds++`。如果连续失败达到 3 轮：

```go
callTools = nil
llmMsgs = append(llmMsgs, system message: stop calling tools and produce deliverable...)
```

也就是告诉模型：别继续调工具了，用已有材料交付，缺口明确标出来。

这和父 loop 的设计一致，避免模型在失败工具上无限试。

**重复工具调用检测**

子 agent 会记录上一个工具调用签名：

```go
type sig struct {
    name string
    hash [32]byte
}
```

签名由：

- tool name
- tool arguments 的 sha256

组成。

如果连续 3 次出现同一个工具名和同一份参数，就认为进入工具循环：

```go
if consecutiveCount >= 3 {
    loopDetected = true
}
```

然后追加一条 system message：

```text
Loop detected: same tool with same arguments 3 times. Stop and produce the deliverable from what you have.
```

并跳出主迭代，进入 forced final delivery。

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:203)。

**达到迭代上限后怎么处理**

如果 `for i := 0; i < maxIterations; i++` 跑完还没自然完成，就进入 forced final delivery：

```go
finalMessages := append(messages, forcedFinalDeliveryNudge(terminationReason, maxIterations))
finalResp, err := a.provider.Chat(ctx, finalMessages, nil, ...)
```

关键点：

- 最后一轮 `tools=nil`。
- 模型不能再调用工具。
- 系统提示要求它基于已有结果产出尽可能完整的 deliverable。
- 如果是 loop detected，提示会说检测到重复工具调用。
- 如果是 iteration cap，提示会说工具迭代用尽。

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:267)。

最后会发 `turn_terminated` 事件：

```go
emitTurnTerminated(ctx, terminationReason, forcedFinalDeliveryTerminationMessage(...), terminationExtra)
```

但从调用方视角，如果 forced final delivery 成功产出文本，`runSubagentLoop` 返回：

```go
return finalResp.Content, nil
```

也就是说“达到上限”本身不一定是 error。它可以是一个带终止事件的正常返回。

**哪些情况会返回 error**

`runSubagentLoop` 非 nil error 通常是基础设施或 LLM 调用失败，不是普通任务没做完。

主要包括：

1. 没有 provider：

```go
return "", fmt.Errorf("agent has no provider configured")
```

2. 子 agent 15 分钟超时：

```go
return "", fmt.Errorf("subagent ran out of its 15m0s wall-time budget...")
```

3. 某轮 `provider.Chat` 返回普通错误：

```go
return "", fmt.Errorf("subagent chat failed at iteration %d: %w", ...)
```

4. forced final delivery 的最后一次 `provider.Chat` 也失败：

```go
return "", fmt.Errorf("subagent forced final delivery failed: %w", err)
```

如果只是：

- 工具调用若干次失败，但最后模型能总结
- 达到 max iterations 后 forced delivery 成功
- 检测到重复 loop 后 forced delivery 成功

这些都可以返回 `content, nil`。

**前端事件**

subagent 会发两类事件。

第一类是 `subagent_progress`：

```text
phase: thinking
phase: running
phase: final-delivery
phase: done
```

其中 `running` 会带工具名列表：

```json
{
  "iteration": 3,
  "max": 12,
  "phase": "running",
  "tools": ["web_search", "web_fetch"]
}
```

这些事件让 UI 不至于在 `delegate_task` 卡片上看起来冻结。

第二类是 `turn_terminated`：

- provider missing
- subagent timeout
- llm error
- loop detected
- iteration cap

注意，这些事件是在同一个父 turn 的 context 里发出去的。子 agent 没有独立 session，所以它的事件本质上还是父聊天流的一部分。

**父 agent 怎么知道该使用 delegate_task**

这里不仅靠工具描述，还靠系统 prompt 里的 task delegation 指令。

在 [context.go](/home/hoodee/fastclaw/internal/agent/context.go:50) 有 `taskDelegationPrompt`，明确告诉模型：

适合委派的场景：

- 查找 fan-out，例如找 30 个 lead，拆成 3 个 “找 10 个”。
- 多 item 处理，例如总结 8 个文档。
- 长探索之后长综合，先让 subagent 探索，再由 parent 综合。

不适合委派的场景：

- 单次搜索、单次文件编辑、单次计算。
- 需要父 agent 持续对话上下文的任务。
- 最终用户答复本身。最终答复应该由 parent 写，subagent 输出只是原材料。

这个 prompt 还强调：如果是多 chunk 工作，要先规划分解，再发 `delegate_task`。Plan mode 里也会把 `delegate_task` 放进工具目录，避免模型在计划阶段不知道有这个工具。

**delegate_task 和 spawn_subagent 的区别**

代码库里还有一个 [tools/subagent.go](/home/hoodee/fastclaw/internal/agent/tools/subagent.go:11)，里面是 `spawn_subagent`。这和这里的 `delegate_task` 不是同一个机制。

区别大致是：

| 机制 | 实现位置 | 调用对象 | 是否新 Agent 实例 | 是否当前 agent 内私有 loop | 主要用途 |
|---|---|---|---|---|---|
| `delegate_task` | [delegate.go](/home/hoodee/fastclaw/internal/agent/tools/delegate.go:41) + [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:77) | 当前 `Agent.RunSubagent` | 否 | 是 | 同一 agent 内拆分大任务 |
| `spawn_subagent` | [tools/subagent.go](/home/hoodee/fastclaw/internal/agent/tools/subagent.go:23) | `SubAgentSpawner.SpawnSubAgent` | 可能是另一个 agent | 否 | 调用专门 agent |

你问的这两个文件主要是 `delegate_task` 机制，也就是“当前 agent 内部临时子循环”。

**一个具体例子**

用户说：

```text
帮我找 30 家 Austin 的小型保险代理公司，整理联系方式和理由。
```

父 agent 可能先计划：

```text
我会拆成 3 个子任务，每个找 10 家，然后合并去重。
```

然后同一轮或者后续执行时发出多个工具调用：

```json
{
  "task": "Find 10 solo / small insurance agencies in Austin, TX. Exclude national chains...",
  "expected_output": "Markdown table: | name | owner | city | phone | source_url | why_fit |",
  "max_iterations": 12
}
```

```json
{
  "task": "Find another 10 small insurance agencies in Austin suburbs...",
  "expected_output": "Markdown table: | name | owner | city | phone | source_url | why_fit |",
  "max_iterations": 12
}
```

即使模型同轮发出多个 `delegate_task`，registry mutex 会让它们一个接一个跑。

每个 subagent 内部自己搜索、fetch、可能 exec/browser，最后返回一张表。父 agent 的上下文里只看到几个 `delegate_task` 的最终 tool result，而不是每个 subagent 的几十条中间搜索结果。最后父 agent 合并、去重、补说明，给用户最终答案。

**这个机制的设计取舍**

优点：

- 父 agent 上下文更干净。
- 每个子任务有独立 iteration budget。
- 适合 fan-out 工作。
- 子 agent 没有 session 持久化，不污染主会话历史。
- 子 agent 复用父 turn state，能访问同一 workspace/sandbox。
- 通过 `RegisterSerial` 避免多个 subagent 抢同一个 browser/sandbox 状态。
- forced final delivery 能在预算耗尽时尽量产出部分结果。

代价：

- 子 agent 串行执行，多个子任务不会真正并行提速。
- 子 agent 看不到父历史，父模型必须把上下文写全。
- 子 agent 和父 agent 共享 registry/sandbox/executor，隔离不是进程级隔离。
- 子 agent 中间过程不进 session，事后审计主要靠事件、日志、trace，而不是聊天历史。
- 没有嵌套委派，复杂树状任务只能由 parent 一层拆分。
- subagent loop 和主 loop 有相似逻辑，长期看可能存在维护重复。

**我对当前实现的判断**

当前实现是一个“单 agent 内部的 bounded worker loop”设计，而不是多 agent 编排框架。它的目标很明确：让父模型把大任务拆成自包含 chunk，每个 chunk 用独立上下文和预算跑完，最后把压缩后的结果交还父模型综合。

从代码上看，这个机制的关键约束都已经显式落地了：

- 工具注册在 agent 构造后完成，因为要闭包引用当前 `ag`。
- `delegate_task` 是 serial tool，避免共享浏览器状态并发冲突。
- 子 agent 继承 turn state，保证 workspace/sandbox/identity 不丢。
- 子 agent 工具集移除 `delegate_task`，防止嵌套。
- 子 agent 不写 session，避免污染父会话。
- 子 agent 有 max iterations 和 15 分钟 timeout 双重边界。
- 失败、循环、迭代上限都有终止事件和 forced final delivery 路径。

所以如果你要理解它的运行机制，可以把它记成：

```text
delegate_task = 当前 Agent 内部的临时 ReAct 子循环工具
```

它不是“把消息发给另一个 agent”，而是“父 agent 调了一个会自己跑 LLM+tools 循环的高级工具”。

## 用户

但是这种模式的delegate_task，和不用delegate_task有什么区别呢，比如我要搜集中国20家券商信息，拆成delegate和不拆，不是一样吗？

## 助手

不完全一样。表面上看都是“搜集 20 家券商信息”，但 `delegate_task` 改变的是**上下文污染、迭代预算、失败边界、最终综合方式**，不是改变“能不能搜”。

用你的例子：

```text
搜集中国 20 家券商信息，整理：名称、官网、总部城市、客服电话、业务特色、来源链接。
```

不用 `delegate_task` 和用 `delegate_task` 的差别大概是这样。

**不用 delegate_task**

父 agent 自己完成全部工作：

```text
父 agent:
  搜索券商列表
  搜索中信证券
  打开中信证券官网
  提取客服电话
  搜索华泰证券
  打开华泰证券官网
  提取信息
  ...
  搜索第 20 家
  整理表格
  输出最终答案
```

整个过程都发生在父 agent 的一个 ReAct loop 里。

问题是，每一次搜索、网页打开、失败、重试、工具结果都会塞进父 agent 当前上下文。做 20 家券商时，父 agent 的上下文里可能堆满：

- 搜索结果页摘要
- 官网 HTML 片段
- 无关页面
- 失败的 fetch
- 重试结果
- 每家公司若干条工具结果
- 中间推理路径
- 可能重复的信息

最后它还要在这个很脏的上下文里综合最终表格。

这类任务容易出现几个问题：

1. **工具迭代预算被探索耗尽**

假设 `maxToolIterations = 20`。

不用 delegate 时，20 次工具调用很快就没了：

```text
1 次搜索券商列表
20 次分别查公司官网 / 客服 / 来源
若干次失败重试
最后还要综合
```

可能还没查完 20 家就达到 iteration cap。

2. **父上下文被中间结果污染**

最终回答阶段，模型要从大量杂乱工具结果里捞出结构化字段。上下文越脏，越容易：

- 漏行
- 字段串错
- 把 A 公司的电话填到 B 公司
- 来源链接混乱
- 被早期错误结果误导
- 忘记用户要求的输出格式

3. **失败粒度太粗**

如果第 13 家券商官网 fetch 失败，父 agent 可能会在同一个大 loop 里继续纠缠这个失败，影响后续 7 家。

4. **最终交付容易被 cap 打断**

它可能在“探索阶段”耗尽预算，最后被迫用不完整上下文强制总结。

**用 delegate_task**

父 agent 先拆任务，比如：

```text
父 agent:
  delegate_task A: 搜集 1-5 家券商，按固定字段输出表格
  delegate_task B: 搜集 6-10 家券商，按固定字段输出表格
  delegate_task C: 搜集 11-15 家券商，按固定字段输出表格
  delegate_task D: 搜集 16-20 家券商，按固定字段输出表格
  合并四个结果
  去重、统一字段、补缺口说明
  输出最终答案
```

每个 subagent 都有自己的私有上下文和自己的工具迭代预算。

区别是：父 agent 最后看到的不是 20 家公司所有搜索过程，而是 4 个已经整理过的子结果。

例如父上下文里最后可能只有：

```text
delegate_task A result:
| 公司 | 官网 | 总部 | 客服 | 特色 | 来源 |
| 中信证券 | ... |
| 国泰海通 | ... |
...

delegate_task B result:
| 公司 | 官网 | 总部 | 客服 | 特色 | 来源 |
...
```

这就干净得多。

**核心差别 1：预算不是一样的**

这是最大差别。

不用 delegate：

```text
父 agent 只有 1 份 iteration budget
```

比如最多 20 轮工具调用。

用 delegate：

```text
父 agent 有自己的 budget
每个 subagent 又有自己的 budget
```

假设拆成 4 个 delegate，每个 `max_iterations = 8`：

```text
父 agent:
  4 次 delegate_task 调用
  1-2 次最终整理

subagent A:
  最多 8 次工具迭代

subagent B:
  最多 8 次工具迭代

subagent C:
  最多 8 次工具迭代

subagent D:
  最多 8 次工具迭代
```

总探索能力变成接近：

```text
父 agent 少量调用 + 4 × 8 子任务迭代
```

而不是所有事情挤在父 agent 的 20 次里。

当然，代码里 `delegate_task` 是串行跑的，所以这不是并行加速。它提升的是**可完成度和上下文质量**，不是墙钟时间。

**核心差别 2：父上下文更干净**

不用 delegate 时，父 agent 最终综合时看到的是原始工具泥沙：

```text
搜索结果 A
搜索结果 B
官网 HTML A
fetch 失败
重试
网页片段
另一家公司网页片段
工具错误
...
```

用 delegate 时，父 agent 最终综合时看到的是子 agent 已经压缩过的结果：

```text
子任务 A：5 家券商的结构化表格
子任务 B：5 家券商的结构化表格
子任务 C：5 家券商的结构化表格
子任务 D：5 家券商的结构化表格
```

这对长表格任务非常重要。模型最容易出错的地方不是“搜不到”，而是在最后综合时被大量上下文干扰。

`delegate_task` 的实际价值有点像 MapReduce：

```text
Map 阶段：多个 subagent 分别查一小批公司，输出统一格式
Reduce 阶段：parent 合并、去重、统一口径、最终答复
```

**核心差别 3：失败被隔离**

不用 delegate：

```text
查第 8 家失败 → 父 agent 自己处理 → 可能反复重试 → 影响整个任务预算
```

用 delegate：

```text
subagent B 负责第 6-10 家
其中第 8 家失败
subagent B 输出：
  第 6、7、9、10 家完整
  第 8 家客服电话未找到，来源如下
父 agent 继续合并其他 subagent 结果
```

失败局限在一个 chunk 里，父 agent 最后可以统一标注缺口。

这对“搜集信息”类任务很关键，因为真实网页经常有：

- 官网打不开
- 页面反爬
- 搜索结果不稳定
- 字段不存在
- 来源互相矛盾
- fetch 到错误页面

delegate 后，失败不会轻易拖垮全局。

**核心差别 4：子任务输出可以强制结构化**

`delegate_task` 有 `expected_output` 参数。

父 agent 可以要求每个子任务都输出同样 schema：

```text
expected_output:
Markdown table with columns:
| 公司名称 | 官网 | 总部城市 | 客服电话 | 业务特色 | 来源链接 | 备注 |
No preamble. One row per company.
If a field is not found, write "未找到" and include the source searched.
```

这样父 agent 合并时很轻松。

不用 delegate 时，父 agent 要在一个大上下文里同时探索和维持输出格式，难度更高。

**核心差别 5：delegate 不等于更快**

这是你直觉里容易混淆的点。

在当前代码里，`delegate_task` 是 serial 的：

```text
delegate A 跑完
delegate B 再跑
delegate C 再跑
delegate D 再跑
```

所以它一般不会比不拆更快，甚至可能更慢，因为每个 subagent 都要额外调用 LLM。

它解决的不是速度，而是：

- 大任务不容易撞父 loop iteration cap。
- 父上下文不会被大量原始工具结果污染。
- 最终表格更稳定。
- 每个 chunk 失败可控。
- 子任务可以各自 forced final delivery，产出部分结果。

如果任务很小，delegate 反而是浪费。

**中国 20 家券商这个例子怎么判断**

如果只是要一个通用列表，例如：

```text
列出中国 20 家知名券商，给我名称和官网。
```

不需要 delegate。父 agent 直接搜一次或几次就够了。

如果要求变成：

```text
搜集中国 20 家券商，字段包括：
公司名称、官网、总部城市、客服电话、是否上市、主要业务特色、近年投行业务排名、财富管理规模线索、来源链接。
每个字段要尽量有来源。
```

这就适合 delegate。

因为每家公司可能要多次搜索和交叉验证。20 家乘以多个字段，很容易把父上下文和工具预算打爆。

**一个更具体的对比**

假设每 5 家券商平均需要：

- 1 次搜索确定公司/官网
- 5 次 fetch 官网或资料页
- 2 次补客服电话/总部信息
- 1 次整理校验

也就是每 5 家约 8 次工具相关迭代。

20 家就是约 32 次以上。

如果父 agent `maxToolIterations = 20`，不用 delegate 很可能查不完。

用 delegate 可以拆成：

```text
delegate_task A:
  中信证券、华泰证券、国泰海通、招商证券、广发证券

delegate_task B:
  中国银河、申万宏源、中金公司、中信建投、国信证券

delegate_task C:
  东方证券、光大证券、方正证券、兴业证券、浙商证券

delegate_task D:
  财通证券、长江证券、东吴证券、国元证券、南京证券
```

每个 subagent 8-12 iterations。

父 agent 最后只做：

```text
合并四张表
检查重复
统一公司简称/全称
输出最终 20 行
标注未找到字段
```

这就是 delegate 的实际价值。

**什么时候不要用 delegate_task**

这些情况不值得拆：

1. **任务很短**

```text
查一下中信证券客服电话。
```

直接查。

2. **需要强连续推理**

比如用户和父 agent 已经讨论了很多上下文，子任务高度依赖这些上下文。如果要传给 subagent 的 task 会变得很长，还不如父 agent 自己做。

3. **需要共享浏览器状态**

比如登录某个后台后连续操作多个页面。因为 subagent 串行且共享 sandbox/browser，虽然不会并发踩踏，但任务边界会变得不清晰。

4. **最终答案本身**

不要让 subagent 写最终用户回复。subagent 的输出应该是原材料，最终整合应该由父 agent 完成。

5. **纯速度诉求**

当前 `delegate_task` 串行，不是并行搜索加速器。想要真正并行，需要不同执行资源、独立 sandbox/browser、独立 registry 或 worker pool，那是另一种架构。

**什么时候应该用 delegate_task**

适合这些模式：

1. **大量同构条目**

```text
找 20 家券商
找 50 个销售线索
总结 10 篇文章
分析 8 个竞品
```

2. **每个条目都要多步查证**

不是只列名字，而是每项要官网、电话、来源、分类、备注。

3. **输出可以分块合并**

每个 subagent 输出同一张 schema 的表格，父 agent 合并。

4. **中间工具结果很长**

网页抓取、搜索结果、PDF、浏览器 snapshot 很容易污染上下文。

5. **用户能接受更长时间，换更完整结果**

因为 subagent 串行，质量/完整性优先于速度。

**你这个问题的准确答案**

你说“拆成 delegate 和不拆，不是一样吗？”

从最终目标看是一样的：都是得到 20 家券商信息。

但从执行机制看不一样：

```text
不用 delegate:
  一个 agent 用一份上下文、一份工具预算，直接查完 20 家。

用 delegate:
  父 agent 做任务规划和最终综合；
  多个临时 subagent 各自用独立上下文和独立预算查一部分；
  父 agent 只接收压缩后的子结果。
```

所以差别不是“搜索能力”，而是**任务组织方式**。

如果任务规模小，delegate 是多余的。

如果任务规模大、字段多、来源多、容易失败，delegate 能显著降低父 agent 被中间结果拖垮的概率。当前实现里它更像“串行 MapReduce 子任务执行器”，不是“并行多 agent 加速器”。

## 用户

那能否将delegate改造成并行执行，尤其是对于只读的任务来说，这样岂不是可以提升整体效率

## 助手

可以，但不能简单把 `RegisterSerial` 换成普通 `Register`。我会先按当前实现的共享资源边界分析：哪些读任务可以并行，哪些“看起来只读”但实际会共享状态。

有两个路径名我刚才按猜测读错了，实际 `TurnState` 在 `registry.go`，工具执行桥在 `sdkbridge.go`。我补读这两块，主要看并行 subagent 会不会共享可变状态。

可以改，而且“只读任务并行 delegate”确实能提升整体效率。但前提是：**不能直接把现在的 `delegate_task` 从 serial 改成 parallel**。当前实现里 serial 不是偶然限制，而是在保护共享资源，尤其是 sandbox、browser daemon、workspace、registry/tool 状态。

更准确的结论是：

```text
可以做一个 parallel readonly delegate 模式；
不建议把现有 delegate_task 默认改成并行。
```

**为什么不能直接并行现有 delegate_task**

当前 `delegate_task` 是这样注册的：

```go
r.RegisterSerial("delegate_task", ...)
```

见 [delegate.go](/home/hoodee/fastclaw/internal/agent/tools/delegate.go:41)。

`RegisterSerial` 会给这个工具套一个 per-tool mutex，见 [registry.go](/home/hoodee/fastclaw/internal/agent/tools/registry.go:513)。所以同一轮里即使模型发出多个 `delegate_task`，实际也是排队跑。

这个锁保护的是这些共享资源：

1. **同一个 sandbox executor**

在 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:97)，子 agent 会继承父 turn state：

```go
inheritSubagentTurnState(subTurn, tools.TurnStateFromContext(ctx))
```

里面会复制：

```go
dst.Executor = src.Executor
dst.WorkingDir = src.WorkingDir
```

也就是说多个 subagent 如果并行，它们默认共享同一个 sandbox executor 和同一个 working directory。

2. **同一个 browser / camoufox daemon**

注释里已经写得很直白：多个 subagent 并行跑浏览器任务，会互相踩页面状态。A 打开的页面可能被 B 导航覆盖，A 取到的 snapshot 可能是 B 的页面。

3. **同一个 workspace**

即使模型说“只读”，它实际可用的工具里还有 `exec`、`write_file`、`edit_file` 等。只要一个 subagent 写了 `todo.md`、下载了文件、改了缓存，其他 subagent 就可能受到影响。

4. **同一个 tool registry**

`a.registry` 是共享的。虽然很多 tool 只读调用本身可以并发，但 registry 持有很多运行态，比如 shell manager、workspace store、skill env、sandboxRequired 等。不是所有工具都天然线程安全或语义隔离。

5. **同一个 provider 实例**

并行 subagent 意味着同一个 `provider` 会同时跑多个 `Chat`。这在概念上可行，但要确认 provider 实现、限流、重试、usage 统计、成本追踪是否都是并发安全的。

所以如果只是把：

```go
RegisterSerial("delegate_task", ...)
```

改成：

```go
Register("delegate_task", ...)
```

短期看能跑，长期一定会遇到难查的问题：浏览器串页、workspace 互相覆盖、文件状态不一致、provider 限流、trace 混乱。

**但只读 delegate 并行是合理方向**

你的判断是对的：对于“只读信息搜集”类任务，并行 subagent 很有价值。

比如：

```text
搜集中国 20 家券商信息
```

可以拆成：

```text
subagent A: 查 1-5 家
subagent B: 查 6-10 家
subagent C: 查 11-15 家
subagent D: 查 16-20 家
```

如果每个 subagent 只允许：

- `web_search`
- `web_fetch`
- `read_file`
- `list_dir`
- 也许某些只读 MCP tool

那它们没有必要串行等待。尤其是 web search / fetch 是网络 IO 密集型，并行会明显减少墙钟时间。

当前串行模式下：

```text
A 跑 4 分钟
B 跑 4 分钟
C 跑 4 分钟
D 跑 4 分钟
总耗时约 16 分钟
```

并行 readonly 模式下：

```text
A/B/C/D 同时跑
总耗时接近最慢的那个，例如 4-6 分钟
```

这正是适合并行的场景。

**关键问题：必须把“只读”做成系统约束**

不能只靠 prompt 说：

```text
请只读，不要写文件
```

这不够。模型可能仍然调用 `exec`、`write_file`、`edit_file`，或者某个工具表面是读取，内部却有副作用。

所以要做 parallel readonly delegate，应该在代码层 enforce：

```text
readonly subagent 的工具集 = 明确 allowlist
```

例如只允许：

```text
web_search
web_fetch
read_file
list_dir
```

明确禁止：

```text
exec
write_file
edit_file
apply_patch
install_skill
message
delegate_task
spawn_subagent
create_cron_job
TTS / image gen / media tools
任何会写 workspace、发消息、安装东西、改外部系统的工具
```

否则“只读并行”只是口头协议，不是安全机制。

**推荐设计 1：新增一个 parallel readonly 工具**

我更建议新增工具，而不是改变现有 `delegate_task`：

```text
delegate_readonly_task
```

或者：

```text
parallel_research_task
```

它的语义非常明确：

```text
Spawn a read-only sub-agent for independent research. It may use only read-only tools such as web_search/web_fetch/read_file/list_dir. Multiple calls may run concurrently.
```

好处是：

- 保留现有 `delegate_task` 的安全语义。
- 不破坏已有模型行为。
- 模型能根据工具名区分“可写委派”和“只读研究委派”。
- 并行能力只给 readonly 任务开放。

大致结构：

```go
func RegisterDelegateReadonlyTask(r *Registry, runner ReadonlySubagentRunner) {
    r.Register("delegate_readonly_task", ..., func(ctx context.Context, raw json.RawMessage) (string, error) {
        ...
        return runner.RunReadonlySubagent(ctx, taskPrompt, args.MaxIterations)
    })
}
```

注意这里用普通 `Register`，不是 `RegisterSerial`。

然后在 agent 里实现：

```go
RunReadonlySubagent(ctx, task string, maxIterations int) (string, error)
```

内部调用：

```go
runSubagentLoop(ctx, task, maxIterations, subagentOptions{
    ReadOnly: true,
    AllowedTools: map[string]bool{
        "web_search": true,
        "web_fetch": true,
        "read_file": true,
        "list_dir": true,
    },
})
```

**推荐设计 2：给现有 delegate_task 增加模式参数**

也可以在现有参数里加：

```json
{
  "task": "...",
  "expected_output": "...",
  "max_iterations": 8,
  "mode": "readonly_parallel"
}
```

但这个方案会复杂一点，因为当前 `delegate_task` 工具整体是 `RegisterSerial` 注册的。一旦外层工具函数被 serial mutex 包住，即使里面识别到 `readonly_parallel`，也已经被锁住了，还是不能并行。

除非你把 `delegate_task` 改成普通 `Register`，再在 handler 内部根据 mode 选择锁：

```go
if mode == "readonly_parallel" {
    return runReadonly()
}

serialMu.Lock()
defer serialMu.Unlock()
return runNormal()
```

这个也可行，但我觉得不如拆成两个工具清晰。

**推荐架构**

我会偏向这个设计：

```text
delegate_task
  - 默认现有行为
  - 可写
  - 可用 exec / file write / browser
  - 串行
  - 适合复杂子任务

delegate_readonly_task
  - 新增
  - 只读工具 allowlist
  - 并行
  - 适合信息搜集 / 多 URL 抽取 / 多公司调研
```

这样模型可以自然选择：

```text
要查 20 家券商资料 → delegate_readonly_task × 4
要修改 5 个文件 → delegate_task 串行或父 agent 自己做
要打开浏览器操作某个网站 → delegate_task 串行
```

**runSubagentLoop 需要怎么改**

现在的 [runSubagentLoop](/home/hoodee/fastclaw/internal/agent/subagent.go:77) 是固定逻辑：

```go
for _, t := range a.registry.Definitions() {
    if t.Function.Name == "delegate_task" {
        continue
    }
    toolDefs = append(toolDefs, t)
}
```

也就是除了 `delegate_task` 以外，其他工具都给子 agent。

要支持 readonly parallel，应该改成 options：

```go
type subagentOptions struct {
    MaxIterations int
    Timeout       time.Duration
    Mode          string
    AllowedTools  map[string]bool
    DeniedTools   map[string]bool
    ReadOnly      bool
}
```

然后工具过滤变成：

```go
func subagentToolDefs(reg *tools.Registry, opts subagentOptions) []provider.Tool {
    var out []provider.Tool
    for _, t := range reg.Definitions() {
        name := t.Function.Name

        if name == "delegate_task" || name == "delegate_readonly_task" {
            continue
        }

        if opts.AllowedTools != nil && !opts.AllowedTools[name] {
            continue
        }

        if opts.DeniedTools[name] {
            continue
        }

        out = append(out, t)
    }
    return out
}
```

普通 `delegate_task`：

```go
opts.AllowedTools = nil
opts.DeniedTools = {"delegate_task", "delegate_readonly_task"}
opts.Serial = true
```

readonly parallel：

```go
opts.AllowedTools = {
    "web_search": true,
    "web_fetch": true,
    "read_file": true,
    "list_dir": true,
}
opts.Serial = false
opts.ReadOnly = true
```

**还需要限制 exec**

这点很重要。

有些任务“看起来只读”，但模型可能用 `exec` 做：

```bash
curl ...
python scrape.py
```

这从语义上可能只是读网络，但从系统角度不是只读：

- 可能写缓存。
- 可能下载文件。
- 可能调用浏览器。
- 可能启动后台进程。
- 可能访问本地文件。
- 可能改变 workspace。
- 可能和其他 subagent 抢 sandbox。

所以 readonly parallel 模式里，第一版我会直接禁用 `exec`。

如果以后想让 readonly subagent 用 `exec`，需要做更重的隔离：

```text
每个 readonly subagent 分配独立 sandbox executor
每个 subagent 独立 working dir
workspace 只读挂载
禁用后台进程
禁用写路径
禁用浏览器共享 daemon，或每个 subagent 独立 browser profile
```

否则“readonly exec”很难保证真的 readonly。

**只读工具也要分级**

可以把工具分成几类。

安全并行：

```text
web_search
web_fetch
read_file
list_dir
```

大概率安全，但要看 provider 限流：

```text
MCP read-only tools
企业搜索工具
知识库查询
memory_search
```

不建议第一版放开：

```text
exec
browser / camoufox
write_file
edit_file
apply_patch
install_skill
message
create_cron_job
tts
image_gen
任何外部写 API
```

尤其是 browser。即使浏览网页是“读”，共享 browser daemon 也不是并行安全的。

**并发数也要有限制**

不能无限并行。

如果用户说：

```text
查 100 家公司
```

模型可能发 20 个 `delegate_readonly_task`。如果全部并行，容易打爆：

- LLM provider 并发限制
- web_search provider rate limit
- web_fetch provider rate limit
- 出站网络
- trace / event 流
- CPU / memory

所以需要 semaphore：

```go
readonlyDelegateSemaphore chan struct{}
```

或者配置项：

```yaml
agents:
  defaults:
    delegate:
      readonly_parallel:
        enabled: true
        max_concurrency: 4
        timeout: 8m
```

行为：

```text
同一 agent 同一 turn 最多 3-5 个 readonly subagent 并行
超过的排队
```

这个和现在的 serial 不冲突，只是从 `1` 放宽到可配置的 `N`。

**父 loop 是否已经支持多个 tool call 并发**

支持。

主 loop 执行工具调用时会走：

```go
a.engine.executeToolsConcurrently(...)
```

见 [sdkbridge.go](/home/hoodee/fastclaw/internal/agent/sdkbridge.go:250)。

所以如果 `delegate_readonly_task` 是普通 `Register`，父模型同轮发出多个 readonly delegate calls，SDK executor 会并发跑它们。

当前之所以不并行，是因为 `delegate_task` 自己内部被 `RegisterSerial` mutex 卡住。

所以要实现 parallel readonly，不需要重写主 loop 的并发模型，主要是：

1. 新增非 serial readonly delegate 工具。
2. 子 agent 工具 allowlist。
3. 并发 semaphore。
4. provider / tool 线程安全审计。
5. 测试。

**并行 readonly 的执行图**

对于“搜集中国 20 家券商信息”，理想执行图是：

```text
父 agent iteration 1:
  tool calls:
    delegate_readonly_task A: 查 1-5 家
    delegate_readonly_task B: 查 6-10 家
    delegate_readonly_task C: 查 11-15 家
    delegate_readonly_task D: 查 16-20 家

SDK executor:
  A/B/C/D 并发执行

每个 readonly subagent:
  私有 messages
  私有 TurnState
  只读工具集
  web_search / web_fetch
  输出统一表格

父 agent iteration 2:
  收到 A/B/C/D 四个 tool_result
  合并、去重、统一字段、输出最终答案
```

这就是真正能提升效率的地方。

**需要注意：并行 subagent 的结果顺序**

工具结果最终要和 tool call ID 对齐。当前 `executeToolsConcurrently` 已经按 `ToolUseID` 做了映射，避免并发返回顺序错乱：

```go
byID := make(map[string]sdktools.ToolCallResponse, len(responses))
...
results := make([]toolCallResult, len(toolCalls))
```

见 [sdkbridge.go](/home/hoodee/fastclaw/internal/agent/sdkbridge.go:281)。

所以多个 readonly delegate 并行返回，从父 loop 角度不是大问题。

**需要注意：事件流会交错**

并行之后，`subagent_progress` 事件会交错：

```text
A thinking
B thinking
C thinking
A running web_search
B running web_fetch
D thinking
...
```

当前事件里只有：

```json
{
  "iteration": 1,
  "max": 8,
  "phase": "thinking"
}
```

它没有 subagent id / task id。

如果并行，需要加一个标识，否则前端不知道进度属于哪个 subagent。

建议在 `RunSubagent` 开始时生成：

```go
subagentID := uuid.NewString()
```

或者用 tool call ID 传进去。更好的是把 `tool_call_id` 从 delegate handler 透传给 runner，但当前 `ToolFunc` 只拿 `ctx` 和 `args`，未必有 tool call ID。

可以先生成内部 id：

```json
{
  "subagent_id": "sub_abc",
  "label": "券商 1-5",
  "iteration": 2,
  "max": 8,
  "phase": "running",
  "tools": ["web_search"]
}
```

否则 UI 会把多个 subagent 的进度混在一起。

**需要注意：costTracker / usage / trace**

并行 subagent 会同时调用：

```go
a.provider.Chat(...)
```

和：

```go
e.costTracker.AddToolDuration(...)
```

要确认这些对象并发安全。

如果它们内部没有锁，可能有 data race。至少要跑：

```bash
go test -race ./internal/agent/...
```

并补并行 subagent 测试。

另外，subagent 现在没有 `meterTokens`，父 loop 只有父模型调用会计量；子 agent 的 provider.Chat 用量是否被统一统计，要看 provider / costTracker 层。如果现在没计入 admin meter，并行后成本会更明显，最好顺手补上或确认设计上有意不计。

**推荐的最小实现路径**

我会分四步做，不建议一步到位大改。

第一步：抽 options，不改行为。

把：

```go
runSubagentLoop(ctx, task, maxIterations)
```

内部工具过滤抽成可配置，但默认行为保持完全一致。

例如：

```go
func (a *Agent) runSubagentLoop(ctx context.Context, task string, opts subagentOptions) (string, error)
```

然后 `RunSubagent` 还是传默认 options。

这一阶段测试应该完全不变。

第二步：新增 readonly runner。

新增：

```go
type ReadonlySubagentRunner interface {
    RunReadonlySubagent(ctx context.Context, task string, maxIterations int) (string, error)
}
```

或直接复用 `SubagentRunner`，但内部走 readonly options。

第三步：新增工具。

注册：

```go
tools.RegisterDelegateReadonlyTask(registry, ag)
```

不用 `RegisterSerial`，但在 runner 内部用 semaphore 控制并发数。

第四步：补测试。

至少要有这些测试：

- 多个 `delegate_readonly_task` 可以并发进入 runner。
- 普通 `delegate_task` 仍然串行。
- readonly subagent 的 tool definitions 不包含 `exec`、`write_file`、`edit_file`、`delegate_task`。
- readonly subagent 可以使用 `web_search` / `web_fetch`。
- 并行进度事件包含 subagent id。
- `go test -race ./internal/agent/...` 不报 race。

**不建议的做法**

不建议这样改：

```go
// 直接把现有 delegate_task 改成普通注册
r.Register("delegate_task", ...)
```

这会把所有子任务都并行化，包括写文件、exec、browser、安装 skill、外部 API 调用。短期可能看起来变快，实际会制造非确定性 bug。

也不建议只在 prompt 里说：

```text
For read-only tasks, you may run delegate_task in parallel.
```

因为当前代码层仍然 serial；如果去掉 serial 但不限制工具，prompt 又防不住副作用。

**对你这个券商例子的建议**

如果是：

```text
找中国 20 家券商的名称、官网、总部、客服电话、来源链接
```

最适合的是 `delegate_readonly_task` 并行模式，而不是现有 `delegate_task`。

理想拆法：

```text
delegate_readonly_task A:
  查 5 家头部综合券商，输出统一表格

delegate_readonly_task B:
  查 5 家上市券商，输出统一表格

delegate_readonly_task C:
  查 5 家区域型券商，输出统一表格

delegate_readonly_task D:
  查 5 家其他代表性券商，输出统一表格
```

每个子任务只允许 web/search/fetch，最后父 agent 合并去重。

这个会比现在的 serial `delegate_task` 更快，也比父 agent 单独查 20 家更稳。

**最终判断**

可以改，而且值得改。但正确方向不是“让 delegate_task 全量并行”，而是引入两个层次：

```text
delegate_task
  串行
  可写 / 可 exec / 可 browser
  安全优先

delegate_readonly_task
  并行
  只读工具 allowlist
  有 max concurrency
  信息搜集效率优先
```

这样既保留现在复杂任务的安全性，又能让你说的“只读搜集类任务”真正吃到并行收益。

## 用户

如果要实现worktree的机制，应该怎么实现？

## 助手

我先按你前面说的并行 `delegate` 语境来理解：这里的 worktree 机制是给每个 subagent 一个独立工作区，避免并行读写互相踩，同时最后能把结果合并回父 turn。先看一下现有 workspace/sandbox 抽象，避免方案脱离代码结构。

现有代码已经有“物化 workspace”的基础：catalog-backed store 会把某个 agent/project/session 视图 materialize 到本地目录，sandbox pool 也按 `(agent, project, session)` 隔离。worktree 机制最自然的落点，就是在 subagent 运行时派生一个临时 session/workspace scope。

重点已经清楚：现有 sandbox pool 的隔离 key 就是 `(agentID, projectID, sessionID)`，所以 worktree 不一定要从零发明容器隔离；可以通过派生临时 `sessionID` 来复用现有隔离能力。关键是还要定义“fork、读写、merge/discard”的语义。

可以。结合你前面说的“并行 delegate / 只读任务 / 信息搜集效率”，我建议把 worktree 机制分成两层理解：

```text
第一层：执行隔离
每个 subagent 有自己的 working dir / sandbox / session scope，互不踩踏。

第二层：结果合并
subagent 完成后，决定把它产生的文件变化合并回父 workspace，还是直接丢弃。
```

在这个代码库里，最自然的实现不是直接引入 Git worktree，而是做一个**workspace worktree abstraction**。它可以借鉴 Git worktree 的语义，但底层接到现有的 `workspace.Store`、materializer 和 sandbox pool。

**当前代码里的落点**

现有代码已经有几个很适合接 worktree 的基础设施：

1. `workspace.Store` 已经按 `(agentID, projectID, sessionID)` 管理文件。

见 [workspace/workspace.go](/home/hoodee/fastclaw/internal/workspace/workspace.go:27)，以及 catalog-backed adapter [catalog_adapter.go](/home/hoodee/fastclaw/internal/workspace/catalog_adapter.go:15)。

2. `CatalogBackedStore.LocalScopeDir` 已经能把某个 `(agentID, projectID, sessionID)` scope materialize 到本地目录。

见 [catalog_adapter.go](/home/hoodee/fastclaw/internal/workspace/catalog_adapter.go:128)。

3. sandbox pool 的隔离 key 也是 `(agentID, projectID, sessionID)`。

见 [sandbox/executor.go](/home/hoodee/fastclaw/internal/sandbox/executor.go:34)。

4. subagent 当前会继承父 turn state 的 `SessionID`、`ProjectID`、`WorkingDir`、`Executor`。

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:295)。

这意味着现在并行 subagent 最大的问题就是：

```text
多个 subagent 继承了同一个 SessionID / WorkingDir / Executor。
```

所以它们共享同一个 workspace 和 sandbox。

worktree 机制要做的事情就是：**不要让 subagent 继承父 session scope，而是 fork 一个临时 child scope。**

---

**推荐模型**

我建议实现成这个模型：

```text
parent workspace scope:
  agentID = agent-1
  projectID = project-1
  sessionID = sess-main

subagent worktree A:
  agentID = agent-1
  projectID = project-1
  sessionID = sess-main.wt.sub-a

subagent worktree B:
  agentID = agent-1
  projectID = project-1
  sessionID = sess-main.wt.sub-b

subagent worktree C:
  agentID = agent-1
  projectID = project-1
  sessionID = sess-main.wt.sub-c
```

每个 subagent 拿到自己的：

```text
WorkingDir
Executor
workspace.Store scope
sandbox container
```

这样即使它们都运行 `exec`、都写 `/workspace/result.md`，也不会互相覆盖。

---

**核心接口设计**

可以新增一个包内 abstraction，例如：

```go
package workspace

type WorktreeManager interface {
    Fork(ctx context.Context, parent Scope, opts ForkOptions) (*Worktree, error)
    Diff(ctx context.Context, wt *Worktree) (*Diff, error)
    Merge(ctx context.Context, wt *Worktree, opts MergeOptions) (*MergeResult, error)
    Discard(ctx context.Context, wt *Worktree) error
}
```

具体类型：

```go
type Scope struct {
    AgentID   string
    ProjectID string
    SessionID string
}

type ForkOptions struct {
    WorktreeID string
    ReadOnly   bool
    Prefix     string
}

type Worktree struct {
    ID     string
    Parent Scope
    Scope  Scope
    Root   string
    BaseRevision int64
    ReadOnly bool
}

type MergeOptions struct {
    Strategy MergeStrategy
    Prefix   string
}

type MergeStrategy string

const (
    MergeDiscard      MergeStrategy = "discard"
    MergeFastForward  MergeStrategy = "fast_forward"
    MergeOverlay      MergeStrategy = "overlay"
    MergePrefix       MergeStrategy = "prefix"
    MergePatch        MergeStrategy = "patch"
)
```

但第一版可以小很多，不必一开始就做复杂 merge。

---

**第一版最小可行方案**

我建议第一版只做这三个能力：

```text
Fork
Discard
MergePrefix
```

也就是：

1. fork 父 workspace 到子 workspace。
2. subagent 在子 workspace 里随便读写。
3. 结束后默认丢弃。
4. 如果需要保留结果，只把子 workspace 的产物复制回父 workspace 的一个子目录，比如：

```text
delegates/<subagent_id>/...
```

这避免文件冲突，也避免复杂三方 merge。

例如：

```text
parent workspace:
  todo.md
  report.md

subagent A worktree:
  result.md
  sources.json

merge prefix:
  delegates/sub-a/result.md
  delegates/sub-a/sources.json
```

父 agent 最后读这些结果，或者直接依赖 tool result 文本，不一定需要把文件合并回去。

---

**为什么第一版不要做真正的三方 merge**

真正的 Git-style merge 要处理：

```text
base version
parent current version
child version
```

然后判断：

```text
child 新增文件
child 修改文件
child 删除文件
parent 同时修改同一文件
二进制文件冲突
目录/文件冲突
```

这会很快变复杂。

对于 subagent/delegate 的主要需求，真正需要的通常不是“把子 agent 的所有文件修改合并回主 workspace”，而是：

```text
隔离执行环境
拿回最终文本结果
必要时保留 artifact
```

所以第一版用 `MergePrefix` 足够安全：

```text
永远不覆盖父 workspace 现有文件。
```

如果要让 subagent 修改主 workspace 的同一个文件，那就不应该走 readonly parallel worktree，而应该走串行 `delegate_task` 或父 agent 自己改。

---

**Fork 怎么实现**

现在 `workspace.Store` 没有 copy scope 的接口，只有：

```go
Put
Get
Stat
List
Delete
Move
```

所以第一版可以用 `List + Get + Put` 做 fork：

```go
func ForkWorkspace(ctx context.Context, ws workspace.Store, parent Scope, child Scope) error {
    files, err := ws.List(ctx, parent.AgentID, parent.ProjectID, parent.SessionID)
    if err != nil {
        return err
    }

    for _, f := range files {
        rc, err := ws.Get(ctx, parent.AgentID, parent.ProjectID, parent.SessionID, f.Path)
        if err != nil {
            return err
        }

        err = ws.Put(ctx, child.AgentID, child.ProjectID, child.SessionID, f.Path, rc, f.Size, f.ContentType)
        rc.Close()

        if err != nil {
            return err
        }
    }

    return nil
}
```

这个是简单可靠的。

缺点是：大 workspace 会复制很多数据。

但你这个场景是 subagent 工作区，一般 workspace 文件不会特别大。等后续再优化成 catalog 层 copy-on-write。

---

**更好的第二版：catalog-level fork**

现有 catalog 里文件记录大概是：

```text
workspace_files
workspace_blobs
```

一个文件指向一个 blob：

```text
workspace_files.current_blob_id → workspace_blobs.id
```

这非常适合做 copy-on-write fork。

fork 时不需要复制 blob，只需要复制 file records：

```text
parent file:
  scope = sess-main
  logical_path = report.md
  current_blob_id = blob-123

child file:
  scope = sess-main.wt.sub-a
  logical_path = report.md
  current_blob_id = blob-123
```

也就是两个 scope 的同名文件指向同一个 blob。

当 child 后续写文件时，`Put` 会创建新 blob 并更新 child 的 file record。parent 不受影响。

这才是更像 Git worktree / snapshot 的机制。

可以在 `FileService` 增加：

```go
func (s *FileService) ForkScope(ctx context.Context, from ScopeRef, to ScopeRef) error
```

底层 SQL 做：

```sql
INSERT INTO workspace_files (
  id,
  agent_id,
  scope_kind,
  project_id,
  session_id,
  logical_path,
  display_name,
  current_blob_id,
  created_at,
  updated_at,
  deleted_at
)
SELECT
  new_id(),
  agent_id,
  to_scope_kind,
  to_project_id,
  to_session_id,
  logical_path,
  display_name,
  current_blob_id,
  now,
  now,
  NULL
FROM workspace_files
WHERE agent_id = ?
  AND scope_kind = ?
  AND project_id = ?
  AND session_id = ?
  AND deleted_at IS NULL;
```

不过不同数据库生成 UUID 的方式不一样，这个 repo 里如果 store abstraction 不方便 SQL 内生成 UUID，就可以在 Go 里 list records 后批量 insert。

---

**worktree ID 怎么设计**

不要直接用用户可见 session ID。建议生成内部 ID：

```go
func newWorktreeSessionID(parentSessionID string) string {
    return parentSessionID + ".wt." + uuid.NewString()
}
```

例如：

```text
sess_abc.wt.6f2c...
```

或者更短：

```text
sess_abc/__worktrees__/sub_6f2c
```

但注意：当前 `sessionID` 可能会参与 path/key 生成，最好避免 `/`，用简单字符：

```text
sess_abc.wt.sub_6f2c
```

另外要打标记，避免这些 worktree scope 出现在普通 WebChat session 列表里。因为它们不是用户会话，只是临时执行工作区。

可以在 workspace 层维护一个表：

```sql
workspace_worktrees (
  id TEXT PRIMARY KEY,
  agent_id TEXT NOT NULL,
  parent_project_id TEXT,
  parent_session_id TEXT,
  worktree_project_id TEXT,
  worktree_session_id TEXT,
  base_revision INTEGER,
  mode TEXT,
  status TEXT,
  created_at INTEGER,
  expires_at INTEGER
)
```

第一版如果不想加表，也可以只靠 sessionID 命名 + TTL 清理，但有表会更可控。

---

**subagent 如何接入 worktree**

现在的逻辑是：

```go
subTurn := a.registry.NewTurnState()
inheritSubagentTurnState(subTurn, tools.TurnStateFromContext(ctx))
ctx = tools.WithTurnState(ctx, subTurn)
```

见 [subagent.go](/home/hoodee/fastclaw/internal/agent/subagent.go:96)。

worktree 版应该改成：

```go
parentTurn := tools.TurnStateFromContext(ctx)

wt, err := a.worktrees.Fork(ctx, WorktreeForkRequest{
    AgentID: parentAgentID,
    ProjectID: parentTurn.ProjectID,
    SessionID: parentTurn.SessionID,
    Mode: mode,
})
if err != nil {
    return "", err
}

subTurn := a.registry.NewTurnState()
inheritSubagentTurnState(subTurn, parentTurn)

subTurn.SessionID = wt.Scope.SessionID
subTurn.ProjectID = wt.Scope.ProjectID
subTurn.WorkingDir = wt.Root
subTurn.Executor = nil // 很重要，不能复用父 executor

if a.sandboxPool != nil {
    ex, err := a.sandboxPool.Get(ctx, a.name, wt.Scope.ProjectID, wt.Scope.SessionID)
    if err != nil {
        return "", err
    }
    subTurn.Executor = ex
}

ctx = tools.WithTurnState(ctx, subTurn)
```

这里有一个关键点：

```go
subTurn.Executor = nil
```

不能继承父 executor。否则 worktree 的 `SessionID` 改了，但实际 exec 仍然跑在父 sandbox 里，就白做了。

应该让 sandbox pool 按新的 `(agent, project, worktreeSessionID)` 创建独立 executor。

---

**WorkingDir 怎么来**

如果有 `workspaceStore` 且实现了 `LocalScoper`，可以通过：

```go
LocalScopeDir(agentID, projectID, worktreeSessionID)
```

拿到 materialized root。

当前 Agent 已经有类似逻辑：

```go
func (a *Agent) scopeWorkingDir(ctx context.Context, projectID, sessionID string) string
```

见 [loop.go](/home/hoodee/fastclaw/internal/agent/loop.go:280)。

可以复用：

```go
subTurn.WorkingDir = a.scopeWorkingDir(ctx, wt.Scope.ProjectID, wt.Scope.SessionID)
```

但是要注意，`scopeWorkingDir` 里如果 materializer 返回的是只读 snapshot 目录，而工具写入后还要 sync 回 store，要确认写路径会不会写到 materialized cache 上。当前 `exec` host 模式会在执行后 `syncWorkingDirToWorkspaceStore`，sandbox 模式则通过 sandbox snapshot sync。这个路径要测试。

---

**read-only worktree 和 writable worktree**

我建议分两种模式：

```text
readonly worktree:
  给并行信息搜集任务用。
  不允许写工具。
  结束直接 discard。
  不 merge。

writable worktree:
  给需要产出 artifact / 文件修改的子任务用。
  独立 workspace。
  结束后按策略 merge。
```

对于你前面说的“只读任务并行 delegate”，其实最干净的是：

```text
readonly subagent + independent sandbox/worktree + no merge
```

如果它只需要返回文本结果，甚至不必 fork 全量 workspace。只要：

- 给它一个独立 empty temp workspace。
- 允许 `web_search` / `web_fetch`。
- 禁掉 `exec` / write tools。
- 返回最终文本。

这种场景下 worktree 只是为了隔离工具执行，不是为了合并文件。

---

**Merge 策略设计**

可以逐步做。

**策略 1：Discard**

默认策略。subagent 返回文本后，worktree 删除。

适合：

```text
信息搜集
网页摘要
表格片段
只读分析
```

**策略 2：Prefix Merge**

把子 workspace 的文件复制回父 workspace 某个目录：

```text
delegates/<worktree-id>/...
```

适合：

```text
子任务生成了 CSV
子任务下载了 PDF
子任务生成了图片
子任务产出了 JSON source dump
```

永不覆盖父文件，最安全。

**策略 3：Explicit Artifacts Merge**

subagent 主动声明要保留哪些文件：

```json
{
  "artifacts": ["result.csv", "sources.json"]
}
```

父 agent 或工具层只 merge 这些文件。

这比全量 merge 更干净。

**策略 4：Overlay Merge**

子 worktree 文件覆盖父 workspace 同路径文件。

这个风险高，应该只给串行、用户明确授权的场景。

**策略 5：Three-way Merge**

最复杂，后面再考虑。需要 base revision 和冲突检测。

---

**Diff 怎么做**

第一版可以简单比较文件列表和大小/mtime。

更严谨的是基于 blob id 或 sha256。

当前 `workspace_blobs` 里有 `sha256` 字段，catalog 层应该能拿到。理想 diff 结果：

```go
type FileChange struct {
    Path string
    Kind ChangeKind // added, modified, deleted, unchanged
    BaseBlobID string
    ParentBlobID string
    ChildBlobID string
}

type Diff struct {
    Added    []FileChange
    Modified []FileChange
    Deleted  []FileChange
}
```

如果用 `Store` interface 第一版做不到 blob id，那就只能：

```text
List parent
List child
比较 path + size + modtime
必要时 Get 内容算 sha256
```

可以接受，但效率一般。

---

**和 sandbox 的关系**

这是 worktree 机制里最重要的部分。

当前 sandbox pool 的 key 是：

```text
(agentID, projectID, sessionID)
```

所以只要给每个 subagent 不同的 worktree sessionID，就能拿到不同 sandbox：

```go
a.sandboxPool.Get(ctx, a.name, wt.ProjectID, wt.SessionID)
```

这会自然隔离：

- `/workspace`
- browser daemon
- shell background processes
- downloads
- temp files
- skill-generated artifacts

这比只换 `WorkingDir` 更彻底。

如果只换本地目录但继承 `Executor`，sandbox 里的 `/workspace` 还是共享的，不够。

---

**和并行 readonly delegate 的关系**

如果实现 worktree，就可以把并行 delegate 分成两个版本。

**轻量 readonly 并行**

```text
不 fork 父 workspace
创建 empty temp scope
只允许 web_search/web_fetch
不允许 exec/browser/write
结束 discard
```

最快、最简单。

**完整 isolated delegate**

```text
fork 父 workspace 到 worktree scope
创建独立 sandbox
允许更多工具
结束按策略 merge/discard
```

适合更复杂任务。

我建议先做前者，再做后者。

---

**建议的代码改造路径**

**第一步：引入 subagent scope options**

不要一开始改 workspace catalog。先把 `runSubagentLoop` 改成能接受 scope/options。

例如：

```go
type subagentOptions struct {
    MaxIterations int
    Timeout time.Duration
    ToolMode subagentToolMode
    Worktree *SubagentWorktree
}

type SubagentWorktree struct {
    ProjectID string
    SessionID string
    WorkingDir string
    Executor sandbox.Executor
    Cleanup func(context.Context) error
}
```

默认行为保持现状。

**第二步：新增 worktree factory**

在 `Agent` 层做一个私有方法：

```go
func (a *Agent) newSubagentWorktree(ctx context.Context, parent *tools.TurnState, mode WorktreeMode) (*SubagentWorktree, error)
```

它负责：

```text
生成 worktree sessionID
fork workspace store
materialize local dir
bind sandbox executor
返回 cleanup
```

伪代码：

```go
func (a *Agent) newSubagentWorktree(ctx context.Context, parent *tools.TurnState, mode WorktreeMode) (*SubagentWorktree, error) {
    wtSessionID := parent.SessionID + ".wt." + uuid.NewString()
    wtProjectID := parent.ProjectID

    if mode == WorktreeFork && a.workspaceStore != nil {
        if err := copyWorkspaceScope(ctx, a.workspaceStore, a.agentID, parent.ProjectID, parent.SessionID, wtProjectID, wtSessionID); err != nil {
            return nil, err
        }
    }

    workingDir := a.scopeWorkingDir(ctx, wtProjectID, wtSessionID)

    var ex sandbox.Executor
    if a.sandboxPool != nil {
        got, err := a.sandboxPool.Get(ctx, a.name, wtProjectID, wtSessionID)
        if err != nil {
            return nil, err
        }
        ex = got
    }

    return &SubagentWorktree{
        ProjectID: wtProjectID,
        SessionID: wtSessionID,
        WorkingDir: workingDir,
        Executor: ex,
        Cleanup: func(ctx context.Context) error {
            if a.sandboxPool != nil {
                _ = a.sandboxPool.Release(a.name, wtProjectID, wtSessionID)
            }
            return nil
        },
    }, nil
}
```

第一版可以不删除 workspace records，只 release sandbox；后面加 TTL cleaner。

**第三步：subagent 使用 worktree**

在 `runSubagentLoop` 里：

```go
subTurn := a.registry.NewTurnState()
inheritSubagentTurnState(subTurn, parentTurn)

if opts.Worktree != nil {
    subTurn.ProjectID = opts.Worktree.ProjectID
    subTurn.SessionID = opts.Worktree.SessionID
    subTurn.WorkingDir = opts.Worktree.WorkingDir
    subTurn.Executor = opts.Worktree.Executor
}
```

**第四步：新增 parallel readonly delegate**

在 tools 层新增：

```go
RegisterDelegateReadonlyTask
```

它不走 `RegisterSerial`。

Agent 实现：

```go
func (a *Agent) RunReadonlySubagent(ctx context.Context, task string, maxIterations int) (string, error) {
    wt, err := a.newSubagentWorktree(ctx, parentTurn, WorktreeEmpty)
    if err != nil {
        return "", err
    }
    defer wt.Cleanup(ctx)

    return a.runSubagentLoopWithOptions(ctx, task, subagentOptions{
        MaxIterations: maxIterations,
        ToolAllowlist: readonlyTools,
        Worktree: wt,
    })
}
```

第一版 readonly 可以 `WorktreeEmpty`，不 fork 父 workspace。

**第五步：writable delegate 再接 fork/merge**

普通 `delegate_task` 可以继续串行，先不动。

后续如果想让普通 delegate 也拥有 worktree：

```text
delegate_task:
  fork parent workspace
  run serial subagent in isolated worktree
  merge strategy: discard / prefix / explicit artifacts
```

这个可以作为第二阶段。

---

**清理机制**

worktree 会产生临时 scope，必须有清理。

至少需要：

```text
sandboxPool.Release(agent, project, worktreeSession)
```

还需要 workspace catalog 清理：

```text
DeleteScope(agentID, projectID, worktreeSessionID)
```

现在 `workspace.Store` 只有 Delete 单文件，没有 DeleteScope。建议新增：

```go
type ScopedStore interface {
    DeleteScope(ctx context.Context, agentID, projectID, sessionID string) error
}
```

或者在 `FileService` 上加：

```go
DeleteScope(ctx, scope ScopeRef) error
```

如果不想第一版加这个，也要加 TTL cleaner，定期删除 `*.wt.*` session scope，否则临时文件会越积越多。

---

**并发控制**

即使有 worktree，也不要无限并行。

建议配置：

```yaml
delegate:
  readonlyParallel:
    enabled: true
    maxConcurrency: 4
    timeout: 8m
  worktree:
    cleanupTTL: 24h
```

代码里 Agent 持有 semaphore：

```go
readonlySubagentSem chan struct{}
```

调用前：

```go
select {
case sem <- struct{}{}:
    defer func(){ <-sem }()
case <-ctx.Done():
    return "", ctx.Err()
}
```

这样 20 个 readonly delegate 不会同时打爆 provider/web search。

---

**事件和 trace 要加 worktree id**

并行之后必须给进度事件加 ID，否则 UI 分不清哪个 subagent 在跑：

```json
{
  "type": "subagent_progress",
  "data": {
    "subagent_id": "sub_123",
    "worktree_session_id": "sess.wt.sub_123",
    "phase": "running",
    "iteration": 2,
    "max": 8,
    "tools": ["web_search"]
  }
}
```

现在 `subagent_progress` 事件没有 subagent id。串行时没问题，并行时会乱。

---

**风险点**

几个地方要特别小心。

1. **不能继承父 Executor**

这是最容易漏的。worktree 的核心是新 scope，新 sandbox。继承父 `Executor` 会导致 `/workspace` 仍然共享。

2. **read_file/write_file 走 store 还是 local dir 要一致**

工具里很多路径会走 `workspaceStore`，使用的是 `TurnState.SessionID` / `ProjectID`。所以 worktree 必须改 `subTurn.SessionID`，不只是改 `WorkingDir`。

3. **exec 后 sync 要写回 worktree scope**

`exec` 后会调用 sync，将 working dir内容写回 workspace store。这个也依赖 `TurnState.SessionID` / `ProjectID`。所以 session scope 必须正确。

4. **materialized cache 不能被多个 writer 共用**

worktree sessionID 不同后，LocalScopeDir 应该返回不同目录。否则并行写仍然会冲突。

5. **project scope 语义**

当前 sandbox 注释里说 projectID 会让同项目聊天共享容器。worktree 如果保留同 projectID 但换 sessionID，是否真的隔离取决于 pool key。当前 pool key 是 `(agentID, projectID, sessionID)`，所以可以隔离。但 workspace `viewForIDs` 可能有 project/session layered view，需要测试 project session 的 materialized 路径是否符合预期。

---

**测试建议**

至少补这些 characterization tests：

1. **Fork creates isolated store scope**

```text
parent 有 a.txt
fork child
child 改 a.txt
parent a.txt 不变
```

2. **Subagent worktree does not reuse parent executor**

用 fake sandbox pool 记录 `Get(agent, project, session)`，断言 subagent 用的是 `.wt.` session。

3. **Parallel worktrees do not share WorkingDir**

启动两个 readonly/writable subagent，断言 `TurnState.WorkingDir` 不同。

4. **Prefix merge does not overwrite parent**

parent 有 `result.md`，child 也有 `result.md`，merge prefix 后 parent 的 `result.md` 不变，新增 `delegates/<id>/result.md`。

5. **Cleanup releases sandbox**

subagent 结束后调用 `Release(agent, project, worktreeSessionID)`。

6. **Race test**

```bash
go test -race ./internal/agent/... ./internal/workspace/... ./internal/sandbox/...
```

---

**推荐落地顺序**

我会这样做：

1. **先做 readonly parallel delegate，不 fork 父 workspace，只给独立 empty worktree/sandbox。**

适合你的信息搜集场景，收益最大，风险最低。

2. **再做 forked worktree。**

支持 subagent 读取父 workspace 中已有文件，比如用户上传的 PDF、CSV、资料包。

3. **再做 prefix merge。**

支持 subagent 产出 artifact，但不覆盖父文件。

4. **最后再考虑 overlay / three-way merge。**

这个复杂度最高，不要第一阶段做。

---

**一个具体执行例子**

用户请求：

```text
搜集中国 20 家券商信息，整理官网、总部、客服电话、业务特色和来源。
```

父 agent 发出 4 个 parallel readonly delegate：

```text
delegate_readonly_task A: 搜集 5 家头部券商
delegate_readonly_task B: 搜集 5 家上市券商
delegate_readonly_task C: 搜集 5 家区域券商
delegate_readonly_task D: 搜集 5 家中小券商
```

系统内部：

```text
A → session: sess-main.wt.a → sandbox A → tools: web_search/web_fetch only
B → session: sess-main.wt.b → sandbox B → tools: web_search/web_fetch only
C → session: sess-main.wt.c → sandbox C → tools: web_search/web_fetch only
D → session: sess-main.wt.d → sandbox D → tools: web_search/web_fetch only
```

结束：

```text
A/B/C/D 返回结构化表格文本
父 agent 合并去重
worktree scope discard
sandbox release
```

如果某个 subagent 生成了 `sources.json`，则可以 prefix merge：

```text
delegates/sub-a/sources.json
```

---

**最终建议**

如果目标是“让并行 delegate 安全可用”，worktree 机制应该这样定义：

```text
每个 subagent fork 一个临时 workspace scope；
每个 worktree scope 对应独立 sessionID；
sandbox pool 用这个 sessionID 创建独立 executor；
subagent 的 TurnState 改成 worktree scope；
工具读写都落到 worktree；
结束后按 discard / prefix merge / explicit artifacts 策略处理；
默认 readonly parallel 只返回文本，不合并文件。
```

第一阶段不要做完整 Git merge。最稳的是：

```text
readonly parallel + isolated temporary scope + discard
```

第二阶段再上：

```text
fork parent workspace + prefix artifact merge
```

这样既能解决你关心的并行效率，也不会把文件冲突、浏览器状态、sandbox 共享这些问题一次性引爆。
