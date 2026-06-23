# dev 分支 channel 后续补丁评估

Author: wwj
Date: 2026-06-23
Status: Proposed

## 1. 背景

本轮查看 `dev` 分支在 `51c38faad173979195bc555787e2b0018f7c6113` 之后的提交，目标是区分：

- 已纳入 `channels` 独立建表方案的改动；
- 与 channel 无直接关系但值得补的高优先级修复；
- 不能原样 cherry-pick、需要结合本地代码重新落的改动。

本地当前已有差异：

- `docs/spark/2026-06-23-channels-dedicated-table-design.md` 已覆盖 channel 独立表。
- 本地已有 `/api/admin/chats?limit=&offset=` 分页契约和 `ListAdminChatSessionsPage`，不纳入 upstream `c3a2510` 的分页改造。
- 本地已有 `sessions.chatter_user_id` 字段和 `store.WithChatterUserID` 写入路径，但 session 列表/读取还没有完整覆盖 parent user 查看 child app_user 会话的场景。

## 2. 建议优先补的提交

### 2.1 `c8cdc45` apply_patch 禁止读写 identity files

意图：`apply_patch` 的 `readForPatch` / `writeForPatch` 也必须走 identity file 拦截，避免通过 patch 工具读取或改写 `SOUL.md`、`IDENTITY.md`、`AGENTS.md`、`agent.json` 等身份文件。

本地现状：

- `internal/agent/tools/apply_patch.go` 的 schema 文案说 identity files 可 Add/Update、不可 Delete/Move。
- `readForPatch` 当前会读取 system file。
- `writeForPatch` 当前会保存单段 system file，并 mirror 到 disk。

建议：追。这个是安全修复，改动小，风险低。

实施点：

- 在 `readForPatch(ctx, path)` 开头调用 `r.identityFileBlocked(path)`，命中则返回 `IdentityFileRefusal`。
- 在 `writeForPatch(ctx, path, content)` 开头同样拦截。
- 同步调整 `applyPatchToolDescription`，不要再宣称 identity files 可 Add/Update。

验证：

- 增加或补充 apply_patch 测试：patch 读取/更新 `SOUL.md`、`IDENTITY.md`、`agent.json` 均被拒绝。

### 2.2 `ee806d8` IM channels 未配置 admins 时不再全员 admin

意图：IM channel 没有配置 `admins[channel]` 时，不应把所有聊天者视为 admin。默认应回退到 FastClaw owner 身份判断，否则群聊/公开 IM 入口的任意用户都能执行 write slash。

本地现状：

- `internal/agent/slash.go:isAdminChatter` 中，IM channel 未配置 allowlist 时仍 `return true`。
- 注释也明确保留 legacy unrestricted behavior。

建议：追。这个是权限边界修复。

实施点：

- 未配置 allowlist 时改为 `return msg.UserID != "" && msg.UserID == a.ownerUserID`。
- 注意 channel 独立表和 chatter 归一化后，`msg.UserID` 在 IM 入站路径应是 FastClaw user id；如果仍是平台原始 id，owner fallback 不会生效，需要先确认 gateway `resolveChatter` / shared identity 路径。

验证：

- 未配置 admins：非 owner IM 用户执行 `/model`、`/personality`、`/compact` 被拒。
- owner 或明确在 `admins[channel]` 中的用户仍可执行。

### 2.3 `f3f51a6` 私聊 `/new` / `/reset` 允许 chatter 自己重置

意图：`/new` / `/reset` 在 DM 中只影响当前 chatter 自己的会话，不应要求 admin；群聊里仍会影响共享会话，继续要求 owner/admin。

本地现状：

- `writeSlashCommands` 包含 `/new` / `/reset`。
- `handleSlashCommand` 直接用 `writeSlashCommands[cmd] && !a.isAdminChatter(msg)` 拦截。

建议：追。它和 `ee806d8` 配套，否则安全修复后普通私聊用户无法重开自己的 session。

实施点：

- 新增 `slashRequiresAdmin(cmd, msg)`：
  - 非 write command 返回 false；
  - `/new` / `/reset` 且 `msg.PeerKind != "group"` 返回 false；
  - 其他 write command 返回 true。
- 替换当前 gate。
- 更新 `/help` 文案。

验证：

- DM `/reset` 不要求 admin。
- group `/reset` 仍要求 admin。
- `/model` 在 DM 仍要求 admin。

### 2.4 `8e3625c` ContextBuilder fallback 用 agent ID 而不是 display name

