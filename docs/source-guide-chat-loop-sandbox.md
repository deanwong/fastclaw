# FastClaw 源码导读：项目结构与 Chat -> Loop -> Sandbox 主链路

这份文档面向第一次系统阅读 FastClaw 核心源码的人，目标是回答三个问题：

1. 项目整体结构怎么分层
2. 服务启动入口在哪里
3. 一次聊天请求是如何从前端进入后端，经过 agent loop，再落到 sandbox/tool 执行的

本文只覆盖核心运行链路，不展开所有后台管理、渠道适配器和周边功能。

## 1. 整体代码模块架构分层

如果先不看具体函数调用，只从代码组织和职责边界看，FastClaw 大致可以分成下面几层。

### 1.1 接入层

这一层负责“把外部请求接进来”，主要包括：

- `web/src`
  - 前端页面、聊天面板、SSE 消费、管理页
- `internal/setup`
  - Web UI 后端、登录态 API、聊天接口、SSE 订阅
- `internal/api`
  - OpenAI 兼容 API
- `internal/webhook`
  - 外部 webhook 接口适配
- `internal/channels`
  - Telegram / Discord / Slack / WeChat / Feishu / LINE 等渠道适配器

这一层的特点是：

- 面向 HTTP、SSE、Webhook、IM 平台事件
- 负责协议适配、鉴权、参数解析、响应输出
- 不直接承担 agent 推理和工具执行

### 1.2 平台编排层

这一层负责“把平台能力装起来，并把请求路由到正确的用户和 agent”。

主要目录：

- `internal/gateway`
- `internal/auth`
- `internal/users`
- `internal/config`
- `internal/taskqueue`
- `internal/cron`
- `internal/plugin`

这一层的职责是：

- 维护平台级 `Gateway`
- 维护 `UserSpace` 懒加载和缓存
- 把一个请求解析到具体 user / agent
- 组织 sandbox pool、workspace store、channel manager、scheduler、plugin manager

可以把这一层理解成“平台 runtime 壳子”。

### 1.3 Agent 运行层

这一层是最核心的业务执行层。

主要目录：

- `internal/agent`
- `internal/session`
- `internal/provider`
- `internal/mcp`

这一层的职责是：

- 构造 agent
- 维护 session / memory / prompt context
- 执行 ReAct loop
- 调用模型
- 注册并执行工具
- 把 tool result 回喂模型
- 输出最终内容流

这层是“Agent 真正思考和行动的地方”。

### 1.4 执行环境层

这一层负责“让 agent 的工具真正跑起来”。

主要目录：

- `internal/sandbox`
- `internal/agent/tools`
- `internal/toolproviders`

这一层的职责是：

- 定义统一工具接口
- 把 `exec/read_file/list_dir/write_file` 这类工具接到具体执行器
- 提供 Docker / E2B / Boxlite 等 sandbox backend
- 提供 web search / web fetch / image gen / tts 等 provider-backed tools

可以把这一层理解成“agent 的手和脚”。

### 1.5 数据与持久化层

这一层负责“把状态、文件、会话和配置落下来”。

主要目录：

- `internal/store`
- `internal/workspace`
- `internal/usage`

这一层的职责是：

- 持久化 users / apikeys / agents / sessions / configs / usage
- 保存 agent 文件和工作区产物
- 支持本地文件系统或对象存储
- 提供 session event replay 和历史恢复能力

这层是“系统的长期记忆和文件底座”。

### 1.6 分层之间的调用方向

正常情况下，主调用方向是：

1. 接入层收到请求
2. 平台编排层找到对应用户和 agent
3. Agent 运行层执行 loop
4. 执行环境层运行工具和 sandbox
5. 数据层负责状态和产物持久化

反过来不应该这样理解：

- `sandbox` 不负责决定哪个 user 能访问哪个 agent
- `store` 不负责业务编排
- `setup` 不负责 agent loop 细节

这也是阅读源码时最重要的分工边界。

### 1.7 用一句话总结这套架构

FastClaw 不是“一个 HTTP 服务直接调一个 agent”，而是：

一个多用户平台 runtime，在接入层接住请求后，先通过平台编排层解析到某个用户空间里的 agent，再由 agent 运行层驱动模型和工具，最后通过执行环境层和数据层把动作真正落地。

