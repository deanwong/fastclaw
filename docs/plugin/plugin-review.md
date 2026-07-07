# Plugin 实现 Review 与同类框架差异对比

> 评审对象：`internal/plugin/`（协议、进程、manager、各 adapter）、gateway 接线（`internal/gateway/gateway.go`）、HTTP 层（`internal/setup/handlers_plugins.go`）、前端（`web/src/app/plugins/`）、`plugins/` 目录下的 5 个实体插件。
> 对比对象：OpenClaw、Claude Code plugins、Model Context Protocol (MCP)。
> 日期：2026-07-07（首版 2026-07-06 已归档为下文历史备注）。

---

## 0. 距离上一版的变化

- 本次全面复核了 `internal/plugin/**` 全部 7 个文件、gateway 接线、setup handlers、前端页面，以及 `plugins/` 目录下的 5 个具体插件（`cognee`、`fastclaw-plugin-demo`、`mem0`、`openclaw-plugin-demo`、`post-turn-echo-demo`）。
- 上一版的 8 类问题 **全部仍存在**。
- 本次新增 7 项来自代码/插件仓的具体问题（第 3 节 3.1–3.7），其中 2 项（3.1 manifest schema 不兼容 → mem0 加载失败；3.7 Ctrl-C 无法退出）已在实机复现为 P0 bug。
- `docs/plugin/plugin-config-schema.md`、`plugin-trust-and-boundaries.md`、`plugins/config-schema-demo/` 等文件目前**未被 review 覆盖**——它们是未提交的探索性草稿，落地时应回到本 review 的清单上再对齐一次。

---

## 0.1 本次修复进度（2026-07-07 追加）

按 §5 的优先级表逐条推进，当前状态：

| 项 | 优先级 | 状态 | 交付 |
|---|---|---|---|
| 3.7 Ctrl-C 挂死（独立进程组 + drain pending + 二次 SIGINT 强退） | P0 | ✅ 已修 | `internal/plugin/process_unix.go`（新增）、`process_windows.go`（新增）、`process.go` 加 `setProcessGroup`、`readLoop` 退出时 drain pending、`Stop` 用 `sync.Once` + 非阻塞 send；`cmd/fastclaw/main.go` 换掉 `signal.NotifyContext`，第二次 Ctrl-C `os.Exit(130)` |
| 3.1 mem0 schema 不兼容 → 静默加载失败 | P0 | ✅ 已修 | `ManifestConfigDef` 新增 `UnmarshalJSON` 支持 bare-value / struct 两种形式；`Default` 从 `string` 改 `json.RawMessage`（顺带解 3.2）；`plugins/mem0/plugin.json` 重写为 struct 形式 |
| 3.4 Process 的锁 / 生命周期（writeMu、Stop 幂等、drain 非阻塞） | P0 | ✅ 已修 | `process.go`：`writeMu` 独立、`Stop` 用 `sync.Once`、pending drain 用非阻塞 select |
| 2.1 目录名 vs `manifest.ID` 一致性 | P0 | ✅ 已修 | `loadManifest` 强校验 `manifest.ID == filepath.Base(dir)`；`Discover` 里失败从 `slog.Warn` 提到 `slog.Error`；重复 id 加告警 |
| 2.3 崩溃时在途 `Call` 挂死 | P0（合并 3.7） | ✅ 已修 | `readLoop` 退出时统一 drain pending，给每个 pending ch 发 `plugin exited` |
| 2.2 配置改动不热生效 | P1 | ✅ 已修 | 新增 `Manager.UpdatePluginConfig`；`setup.PluginController` interface + `handleUpdatePlugin` 在保存 config 后调用 |
| 3.5 `handleListPlugins` 与 manager 视角脱节 | P1 | ✅ 已修 | `handleListPlugins` / `handleListHookPlugins` 优先走 `PluginController.PluginsInfo()`，`status` 从 `Process.IsRunning()` 推导；manager 未注入时保留原文件扫描 fallback |
| 3.2 `Default` 只能是 string | P1 | ✅ 已修 | 与 3.1 一并 —— `Default` 已改 `json.RawMessage`，数字 / 布尔默认值保留原始 JSON 类型 |
| 3.3 `plugins/` 目录规范化 | P1 | ✅ 部分修 | 新增 `plugins/README.md` 讲规范；补齐 `fastclaw-plugin-demo` / `openclaw-plugin-demo` / `post-turn-echo-demo` / `mem0` 的 `README.md`；新增 `internal/plugin/manager_test.go` 覆盖两种 config 形式 + 目录名校验 + 遍历 `plugins/` 所有 `plugin.json` 的 lint 测试。**未做**：`plugins/_template/` 脚手架、`command` 可执行性 CI 校验 |
| 2.5 `initialize` 版本协商 | P2 | ✅ 已修 | 新增 `ProtocolVersion = "2026-07-07"` 常量；`InitializeParams` 加 `protocolVersion` + `host{name,version}`；`InitializeResult` 新增用于解析插件回声；`Manifest` 新增可选 `protocolVersion` + `minHostVersion`；`Manager` 加 `HostInfo` + `SetHostInfo` + `DefaultHostInfo` 包级 var；cmd 层在 `runGateway` 顶部注入 `plugin.DefaultHostInfo`；不匹配的 manifest 在 `Discover` 阶段直接 reject，插件在 initialize 回声不同版本时 `slog.Warn` |
| 2.4 stdout 行上限 | P2 | ✅ 已修 | 缓冲上限从 1 MB 抬到 16 MB（`pluginStdoutMaxLine`），超限时 `bufio.ErrTooLong` 用 `slog.Error` 明确报出 |
| 3.6 `command` 支持数组 / shell-aware 切分 | P2 | ✅ 已修 | `Manifest.Command` 改为 `CommandSpec`（`[]string`）；`UnmarshalJSON` 接受 string 或数组；string 形式用自实现的 POSIX-style shell 切分器（单双引号、反斜杠转义）；含空格路径的插件安装不再炸；附单测覆盖 |
| ListProviders 只吞 `-32601` | P2 | ✅ 已修 | 新增 `isMethodNotFound` 用 `errors.As(*RPCError)` 精确识别 code=`-32601`；其它错误正常传播；附单测 |
| 2.6 信任模型 / 沙箱、2.7 与 MCP 定位边界、2.8 剩余 | P3 | ⏸ 保留 | 需要产品 / 协议层决策，不在本次代码修复范围 |

