# FastClaw / TalentsView 项目架构说明

本文档描述当前仓库的实现级架构，目标不是给一个抽象的顶层图，而是把运行时对象、模块边界、核心数据流和扩展点说明清楚，方便后续维护、排障和重构。

本文基于 2026-06-25 仓库代码整理，重点覆盖：

- Go 后端单进程运行时：Gateway、Setup Server、OpenAI-compatible API、UserSpace、Agent、TaskQueue、Channel、Workspace、Sandbox。
- Next.js 管理台：页面结构、API 封装、聊天流式渲染和状态组织。
- 数据和配置模型：Store 接口、sessions、session_messages、session_events、configs、agent_files、workspace catalog。
- 关键端到端链路：Web Chat 流式、OpenAI `/v1/chat/completions`、IM 入站到出站、Workspace/Sandbox 文件同步、Skill 安装和加载。

## 1. 总体形态

FastClaw / TalentsView 是一个 Go 单二进制应用，内嵌 Next.js 静态管理台。后端负责：

- 对外提供管理台 API 和静态 UI。
- 提供 OpenAI-compatible API，例如 `/v1/chat/completions`。
- 承载多用户、多 Agent 的运行时。
- 连接 IM/Webhook/WebSocket 等 channel。
- 驱动 ReAct Agent loop、工具调用、技能加载、沙箱执行、工作区文件读写、定时任务和插件。

前端位于 `web/`，构建产物嵌入 Go 包 `internal/setup/web`，由 `internal/setup.Server` 作为 SPA fallback 输出。

后端的中心对象是 `gateway.Gateway`。它不是纯 HTTP server，而是一个长生命周期编排器，负责把 Store、配置、UserSpace、Channel、TaskQueue、Workspace、Sandbox、Plugin、Cron、Usage、Observability 等运行时对象组装起来。

简化拓扑如下：

```mermaid
flowchart TB
  Browser[Next.js Dashboard] -->|/api/* cookie session| Setup[internal/setup.Server]
  APIClient[API Client] -->|/v1/* Bearer API key| OpenAIAPI[internal/api.Server]
  IM[Telegram/Slack/Wechat/Line/Discord/Feishu/Webhook] --> Channels[internal/channels.Manager]

  Setup --> Gateway[internal/gateway.Gateway]
  OpenAIAPI --> Gateway
  Channels --> Bus[internal/bus.MessageBus]
  Bus --> Gateway
  Gateway --> TaskQueue[internal/taskqueue.Queue]
  TaskQueue --> UserSpace[per-user gateway.UserSpace]
  UserSpace --> Agents[internal/agent.Agent]
  Agents --> Provider[internal/provider.Provider]
  Agents --> Tools[agent/tools + mcp + plugins + toolproviders]
  Tools --> Sandbox[internal/sandbox.ExecutorPool]
  Tools --> Workspace[internal/workspace.Store]

  Gateway --> Store[internal/store.Store: SQLite/Postgres]
  Workspace --> Blob[Local/S3 blob store or direct fs]
  Gateway --> Cron[internal/cron.Scheduler]
  Gateway --> Plugins[internal/plugin.Manager]
```

## 2. 仓库结构

### 2.1 后端入口和核心目录

| 路径 | 职责 |
| --- | --- |
| `cmd/fastclaw/main.go` | CLI 入口。默认启动 Gateway，初始化 env、log/APM、bundled skills、Gateway、auth resolver、setup server、api server。 |
| `internal/gateway` | 后端运行时总编排。创建 Store、UserSpace registry、WorkspaceRuntime、Channel Manager、TaskQueue、SandboxPool、Cron、Plugin Manager，并启动后台循环。 |
| `internal/setup` | 管理台 HTTP server 和 dashboard API。注册 `/api/*`，挂载 OpenAI API server，输出内嵌 Next.js 静态文件。 |
| `internal/api` | OpenAI-compatible API。注册 `/v1/chat/completions`、`/v1/agents`、`/v1/users`、`/ws`。 |
| `internal/auth` | 请求身份解析。支持 cookie session 和 Bearer API key，并把统一 `Identity` 写入 context。 |
| `internal/users` | 用户、API key、app user/account 相关服务。 |
| `internal/store` | 持久化接口和 SQLite/Postgres 实现。用户、Agent、session、event、file、config、channel、cron、goal、workspace catalog 等都在这里或由它支撑。 |
| `internal/agent` | Agent ReAct loop、上下文构建、记忆、skills、hooks、goal、streaming、session binding、sandbox binding。 |
| `internal/agent/tools` | 内置工具注册表、TurnState、工具执行上下文、子 Agent、workspace/sandbox 相关工具。 |
| `internal/provider` | LLM Provider 抽象及 OpenAI、Anthropic 实现。 |
| `internal/session` | Agent session 管理。维护 LLM working set 和持久化 session archive。 |
| `internal/workspace` | 逻辑工作区文件 API、catalog、blob store、DirectFS、materializer、runtime view。 |
| `internal/sandbox` | Executor 和 ExecutorPool 抽象，Docker/E2B/Boxlite 实现，生命周期和 workspace 同步。 |
| `internal/channels` | Channel 接口、Channel Manager、各 IM/channel adapter 的共同抽象。 |
| `internal/bus` | InboundMessage/OutboundMessage 和进程内消息总线。 |
| `internal/taskqueue` | 按 chat key 串行化的后台任务队列，承担 IM/cron/webhook 异步执行。 |
| `internal/cron` | 定时任务调度，把触发结果投递到 bus/task queue。 |
| `internal/plugin` | 插件进程管理和 JSON-RPC 协议。插件可提供 channel、tool、provider、hook。 |
| `internal/mcp` | MCP client/manager，接入外部 MCP tools。 |
| `internal/toolproviders` | 平台内置的工具提供方，例如 webfetch、websearch、tts、imagegen。 |
| `internal/config` | env bootstrap config、DB config 合并后的运行时配置结构。 |
| `internal/scope` | 配置作用域合并逻辑，处理 system/user/agent 层级覆盖。 |
| `internal/observability`、`internal/apm*`、`internal/logx` | 日志、APM、runtime tracing。 |
| `internal/privacy`、`internal/policy` | PII scrub、策略/安全相关逻辑。 |
| `internal/webhook` | 可选 webhook server。 |
| `internal/daemon`、`internal/agentcli` | 辅助运行方式或 CLI 能力。 |