意图：`ContextBuilder` 读取 agent file fallback 时必须用数据库 agent id。传 display name 会导致 `GetAgentFile` 的 agent owner fallback 查不到行，进而系统提示词丢失 `SOUL.md` / `IDENTITY.md`。

本地待查点：

- 重点检查 `internal/agent/loop.go:ReloadWorkspaceFiles` 或重建 `ContextBuilder` 的路径。
- 如果存在 `ctxBuilder.agentID = a.name` 或等价 display name 赋值，改为 `a.agentID`。

建议：追。属于 ID/name 混淆修复，改动应很小。

验证：

- 构造 agent display name 与 id 不同的场景，`BuildSystemPrompt` 能读到 owner bucket 下的 `SOUL.md` / `IDENTITY.md`。

### 2.5 `9d673c1` 明确 media refs 时跳过 workspace fallback 扫描

意图：当 `splitMediaFromReply` 已从 assistant markdown 中解析出明确图片引用时，不应再执行基于 mtime 的 `appendRecentWorkspaceMedia`，否则 sandbox mount/restart 刷新 mtime 后会把旧图也发到 IM。

本地现状：

- `internal/gateway/gateway.go` 当前无条件执行：

```go
items = appendRecentWorkspaceMedia(ctx, g.workspace.Store, task.AgentID, task.Message.ProjectID, workspaceSessionKey, turnStart, items)
```

建议：追。这个是实际媒体发送错误修复。

实施点：

- 改为 `if len(items) == 0 { items = appendRecentWorkspaceMedia(...) }`。
- 保留 fallback 作为"模型生成图片但回复里没显式 markdown 引用"的兜底。

验证：

- 回复中包含 `![x](file.png)` 时只发送该文件。
- 回复不含显式图片引用但本 turn 生成了图片时，fallback 仍发送最近图片。

### 2.6 `61c9e5c` chatter timezone 用于历史消息 timestamp 和 runtime context

意图：系统 prompt 的 current time、历史消息 `[time]` 前缀、runtime context 都应使用当前 chatter 的 timezone，而不是 owner 或 server local。

本地现状：

- `ContextBuilder` 已有 `SetTimezoneResolver` 和 `chatterLocation(chatterUID)`。
- `BuildSystemPromptAs` 使用 chatter timezone。
- `BuildRuntimeContext(channel, chatID)` 当前仍没有显式 chatter 参数。
- 需要检查 `withMessageTimestamps` 是否仍通过 registry 当前 user 或 owner 间接取 timezone。

建议：追，但按本地已有实现做最小补丁，不要引入 upstream `267fcd4` 的 prompt 大重构。

实施点：

- 增加 `BuildRuntimeContextAs(chatterUID, channel, chatID)`，`BuildRuntimeContext` 调它并传默认 user。
- 历史消息 timestamp 函数显式接收 `chatterUID`，不要从 registry 的可变状态隐式取。
- 在 plan / non-stream / stream 三条 agent turn 路径传入当前 `chatterUID`。

验证：

- 增加测试：`USER.md` 中 `Timezone: Asia/Shanghai` 时，历史消息 UTC 时间转成上海时间。
- runtime context 输出 `Timezone: Asia/Shanghai`。

### 2.7 `00dc3ff` admin chats 返回 chatter/owner externalId

意图：`/api/chats` / `/api/admin/chats` 的 session entry 返回 `chatterUserId`、`chatterExternalId`、`chatterDisplayName`、`ownerExternalId`，方便上层 SaaS 把 FastClaw identity 映射回外部用户。

本地现状：

- 本地只有 `/api/admin/chats` 和 `/api/chat/sessions`，没有 upstream 的 `/api/chats` 路由。
- `sessions.chatter_user_id` 已存在，但 `ListSessions` 当前没有 scan `chatter_user_id`。
- `ListAdminChatSessionsPage` 当前 join `users u ON u.id = s.user_id`，返回 owner username/displayName/email，但没有 `external_id`，也没有 join `s.chatter_user_id` 对应用户。
- 前端 `AdminChatSessionEntry` 类型没有 externalId 字段。

建议：追，但只落到本地真实接口：优先补 `/api/admin/chats`。普通 chat sidebar 暂时不需要 externalId，除非产品明确要展示/回传。

实施点：

- `AdminChatSessionRecord` 增加：
  - `OwnerExternalID`
  - `ChatterUserID`
  - `ChatterExternalID`
  - `ChatterDisplayName`