**测试**：`go build ./...`、`go test ./internal/plugin/... ./internal/setup/...` 全绿。

**分 PR 建议**（按改动粒度）：
1. Ctrl-C 挂死修复（3.7 + 3.4 + 2.3 合并）：`internal/plugin/process*.go`、`cmd/fastclaw/main.go`
2. Manifest / manager 收紧（3.1 + 2.1 + 3.2 + 3.5 + 2.2）：`internal/plugin/manager.go`、`internal/setup/{server.go,handlers_plugins.go}`、`cmd/fastclaw/main.go`、`plugins/mem0/plugin.json`、`internal/plugin/manager_test.go`
3. P2 协议 & 命令健壮性（2.4 + 3.6 + 2.5 + ListProviders）：`internal/plugin/{process.go,manager.go,protocol.go}`
4. 文档（3.3）：`plugins/README.md`、四份插件 README、本 review 更新

---

## 附录 A：Plugin 与主进程的整体调用图

本节把 plugin 子进程如何和 fastclaw 主进程连起来、以及四个扩展点（tool / channel / provider / hook）各自的调用路径讲清楚。所有代码位置以 `internal/plugin/` 与 `internal/gateway/gateway.go` 当前版本为准。

### A.1 顶层视图：一个插件的生命周期

```
                fastclaw 主进程                              plugin 子进程
                                                            (独立 OS 进程)
   ┌──────────────────────────────────┐
   │ gateway.Run()                    │
   │  └─ pluginMgr = NewManager(bus)  │
   │     Discover(paths)  ──扫描目录── plugin.json                              
   │     ApplyConfig(cfg) ──合并用户配置──                                       
   │     StartAll(ctx)                │  fork/exec ─────► ┌──────────────────┐
   │      ├─ NewProcess               │                  │  stdin  (读)     │
   │      ├─ Start → exec.Cmd         │                  │  stdout (写)     │
   │      │   stdin/stdout/stderr Pipe│◄──── stderr ─────┤  stderr (日志)   │
   │      ├─ readLoop  goroutine ─────┤                  │                  │
   │      ├─ logStderr goroutine ─────┤                  │  event loop:     │
   │      └─ Call("initialize",cfg)   │──JSON-RPC req──► │   read stdin     │
   │                                  │◄──JSON-RPC res── │   dispatch       │
   │                                  │                  │   write stdout   │
   │  RegisterPluginTools/Providers/  │  更多 JSON-RPC   │                  │
   │  Hooks/ChannelAdapter …          │  按需 round-trip │                  │
   │                                  │                  │                  │
   │  ctx.Done()                      │                  │                  │
   │  StopAll()                       │                  │                  │
   │   ├─ Call("shutdown")            │─────────────────►│  cleanup, exit   │
   │   ├─ stdin.Close()               │                  │                  │
   │   └─ Wait / Kill on timeout      │                  └──────────────────┘
   └──────────────────────────────────┘
```

**关键 primitive**（在 `internal/plugin/process.go` 里）：

- `Call(method, params)`：同步请求，塞进 pending map，等 `readLoop` 派发响应。
- `Notify(method, params)`：单向通知，没有 id、不等回应。
- `readLoop`：唯一的 stdout 消费者。分派 `id != nil` 的 response 到 pending，其余走 `onNotify` 回到 `manager.handleNotification`。
- `SetNotifyHandler`：`Manager.StartAll` 里注册；所有插件→主进程的**主动通知**都汇到这里再分发。

### A.2 消息方向与谁发起

| 方向 | 类型 | 例子 | 触发方 |
|---|---|---|---|
| 主 → 插件 | Request（等回应）| `initialize`、`shutdown`、`tool.list`、`tool.execute`、`provider.list`、`provider.execute`、`channel.send`、`hook.register`、`hook.fire`（同步 hook 点）| 主进程主动发 |
| 主 → 插件 | Notification（不等）| `hook.fire`（异步 hook 点）| 主进程主动发 |
| 插件 → 主 | Notification（不等）| `message.inbound`（channel 插件收到用户消息）、`chat.send`（hook 插件推送后续消息）| 插件主动发 |
| 插件 → 主 | Response | 上一列所有 Request 的回应 | 由主进程 Request 触发 |

**没有** 插件 → 主的 Request——协议里插件不能向主进程发起需要主进程返值的调用。所有 “插件想让主进程做事” 都通过 notification（`message.inbound` / `chat.send`）触发，主进程随后可能会用另一次 Request 走回来。

### A.3 四个扩展点各自的调用路径

#### A.3.1 Tool 插件——被 agent 主动调用的 “函数”

用户消息进 agent、LLM 决定 “我要调用 `mem0_get_memory`”，然后走：