### 2.2 前端目录

| 路径 | 职责 |
| --- | --- |
| `web/src/app` | Next.js App Router 页面。包含登录、onboard、overview、agents、chat、providers、channels、skills、plugins、tools、cron、settings、admin 等页面。 |
| `web/src/components` | 共享组件。`chat-screen.tsx` 是主要聊天界面，`app-shell.tsx` 是登录后页面的常驻框架。 |
| `web/src/components/chat` | 聊天相关拆分组件。 |
| `web/src/components/ui` | 基础 UI 组件。 |
| `web/src/api` | 前端领域 API 模块。`core.ts` 提供 `apiFetch`，其他模块按 auth/user/agent/chat/config/skill/plugin/channel/workspace/usage 拆分。 |
| `web/src/hooks` | SWR 和 React hooks，例如 `useAgent`、`useAgents`、`useChatSessions`、`useChatStream`、`useSkills`。 |
| `web/src/lib` | base path、chat session store、turn termination、工具函数等。`lib/api.ts` 是兼容性 barrel re-export。 |
| `web/src/i18n` | 多语言资源和 locale provider。 |

## 3. 启动链路

入口在 `cmd/fastclaw/main.go`。默认命令会执行 `runGateway`。

启动顺序可以拆成以下阶段：

1. 读取环境配置
   - `config.LoadEnv` 读取 `FASTCLAW_*` 等 bootstrap 配置。
   - 初始化日志、APM、trace 相关设置。

2. 安装 bundled skills
   - `agent.InstallBundledSkills` 确保内置 skills 可用。
   - 这一步发生在 Gateway 创建前，避免运行时找不到 bundled skill 文件。

3. 创建 Gateway
   - `gateway.New(env)` 是主装配点。
   - 打开 `store.Store`，默认 SQLite，也支持 Postgres。
   - 建立 `bus.MessageBus`。
   - 加载对象存储和 workspace 配置。
   - 创建 `usage.Meter`。
   - 创建 `workspace.WorkspaceRuntime`。
   - 创建 `channels.Manager`，并注册内置 web channel。
   - 创建 cron scheduler。
   - 根据配置创建 webhook server。
   - 根据配置创建 plugin manager。
   - 创建 gateway-wide sandbox pool。
   - 创建 account service、observability tracer、UserSpace registry。
   - 创建 task queue worker closure：真正的 Agent turn 在这里被执行。
   - 从 Store 注册 channel rows。

4. 创建 auth resolver
   - `auth.NewResolver(gw.Store())` 绑定到同一个 Store。
   - 后续 setup server 和 api server 共用身份解析能力。

5. 创建 setup server
   - `setup.NewServer(...)` 或等价构造负责管理台和 dashboard API。
   - 通过 setter 注入 task queue、config、user resolver、store、workspace、usage meter、auth、web channel、shutdown、chat event hub。

6. 创建 OpenAI-compatible API server
   - `api.NewServer(...)` 负责 `/v1/*` 和 `/ws`。
   - 由 setup server 在同一个 mux 上调用 `apiServer.RegisterRoutes(mux)`。

7. 启动 HTTP 和后台循环
   - `setup.Server.Run` 注册 `/api/*`、`/v1/*`、静态 UI fallback。
   - `gw.Run(ctx)` 启动 UserSpace evictor、dedup cleanup、inbound processor、channel manager、cron、webhook、plugins，并在 shutdown 时 drain task queue、关闭 sandbox pool/tracer。

## 4. 后端运行时对象

### 4.1 Gateway

`internal/gateway.Gateway` 是运行期的中心对象。它持有或协调：

- `store.Store`：关系型持久化。
- `bus.MessageBus`：进程内 inbound/outbound 消息。
- `channels.Manager`：channel 生命周期和收发。
- `taskqueue.Queue`：异步 turn 执行和同 chat 串行化。
- `workspace.WorkspaceRuntime`：workspace backend 和 runtime view。
- `sandbox.ExecutorPool`：gateway 级共享沙箱池。
- `cron.Scheduler`：定时任务触发。
- `plugin.Manager`：插件进程和插件能力注册。
- `userspaceRegistry`：按用户懒加载 UserSpace。
- `usage.Meter` 和 observability tracer。

Gateway 的核心职责不是处理单个 HTTP 请求，而是：

- 把外部 channel 的消息路由到正确用户和 Agent。
- 管理每个用户的运行时配置和 Agent 集合。
- 将多来源触发的任务统一放进 TaskQueue。
- 统一处理 channel owner、chatter identity、dedup、group mention、steering 等跨 channel 行为。

### 4.2 UserSpace

`internal/gateway.UserSpace` 是每个用户的运行时视图，懒加载并缓存。它包含：

- `UserID`
- resolved `Config`
- `Provider`
- `Agents`
- borrowed `SandboxPool`
- borrowed `PluginMgr`

UserSpace 不是简单的数据对象，它代表「某个用户看到的完整执行环境」。同一个物理 Gateway 进程里，不同用户可以有不同 provider、tools、channels、skills、agent config。

重要语义：

- UserSpaces 按 authenticated user 懒加载。
- `assembleConfig` 会读取 system/user/agent 的作用域配置并合并。
- sandbox pool 是 Gateway 级共享资源，UserSpace 只是借用，UserSpace eviction 不应该关闭 pool。
- `EnsureAgent` 支持 super_admin 或跨用户绑定场景，把 foreign agent attach 到当前 caller 的 UserSpace 视图。
- 旧的 global local agent manager 已基本退场，运行时以 UserSpace 为中心。

### 4.3 Agent Manager 和 Agent

`internal/agent.Agent` 是 ReAct agent loop。它内部持有：

