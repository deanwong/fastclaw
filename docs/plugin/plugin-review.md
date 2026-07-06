# Plugin 实现 Review 与同类框架差异对比

> 评审对象：`internal/plugin/`（协议、进程、manager、各 adapter）、gateway 接线（`internal/gateway/gateway.go`、`userspace.go`）、HTTP 层（`internal/setup/handlers_plugins.go`）、前端（`web/src/app/plugins/`）。
> 对比对象：OpenClaw、Claude Code plugins、Model Context Protocol (MCP)。
> 日期：2026-07-06

---

## 1. 当前实现概述

FastClaw 的 plugin 是**独立子进程 + JSON-RPC 2.0 over stdin/stdout** 的扩展机制，与 skill / skill-pack（Markdown 内容包）是两套完全独立的系统。

- **清单**：每个插件目录一个 `plugin.json`（`manager.go:37`），必填 `id`、`command`；`type` / `capabilities` 决定扩展点。
- **进程**：`exec.CommandContext` 按空白切分 `command` 启动，newline-delimited JSON-RPC，1MB stdout buffer（`process.go:62-107`）。
- **扩展点**：`tool`（`tool.list`/`tool.execute`）、`channel`（`channel.send` + `message.inbound`）、`provider`（`provider.list`/`provider.execute`，填充 web_search/image_gen 等 slot）、`hook`（5 个生命周期点，`before_*` 同步、其余异步）。
- **生命周期**：`Discover → ApplyConfig → StartAll(initialize) → 注册进各子系统 → StopAll`（gateway 启动/退出时各一次，`gateway.go:653-677`）。
- **权限**：hook 插件**按 agent opt-in**（`userspace.go:846`，默认拒绝，理由充分）；tool/provider/channel 插件系统级全局生效。
- **多租户**：provider 调用每次重发凭证（`ProviderConfigWire`），插件不得缓存——这一点设计正确。

**整体判断**：架构方向与 MCP 高度一致（子进程隔离、stdio JSON-RPC、`initialize` 握手、动态 `tool.list`），是三个对比框架里最贴近“协议化子进程”的一种。相较 OpenClaw 的 in-process 模型，隔离性更好；相较 Claude Code 的“静态文件包 + 委托给 MCP/LSP”，则更自成体系。

---

## 2. 发现的问题

### 2.1 目录名与 manifest.ID 不一致会导致启用/禁用静默失效 —— 🔴 Bug

- Manager 以 **`manifest.ID`** 为 map key（`manager.go:107` `m.plugins[manifest.ID]`），`ApplyConfig` 也按此 key 查找（`manager.go:125`）。
- 但 HTTP 层用**目录名**作 id：`handleListPlugins`/`handleUpdatePlugin` 直接用 `entry.Name()` / `r.PathValue("id")`（`handlers_plugins.go`），前端拿到并回写的 `Plugins.Entries[id]` 也就是目录名。
- 若 `plugin.json` 里的 `id` 与其所在目录名不同，UI 写入 `Entries[目录名]`，而 `ApplyConfig` 查 `m.plugins[manifest.ID]` → 命不中 → **开关点了没反应，静默 no-op**。

**建议**：二选一——(a) 发现时强制 `manifest.ID == 目录名`，不一致则拒绝加载并告警；或 (b) HTTP 层也解析 `plugin.json` 用真正的 `manifest.ID`。推荐 (a)，与 Claude Code / OpenClaw“id 即 canonical key”的约定一致。

### 2.2 配置改动不热生效，且 `status` 是假的 —— 🟠 中

- `handleUpdatePlugin` 只写配置，**没有**回调 manager 的 `ApplyConfig` + 重启/停起进程（`grep StartAll/ApplyConfig` 在 `internal/setup/` 与 `reload.go` 中均无命中）。改 enabled/config 后必须**重启 gateway** 才生效。
- `handleListPlugins` 的 `status` 字段是从 config 的 `enabled` 推导（`enabled?"running":"stopped"`），**不是查真实进程状态**。插件崩溃后 UI 仍显示 “running”。
- 对比：OpenClaw `plugins enable` 会即时装载；Claude Code `enable/disable` 即时生效。

**建议**：update 后触发一次 manager 层的 reconfigure（至少对该 id 做 stop→apply→start）；`status` 改为读 `Process.IsRunning()`。若短期不做热生效，UI 应明确提示“需重启生效”。