```
LLM chose a tool call
      │
      ▼
agent tool registry ──► registered fn (在 tool_adapter.go)
      │
      │  fn(ctx, args json.RawMessage) string
      │
      ▼
Manager.ExecuteTool(pluginID, name, args)
      │  JSON-RPC Call "tool.execute"
      ▼
plugin.process ──stdin──►  plugin 子进程执行工具
plugin.process ◄──stdout── {"result":"..."}
      │
      ▼
tool result 回到 agent loop 作为 tool_result message
```

`RegisterPluginTools` 在 gateway 启动时对每个 tool 插件调一次 `tool.list`，把返回的每个工具用 `qualifiedName = pluginID + "_" + name` 注册进 tool registry。如果 tool 名跟 built-in 撞名，plugin 版本会**覆盖** built-in（`tool_adapter.go:42`）——这是有意的 override。

#### A.3.2 Channel 插件——双向的 IM/聊天入口

Channel 插件同时承担 “收” 和 “发” 两个方向。它不像 tool 被 agent 拉起来，而是**长期驻留、按事件驱动**。

```
用户在插件负责的渠道发消息 (feishu / discord / wecom / …)
      │
      ▼
plugin 子进程通过自己的 SDK 拿到消息
      │
      │  发 notification "message.inbound"
      ▼
Manager.handleNotification("message.inbound")
      │  组装 bus.InboundMessage
      ▼
bus.Inbound ──► userspace → agent loop → LLM → tool calls … → 最终回复
      │
      ▼
channel manager 找 “这个 channel 对应的 Channel 实现” = ChannelAdapter
      │
      ▼
ChannelAdapter.SendMessage(msg)
      │
      ▼
Manager.SendToChannel(pluginID, chatID, text)
      │  JSON-RPC Call "channel.send"
      ▼
plugin 子进程 ──通过 SDK 调 IM 平台 API─► 用户看到回复
```

关键点：
- 插件在 `channels.Channel` 接口层被抽象成 `ChannelAdapter`（`channel_adapter.go`），channel manager 完全不知道背后是插件还是内置 channel。
- Adapter 的 `Start` 只是阻塞等 ctx 完事——真正的接收动作在插件子进程里做，通过 `message.inbound` notification 主动推。
- 对比 tool：**tool 是同步 request/response、单次；channel 是双向长连接**。

#### A.3.3 Provider 插件——填充 “tool 类别下的一个后端” 的槽位

**先解释 provider 是干嘛的**：fastclaw 里有一批 “抽象工具类别”——`web_search`、`image_gen`、`web_fetch`、`tts`。每个类别只对 LLM 暴露一个工具（例如就叫 `web_search`），但背后可以配 **多家实现**：exa、brave、tavily、searxng…… 每家实现就是一个 provider。运行时用 `Chain` 把 “按顺序尝试 provider A → 失败 fallback 到 B” 编排起来（`internal/toolproviders/registry.go`）。

Provider 插件让 **第三方用一个子进程实现一个新 provider**（比如接一个私有的 kagi 客户端），插进已有的 chain 里去，跟内置的 exa/brave 走同一条 fallback 逻辑。

```
LLM 选中类别工具 (例如 web_search)
      │
      ▼
tool fn = chain.Execute(ctx, args)
      │
      │  按 Chain.Order 顺序试各 provider
      ▼
Provider(kagi).Execute(req)     ← 这里 Provider 可能是插件适配器
      │
      ▼    (是插件时)
pluginProvider.Execute → Manager.ExecuteProvider(pluginID, params)
      │  params.Config 是本次 tenant 的凭证（每次都发，插件不许缓存）
      │  JSON-RPC Call "provider.execute"
      ▼
plugin 子进程 ── HTTP → kagi API ──► 拿结果
      │
      ▼
{text, error, retriable} 回到 pluginProvider.Execute
      │
      ├─ err ≠ nil / retriable=true → 抛 toolproviders.Retry(err)
      │                                → chain 继续下一个 provider
      └─ text ≠ "" → 直接返回给 tool fn
```

**关键差异 vs tool 插件**：
- tool 插件的工具**直接**变成 LLM 可见工具（`mem0_get_memory`）；
- provider 插件的能力**间接**通过一个类别工具（`web_search`）被 LLM 使用，而且和 built-in provider **可互换 + 可 fallback**。
- provider 的 config（API key / endpoint / options / model）不是 initialize 时一次性下发，而是**每次 `provider.execute` 都随参重发**——这是显式的多租户设计，插件不能在自己进程里缓存凭证。

`RegisterPluginProviders`（`provider_adapter.go:66`）在 gateway 启动时对所有 tool-capable 插件（是的，capability 复用 `tool` 名字）调一次 `provider.list`，把每个 `{category, name}` 组合注册进全局 `toolProviderRegistry`。冲突（同 category+name 已注册）时**替换** built-in——允许插件有意覆盖。

#### A.3.4 Hook 插件——插到 agent loop 的 5 个生命周期点

Hook 让插件**观察或修改** agent 在跑一轮对话时的关键时刻。5 个点定义在 `hook_adapter.go:15-21`：

| 点 | 时机 | 同步/异步 | 用例 |
|---|---|---|---|
| `before_model_call` | 调 LLM 前 | **同步**（等回应，可改 messages）| 注入长期记忆（mem0/cognee）、注入系统提示 |
| `after_model_call` | LLM 回应后 | 异步 | 观测、日志、指标 |
| `before_tool_call` | 调 tool 前 | **同步**（可改 messages）| 参数改写、权限拦截 |
| `after_tool_call` | tool 返回后 | 异步 | 记录 tool 使用、审计 |
| `post_turn` | 一整轮 agent turn 结束 | 异步 | 追加内容（TTS 音频、翻译、总结）→ 通过 `chat.send` 推送 |