- provider：LLM 调用抽象。
- tools registry：内置工具、MCP 工具、插件工具、toolproviders。
- session manager：会话 working set 和 archive。
- context builder：系统提示、identity/memory/skills/channel hints/workspace 信息。
- memory：SOUL/IDENTITY/USER/MEMORY 等身份和记忆文件。
- hooks：插件 hook 或内置 hook。
- sandbox pool：每 turn 绑定 session scoped executor。
- workspace store：工具读写 workspace 文件。
- usage meter、cost tracker、runtime tracer。
- goal store：`/goal` 功能状态。

Agent 的关键设计点：

- Agent 对外以 `HandleMessage`、`HandleMessageStream`、`HandleWebChatStream` 等方式处理一次 turn。
- 每个 turn 会创建 `TurnState`，绑定 session、project、channel、chatID、working dir、executor。
- 当 sandbox pool 存在时，Agent 在 turn 开始时通过 `(agentID, projectID, sessionID)` 获取 executor。
- 工具注册表是共享对象，但当前设计依赖「同一个 agent 的同一时刻只有一个 chat turn 在执行」这个不变量。Gateway/taskqueue 对 IM 场景做了 chat key 串行化，后续如果要放开并发，需要重新审视 registry/TurnState 的可变状态边界。

## 5. HTTP 表面

### 5.1 setup.Server 管理台 API

`internal/setup.Server` 是 dashboard server。它注册：

- 健康检查：`/healthz`、`/livez`、`/readyz`
- 登录和用户：`/api/login`、`/api/logout`、`/api/me`、`/api/me/password`
- onboarding/register：`/api/onboard`、`/api/register`
- admin：`/api/admin/registration`、`/api/admin/chats`
- 配置：`/api/config`、`/api/test-provider`
- chat：`/api/chat`、`/api/chat/stream`、`/api/chat/steer`、`/api/chat/history`、`/api/chat/todo`、`/api/chat/sessions`、`/api/chat/subscribe`
- agents：`/api/agents`、`/api/agents/{id}`、ACL、config、registered tools
- groups：`/api/groups`
- agent files/workspace：`/api/agents/{id}/files*`、`/api/agents/{id}/workspace/reveal`
- system files：`/api/agents/{id}/system-files/{name}`
- projects：`/api/agents/{id}/projects`
- agent channels：`/api/agents/{id}/channels/*`
- inbound webhooks：`/api/feishu/webhook/{appId}`、`/api/line/webhook/{accountId}`
- skills：`/api/skills*`、`/api/agents/{id}/skills*`
- plugins/hooks：`/api/plugins`、`/api/plugins/hook`
- tools：`/api/tools`
- providers/channels：`/api/providers`、`/api/channels`、`/api/scoped-channels`
- cron：`/api/cron`、`/api/agents/{id}/cron`
- tasks：`/api/tasks`
- apikeys：`/api/apikeys`
- users：`/api/users*`
- usage：`/api/usage`、`/api/agents/{id}/usage`

这些 API 使用 `auth.Middleware` 或 admin middleware。大部分 dashboard 请求使用 `fastclaw_session` cookie。

### 5.2 OpenAI-compatible API

`internal/api.Server` 注册在同一个 mux 上：

- `POST /v1/chat/completions`
- `GET /v1/agents`
- `POST /v1/users`
- `/ws`

该层面向 API consumers 和 CLI，主要使用 Bearer API key。它复用 Gateway/UserSpace/Agent 能力，但返回 OpenAI-compatible 结构。`/v1/chat/completions` 会解析 agent、user、session、stream 等参数，然后调用 Agent 并返回普通 JSON 或 SSE stream。

### 5.3 SPA 和 base path

`setup.Server.Run` 最后注册 SPA fallback：

- 静态资源由内嵌 Next.js export 提供。
- 对动态路由做 fallback 映射，例如 `/agents/{id}/chat/{session}`、`/project/{pid}` 可以落到 build-time placeholder 页面。
- 支持 `basePath` 包装，部署在非根路径时由 outer mux 处理。

## 6. 身份、权限和多租户模型

### 6.1 auth.Identity

`internal/auth` 把两类凭证统一解析为 `Identity`：

- Cookie session：`fastclaw_session`，由 `/api/login` 签发，查 `web_sessions` 表。
- Bearer API key：查 `apikeys` 和关联 agent ACL。

`Identity` 包含：

- `UserID`
- `Role`
- `AuthMethod`: `session`、`apikey`、`gateway`
- API key 元数据：`APIKeyID`、`APIKeyType`、`APIKeyAgents`
- `ActAsUserID`: super_admin 只读 impersonation。

关键语义：

- `EffectiveUserID()` 是本次请求读取数据的 user。
- `ReadOnly()` 在 actAs 模式下为 true，mutating handler 需要拒绝。
- `CanAccessAgent(agentID)` 对 API key 做 agent scope gate。
- `CanAdminPlatform()` 区分 platform admin 权限和普通 agent 访问权限。
- `WithIdentity` 同时把 effective user 写入 `config.WithUserID(ctx, uid)`，后续 store/config/sandbox 可从 context 读取。

### 6.2 Owner、Caller、Chatter

代码里有三个容易混淆的身份概念：

- Owner user：Agent 或 channel 绑定归属的 FastClaw 用户。
- Caller user：当前 HTTP 请求/API key/session 对应的用户，可能是 owner，也可能是 super_admin actAs。
- Chatter user：实际聊天者。IM sender 会被规范化为 `u_xxx` app user，用于 `USER.md`、`MEMORY.md`、per-chatter skills 等。

Gateway 在 `processInbound` 中会先解析 owner，再对 IM sender 做 `resolveChatter`：

- 如果 inbound 带 `OwnerUserID`，优先使用。
- 否则查 receiving channel row，得到 channel owner。
- 如果 `msg.UserID` 不是 `u_` 前缀，则以 `channel:accountID:platformUserID` 为 external id 懒创建 app user。

这样 downstream Agent 不需要理解 Telegram/Wechat/Slack 等平台侧用户 ID 命名空间。