### 1.8 模块依赖关系图

下面这张图不是精确到每个 package import 的静态依赖图，而是更适合源码阅读时建立全局认知的“职责层次图”。

```mermaid
graph TD
    subgraph Access["接入层"]
        WEB["web/src<br/>前端页面"]
        SETUP["internal/setup<br/>Web API / Chat / SSE"]
        OPENAI["internal/api<br/>OpenAI 兼容接口"]
        WEBHOOK["internal/webhook<br/>Webhook 入口"]
        CHANNELS["internal/channels<br/>IM 渠道适配"]
    end

    subgraph Orchestration["平台编排层"]
        GATEWAY["internal/gateway<br/>Gateway / UserSpace"]
        AUTH["internal/auth<br/>鉴权"]
        USERS["internal/users<br/>用户 / API Key"]
        CONFIG["internal/config<br/>配置解析"]
        CRON["internal/cron<br/>调度"]
        PLUGIN["internal/plugin<br/>插件管理"]
        QUEUE["internal/taskqueue<br/>任务队列"]
    end

    subgraph AgentRuntime["Agent 运行层"]
        AGENT["internal/agent<br/>Agent / Loop / Registry"]
        SESSION["internal/session<br/>Session / session_key"]
        PROVIDER["internal/provider<br/>LLM Provider"]
        MCP["internal/mcp<br/>MCP 工具接入"]
    end

    subgraph Execution["执行环境层"]
        TOOLS["internal/agent/tools<br/>内建工具"]
        SANDBOX["internal/sandbox<br/>Docker / E2B / Boxlite"]
        TOOLPROV["internal/toolproviders<br/>WebSearch / WebFetch / TTS / ImageGen"]
    end

    subgraph Data["数据与持久化层"]
        STORE["internal/store<br/>关系型存储"]
        WORKSPACE["internal/workspace<br/>文件产物存储"]
        USAGE["internal/usage<br/>用量统计"]
    end

    WEB --> SETUP
    SETUP --> AUTH
    SETUP --> GATEWAY
    OPENAI --> AUTH
    OPENAI --> GATEWAY
    WEBHOOK --> GATEWAY
    CHANNELS --> GATEWAY

    GATEWAY --> USERS
    GATEWAY --> CONFIG
    GATEWAY --> CRON
    GATEWAY --> PLUGIN
    GATEWAY --> QUEUE
    GATEWAY --> AGENT
    GATEWAY --> STORE
    GATEWAY --> WORKSPACE
    GATEWAY --> USAGE
    GATEWAY --> SANDBOX

    AGENT --> SESSION
    AGENT --> PROVIDER
    AGENT --> MCP
    AGENT --> TOOLS
    AGENT --> STORE
    AGENT --> WORKSPACE
    AGENT --> USAGE

    TOOLS --> SANDBOX
    TOOLS --> TOOLPROV
    TOOLS --> STORE
    TOOLS --> WORKSPACE

    SESSION --> STORE
    MCP --> AGENT
```

## 2. 推荐先建立的整体认知

FastClaw 运行时可以粗看成 5 层：

1. `web/src`: 前端页面，负责发起 chat 请求和消费 SSE 流
2. `internal/setup`: Web 后端和 `/api/*` 路由层
3. `internal/gateway`: 平台运行时总控，负责存储、workspace、user space、sandbox pool、cron、channel
4. `internal/agent`: agent 核心逻辑，包含会话、prompt、tool registry、ReAct loop、streaming
5. `internal/sandbox`: sandbox 抽象和具体后端实现，如 Docker / E2B / Boxlite

其中最关键的对象关系是：

- `Gateway`: 平台级运行时总控
- `UserSpace`: 某个用户的运行时视图
- `Manager`: 一个 `UserSpace` 下可访问的 agent 集合
- `Agent`: 单个 agent 的执行核心
- `Registry`: 当前 agent 挂载的工具集合和会话态执行上下文
- `ExecutorPool` / `Executor`: sandbox 生命周期和单次执行抽象

## 3. 目录结构速览

### 3.1 顶层目录

- `cmd/fastclaw/`
  - CLI 和程序主入口
- `internal/`
  - 后端核心实现