```
agent loop 到某个 hook point
      │
      ▼
HookRegistry.Fire(point, hookContext)
      │
      ▼
每个已注册的 HookFunc（含 plugin hook adapter 注册的那个）
      │
      ├─ 同步点：Manager.Process.Call("hook.fire", params)  ── 10s timeout
      │            │
      │            ▼
      │         plugin 子进程处理，返回 {messages: [...]}
      │            │
      │            ▼
      │         如果 messages 非空，覆盖 hc.Messages
      │
      └─ 异步点：Manager.Process.Notify("hook.fire", params)  ── fire-and-forget
                   │
                   ▼
                plugin 处理（可选发 chat.send 通知回来）
```

Hook 插件是**唯一带 per-agent opt-in 的扩展点**：`RegisterPluginHooks(ctx, mgr, pluginID, agentRegistry, agentName)` 是 per-agent 调用的，agent 主动列出想开哪些 hook 插件才装（`userspace` 层）。tool / channel / provider 都是系统级全局注册，粒度差异是特意的。

**`chat.send` 是 hook 的伴生机制**：`post_turn` 异步 hook 里插件可以主动发 `chat.send` notification，`Manager.handleNotification` 把它转成 `bus.OutboundMessage` 塞进 `bus.Outbound`，走跟 agent 主回复同一条出站路径。为了让 chat.send 的消息**排在** agent 主回复之后（不是之前抢镜），加了 50ms 默认延迟（`manager.go:26,431`），可通过 `FASTCLAW_PLUGIN_CHAT_SEND_DELAY_MS` 调。

### A.4 四个扩展点的关系总览

```
                              plugin 子进程
                                    │
        ┌───────────────┬───────────┼──────────────┬──────────────┐
        │               │           │              │              │
       tool           channel    provider         hook       (可组合，同一
        │               │           │              │        插件多 capability)
        ▼               ▼           ▼              ▼
  agent 可见工具  IM 双向接入   tool 类别的      agent loop
  （直接 LLM 可调用）          一个后端          切面 (5 点)
                              (间接被 LLM 用)
        │               │           │              │
        └── 系统级全局 ──┘           └── 系统级全局 ─┴── per-agent opt-in
```

**一个插件可以同时有多个 capability**——例如 `cognee` 同时是 `hook` 和 `tool`（`plugins/cognee/plugin.json`），一个 `plugins/xxx` 目录起一个子进程，通过 `capabilities: ["hook", "tool"]` 承担多重角色。

### A.5 两条常见 “看起来相似但截然不同” 的路径

**tool 插件 vs provider 插件**：都能被 LLM 用到工具——区别在于 tool 插件**新增一个工具**，provider 插件**替换/扩充一个已有类别工具的后端**。要新加一个 `send_email` 能力就用 tool；要给已有的 `web_search` 换个搜索引擎就用 provider。

**message.inbound vs chat.send**（两者都是插件→主的 notification）：
- `message.inbound` = “有个新用户消息”，会**触发一次 agent turn**（走 agent loop、调 LLM、调工具、生成回复）。
- `chat.send` = “有一条已经准备好的消息要发出去”，**跳过 agent**，直接进 `bus.Outbound`。适合 post-turn hook 追加内容，不该用它来 “把用户输入喂给 agent”。

搞混这两者会有很难调的 bug：用 `chat.send` 想触发 agent 时永远没反应；用 `message.inbound` 想追加内容会造成 agent 重跑一轮。

---

## 1. 当前实现概述

FastClaw 的 plugin 是 **独立子进程 + JSON-RPC 2.0 over stdin/stdout** 的扩展机制，与 skill / skill-pack（Markdown 内容包）是两套完全独立的系统。

- **清单**：每个插件目录一个 `plugin.json`（`manager.go:39`），必填 `id`、`command`；`type` / `capabilities` 决定扩展点。
- **进程**：`exec.CommandContext` 按 `strings.Fields` 切分 `command` 启动（`process.go:62`），newline-delimited JSON-RPC，1 MB stdout buffer（`process.go:96–97`）。
- **扩展点**：`tool`（`tool.list` / `tool.execute`）、`channel`（`channel.send` + `message.inbound`）、`provider`（`provider.list` / `provider.execute`，填充 web_search / image_gen 等 slot）、`hook`（5 个生命周期点，`before_*` 同步、其余异步）。
- **生命周期**：`Discover → ApplyConfig → StartAll(initialize) → 各子系统注册 → StopAll`（gateway 启动/退出时各一次，`gateway.go:653-677`）。
- **权限**：hook 插件按 agent opt-in（默认拒绝，理由充分）；tool/provider/channel 插件系统级全局生效。
- **多租户**：provider 调用每次重发凭证（`ProviderConfigWire`），插件不得缓存——这一点设计正确。

**整体判断**：架构方向与 MCP 高度一致（子进程隔离、stdio JSON-RPC、`initialize` 握手、动态 `tool.list`），是三个对比框架里最贴近 “协议化子进程” 的一种。相较 OpenClaw 的 in-process 模型，隔离性更好；相较 Claude Code 的 “静态文件包 + 委托 MCP/LSP”，则更自成体系。但工程细节离 MCP 的成熟度仍有明显差距（版本协商缺失、崩溃恢复缺失、写读锁未分离等）。

---

## 2. 上一版遗留问题的现状