## 7. 配置和作用域

配置来源分两层：

1. bootstrap env config
   - 来自 `FASTCLAW_*` 等环境变量。
   - 用于数据库、监听地址、初始运行参数、对象存储、sandbox 等进程级配置。

2. DB configs
   - 统一存储在 `configs` 表，对应 `store.ConfigRecord`。
   - 通过 `kind` 区分 provider、channel、tool、plugin、settings 等。
   - 作用域由 `(user_id, agent_id)` 表示，同时有 denormalized `scope` label。

作用域语义：

| user_id | agent_id | scope 含义 |
| --- | --- | --- |
| empty | empty | system/global |
| non-empty | empty | user |
| non-empty | non-empty | agent |

`internal/scope` 和 Gateway 的 config assembly 会把 system/user/agent 多层配置合成当前 UserSpace 或 Agent 的 resolved config。

这套设计的好处是配置类型扩展不需要新增很多业务表，但代价是：

- `ConfigRecord.Value` 是 JSON 字段，schema 约束主要在应用层。
- handler 需要明确知道自己读写的是哪种 `kind` 和哪层 scope。
- 迁移历史较复杂，`internal/store/database.go` 有多段 configs scope migration。

## 8. 持久化模型

### 8.1 Store 接口

`internal/store.Store` 是后端统一持久化接口。实现包括 SQLite 和 Postgres。

主要数据域：

- users、web sessions、API keys、external identities、groups、agent ACL
- agents
- sessions
- session_messages
- session_events
- agent_files
- channels
- configs
- cron jobs
- channel leases
- goals
- workspace catalog

Store 接口偏宽，原因是它承担了平台大多数关系型数据访问。优势是依赖收敛，缺点是模块边界较重，业务语义容易集中到一个大接口。

### 8.2 Agent 和 session

Agent 记录：

- `AgentRecord` 包含 `ID`、`UserID`、`Name`、`Config` 等。
- Agent 的动态配置可同时来自 `agents.config`、`configs` 表以及 agent files。

Session 有两个历史层：

- `sessions.messages`：LLM working set，用于模型上下文。它是当前会话工作集，不等于完整 UI archive。
- `session_messages`：append-only archive，用于 UI 历史、审计、admin chats、origin 信息。

此外还有：

- `session_events`：流式事件持久化。`/api/chat/subscribe?since=N` 使用它做 SSE resume 和去重。
- `sessions` 还记录 channel/account/chat triple、projectID、chatterUserID 等，用于 IM 和 web session 统一查询。

### 8.3 Agent files

`agent_files` 用于保存 Agent 身份文件、技能文件或其他逻辑文件。当前语义是：

- key 包含 `agent_id`、`user_id`、`filename`。
- `GetAgentFile` 会偏向 caller 自己的 row，再 fallback 到 agent owner row。
- `GetAgentFileExact` 是严格读取指定 `(agent, user, filename)`。
- `USER.md`、`MEMORY.md` 等 per-chatter 文件依赖 chatter user ID。

这形成了「owner/template + per-user override」的覆盖模型。

### 8.4 Channels

Channel rows 已从早期 configs/channel 混合形态演进为专门表：

- channel type
- account ID
- owner user ID
- agent binding
- credential/config
- lease 信息

Gateway inbound routing 依赖 channel row 解析 receiving account 的 owner，避免把未识别 inbound 静默路由到默认用户。

### 8.5 Workspace catalog

Workspace 不是简单的本地目录。它有逻辑文件层：

- catalog records：scope、view、file、blob、head、events、snapshots。
- blob store：Local/S3 等实际内容存储。
- runtime view：给 sandbox 或 DirectFS 提供可执行/可读写视图。

详细见 `internal/workspace`。

## 9. Workspace 和文件系统架构

### 9.1 workspace.Store

`internal/workspace.Store` 是逻辑文件接口：

- `Put`
- `Get`
- `Stat`
- `List`
- `Delete`
- `Move`
- `SignedURL`

它隐藏底层存储是 local blob、S3 blob、catalog-backed store 还是 direct filesystem。

### 9.2 RuntimeView

`workspace.WorkspaceBackend` 扩展了 `Store`，提供：

- `RuntimeView`
- revision
- backend name
- close

RuntimeView 有两种模式：

- `materialized`：把逻辑 workspace materialize 到本地路径或沙箱路径。
- `direct`：直接以文件系统路径暴露。

Agent turn 中的 working dir 由 `(agentID, projectID, sessionID)` 共同决定。这样同一 Agent 的不同 project/session 可以隔离 workspace。

### 9.3 WorkspaceRuntime

Gateway 创建 `workspace.WorkspaceRuntime`，再把它注入 setup server、Agent/tool registry、sandbox pool 等。

典型文件访问路径：

- UI 上传文件：`POST /api/agents/{id}/files?sessionId=...`
- setup handler 校验 agent/session 权限。
- 写入 `workspace.Store` 的对应 scope。
- Agent turn 中工具通过 workspace store 或 sandbox mount 读取。
- UI 通过 `/api/agents/{id}/files`、`/files/{path...}`、`/workspace/reveal` 查看。

## 10. Sandbox 架构

### 10.1 Executor 和 ExecutorPool

`internal/sandbox` 定义：

- `Executor`: `Exec`、`ReadFile`、`WriteFile`、`ListDir`、`Backend`、`Close`
- `ExecutorPool`: `Get(agentID, projectID, sessionID)`、`Release`、`CloseAll`、`Backend`

支持的 backend 包括：

- Docker
- E2B
- Boxlite

Pool 以 `(agentID, projectID, sessionID)` 为 scope 获取 executor，避免不同 session 共享同一工作目录。

### 10.2 生命周期

Gateway 启动时创建系统级 sandbox pool：

- pool 是共享的，挂到每个 UserSpace/Agent 上。
- UserSpace eviction 不关闭 pool。
- Gateway shutdown 时统一 `CloseAll`。

Agent turn 开始时：