- `ListAdminChatSessionsPage`：
  - select `COALESCE(u.external_id, '')` 作为 owner external id；
  - left join `users cu ON cu.id = s.chatter_user_id`；
  - select `s.chatter_user_id`、`cu.external_id`、`cu.display_name`。
- `handleAdminChats` 输出非空字段：
  - `ownerExternalId`
  - `chatterUserId`
  - `chatterExternalId`
  - `chatterDisplayName`
- `web/src/api/chat.ts` 类型补字段。UI 是否展示可暂不做，保证调用方可读。

验证：

- 插入一条 `sessions.chatter_user_id` 不同于 `sessions.user_id` 的会话，`/api/admin/chats` 返回两个 identity 的 external id。

## 3. 中高优先级但需成组评估的 session 修复

### 3.1 `05ed1b1` + `84a179f` + `f94119f` + `e18620e`

意图：

- parent web user 能在侧边栏看到 child app_user 产生的 sessions。
- 打开历史时按 session 实际 owner 读取 messages/archive。
- 只能读取 caller 自己或 caller 的 child app_user，避免通过 session_key 越权读其他人的会话。
- 缓存 owner 解析，避免 N+1。

本地现状：

- admin chats 已经从 DB 层分页 join sessions，不再靠 owner pair fan-out。
- 普通 agent chat sidebar 仍走 `ag.WebChatSessions()` -> `StoreAdapter.ListWebSessions()` -> `ListSessions(userID, agentID)`。
- `ListSessions` 只查 `WHERE user_id = ? AND agent_id = ?`，不会包含 child app_user。
- `StoreAdapter` 没有 `LookupSessionOwner`，`GetSession` / `ListMessages` 仍按 adapter user 读。
- 本地 `GetUserByExternal(ctx, apikeyID, externalID)` 是按 API key 查 app_user，不是 upstream 那种按 `owner_user_id + external_id` 查 historical chatter；不能直接套 `81c90af` / `bf9cfb3` 的同名调用语义。

建议：如果 app_user / API key / IM channel 绑定是核心路径，应作为一组补。不要只补 `84a179f`，必须同时补 `f94119f` 的权限校验。

本地落法：

- Store 增加 `LookupSessionOwner(ctx, agentID, sessionKey)`。
- `StoreAdapter` 增加 `resolveSessionOwner` + cache，并校验 owner 是 `a.userID` 或 `GetUser(owner).OwnerUserID == a.userID`。
- `GetSession` / `ListMessages` 使用 resolved owner。
- 是否修改 `ListSessions` 包含 child app_user，要看产品期望：如果 owner 的 agent sidebar 要看到 app_user 会话，则按 upstream 补；如果只在 admin chats 看，暂不改。
- historical chatter 迁移如果也要做，需要先设计本地的 external identity 查找接口，不能复用当前 `GetUserByExternal(apikeyID, externalID)`。

验证：

- parent 能读 child app_user session history。
- parent 不能通过伪造 session_key 读非 child 用户 session。
- admin chats 仍能分页列出所有会话。

## 4. 暂不纳入的分页改造

`c3a2510` 先不追。本地已经有 `/api/admin/chats?limit=&offset=`、`ListAdminChatSessionsPage` 和对应 UI，直接引入 upstream 的 `/api/chats` / `page&pageSize` 改造会和当前契约冲突。

本轮不设计、不实现 `/api/chat` 或 `/api/chats` 的新增分页能力。

## 5. 暂不建议原样补

- `267fcd4`：不是纯 prompt 模块化，混入 chatbot 工具白名单、WeChat 图片、timezone 双写、debug env、iteration cap；且新文件过大。只拆 `61c9e5c` 需要的 timezone 小补丁。
- `9803455`：`set_preference` 会让模型保存任意 key/value，示例包含 API key，返回值还可能回显敏感值；需要重新设计 allowlist 和脱敏。
- `31cf360`：MCP UI 单文件 456 行，不符合当前文件行数限制；要做就拆组件后再落。
- `49f187b`：CI 优化，和当前目标无关。

## 6. 建议实施顺序

1. 安全小补丁：`c8cdc45`、`ee806d8`、`f3f51a6`。
2. 正确性小补丁：`8e3625c`、`9d673c1`。
3. timezone 小补丁：`61c9e5c` 中和 timestamp/runtime context 相关的部分。
4. admin chats identity 字段：按本地 `/api/admin/chats` 契约落 `00dc3ff`。
5. app_user session owner 读取链：成组评估并补 `05ed1b1` / `84a179f` / `f94119f` / `e18620e`。