### 2.3 进程崩溃无恢复，且崩溃时在途调用可能悬挂 —— 🟠 中

- 无重启/健康检查。子进程意外退出后 `readLoop` 只把 `running=false`（`process.go:249-253`），**没有** drain `pending` map（drain 只在 `Stop` 里做，`process.go:233`）。
- 结果：进程在一次 `Call` 途中崩溃时，该调用的 pending channel 永远收不到响应，只能靠调用方 `ctx` 超时兜底。同步 hook 有 10s 超时（`hook_adapter.go:38`）尚可；但 `tool.execute`/`provider.execute` 用的是调用方 ctx，最坏可长时间阻塞一个 agent turn。
- 对比：MCP 明确定义 transport 级生命周期（stdio 关闭 → SIGTERM → SIGKILL）；生产级实现通常带重启退避与心跳。

**建议**：`readLoop` 退出时也 drain `pending`（返回“plugin exited”错误）；加进程退出监听 + 有限次重启退避；可选加心跳/`ping`。

### 2.4 1MB stdout 行上限会让大结果“毒死”插件 —— 🟡 低

`process.go:97` 把 scanner buffer 固定为 1MB。单条 JSON-RPC 消息（例如超大 `tool.execute` 结果）超过 1MB 时 `Scan` 返回错误、`readLoop` 直接退出、插件被判死。

**建议**：调大上限或改用长度前缀 / `json.Decoder` 流式解析；至少在超限时给出明确日志而非静默判死。

### 2.5 缺少版本 / 能力协商 —— 🟡 低（设计缺口）

`initialize` 只发 `{config}`，没有 `protocolVersion`、host 版本、也没有能力协商回执。清单里没有 `minHostVersion` / `apiVersion` / `compat` 字段。

- 对比：MCP 在 `initialize` 做版本协商并可失败降级；OpenClaw 有 `compat.pluginApi` + `minHostVersion` semver floor；Claude Code 有 `version` + 逐特性 `min-version`。
- 现状靠“方法未知即视为不支持”（`ListProviders` 吞掉 unknown-method，`manager.go:306`）做前向兼容——能用但脆弱，一旦要引入破坏性协议变更就没有抓手。

**建议**：`initialize` 增加 `protocolVersion` 与 host 版本；清单增加 `apiVersion`/`minHostVersion`，加载时校验并告警。

### 2.6 信任与沙箱模型偏弱 —— 🟡 低（需明确取舍）

- 插件即“放进目录就能起的任意可执行命令”，无签名、无 checksum、无沙箱、无按能力的运行时批准。信任边界 = “谁能写 plugins 目录”。
- tool/provider/channel 插件系统级全局生效，无 per-tenant / per-agent 门控（唯有 hook 做了 per-agent opt-in，值得肯定）。
- 对比：OpenClaw 有 `requireApproval` 的按调用批准 + install policy + 文件 owner 校验；Claude Code 有 install scope 信任对话框、`sensitive` 配置进 keychain、plugin agent 禁止声明 hooks/MCP/permissionMode；MCP 规范要求 human-in-the-loop。

**建议**：明确并文档化信任模型（是否假设 plugins 目录=可信管理员操作）；清单增加 `expectedIntegrity`/来源信息；考虑把 hook 那套 per-agent opt-in 推广到 tool/channel/provider；敏感 config 字段（已有 `Sensitive` 标记，`manager.go:55`）应确认在存储与日志中确实脱敏。

### 2.7 与 MCP 扩展点重叠 —— 🟡 低（架构层）

FastClaw 另有 per-agent MCP server 配置（`ResolvedAgent.MCPServers`）。于是“给 agent 加一个外部工具”有**两条并行路径**：plugin tool 与 MCP server，二者协议不同、生命周期不同、配置位置不同。

**建议**：文档层面清晰界定二者定位（例如：MCP 用于对接外部标准工具；plugin 用于 channel/provider/hook 这类 MCP 覆盖不到的宿主集成）。长期可评估让 plugin 的 tool 能力直接复用 MCP，减少一套自造协议的维护成本。

### 2.8 其它较小项