1. 创建或复用 `TurnState`。
2. 设置 sessionID、projectID、channel、chatID。
3. 计算 working dir。
4. 如果有 sandbox pool，通过 `Get` 获取 executor。
5. 把 executor 放到 TurnState，工具执行时读取。

如果 sandbox 被配置为必需但 executor 获取失败，tool registry 会拒绝 host-shell fallback，避免提示里说在 `/workspace`，实际却跑在宿主机。

### 10.3 Workspace 同步

Sandbox lifecycle 和 workspace runtime 之间有双向同步问题：

- turn 前需要 hydrate workspace 到 executor 可见位置。
- turn 后需要 snapshot 或同步生成的文件回 workspace store。
- Docker/E2B/Boxlite 各自有不同的 bundle/snapshot 实现。

这也是当前架构里最容易出错的边界之一：Agent 工具、workspace store、sandbox executor、UI 文件列表必须对同一个 logical scope 达成一致。

## 11. Agent Turn 生命周期

一次 Agent turn 大致如下：

```mermaid
sequenceDiagram
  participant Caller as HTTP/Channel/Cron
  participant Gateway as Gateway/Setup/API
  participant Space as UserSpace
  participant Agent as Agent
  participant Session as session.Manager
  participant Provider as LLM Provider
  participant Tools as Tool Registry
  participant Sandbox as Sandbox Executor
  participant Store as Store/Workspace

  Caller->>Gateway: message/request
  Gateway->>Space: getOrLoad(userID)
  Space->>Agent: find/ensure agent
  Gateway->>Agent: HandleMessage/Stream
  Agent->>Session: load/create session working set
  Agent->>Sandbox: bind executor by agent/project/session
  Agent->>Store: load memory/agent files/skills
  Agent->>Provider: send messages + tools
  Provider-->>Agent: text/tool calls/stream chunks
  Agent->>Tools: execute tool calls
  Tools->>Sandbox: exec/read/write when needed
  Tools->>Store: workspace/session/goal updates
  Agent->>Session: save working set and archive
  Agent-->>Gateway: final reply/events
```

关键阶段：

1. 请求规范化
   - Web/API/IM/Cron 的请求都会转成统一上下文：user、agent、session、project、channel/chat、attachments、params。

2. session 绑定
   - `session.Manager` 根据 `(user, agent, sessionKey)` 加载或创建 session。
   - Web session key 通常就是前端 sessionId。
   - IM session key 可能是根据 channel/account/chatID 解析出的 opaque `s-...`。

3. context 构建
   - 加载 system prompt、Agent identity、USER/MEMORY、skills、channel hints、workspace 信息。
   - 根据 prompt mode 和 tool filter 决定可用工具。

4. provider 调用
   - Provider 抽象统一 OpenAI/Anthropic 的 message、tool call、usage、stream。
   - `RawAssistant` 用于保留 provider 原始 assistant JSON，支持 prompt cache 或 replay。

5. 工具调用循环
   - Agent 处理 provider 返回的 tool calls。
   - 工具可能访问 workspace、sandbox、MCP、plugins、toolproviders、goal store。
   - 循环受 `maxToolIterations`、`maxParallelToolCalls` 等配置约束。

6. 持久化和事件
   - append `session_messages`。
   - 更新 `sessions.messages` working set。
   - 流式场景写 `session_events`，供 SSE resume。
   - 记录 usage/cost/trace。

## 12. Channel 和消息总线

### 12.1 bus.MessageBus

`internal/bus` 定义两类中心消息：

- `InboundMessage`
  - channel、accountID、chatID、projectID、userID、ownerUserID、agentID
  - text、attachments、params、source、channel data
  - peer kind、mentions、senderName、messageID

- `OutboundMessage`
  - channel、accountID、agent、chatID
  - text、media
  - split flag

MessageBus 本质是进程内 buffered channel。它把 channel adapter 和 Gateway/TaskQueue 解耦。

### 12.2 Channel 接口

`internal/channels.Channel` 约定：

- `Name`
- `AccountID`
- `BotUsername`
- `Start`
- `Send`
- `SendMessage`
- `SendTyping`

可选接口：

- `StreamingReplyChannel`：支持更细粒度的流式回复。

Outbound 还支持 split marker `<|split|>`。Agent 可以生成多 bubble 回复，dispatcher 根据 `AllowSplit` 和 marker 拆分后交给 channel adapter。

### 12.3 Inbound routing

Gateway `processInbound` 的顺序：

1. 从 `msg.OwnerUserID` 或 channel row 解析 owner。
2. owner 为空则 drop，不做默认用户 fallback。
3. dedup，避免重复消息进入 task queue。
4. `resolveChatter` 把平台侧 sender ID 规范化为 FastClaw `u_xxx`。
5. DM 走 `routeDM`。
6. group 走 `routeGroup`，处理 bot message injection、mentions、agent targeting。

DM routing：

- 加载 owner 的 UserSpace。
- `matchAgent` 找到目标 Agent。
- 如果可以 steering，折叠进当前 in-flight turn。
- 否则提交 task queue，key 为 `channel:accountID:chatID`。

Group routing：

- 找出绑定到该 group message 的 agents。
- bot message 通常作为 group context 注入。
- mention 命中特定 agent 时，目标 agent 执行 turn，其余 agent 只注入消息。
- 对 in-flight turn 同样尝试 steering。

### 12.4 TaskQueue

TaskQueue 负责异步执行 turn，并按 chat key 串行化同一个 conversation：

- 避免同一 chat 的两个消息并发改同一 session working set。
- key 包含 channel、accountID、chatID，避免两个 bot 的同名 chat ID 互相阻塞。
- worker closure 在 Gateway.New 中组装，执行：
  - 加载 UserSpace。
  - 找 Agent。
  - materialize inbound attachments。
  - 如果是 web streaming hub 相关任务，附加 streaming events。
  - 调用 `ag.HandleMessage`。
  - 拆出 media。
  - 投递 `OutboundMessage`。

## 13. Web Chat 流式架构

### 13.1 前端 ChatScreen