- `web/`
  - 前端页面和 API 调用
- `deploy/`
  - Docker / Helm / K8s 部署清单
- `plugins/`
  - 插件示例
- `skills/`
  - 自带 skill 示例
- `workspace/`
  - 运行时工作目录相关内容

### 3.2 `internal/` 里与主链路最相关的目录

- `internal/setup/`
  - 聊天 API、SSE、登录态 Web 服务
- `internal/gateway/`
  - 平台运行时装配、用户空间懒加载、渠道路由
- `internal/agent/`
  - agent 实现、tool loop、skills、memory、subagent
- `internal/session/`
  - session 管理和 `session_key`
- `internal/store/`
  - 数据库存储
- `internal/workspace/`
  - agent 文件产物的持久层
- `internal/provider/`
  - 大模型 provider 抽象
- `internal/sandbox/`
  - sandbox 抽象、池化和具体执行器

## 4. 服务启动主入口

### 4.1 CLI 入口

主入口是：

- [cmd/fastclaw/main.go](/app/develop/fastclaw/cmd/fastclaw/main.go:85)

关键路径：

1. `main()` 构造 Cobra root command
2. 默认执行 `runGateway()`
3. `runGateway()` 创建 `Gateway`
4. `runGateway()` 创建 `setup.Server`
5. `setup.Server.Run()` 启动 HTTP 服务

### 4.2 `runGateway()` 做了什么

位置：

- [cmd/fastclaw/main.go](/app/develop/fastclaw/cmd/fastclaw/main.go:126)

关键动作：

- 读取环境变量配置
- 安装 bundled skills
- 创建 `gateway.New(env)`
- 创建鉴权 `authResolver`
- 创建 `setup.NewServer(port)`
- 把 `Gateway` 的 store、workspace、usage、web channel、chat event hub 注入 `setup.Server`
- 创建 OpenAI 兼容 API server
- 最后启动 web server

可以把它理解为“把运行时核心对象全部装好，然后暴露成 HTTP 服务”。

## 5. 核心后端装配：`gateway.New`

位置：

- [internal/gateway/gateway.go](/app/develop/fastclaw/internal/gateway/gateway.go:212)

`gateway.New()` 是理解整个系统运行时的第一关键点。

它主要做这些事情：

1. 创建消息总线 `bus`
2. 打开关系型存储 `store`
3. 创建 workspace store
4. 初始化 usage meter
5. 构造 system 级 sandbox pool
6. 初始化 plugin manager、channel manager、scheduler、webhook server
7. 创建 `userSpaceRegistry`

注意两点：

- `Gateway` 启动时不会把所有 agent 全量加载进内存
- agent 是按 user 维度懒加载到 `UserSpace` 的

也就是说，`Gateway` 更像一个平台 runtime，而不是一个“单 agent 进程”。

## 5. HTTP 层入口

### 5.1 Web 路由注册

位置：

- [internal/setup/server.go](/app/develop/fastclaw/internal/setup/server.go:199)

与聊天最相关的接口是：

- `POST /api/chat`
- `POST /api/chat/stream`
- `POST /api/chat/steer`
- `GET /api/chat/history`
- `GET /api/chat/subscribe`

其中最重要的是：

- [internal/setup/handlers.go](/app/develop/fastclaw/internal/setup/handlers.go:1001) `handleChatStream`

### 5.2 前端发送请求

前端入口：

- [web/src/lib/api.ts](/app/develop/fastclaw/web/src/lib/api.ts:1065) `sendChatStream`
- [web/src/components/chat-screen.tsx](/app/develop/fastclaw/web/src/components/chat-screen.tsx:1322)

前端会：

1. 调用 `POST /api/chat/stream`
2. 并行消费返回流
3. 同时维持 `GET /api/chat/subscribe` 的 SSE 订阅，用于补流和异步事件同步

## 6. Chat 主链路概览

下面是最核心的一条执行链：