| 项 | 状态 | 说明 / 代码位置 |
|---|---|---|
| 2.1 目录名与 `manifest.ID` 不一致导致启用/禁用静默失效 | 🔴 仍存在 | `handlers_plugins.go:33,53,162` 用 `entry.Name()` 作 key；`manager.go:108` 用 `manifest.ID`。二者不一致时 `ApplyConfig` 静默 no-op。 |
| 2.2 配置改动不热生效，`status` 为假 | 🟠 仍存在 | `handleUpdatePlugin` 只写 config，`ApplyConfig` / `StartAll` 在 setup 层无调用；`status` 从 `enabled` 推导，不查 `Process.IsRunning()`。 |
| 2.3 进程崩溃无恢复，pending 悬挂 | 🟠 仍存在 | `process.go:249-253` 的 `readLoop` defer 只置 `running=false`，未 drain `pending`。 |
| 2.4 1 MB stdout 行上限 | 🟡 仍存在 | `process.go:97` 硬编码 1 MB。 |
| 2.5 无版本 / 能力协商 | 🟡 仍存在 | `InitializeParams` 只有 `Config`；无 `protocolVersion` / `apiVersion` / `minHostVersion`。 |
| 2.6 信任模型 / 沙箱偏弱 | 🟡 仍存在 | 无签名、无 checksum、无按能力批准；仅 hook 有 per-agent opt-in。 |
| 2.7 与 MCP 扩展点重叠 | 🟡 仍存在 | plugin.tool 与 `ResolvedAgent.MCPServers` 二条并行路径。 |
| 2.8 其它（重复 ID 静默覆盖、写入作用域） | 🟡 仍存在 | `manager.go:107-112` 无冲突告警。 |

---

## 3. 本次新增的问题

### 3.1 `plugins/mem0/plugin.json` 与 manifest schema 不兼容 → mem0 静默加载失败 —— 🔴 P0 Bug

`internal/plugin/manager.go:47` 把 `config` 字段声明为 `map[string]ManifestConfigDef`（结构体值）。而 `plugins/mem0/plugin.json` 里写的是 bare value 形式：

```json
"config": {
  "url": "http://127.0.0.1:8100",
  "apiKey": "",
  "topK": 5
}
```

Go `json.Unmarshal` 直接报 `cannot unmarshal string into Go struct field Manifest.config of type main.ManifestConfigDef`，`loadManifest` 返回 error，`Discover` 走 `slog.Warn("plugin: skip directory", ...)` 静默把 mem0 拒掉——**mem0 不会出现在插件列表里，enable/disable 无从谈起，也就没人能发现它没跑**（本次通过独立 Go 程序在 `plugins/mem0/plugin.json` 上复现了这个错误）。

`plugins/cognee/plugin.json`、`plugins/fastclaw-plugin-demo/plugin.json` 等用了 struct 形式（`{"type":"string","default":"..."}`）能正常解析。也就是说仓库同时存在**两种互不兼容的 config schema**，而 loader 只支持一种。

**建议（择一）**：
- (a) 把 `ConfigSchema` 改成 `map[string]json.RawMessage` 或 `map[string]interface{}`，代码里再按 “struct 形态 / bare-value 形态” 两种做兼容解析——短期不动插件仓，风险最小。
- (b) 修 `plugins/mem0/plugin.json` 让它符合 struct schema，并同时在 `loadManifest` 加更强的错误暴露（不能再 skip directory 就静默）。

配合 3.2、3.3 更彻底。

### 3.2 `ManifestConfigDef.Default` 只能是 string，导致 number/boolean 默认值全被写成字符串 —— 🟠 P1

`manager.go:52-58` 里 `Default string`。查 `plugins/cognee/plugin.json`：

```json
"topK":        { "type": "number",  "default": "3"    },
"autoRecall":  { "type": "boolean", "default": "true" },
"minScore":    { "type": "number",  "default": "0.3"  }
```

数字/布尔默认值都被迫写成字符串。这带来两个下游后果：
- 插件端（`plugins/cognee/plugin.py`）必须自己做 `int(cfg["topK"])` / 字符串→bool 转换，容易漏。
- 前端 JSON 编辑（`web/src/app/plugins/page.tsx:203` 是纯 `JSON.parse(configJson)`）不知道字段真实类型，用户改完可能是 `"3"` 也可能是 `3`，把类型漂移直接放到运行时。

**建议**：`Default` 改成 `json.RawMessage` 或 `interface{}`，保留原始类型；写入 initialize 时按 `type` 做一次校验/转换。

### 3.3 `plugins/` 目录规范化程度差异大 —— 🟠 P1

同一个 5 个实体插件的仓库，规范度落差极大：

| 插件 | plugin.json 完整性 | README / 文档 | 示例配置 | 语言 | 备注 |
|---|---|---|---|---|---|
| `cognee` | 完整（19 个字段、`sensitive` 齐、`AGENTS.md.example`） | ✅ `README.md` 2.9 KB + `AGENTS.md.example` 5.8 KB | ✅ | Python | 但 numeric/bool 默认值全被字符串化（见 3.2）|
| `fastclaw-plugin-demo` | 极简 `"config": {}` | ❌ | ❌ | Python | tool 类；文档缺失，示例不够 |
| `mem0` | **schema 不兼容**（见 3.1） | ❌ | ❌ | Python | 加载失败，用户看不到 |
| `openclaw-plugin-demo` | 命令引用 `../../tools/openclaw-plugin-bridge/proxy.js` | ❌ | ❌ | Node | 相对路径 + 无 README，二次上手障碍大 |
| `post-turn-echo-demo` | 无 `config` 字段 | ❌ | ❌ | Python | 示例最干净、注释最好，可作为 hook 类骨架 |