主聊天界面在 `web/src/components/chat-screen.tsx`。它负责：

- 从 URL 解析 agent/session/project。
- 使用 SWR hooks 加载 agent、skills、sessions。
- 管理 composer、attachments、skill menu、slash menu、file mentions。
- 管理 todo panel、workspace panel。
- 使用 virtualization 渲染 message list。
- 通过 `useChatStream` 和 `chatSessionStore` 管理历史加载、SSE subscribe、流式状态。

`useChatStream` 已从 ChatScreen 中拆出，主要负责：

- 加载 chat history 和 latest event cursor。
- 打开 `/api/chat/subscribe` EventSource。
- 把服务端 ChatStreamEvent 应用到 client-side session store。
- 避免 history fetch 覆盖正在流式输出的 live bubble。
- 根据 event seq 做去重和 resume。

### 13.2 Web Chat POST + SSE 双通道

当前 web chat 有两条协作路径：

1. `POST /api/chat/stream`
   - 前端提交用户消息。
   - setup handler 同步启动 Agent streaming。
   - response body 返回流式事件。
   - 同时写 `session_events`，让 subscribe 连接能 resume 或补齐。

2. `GET /api/chat/subscribe?agentId=...&sessionId=...&since=N`
   - 前端 EventSource 常驻订阅。
   - 用 `since` 从 `session_events` 补历史 event。
   - 接收由同一 hub 广播的 live events。
   - 客户端通过 `seq` 避免和 POST stream 重复渲染。

这套设计解决了刷新、切换 session、网络重连和 async turn 的 UI 同步问题，但也增加了复杂度：POST stream 和 subscribe stream 必须共享事件格式、seq、终止 metadata 和 dedup 规则。

## 14. OpenAI-compatible Chat Flow

`POST /v1/chat/completions` 由 `internal/api/openai.go` 处理。

典型流程：

1. API server auth middleware 解析 Bearer API key。
2. 解析 request body，识别 model/agent、messages、stream、metadata、end user。
3. 根据 identity 和 API key scope 过滤可访问 agents。
4. 解析或创建 app user。`/v1/users` 和 `X-Fastclaw-End-User` 可用于绑定 end user。
5. 解析 session key。
6. 加载对应 UserSpace 和 Agent。
7. 把 OpenAI-compatible request 转成 Agent 所需 message/params。
8. 调用 Agent 非流式或流式处理。
9. 返回 OpenAI-compatible response 或 SSE chunks。

与 dashboard chat 的差异：

- 认证主要是 API key，不是 cookie session。
- 输出格式遵循 OpenAI API。
- agent 列表由 `/v1/agents` 暴露，且需要按 API key scope 过滤。
- 用户体系可能涉及 app user/end user，而不是浏览器登录用户。

## 15. Skills、MCP、Tool Providers 和 Plugins

### 15.1 Skills

Skills 是 prompt/tool 使用层面的扩展资料，支持多层来源：

- bundled skills：启动时安装。
- global/system skills。
- user skills。
- agent skills。
- per-chatter/private skills。

技能安装 API：

- `GET /api/skills`
- `GET /api/skills/search`
- `GET /api/skills/detail`
- `POST /api/skills/install`
- `POST /api/skills/upload`
- `DELETE /api/skills/user/{name}`
- `GET /api/agents/{id}/skills`
- `GET /api/agents/{id}/skills/installed`
- `DELETE /api/agents/{id}/skills/{name}`

运行时加载特点：

- Agent turn 中 SkillsLoader 会按作用域和配置加载。
- 当 `workspaceStore` 存在时，会从共享 workspace/object store hydrate skill dirs，避免多副本部署时只看本地磁盘。
- `load_skill` 使用 progressive disclosure，减少一次性注入所有 skill 内容造成的上下文浪费。

### 15.2 MCP

`internal/mcp` 提供 MCP client 和 manager：

- stdio client
- HTTP client
- tools/list 和 tools/call 协议适配
- 将外部 MCP tools 注册进 Agent tools registry

MCP 是工具生态接入点，和 plugin tools 一样需要进入 Agent 的工具调用循环。

### 15.3 Tool Providers

`internal/toolproviders` 是平台内置工具提供方：

- webfetch
- websearch
- tts
- imagegen

它们通常由 DB config 控制 enable/credential，并通过 tools registry 暴露给 Agent。

### 15.4 Plugins

`internal/plugin` 管理外部插件进程：

- manifest 描述插件能力和配置。
- process 通过 stdin/stdout JSON-RPC 通讯。
- protocol 定义 initialize、channel send、tool list/execute、provider execute、hook fire、chat send 等 wire shape。

插件可以提供：

- Channel adapter
- Tool
- Provider
- Hook

Gateway 启动时根据配置启动 plugin processes/providers/channels。setup API 提供 admin 插件列表和启停/配置能力：

- `GET /api/plugins`
- `PUT /api/plugins/{id}`
- `GET /api/plugins/hook`

## 16. Cron 和异步任务

`internal/cron.Scheduler` 从 Store 读取 cron jobs，并在触发时生成 inbound message 或 task。

相关 API：

- legacy/user-level：`/api/cron`
- agent-level：`/api/agents/{id}/cron`

Cron 与普通 channel message 共享 Agent turn 执行通道：

- 需要 owner user 和 agent。
- 需要 channel/chat/session 地址，部分由创建 job 时保存。
- 最终进入 bus/task queue，由同一 worker closure 调用 Agent。

这样做的好处是 cron、webhook、IM、web async turn 都复用同一套限流、session、workspace、outbound 机制。

## 17. 前端架构

### 17.1 App Shell

`web/src/app/layout.tsx` 包装：

- `ThemeProvider`
- `LocaleProvider`
- `AuthGuard`
- `AppShell`

`AppShell` 对登录后页面保持 sidebar 常驻。bare paths 包括：

- `/`
- `/onboard`
- `/signup`

登录入口 `web/src/app/page.tsx` 根据状态重定向：

- 未配置：`/onboard/`
- super_admin：`/overview/`
- 普通用户：`/agents/`