1. 前端 `sendChatStream()`
2. 后端 `handleChatStream()`
3. `resolveAgent()` 找到当前用户视角下的 agent
4. `Gateway.UserSpaceForCtx()`
5. `userSpaceRegistry.getOrLoad()`
6. `loadUserSpace()` 组装当前用户的 agents/config/providers
7. `agent.NewManager()` 构建 agent manager
8. `Agent.HandleWebChatStream()`
9. `Agent.HandleMessage()` / `HandleMessageStream()`
10. `bindSession()` 绑定 session 上下文和 sandbox executor
11. `provider.Chat()` 跑 ReAct 一轮
12. 如果有 tool calls，走 `executeToolsConcurrently()`
13. 对于 `exec` / `read_file` / `list_dir`，最终走 sandbox executor
14. 最终内容通过 event hub + SSE 回前端

## 7. Mermaid 时序图

### 7.1 Chat -> Loop -> Sandbox

```mermaid
sequenceDiagram
    participant UI as Web UI
    participant API as setup.handleChatStream
    participant HUB as EventHub
    participant GW as Gateway
    participant US as UserSpaceRegistry
    participant MGR as agent.Manager
    participant AG as Agent
    participant REG as Tool Registry
    participant LLM as Provider
    participant SDK as sdkEngine
    participant SBP as SandboxPool
    participant SB as Sandbox Executor
    participant DB as Store

    UI->>API: POST /api/chat/stream
    API->>API: resolveAgent(agentId)
    API->>GW: UserSpaceForCtx(userID)
    GW->>US: getOrLoad(userID)
    US-->>GW: UserSpace
    GW-->>API: AgentHandle

    API->>HUB: Subscribe(userID, agentID, sessionID)
    API->>AG: HandleWebChatStream(...)

    AG->>AG: build InboundMessage
    AG->>AG: HandleMessage / HandleMessageStream
    AG->>DB: load/update session history
    AG->>REG: bindSession(sessionID, projectID)
    REG->>SBP: Get(agentID, projectID, sessionID)
    SBP-->>REG: Executor

    loop ReAct iterations
        AG->>LLM: provider.Chat(messages, toolDefs)
        alt no tool calls
            AG->>LLM: provider.ChatStream(...)
            LLM-->>AG: content_delta / content
            AG->>HUB: emit chat events
            HUB-->>API: stream events
            API-->>UI: SSE chunks
        else has tool calls
            AG->>SDK: executeToolsConcurrently(toolCalls)
            loop each tool call
                SDK->>REG: call tool
                alt tool needs sandbox
                    REG->>SB: Exec/ReadFile/ListDir
                    SB-->>REG: tool result
                else direct tool
                    REG-->>SDK: tool result
                end
            end
            SDK-->>AG: tool results
            AG->>DB: append tool messages
        end
    end

    AG->>DB: persist final assistant message
    AG->>HUB: emit done
    HUB-->>API: done event
    API-->>UI: done
```

### 7.2 UserSpace 懒加载

```mermaid
sequenceDiagram
    participant Req as Authenticated Request
    participant GW as Gateway
    participant REG as userSpaceRegistry
    participant LUS as loadUserSpace
    participant DB as Store
    participant MGR as agent.Manager
    participant AG as Agent

    Req->>GW: UserSpaceForCtx(userID)
    GW->>REG: getOrLoad(userID)
    alt cache hit
        REG-->>GW: existing UserSpace
    else cache miss
        REG->>LUS: loadUserSpace(userID)
        LUS->>DB: ListAgents / ListConfigs / GetConfigByName
        LUS->>MGR: NewManager(resolvedAgents, provider, ...)
        loop each agent
            MGR->>AG: buildAgent()
        end
        LUS-->>REG: UserSpace
        REG-->>GW: UserSpace
    end
```

## 8. 关键源码阅读顺序

如果你要最快抓住主线，建议按下面顺序跳读。

### 8.1 启动与装配

1. [cmd/fastclaw/main.go](/app/develop/fastclaw/cmd/fastclaw/main.go:126)
2. [internal/gateway/gateway.go](/app/develop/fastclaw/internal/gateway/gateway.go:212)
3. [internal/setup/server.go](/app/develop/fastclaw/internal/setup/server.go:199)

### 8.2 请求进入聊天系统

4. [internal/setup/handlers.go](/app/develop/fastclaw/internal/setup/handlers.go:1001) `handleChatStream`
5. [internal/setup/handlers.go](/app/develop/fastclaw/internal/setup/handlers.go:1195) `handleChatSubscribe`
6. [internal/setup/handlers.go](/app/develop/fastclaw/internal/setup/handlers.go:282) `resolveAgent`