**共通问题**：
- 5 个插件里只有 1 个（cognee）有 README。demo 类应当带最小 “协议解释 + 运行方法 + 期望环境” 段落，否则新插件作者只能反推源码。
- 没有仓库级的 `plugins/README.md` 说明 “每个插件应含什么、命名规范、demo 与生产插件的差别”。
- 缺少 “模板插件” 目录（例如 `plugins/_template/`），让作者可以 `cp -r` 起步。
- 没有 CI 校验：`plugin.json` 是否合法、`id` 是否等于目录名、`command` 是否可执行、`capabilities` 是否与 host 已知集合相符——只要有一步 lint，就能拦掉 3.1 那种事故。

**建议**：
1. 在 `plugins/` 加一个 `README.md`，说明规范；再加一个 `_template/` 目录（可基于 `post-turn-echo-demo` 精简）作为脚手架。
2. `mem0` 补齐 README + 修正 schema；`fastclaw-plugin-demo` / `openclaw-plugin-demo` 各补一份 3–5 段的 README。
3. 增加一个 `go test ./internal/plugin` 或 pre-commit lint，遍历 `plugins/*/plugin.json` 尝试 unmarshal，并断言 `id == filepath.Base(dir)`。这一条对 3.1 是根治性的。

### 3.4 `process.go` 的锁与生命周期缺陷 —— 🔴 P0（属进程层根因）

复盘 `process.go` 得到 3 个具体缺陷：

1. **stdin 写锁与 readLoop 分派锁共用同一个 `p.mu`**（`process.go:139-141` vs `process.go:276-278`）。若插件 stdin 缓冲被填满、`Write` 阻塞在 `p.mu` 内，`readLoop` 收到响应后也拿不到锁去分派——**互相锁死**。应拆一个独立 `writeMu`。
2. **`Stop` 里的 pending drain 用无缓冲 send**（`process.go:235` `ch <- &Response{Error: ...}`）。`pending` 里的 ch 是 `make(chan *Response, 1)`（`process.go:118`）；如果这时正好有一条响应已经塞进 ch（缓冲满）而调用方 ctx 也刚超时，Stop 就会阻塞在这里。应改为 `select { case ch <- ...: default: }`。
3. **`Stop` 不幂等**。两个 goroutine 同时进 `Stop` 都会通过 `running` 检查、各发一次 shutdown、各 Kill 一次。`Kill` 幂等但状态机不干净。应用 `sync.Once` 或原子标志包住。

另外补一条 warning：**`readLoop` 退出时未 drain pending**（`process.go:249-253`），子进程崩溃时所有在途 `Call` 只能靠调用方 ctx 兜底。tool.execute / provider.execute 用调用方 ctx，最坏可长时间阻塞一个 agent turn。已在上一版 2.3 提到，这里放在同一条 P0 内合并处理更集中。

### 3.5 `handleListPlugins` 与 manager 视角脱节 —— 🟠 P1

`handlers_plugins.go:14-76` 完全绕开 manager：直接 `os.ReadDir(pluginsDir)` + `os.ReadFile(plugin.json)`。含义：

- manager 因 manifest 无效而 skip 的插件（3.1 的 mem0）UI 仍然会列出来，且显示为 stopped 或按 config 显示为 running；**UI 展示与实际运行状态完全对不上**。
- 目录名与 manifest.ID 不一致的插件（2.1）UI 用目录名操作，manager 用 manifest.ID，前后不通。

**建议**：`handleListPlugins` 走 `pluginMgr.Plugins()`，附 `Process.IsRunning()` 做 `status`。这一步顺带把 2.1、2.2、3.1 三条的 UI 侧统一解决。

### 3.6 `strings.Fields` 切 `command` 无法处理含空格路径 —— 🟡 P2

`process.go:62`：`parts := strings.Fields(p.manifest.Command)`。`plugins/openclaw-plugin-demo` 的 command 已经引用相对路径 `../../tools/openclaw-plugin-bridge/proxy.js`；一旦用户装到含空格目录（`~/Application Support/...`）就直接炸。

**建议**：manifest 允许 `command` 是 `string | []string`；string 形式改用 shell-aware 切分（如 `github.com/google/shlex`）。

### 3.7 Ctrl-C 无法退出进程，需要 `kill -9` —— 🔴 P0（实机复现）

**现象**：终端里跑 `fastclaw`，按 Ctrl-C 后日志打出 `shutdown signal received, entering drain mode`，紧接着所有 Python plugin 抛 `KeyboardInterrupt`，然后**主进程挂死不返回**。用户再按 `^C^C^C` 全部被吞掉，只能用 `kill -9` 或关终端。

真实日志片段：

```
^Ctime=... level=INFO msg="shutdown signal received, entering drain mode"
time=... level=INFO msg="plugin stderr" plugin=cognee line="Traceback (most recent call last):"
time=... level=INFO msg="plugin stderr" plugin=cognee line="  File \".../cognee/plugin.py\", line 802, in main"
time=... level=INFO msg="plugin stderr" plugin=cognee line="    for line in sys.stdin:"
time=... level=INFO msg="plugin stderr" plugin=cognee line=KeyboardInterrupt
time=... level=INFO msg="plugin stderr" plugin=fastclaw-plugin-demo line=KeyboardInterrupt
^C^C^C   ← 无响应
```

**根因链（三个缺陷叠加，缺一不至于挂到 kill -9）**：