### 17.2 页面组织

主要页面分组：

- `/agents`：Agent 列表和创建。
- `/agents/[id]/*`：Agent 详情、chat、context、customize、models、skills、scheduler、channels、plugins、usage、sessions。
- `/chat`：旧/简化聊天页。
- `/providers`、`/models`：Provider 和模型配置。
- `/channels`、`/channels-config`：channel 配置。
- `/skills`、`/tools`、`/plugins`：扩展能力管理。
- `/cron`：定时任务。
- `/settings/*`：账户、通用、runtime、about。
- `/groups`、`/apikeys`：访问控制和 API key。
- `/admin/users`、`/admin/chats`、`/admin/usage`：平台管理。

### 17.3 API 模块

`web/src/api/core.ts` 提供 `apiFetch`：

- 统一 base path。
- 统一 credentials/auth token。
- 统一错误处理入口。

领域模块：

- `auth.ts`
- `user.ts`
- `agent.ts`
- `chat.ts`
- `config.ts`
- `skill.ts`
- `plugin.ts`
- `channel.ts`
- `workspace.ts`
- `usage.ts`

`web/src/lib/api.ts` 只是兼容旧 import 的 barrel re-export，新代码应直接从 `web/src/api/*` 领域模块导入。

### 17.4 Client State

前端主要状态来源：

- SWR：agents、agent detail、skills、chat sessions 等 server state。
- `chatSessionStore`：聊天会话本地 store，支撑流式增量更新、history load、todo、subagent progress、streaming bubble。
- React local state：ChatScreen composer、sidebar/panel、菜单、拖拽、附件等 UI 状态。

ChatScreen 是目前前端最重的组件之一，承担了路由解析、会话状态、附件、workspace panel、todo、streaming、virtualized message list 等多种职责。

## 18. 部署和存储模式

### 18.1 单进程模式

当前架构以单 Go 进程为主：

- HTTP server
- Gateway background loops
- Channel manager
- TaskQueue worker
- Cron
- Plugin subprocesses
- Sandbox pool

这降低部署复杂度，但也意味着进程内 MessageBus、TaskQueue、Channel leases、session event hub 等需要注意多副本部署边界。

### 18.2 数据库

默认 SQLite，支持 Postgres。

SQLite 适合本地/单机部署。Postgres 更适合多人、多副本或长期生产数据。

### 18.3 Workspace/Object Store

Workspace 后端可组合：

- 本地 blob store
- S3 blob store
- catalog-backed store
- DirectFS
- materialized runtime view

多副本部署时，workspace store 和 skills hydrate 需要使用共享存储，否则某个副本上传的文件/skill 另一个副本不可见。

### 18.4 Sandbox Backend

Sandbox backend 由配置选择：

- Docker：本地容器执行。
- E2B：远程沙箱。
- Boxlite：轻量隔离执行。

生产环境需要关注：

- sandbox 镜像或运行时可用性。
- workspace mount/sync 延迟。
- executor 生命周期清理。
- 资源限制。

## 19. 关键端到端流程

### 19.1 Dashboard Web Chat 流式输出

1. 用户在 `ChatScreen` 输入消息并发送。
2. 前端为 session 创建/更新本地 user bubble 和 assistant streaming bubble。
3. 前端调用 `POST /api/chat/stream`。
4. setup handler 通过 auth identity 解析 user。
5. handler 解析 agentId、sessionId、projectId、attachments、params。
6. handler 获取 UserSpace 和 Agent。
7. Agent 绑定 session、workspace、sandbox、TurnState。
8. Agent 调用 provider，收到 stream chunks 和 tool calls。
9. 每个 stream event 写给 POST response，同时追加到 `session_events`。
10. 前端 `useChatStream` 应用 POST stream 增量。
11. 并行的 `/api/chat/subscribe` 也可能收到相同事件，通过 seq 去重。
12. turn 结束后保存 `session_messages` 和 `sessions.messages`，更新 todo/subagent/tool metadata。

### 19.2 `/api/chat/subscribe` 恢复

1. 前端先请求 `/api/chat/history`，拿到 history 和 latest event seq。
2. `useChatStream` 设置 `subscribeSince = latestEventSeq`。
3. 打开 EventSource：`/api/chat/subscribe?agentId=...&sessionId=...&since=N`。
4. 服务端先 replay `session_events` 中 seq > N 的事件。
5. 后续 live events 通过 hub 推送。
6. 客户端维护 `maxSeq`，过滤已经由 history 或 POST stream 渲染过的事件。

### 19.3 OpenAI API Chat Completion

1. API client 使用 Bearer key 请求 `/v1/chat/completions`。
2. auth resolver 解析 API key 类型和 agent scope。
3. API handler 解析 body 中的 model/agent/messages/stream。
4. 根据 key 权限和 agent ownership 过滤可用 Agent。
5. 解析 end user 或创建 app user。
6. 加载 caller 的 UserSpace，确保目标 Agent 可用。
7. 调用 Agent 非流式或流式处理。
8. 将 Agent 输出转换为 OpenAI-compatible response。

### 19.4 IM 入站到出站

1. Channel adapter 收到 Telegram/Slack/Wechat/Line/Discord/Feishu 等消息。
2. Adapter 构造 `bus.InboundMessage` 投递到 `bus.Inbound`。
3. Gateway `processInbound` 消费消息。
4. 解析 owner user，失败则 drop。
5. dedup。
6. 规范化 chatter user。
7. DM 或 group routing 找到目标 Agent。
8. 如果目标 Agent 有 in-flight turn 且消息可 steering，则折叠进去。
9. 否则 `taskQueue.Submit`，key 为 `channel:accountID:chatID`。
10. TaskQueue worker 调用 Agent。
11. Agent 产出 reply 和 media。
12. Worker 投递 `bus.Outbound`。
13. Channel manager 从 outbound 发送到对应 channel adapter。
14. Adapter 调用平台 API 发消息、typing、streaming reply 或 media。

### 19.5 Workspace 文件写入和沙箱同步