### 8.3 当前用户如何拿到 agent

7. [internal/gateway/gateway.go](/app/develop/fastclaw/internal/gateway/gateway.go:493) `UserSpaceForCtx`
8. [internal/gateway/userspace.go](/app/develop/fastclaw/internal/gateway/userspace.go:953) `getOrLoad`
9. `internal/gateway/userspace.go` 中的 `loadUserSpace`

### 8.4 Agent 构建

10. [internal/agent/manager.go](/app/develop/fastclaw/internal/agent/manager.go:117) `NewManager`
11. [internal/agent/manager.go](/app/develop/fastclaw/internal/agent/manager.go:159) `buildAgent`
12. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:185) `NewAgent`
13. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:189) `NewAgentWithFullCfg`

### 8.5 Chat Loop 核心

14. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:153) `bindSession`
15. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:415) `HandleWebChat`
16. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:453) `HandleWebChatStream`
17. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:2494) `HandleMessageStream`

### 8.6 Tool Call 执行

18. [internal/agent/sdkbridge.go](/app/develop/fastclaw/internal/agent/sdkbridge.go:133) `executeToolsConcurrently`
19. [internal/agent/tools/exec.go](/app/develop/fastclaw/internal/agent/tools/exec.go:104) `makeExecToolFull`

### 8.7 Sandbox 实现

20. [internal/sandbox/executor.go](/app/develop/fastclaw/internal/sandbox/executor.go:8)
21. [internal/sandbox/docker_executor.go](/app/develop/fastclaw/internal/sandbox/docker_executor.go:240) `DockerExecutorPool.Get`
22. [internal/sandbox/docker_executor.go](/app/develop/fastclaw/internal/sandbox/docker_executor.go:35) `DockerExecutor.Exec`

## 9. 逐层说明：主链路里每层到底做什么

### 9.1 `handleChatStream`

位置：

- [internal/setup/handlers.go](/app/develop/fastclaw/internal/setup/handlers.go:1001)

职责：

- 解析请求体
- 解析 attachments / inline images
- `resolveAgent()`
- 订阅 `EventHub`
- 创建一个与客户端断连解耦的 `agentCtx`
- 启动 `ag.HandleWebChatStream(...)`
- 把 `EventHub` 的事件转成 SSE 响应

它本身不负责 prompt、tool 或 sandbox，只负责把一次 HTTP chat turn 接起来。

### 9.2 `resolveAgent`

位置：

- [internal/setup/handlers.go](/app/develop/fastclaw/internal/setup/handlers.go:282)

职责：

- 根据当前请求身份拿到“这个用户能访问到的 agent”
- 不直接从全局 map 取 agent
- 必须经过当前 user 的 `UserSpace`

这一步体现了多用户设计：agent 访问不是全局裸暴露，而是经过 user scope 的。

### 9.3 `UserSpaceForCtx` 和 `getOrLoad`

位置：

- [internal/gateway/gateway.go](/app/develop/fastclaw/internal/gateway/gateway.go:493)
- [internal/gateway/userspace.go](/app/develop/fastclaw/internal/gateway/userspace.go:953)

职责：

- `Gateway` 维护一个 `userSpaceRegistry`
- 每个用户第一次访问时才加载自己的 `UserSpace`
- 已加载的 `UserSpace` 会缓存复用

`loadUserSpace()` 会做这些事：

- 从 DB 读这个用户拥有的 agents
- 解析系统层、用户层、agent 层配置
- 组装 provider
- 为每个 agent 准备 home、skills、workspace store
- 创建 `agent.Manager`

### 9.4 `Manager.buildAgent`

位置：

- [internal/agent/manager.go](/app/develop/fastclaw/internal/agent/manager.go:159)

职责：

- 调 `NewAgent...` 创建 agent
- 注入 session store、memory store、workspace store、data store
- 把 identity files / memory / workspace / cron tools / timezone tool / goal store 这些能力接上

这是 agent 被“平台化接线”的地方。

### 9.5 `HandleWebChatStream`

位置：

- [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:453)

职责：