- `Discover` 对重复 `manifest.ID` 静默后者覆盖前者（`manager.go:107`），无冲突告警。
- `plugins/{id}` 写入作用域：`saveUserConfig` 对 super_admin 无 `actAs` 时写系统行（uid=""），与 gateway 读取的系统作用域一致；但若 `admin()` 放行了非 super_admin，写入会落到该用户作用域而 gateway 读不到。建议确认 `admin()` 仅限 super_admin，或显式强制系统作用域。
- 前端 `plugins/page.tsx` 的 “Install Plugin” 是未接线的占位按钮——无安装流程（对比 ClawHub / Claude Code marketplace）。注意 skill-pack 侧反而已有 SkillHub/ClawHub 等 registry，两套系统成熟度不对称。

---

## 3. 与同类框架的差异对比

| 维度 | FastClaw plugin | OpenClaw | Claude Code | MCP |
|---|---|---|---|---|
| 清单 | `plugin.json`（必填 `id`,`command`） | `openclaw.plugin.json`（`id`+`configSchema`）+ `package.json` | `.claude-plugin/plugin.json`（仅 `name` 必填，可省） | 无静态清单，`initialize`+`*/list` 动态 |
| 进程模型 | **子进程**，stdio JSON-RPC 2.0 | **in-process** JS 模块 | 静态文件包；组件走子进程/MCP/LSP | **子进程 stdio** 或独立 HTTP server |
| 扩展点 | tool / channel / provider / hook(5) | tool/channel/多种 provider/hook/gateway method/CLI/service/slot | skill/agent/hook/MCP/LSP/monitor/theme/bin | tool/resource/prompt(+client roots/sampling) |
| 发现/安装 | 手动放目录，无 registry；UI 安装为占位 | ClawHub + npm/git/local；`plugins.allow/deny` | marketplace.json + 缓存拷贝；4 种 scope | host 配置指向命令/URL，运行时发现 |
| 启用/禁用 | 写 config，**不热生效**（需重启） | `plugins enable` 即时 | `enable/disable` 即时 | 由 host 配置增删 |
| 版本/兼容 | **无**协商；靠“未知方法即不支持” | `compat.pluginApi`+`minHostVersion` semver + 适配器 | `version` 或 git SHA + 逐特性 min-version | date-string `protocolVersion` 协商+降级 |
| 权限/安全 | hook per-agent opt-in；其余全局；无沙箱/批准 | 按调用 `requireApproval` + install policy | scope 信任门 + 敏感入 keychain + agent 限制 | human-in-loop SHOULD + Origin 校验 |
| 凭证/多租户 | provider 每调用重发凭证（正确）；插件 initialize 单份全局 config | 单用户自托管 | 单用户 CLI | 协议不定义，委托 transport |
| 崩溃恢复 | **无**重启/心跳；崩溃时在途调用靠 ctx 超时 | 需 `gateway restart` | 组件级由各自机制 | transport 级生命周期定义清晰 |

### 关键结论

1. **方向正确**：子进程 + stdio JSON-RPC + `initialize` 握手 + 动态 `tool.list`，本质就是一个“MCP 的近亲”。隔离性优于 OpenClaw 的 in-process。
2. **协议成熟度落后于 MCP**：缺版本协商、缺 transport 级生命周期语义（崩溃 drain / 重启 / 心跳）、行大小上限过死。这几点 MCP 都已规范化，可直接借鉴。
3. **发现/安装/热生效落后于 OpenClaw 与 Claude Code**：无 registry、无热生效、`status` 失真。skill-pack 侧已有 registry，plugin 侧应对齐。
4. **安全模型偏“信任本地管理员”**：可接受，但需显式文档化；hook 的 per-agent opt-in 是亮点，值得推广到其它扩展点。
5. **存在一个明确 bug（2.1 目录名 vs manifest.ID）**，建议优先修复。

---

## 4. 建议优先级

| 优先级 | 项 | 出处 |
|---|---|---|
| P0 | 修目录名/manifest.ID 不一致导致开关失效 | 2.1 |
| P1 | 配置改动热生效 + `status` 读真实进程状态 | 2.2 |
| P1 | 崩溃时 drain pending + 进程退出监听/重启退避 | 2.3 |
| P2 | `initialize` 版本协商 + 清单 `apiVersion`/`minHostVersion` | 2.5 |
| P2 | stdout 行上限调大 / 流式解析 | 2.4 |
| P2 | 明确并文档化信任模型；敏感字段脱敏核实 | 2.6 |
| P3 | 界定 plugin-tool 与 MCP-server 的定位边界 | 2.7 |
| P3 | 重复 ID 告警、写入作用域核实、安装流程 | 2.8 |