**(a) SIGINT 被广播到整个进程组**——`process.go:68` 用 `exec.CommandContext` 启动子进程，**没有设 `SysProcAttr{Setpgid: true}`**（`grep -rn SysProcAttr internal/plugin/` 为空）。Linux 下 `fork+exec` 出的子进程默认继承父进程的进程组 ID，终端 Ctrl-C 内核会把 SIGINT 发给**整个前台进程组**，主进程和所有 plugin **同时**收到。plugin 在 `for line in sys.stdin:` 上被打断抛 `KeyboardInterrupt` **瞬间死掉**，这时主进程根本还没来得及发 `MethodShutdown` RPC——`plugin.py` 里的 `elif method == "shutdown":` 清理分支永远走不到。

**(b) plugin 死掉后主进程在途 `Call` 永远返回不了**（真正挂死的地方）——子进程死 → `readLoop.Scan()` 收 EOF 退出 → `process.go:249-253` 的 defer 只把 `running=false`，**从来不 drain `pending`**。任何这时在 `process.go:149` `select { case resp := <-ch: }` 上等着的 `Call()` 就永远卡住。这里雪上加霜的是：`hook.fire` 有 10s timeout（`hook_adapter.go:38`）能自己解开，但 `tool.execute` / `provider.execute` / `channel.send` 全部用调用方 ctx（`manager.go:295,333,352`），**没有独立超时**——只要调用方 ctx 没超时，这些 Call 就永远挂。挂着的 Call 拖住 agent turn；agent turn 拖住 `taskQueue.Drain(drainCtx)`（`gateway.go:668`）；某些收尾还可能拖住 `wg.Wait()`（`gateway.go:674`）永远不返回。

**(c) 二次 Ctrl-C 打不掉进程**（用户被彻底困住）——`cmd/fastclaw/main.go:271` 用 `signal.NotifyContext(ctx, SIGINT, SIGTERM)`。Go 的 `NotifyContext` 在 `stop()` 被调用前会**一直**拦截这两个信号；`defer stop()` 又要等 `runAgentGateway` 返回才跑。用户卡在 `gw.Run(ctx)` 出不来 → 后续 `^C^C^C` 全部被 Go signal 层**默默吞掉**，用户失去 escape hatch。

**验证方式**：
- 独立进程组缺失：`grep -rn 'SysProcAttr\|Setpgid' internal/plugin/ cmd/fastclaw/` → 无输出。
- pending 未 drain：`process.go:248-253` defer 里没有遍历 `p.pending`。
- 二次 SIGINT 无兜底：`cmd/fastclaw/main.go:273-277` 的 goroutine 只做了 `StartDrain()` + 打一行日志，没有第二次触发的强退分支。

**建议（三条必须一起打，缺一挂死概率显著下降但仍存在）**：

1. **让 plugin 子进程独立进程组**——`process.go:68` 之后加：
   ```go
   cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
   ```
   这样终端 SIGINT 不再直接送到 plugin。plugin 只在主进程发 `MethodShutdown` RPC 或 stdin 关闭后才退，恢复正规 `Call("shutdown") → Wait/Kill` 链路，plugin 内的 shutdown 清理逻辑（cognee 的向量库 flush 等）能真正跑到。
   
   Windows/darwin 需要各自的等价处理（darwin 上 `Setpgid: true` 同样可用；Windows 需要 `CreationFlags: CREATE_NEW_PROCESS_GROUP`）——建议 build tag 分平台。

2. **`readLoop` 退出时 drain `pending`**——把 `process.go:249-253` 的 defer 改成：
   ```go
   defer func() {
       p.mu.Lock()
       p.running = false
       for id, ch := range p.pending {
           select {
           case ch <- &Response{Error: &RPCError{Code: -1, Message: "plugin exited"}}:
           default:
           }
           delete(p.pending, id)
       }
       p.mu.Unlock()
   }()
   ```
   注意用非阻塞 select（`pending` 的 chan 是 buffer=1，可能已被 `Stop()` 里的 drain 抢先塞满，正常路径也可能有响应已到）。这条与 3.4 第 4 点是同一处代码，落地时**要合并**成一次修改。

3. **二次 SIGINT 强退兜底**——把 `cmd/fastclaw/main.go:271-277` 改造：不用 `signal.NotifyContext`，改自己开 `signal.Notify(sigCh, SIGINT, SIGTERM)`。第一次触发调 `cancel()` 走 graceful drain；**第二次直接 `os.Exit(130)`**（130 是 128+SIGINT 的约定 exit code）。这是 kubectl / docker / containerd 通行的兜底做法，给用户一个必然生效的 escape hatch，任何未来的挂死也能砸掉。

**优先级**：三条都是 P0，但从"最小改动 → 最大止血"排序应当是 (1) → (2) → (3)。单独打 (1) 能修 95% 的正常 Ctrl-C 场景；(2) 修子进程崩溃/OOM 场景；(3) 是最后一道防线。

---

## 4. 与同类框架的差异对比

（无变化，与上版一致。保留供参照。）