- 把 web 请求里的 `sessionId/projectId/userID/text/imageURLs/params`
  转成统一的 `bus.InboundMessage`
- 调 `HandleMessage()`

也就是说，Web chat 不是单独一条业务逻辑，而是统一走 agent 内部的 inbound message 模型。

### 9.6 `bindSession`

位置：

- [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:153)

职责：

- 把 `sessionID/projectID/channel` 写进 tool registry
- 如果 agent 有 sandbox pool，就按 `(agent, project, session)` 取 executor
- 把 executor 绑到 registry 上

这一步非常关键，因为 tool 在执行时并不知道 HTTP 请求，它只知道 registry 当前绑定了什么执行上下文。

### 9.7 `HandleMessageStream`

位置：

- [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:2494)

这是最核心的 loop。

它主要做：

1. 处理 slash command
2. 解析 chatter user
3. 给 sandbox/store 打上 user/chatter 上下文
4. 刷新 skills
5. 获取 session
6. `bindSession()`
7. 组装 system prompt 和 messages
8. 调 `provider.Chat()`
9. 如果返回 tool calls，就执行工具并把 `tool` 消息追加回历史
10. 如果没有 tool calls，就走 `provider.ChatStream()` 输出最终流
11. 持久化 assistant message
12. 触发 post-turn 流程

可以把它理解为一个典型的 ReAct 循环：

- 模型思考
- 产生 tool call
- 执行工具
- 把结果回喂模型
- 直到模型给出最终回答

### 9.8 `executeToolsConcurrently`

位置：

- [internal/agent/sdkbridge.go](/app/develop/fastclaw/internal/agent/sdkbridge.go:133)

职责：

- 把 FastClaw registry 转成 SDK registry
- 把 provider 返回的 tool calls 转成 SDK 的执行请求
- 并发执行只读工具
- 收集 tool results
- 保证每个 tool_use 最终都能对应一个 tool_result

这是 tool fan-out 的实际入口。

### 9.9 `exec` 工具如何决定走 sandbox

位置：

- [internal/agent/tools/exec.go](/app/develop/fastclaw/internal/agent/tools/exec.go:104)

它的核心判断是：

- 显式要求 sandbox
- agent 当前启用了 sandbox
- registry 标记当前必须用 sandbox

满足这些条件时，就会走：

- `sbCfg.Pool.Get(...).Exec(...)`

否则才走宿主机 `sh -c`。

如果系统要求 sandbox 但拿不到 executor，会直接报错，不会降级到 host shell。

### 9.10 Docker sandbox 怎么挂载 workspace

位置：

- [internal/sandbox/docker_executor.go](/app/develop/fastclaw/internal/sandbox/docker_executor.go:240)

最关键的逻辑是：

- 普通 session chat:
  - 挂载 catalog materializer 生成的 `workspace-materialized/session_view/.../<revision>/`
- project chat:
  - 挂载 catalog materializer 生成的 `workspace-materialized/project_tree_view/.../<revision>/`
  - `cwd` 设到 `/workspace/<session>`

这样就能同时满足：

- 同一个 project 下多个 chat 共享文件视图
- 但不同 chat 的 shell/进程状态仍然隔离

另外还会挂：

- agent skill dirs
- 当前 chatter 的 per-user skills dir

### 9.11 Skill 的实际分层、目录和优先级

如果只看磁盘目录，很容易把 skill 体系误读成只有 `global` 和 `agent` 两层。实际运行时，`SkillsLoader` 定义的是一套更细的逻辑分层。

位置：

- [internal/agent/skills.go](/app/develop/fastclaw/internal/agent/skills.go:162)
- [internal/agent/tools/load_skill.go](/app/develop/fastclaw/internal/agent/tools/load_skill.go:41)

按优先级从高到低，实际是：

1. `agent`
   - 路径：`$FASTCLAW_HOME/agents/<agentID>/agent/skills/`
   - 当前 agent 私有，优先级最高
2. `personal`
   - 路径：`$FASTCLAW_HOME/users/<userID>/skills/`
   - 当前 chatter / end-user 的私有 skill 桶
   - 能跨 agent 复用，但和其他用户隔离
3. `team`
   - 路径：`<teamDir>/skills/`
   - 代码支持，但当前主运行路径里通常未启用，因为构造 loader 时 `teamDir` 传空