1. 用户上传文件或 Agent 工具生成文件。
2. 文件写入 logical workspace scope：agent/project/session。
3. 如果 turn 需要 sandbox，executor 获取时会 hydrate 对应 workspace。
4. 工具在 sandbox 内读写 `/workspace` 或 scoped working dir。
5. turn 结束或生命周期节点触发 snapshot。
6. snapshot 将新增/变更文件同步回 workspace store。
7. UI 通过 `/api/agents/{id}/files` 或 WorkspacePanel 展示最新文件。

### 19.6 Skill 安装和 turn 内加载

1. 用户在 UI 搜索或上传 skill。
2. 前端调用 `/api/skills/install` 或 `/api/skills/upload`。
3. setup handler 校验权限和目标 scope。
4. skill 内容写入 user/agent/global 对应位置，可能进入 workspace/object store。
5. Agent turn 开始时 SkillsLoader 根据 resolved config 和作用域加载可用 skills。
6. prompt 中不会一次性注入所有 skill 细节，而是通过 skill 列表和 `load_skill` 工具逐步读取。

## 20. 扩展点

### 20.1 新 Provider

可选路径：

- 在 `internal/provider` 新增 provider 实现，实现 `Provider` 接口。
- 或通过 plugin provider 协议提供。

需要处理：

- message/tool call 转换。
- streaming chunks。
- usage/cost。
- provider-specific raw assistant 保存。
- config schema 和 UI provider 配置。

### 20.2 新 Tool

可选路径：

- 内置工具：放在 `internal/agent/tools` 或相关子模块。
- Tool provider：放在 `internal/toolproviders`。
- MCP：外部 MCP server 暴露。
- Plugin：通过 JSON-RPC `tool.list`/`tool.execute` 暴露。

需要关注：

- TurnState 依赖。
- sandbox/host 执行边界。
- workspace scope。
- PII/privacy。
- tool result metadata 在 UI 的呈现。

### 20.3 新 Channel

可选路径：

- 内置 channel adapter，实现 `channels.Channel`。
- Plugin channel adapter。

需要关注：

- accountID 和 credential key。
- channel row 持久化。
- inbound sender ID 到 app user 的规范化。
- DM/group/mention 语义。
- outbound media 和 split reply 支持。
- webhook/long connection 生命周期。

### 20.4 新 Dashboard 页面

推荐路径：

- 在 `web/src/app` 下添加路由。
- API 调用放到 `web/src/api/<domain>.ts`。
- server state 用 SWR hook 封装。
- 复杂组件拆进 `web/src/components/<domain>`。
- 后端 handler 放在 `internal/setup/handlers_<domain>.go`，路由在 `server.go` 注册。

## 21. 当前架构热点

这些不是立即必须修复的问题，但属于后续维护和重构时应优先关注的区域。

### 21.1 Agent 和 ChatScreen 都偏大

后端 `internal/agent.Agent` 聚合了 provider、session、memory、context、skills、hooks、sandbox、workspace、goals、usage、observability 等大量职责。前端 `ChatScreen` 同样承担路由、输入、附件、流式、workspace、todo、sessions、virtual list 等多种职责。

建议：

- 后端继续按 turn lifecycle 拆 service，例如 session binder、context assembler、tool loop runner、stream event writer。
- 前端继续把 composer、message list、workspace panel、stream controller、route/session coordinator 拆成更明确的子模块。

### 21.2 Store 接口过宽

`store.Store` 是所有持久化能力的大接口。好处是依赖统一，坏处是测试替身和模块边界会越来越重。

建议：

- 在业务模块内定义窄接口，例如 AgentSessionStore、ConfigStore、WorkspaceCatalogStore、AuthStore。
- DBStore 继续实现所有接口，但调用方依赖窄接口。

### 21.3 Web Chat 双流复杂度高

`POST /api/chat/stream` 和 `/api/chat/subscribe` 同时存在，依靠 seq 去重和 session_events resume。功能强，但对事件格式一致性要求高。

建议：

- 把 ChatStreamEvent schema 独立成稳定协议文档。
- 为 event replay、dedup、termination metadata 增加端到端测试。
- 前端 store 的事件 reducer 可以独立测试。

### 21.4 Workspace/Sandbox 边界需要持续收敛

Workspace logical scope、RuntimeView、sandbox mount、snapshot、UI files list 之间的边界复杂，且多 backend 行为不同。

建议：

- 明确一个 canonical scope model：agent/project/session/path。
- 为每个 sandbox backend 建统一的 workspace sync contract test。
- UI 文件列表只展示 logical workspace，不直接依赖 runtime path。

### 21.5 ConfigRecord JSON 灵活但缺少 schema 防线

`configs` 表承载多种 kind。扩展快，但 schema 约束弱。

建议：

- 每个 config kind 建立 typed validator。
- 保存前统一 normalize。
- UI 和后端共享字段含义文档，避免出现兼容性字段漂移。

## 22. 阅读代码建议

如果要快速理解系统，建议按这个顺序读：

1. `cmd/fastclaw/main.go`
2. `internal/gateway/gateway.go`
3. `internal/gateway/userspace.go`
4. `internal/setup/server.go`
5. `internal/api/server.go` 和 `internal/api/openai.go`
6. `internal/auth/auth.go`
7. `internal/store/store.go`
8. `internal/session/manager.go`
9. `internal/agent/loop.go`
10. `internal/agent/tools`
11. `internal/workspace/workspace.go`、`runtime_view.go`、`catalog_*`
12. `internal/sandbox/executor.go`、`lifecycle.go`
13. `internal/channels/base.go`、`internal/gateway/routing.go`
14. `web/src/app/layout.tsx`、`web/src/components/app-shell.tsx`
15. `web/src/components/chat-screen.tsx`
16. `web/src/hooks/useChatStream.ts`
17. `web/src/api/*`

这条路径基本覆盖了从进程启动、HTTP 暴露、身份解析、用户运行时、Agent turn、存储、workspace/sandbox，到前端聊天 UI 的完整闭环。