| 维度 | FastClaw plugin | OpenClaw | Claude Code | MCP |
|---|---|---|---|---|
| 清单 | `plugin.json`（必填 `id`,`command`） | `openclaw.plugin.json`（`id`+`configSchema`）+ `package.json` | `.claude-plugin/plugin.json`（仅 `name` 必填，可省） | 无静态清单，`initialize`+`*/list` 动态 |
| 进程模型 | **子进程**，stdio JSON-RPC 2.0 | **in-process** JS 模块 | 静态文件包；组件走子进程/MCP/LSP | **子进程 stdio** 或独立 HTTP server |
| 扩展点 | tool / channel / provider / hook(5) | tool / channel / 多种 provider / hook / gateway method / CLI / service / slot | skill / agent / hook / MCP / LSP / monitor / theme / bin | tool / resource / prompt (+ client roots / sampling) |
| 发现/安装 | 手动放目录，无 registry；UI 安装为占位 | ClawHub + npm/git/local；`plugins.allow/deny` | marketplace.json + 缓存拷贝；4 种 scope | host 配置指向命令/URL，运行时发现 |
| 启用/禁用 | 写 config，**不热生效**（需重启） | `plugins enable` 即时 | `enable/disable` 即时 | 由 host 配置增删 |
| 版本/兼容 | **无**协商；靠 “未知方法即不支持” | `compat.pluginApi`+`minHostVersion` semver + 适配器 | `version` 或 git SHA + 逐特性 min-version | date-string `protocolVersion` 协商 + 降级 |
| 权限/安全 | hook per-agent opt-in；其余全局；无沙箱/批准 | 按调用 `requireApproval` + install policy | scope 信任门 + 敏感入 keychain + agent 限制 | human-in-loop SHOULD + Origin 校验 |
| 凭证/多租户 | provider 每调用重发凭证（正确）；插件 initialize 单份全局 config | 单用户自托管 | 单用户 CLI | 协议不定义，委托 transport |
| 崩溃恢复 | **无**重启/心跳；崩溃时在途调用靠 ctx 超时 | 需 `gateway restart` | 组件级由各自机制 | transport 级生命周期定义清晰 |

### 关键结论

1. **方向正确**：子进程 + stdio JSON-RPC + `initialize` 握手 + 动态 `tool.list`，本质是 “MCP 的近亲”，隔离性优于 OpenClaw。
2. **协议成熟度落后于 MCP**：缺版本协商、缺 transport 级生命周期语义、行大小上限过死。
3. **发现/安装/热生效落后于 OpenClaw 与 Claude Code**：无 registry、无热生效、`status` 失真。skill-pack 侧已有 registry，plugin 侧应对齐。
4. **`plugins/` 仓库本身规范度弱**：schema 分裂、README 稀缺、无模板、无 lint。这是 3.1 事故的土壤。
5. **安全模型偏 “信任本地管理员”**：可接受，但需显式文档化。

---

## 5. 建议优先级（综合代码 + `plugins/` 规范度）

| 优先级 | 项 | 出处 | 一句话行动 |
|---|---|---|---|
| **P0** | Ctrl-C 挂死进程，需要 kill -9 | 3.7 | plugin 子进程用 `Setpgid: true` 独立进程组；`readLoop` 退出时 drain pending；`main.go` 二次 SIGINT 直接 `os.Exit(130)` |
| **P0** | 修 `mem0` schema 与 loader 不兼容 → 静默加载失败 | 3.1 | 让 `ConfigSchema` 兼容 bare-value 形式，或修 `plugins/mem0/plugin.json`；同时 `loadManifest` 失败应 error 而非静默 |
| **P0** | 修 `Process` 的三处锁/生命周期缺陷 | 3.4 + 2.3 | 拆 `writeMu`；`Stop` drain 用非阻塞 send；`Stop` 用 `sync.Once`；`readLoop` 退出时也 drain pending（与 3.7 第 2 条合并） |
| **P0** | 修目录名 vs `manifest.ID` 一致性 | 2.1 | `loadManifest` 强校验 `manifest.ID == filepath.Base(dir)`，不一致直接拒绝加载 |
| **P1** | 配置改动热生效 + `status` 读真实进程状态 | 2.2 + 3.5 | `handleUpdatePlugin` 之后走 manager stop→apply→start；`handleListPlugins` 改问 manager |
| **P1** | `Default` 支持非 string 类型 | 3.2 | `Default` 改 `json.RawMessage`；initialize 时按 `type` 校验 |
| **P1** | `plugins/` 目录规范化 | 3.3 | 加 `plugins/README.md` + `plugins/_template/`；补齐 5 个插件的 README；补一个 lint 单测遍历 `plugin.json` |
| **P2** | `initialize` 版本协商 + `apiVersion`/`minHostVersion` | 2.5 | 协议加 `protocolVersion` 与 host 版本，加载时校验 |
| **P2** | stdout 行上限调大 / 流式解析 | 2.4 | 至少 16 MB，或换 `json.Decoder`；超限给明确日志 |
| **P2** | `command` shell-aware 切分或支持数组形式 | 3.6 | 引 `shlex`，或 `command` 兼容 `[]string` |
| **P2** | `ListProviders` 只吞 `-32601` | 上版 2.5 尾 | 识别 method-not-found 才 tolerate，网络/超时错误正常上报 |
| **P3** | 明确并文档化信任模型；把 hook 的 per-agent opt-in 推广到 tool/channel/provider | 2.6 | 决定 “plugins 目录 = 可信管理员” 是否可接受；写清 |
| **P3** | 界定 plugin-tool 与 MCP-server 的定位边界 | 2.7 | 长期评估让 plugin.tool 直接复用 MCP |
| **P3** | 重复 ID 告警、写入作用域核实、安装流程 | 2.8 | Discover 遇重复 ID 报 warn；前端 “Install Plugin” 接线或删除 |

**首个 PR 建议范围**：3.7（Ctrl-C 挂死）单独打一个 PR，最紧急、影响所有开发者日常，且 3 条子改动都集中在 `internal/plugin/process.go` + `cmd/fastclaw/main.go`，改动很小。3.7 的第 2 条（`readLoop` drain pending）顺手把 3.4 的第 4 点吞掉。剩余 P0（3.1 schema 兼容 / 3.4 Process 锁 / 2.1 目录名一致性）可以打包成第二个 PR，都不改协议、不动 UI，改动集中在 `internal/plugin/`。P1 的 3 条各自成一个 PR 更合适。