4. `user`
   - 路径：`filepath.Join(homeDir, "skills")`
   - 逻辑上存在的一层
5. `managed`
   - 路径：`$FASTCLAW_HOME/skills/`
   - 全局共享层，bundled skills 也会落到这里
6. `extra`
   - 路径：`skills.load.extraDirs`
   - 通过配置额外追加，优先级最低

几个容易混淆但很关键的点：

- `load_skill` 读取完整 `SKILL.md` 时，也按同样的优先级顺序搜索目录，而不是单独走另一套路径规则。
- `bundled skills` 不是单独的 level。它们只是内嵌在二进制里，启动时安装进 `$FASTCLAW_HOME/skills/`，所以本质上属于 `managed` 层。
- 对聊天过程中创建的 `skills/...` 文件，默认优先写入当前 chatter 的 `personal` 层；只有没有 `userID` 的旧路径下，才会退回 agent home。
- 代码里 `user` 和 `managed` 是两个逻辑层，但当前 runtime 里 `homeDir` 本身通常就是 `FASTCLAW_HOME`，所以这两层在物理路径上可能重合，都会指向 `$FASTCLAW_HOME/skills/`。

这也解释了为什么只看宿主机目录时，经常会觉得“明明只有 global 和 agent 两层”，但运行时行为又明显带有 per-user 隔离能力。

## 10. 读这条主链路时最值得特别关注的设计点

### 10.1 Agent 不是全局单例，而是 UserSpace 内的一部分

这意味着很多行为都要带 user scope 理解，包括：

- session history
- memory
- agent 可见性
- public agent attach

### 10.2 sandbox 不是在 agent 创建时就固定绑定

真正的 executor 绑定发生在每次 turn 顶部的 `bindSession()`。

这意味着：

- sandbox 是 session-scoped / project-scoped 的
- 同一个 agent 的不同 chat 可以拿到不同 executor

### 10.3 SSE 有两条流

- `POST /api/chat/stream` 的响应流
- `GET /api/chat/subscribe` 的长期 SSE 订阅

前者负责当前 turn 的即时结果，后者负责：

- 补流
- 页面刷新恢复
- 异步消息
- 跨标签页同步

### 10.4 工具执行和文件持久化是两层概念

- 工具运行的工作目录可能在 sandbox 内
- 最终用户看到的文件要通过 workspace/store 暴露出来

Docker bind mount 时这两层几乎重合；远端 sandbox 则需要显式同步。

## 11. 最短抓主线版本

如果你只想用 30 分钟快速抓主链路，建议只看这些函数：

1. [cmd/fastclaw/main.go](/app/develop/fastclaw/cmd/fastclaw/main.go:126)
2. [internal/gateway/gateway.go](/app/develop/fastclaw/internal/gateway/gateway.go:212)
3. [internal/setup/server.go](/app/develop/fastclaw/internal/setup/server.go:234)
4. [internal/setup/handlers.go](/app/develop/fastclaw/internal/setup/handlers.go:1001)
5. [internal/gateway/userspace.go](/app/develop/fastclaw/internal/gateway/userspace.go:953)
6. [internal/agent/manager.go](/app/develop/fastclaw/internal/agent/manager.go:159)
7. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:153)
8. [internal/agent/loop.go](/app/develop/fastclaw/internal/agent/loop.go:2494)
9. [internal/agent/sdkbridge.go](/app/develop/fastclaw/internal/agent/sdkbridge.go:133)
10. [internal/agent/tools/exec.go](/app/develop/fastclaw/internal/agent/tools/exec.go:104)
11. [internal/sandbox/docker_executor.go](/app/develop/fastclaw/internal/sandbox/docker_executor.go:240)

## 12. 后续扩展阅读建议

把主链路看懂后，建议继续看这些方向：

- `internal/session/`
  - session key、project、chat history 读写
- `internal/store/`
  - session_events、users、apikey、configs 的真实落库模型
- `internal/gateway/routing.go`
  - IM / webhook 消息是如何进入同一条 agent 链路的
- `internal/api/openai.go`
  - OpenAI 兼容接口如何复用 agent runtime
- `internal/mcp/`
  - MCP 工具如何接到 agent registry
