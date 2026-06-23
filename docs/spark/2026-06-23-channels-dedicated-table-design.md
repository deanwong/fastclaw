# Channels 独立建表设计方案

Author: wwj
Date: 2026-06-23
Status: Proposed

## 1. 背景

目前 IM 渠道绑定（Telegram / Discord / Slack / LINE / WeChat / Feishu / WeCom）的所有数据都存在 `configs` 表里，靠 `kind='channel'` 这个区分位和 JSON `data` blob 来承载渠道字段。

参考实现：upstream 作者在 commit `51c38fa` 起做了渠道独立建表的重构，并通过若干后续提交（`3f79959`、`030b654`、`35197e9`、`fb7d32c`、`47255ef`、`ee806d8`）演进到"单写 channels 表 + 强类型字段 + 跨渠道身份共享"的终态。后续 `416970b` / `07cc69d` 进一步把 `configs` 从三类混表精简为 provider/setting 专用表，和 channel 拆表是同一条收敛线，但本方案先不改 `configs` 原表结构。

我们项目尚未上线，没有迁移压力，因此本方案直接采用**一次性切换**：

- 新建 `channels` 表，承载所有渠道绑定。
- 同步移除 `configs.kind='channel'` 这一路（保留 `provider` / `setting`，它们不受影响）。
- 不写迁移逻辑、不双写、不兜底读旧表。
- 仓库当前比 upstream 多一个 `wecom` 渠道，本次一并纳入新表。

## 2. 现状梳理

### 2.1 `configs` 表当前承担的渠道职责

```sql
configs (
  id, kind, scope, user_id, agent_id, name, enabled,
  credential_key, data TEXT, created_at, updated_at,
  UNIQUE (kind, user_id, agent_id, name)
)
```

渠道相关时：

- `kind = 'channel'`
- `name` = 渠道类型（`telegram`/`wechat`/`wecom` …）
- `credential_key` = `AccountID`（bot username / app_id / ilink_bot_id）
- `data` 里塞 `ChannelConfig`（含 `BotToken`、`AppToken`、`Accounts` map）
- `UNIQUE(kind, user_id, agent_id, name)` 导致一个 `(user, agent, channelType)` 只能写一行，多账号被迫塞进 `Accounts` map

### 2.2 现状的痛点

1. **字段被 JSON 吞没**：`bot_token`、`base_url`、`platform_user_id` 都藏在 `data` 里，DB 层无法约束、无法索引、无法直查。
2. **唯一性约束错位**：约束是 `(kind, user_id, agent_id, name)`，但业务真正的唯一性是 `(channel_type, account_id)` —— 一个 Telegram bot 在全局只能绑一个 agent，但目前要靠应用层 `assertChannelCredentialUnique` 兜。
3. **多账号嵌套结构**：单行 `Accounts` map 让连接 / 断开 / 列举要 patch JSON，逻辑分散在 `handleConnectAgent*` / `handleDisconnectAgentChannel` 中（见 `internal/setup/handlers_agent_channels.go:306-348` 那段 `delete(cc.Accounts, accountID)` + rewrite-or-drop 分支）。
4. **路由查找走应用层 join**：`LookupChannelByCredential(channelType, credKey)` 实质是 `WHERE kind='channel' AND name=? AND credential_key=?`，索引 `idx_configs_credential(kind, credential_key)` 命中后还要在应用层解 JSON 拿 `bot_token`、`base_url`。
5. **scope 抽象与渠道语义错配**：`scope.SaveChannel` / `scope.Channels` 走的是 `system → user → agent → user-agent` 四层 merge 模型（disabled inner 行覆盖 outer），但渠道是绑定语义不是配置叠加语义，这层 merge 对渠道没有意义，反而让代码绕。
6. **缺少业务字段的扩展位**：跨渠道共享身份（`shared_identity`）、平台用户 ID（`platform_user_id`）等字段加进 `data` 不被强约束；upstream `fb7d32c` 引入这些字段时连续踩了 3 个 PostgreSQL bool→int 序列化坑（`256a610`、`3df4341`、`47255ef`）。

### 2.3 channel 拆出后的 `configs` 精简机会

channel 仍在 `configs` 表里时，`configs` 必须同时承担三套语义：

- provider / setting：按配置 scope 查找和 merge。
- channel：按 `(channel_type, account_id)` 路由入站消息。
- channel credential：靠 `credential_key` 加速 bot/account 查找。

channel 拆到 `channels` 表后，`credential_key` 的 channel 路由职责会消失；`user_id` / `agent_id` 也可以在后续收敛为单列 `scope_id`。这对应 upstream `416970b` / `07cc69d` 的意图：

- `416970b`：新增 `scope_id`，把 `user_id` / `agent_id` 的查找键合并为一列。
- `07cc69d`：删除 `user_id`、`agent_id`、`credential_key` 三列，`configs` 只保留 provider / setting。

不过本轮先不改 `configs` 原表结构，不删除 `user_id` / `agent_id` / `credential_key`，也不改 `configSelectCols`。原因是 channel 独立表已经能解决路由和强类型字段问题，`configs` 精简属于后续清理项，单独做更容易控制影响面。

## 3. 目标

1. 新建 `channels` 表，字段强类型，承担所有 IM 绑定数据。
2. `configs` 表不再承载 channel 读写路径；原表结构本轮先保持不动。
3. 一行 = 一个 `(channel_type, account_id)` 绑定，`UNIQUE(type, account_id)` 强制 DB 层约束。
4. Gateway 启动注册、入站路由 owner 查找、Setup 增删改查、Scope 包都切到新表，**单写单读**，不留兼容分支。
5. Schema 一次到位，覆盖 fastclaw 当前 6 个渠道 + gru-fs 自有的 `wecom`，且预留 upstream 已经验证过的 `shared_identity`、`platform_user_id`、`base_url` 等字段。

## 4. 表设计

### 4.1 `channels` 表 DDL

```sql
CREATE TABLE IF NOT EXISTS channels (
  id               TEXT PRIMARY KEY,
  user_id          TEXT NOT NULL DEFAULT '',  -- 绑定者（binder）的 u_xxx
  agent_id         TEXT NOT NULL DEFAULT '',  -- 绑到哪个 agent
  type             TEXT NOT NULL,             -- telegram/discord/slack/line/wechat/feishu/wecom
  account_id       TEXT NOT NULL,             -- bot 的唯一标识（username/app_id/ilink_bot_id）
  enabled          INTEGER NOT NULL DEFAULT 1, -- bool→int，跨 SQLite/PostgreSQL 统一
  bot_token        TEXT NOT NULL DEFAULT '',
  app_token        TEXT NOT NULL DEFAULT '',  -- Slack 的 app token / Feishu 的 app secret
  base_url         TEXT NOT NULL DEFAULT '',  -- wechat iLink / wecom 私有部署的 region 域名
  platform_user_id TEXT NOT NULL DEFAULT '',  -- wechat openID / 扫码登录方 user id
  encrypt_key      TEXT NOT NULL DEFAULT '',  -- Feishu webhook 加密 key
  use_long_conn    INTEGER NOT NULL DEFAULT 0, -- Feishu 长连接开关
  shared_identity  INTEGER NOT NULL DEFAULT 0, -- 跨渠道共用 session/memory（upstream 35197e9）
  data             TEXT NOT NULL DEFAULT '{}', -- 兜底扩展（adapter 私有字段）
  created_at       TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at       TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  UNIQUE (type, account_id)
);

CREATE INDEX IF NOT EXISTS idx_channels_user  ON channels (user_id, agent_id);
CREATE INDEX IF NOT EXISTS idx_channels_agent ON channels (agent_id);
```

### 4.2 字段决策说明

| 字段 | 为什么独立 |
|---|---|
| `bot_token` / `app_token` / `base_url` / `encrypt_key` / `use_long_conn` | adapter 启动时高频读取，独立列避免每次都解 JSON |
| `platform_user_id` | wechat iLink 路径需要 X-WECHAT-UIN，单独列可索引 |
| `shared_identity` | upstream 已验证的关键开关；写读路径都强类型 |
| `data` | 仍保留，承接未来 adapter 私有字段（例如 wecom 的 corp/agent 元信息），不强求一次性穷举 |
| `bool→int` | 全部 `INTEGER`。SQLite 隐式兼容 bool；PostgreSQL `pq` 驱动会把 Go `bool` 序列化成字符串 `"true"`/`"false"`，写入 `INTEGER` 列报语法错误。upstream 连踩 3 次（`256a610`/`3df4341`/`47255ef`）后才修干净，我们直接按 int 设计避坑 |

### 4.3 多账号建模变化

老模型：一行 `(user, agent, telegram)` + JSON `Accounts: {usernameA: {...}, usernameB: {...}}`

新模型：两行 `(user, agent, telegram, usernameA)` + `(user, agent, telegram, usernameB)`

好处：

- `UNIQUE(type, account_id)` 在 DB 层即可拦截"同一个 bot 被绑到两个 agent"。
- 列举/删除单个 account 不需要解 JSON patch。
- `LookupChannel(type, accountID)` 是一次主键查询，不再扫 JSON。

`config.ChannelConfig.Accounts` map 在内存模型保留（adapter 启动时要枚举），但**只在 adapter 启动路径临时聚合**，不再是存储形态。

### 4.4 `configs` 表暂不改

`416970b` / `07cc69d` 的 `scope_id` 精简方向和 channel 拆表有关，但本方案不把它作为必做项。落地 channel 独立表时：

- 保留现有 `configs` DDL。
- 保留 `configSelectCols` 中的 `user_id` / `agent_id` / `credential_key`。
- `provider` / `setting` 的 `SaveConfig`、`ListConfigs`、`GetConfigByName` 逻辑不动。
- 只保证 channel 相关代码不再写入或读取 `configs.kind='channel'`。

后续如果要清理 `configs`，再单独设计 `scope_id` 终态和表重建/兼容策略。

## 5. Store 层改动

### 5.1 新增 `ChannelRecord`

```go
// internal/store/store.go

type ChannelRecord struct {
    ID             string                 `json:"id"`
    UserID         string                 `json:"userId"`
    AgentID        string                 `json:"agentId"`
    Type           string                 `json:"type"`
    AccountID      string                 `json:"accountId"`
    Enabled        bool                   `json:"enabled"`
    BotToken       string                 `json:"botToken,omitempty"`
    AppToken       string                 `json:"appToken,omitempty"`
    BaseURL        string                 `json:"baseUrl,omitempty"`
    PlatformUserID string                 `json:"platformUserId,omitempty"`
    EncryptKey     string                 `json:"encryptKey,omitempty"`
    UseLongConn    bool                   `json:"useLongConn,omitempty"`
    SharedIdentity bool                   `json:"sharedIdentity,omitempty"`
    Data           map[string]interface{} `json:"data,omitempty"`
    CreatedAt      time.Time              `json:"createdAt"`
    UpdatedAt      time.Time              `json:"updatedAt"`
}
```

### 5.2 Store 接口新增 6 个方法

```go
// internal/store/store.go (Store interface)

// --- Channels (IM bot bindings) ---
ListChannels(ctx context.Context, userID, agentID string) ([]ChannelRecord, error)
ListAllChannels(ctx context.Context) ([]ChannelRecord, error)
ListChannelsByUser(ctx context.Context, userID string) ([]ChannelRecord, error)  // 反向：用户绑到外部 agent
GetChannel(ctx context.Context, id string) (*ChannelRecord, error)
SaveChannel(ctx context.Context, ch *ChannelRecord) error
DeleteChannel(ctx context.Context, id string) error
LookupChannel(ctx context.Context, channelType, accountID string) (*ChannelRecord, error)
```

### 5.3 Store 接口删除 1 个方法

```go
// 删除：
LookupChannelByCredential(ctx context.Context, channelType, credKey string) (*ConfigRecord, error)
```

`ListConfigs` / `QueryAllConfigs` / `ListConfigsByUser` 等通用方法保留（provider/setting 还用），但不再被任何渠道相关代码调用。

### 5.4 `SaveChannel` 的写法要点

- Postgres 用 `$N` 占位符，SQLite/MySQL 用 `?`，复用现有 `d.ph(n)` / `d.dialect` 模式。
- `INSERT ... ON CONFLICT (type, account_id) DO UPDATE SET ...` upsert。
- `Enabled` / `UseLongConn` / `SharedIdentity` 三个 bool **写入前显式转 `int`，读出时按 `int` scan 再转 `bool`**。
- `ID` 为空时生成 `ch_<10bytes hex>`（参考 upstream `randomChannelID`）。

### 5.5 `ConfigRecord` 暂不调整

本轮不改 `ConfigRecord` 和 `configs` 的 provider / setting 读写。只做 channel 路径切换：

- channel 新增、列表、删除、启动注册、入站路由全部走 `channels` 表。
- `scope.SaveChannel` / `scope.Channels` 删除或停止使用。
- `LookupChannelByCredential` 从 channel 业务路径移除；如果为了过渡保留接口，不再作为新代码依赖。

## 6. Gateway 层改动

### 6.1 启动注册 (`internal/gateway/gateway.go`)

替换 `registerChannelsFromStore`：

```go
func registerChannelsFromStore(st store.Store, mb *bus.MessageBus, chanMgr *channels.Manager) error {
    if st == nil { return nil }
    rows, err := st.ListAllChannels(context.Background())
    if err != nil { return err }
    for _, r := range rows {
        if !r.Enabled { continue }
        if err := registerChannelFromRecord(r, mb, chanMgr, st, false); err != nil {
            slog.Warn("register channel failed",
                "type", r.Type, "user_id", r.UserID, "agent_id", r.AgentID, "error", err)
        }
    }
    return nil
}
```

`allChannelRows` 直接删除。

### 6.2 适配器注册 (`internal/gateway/channels.go`)

`registerChannelInstance(rec store.ConfigRecord, ...)` → 替换为：

```go
func registerChannelFromRecord(rec store.ChannelRecord, mb *bus.MessageBus,
    chanMgr *channels.Manager, st store.Store, hot bool) error {
    cc := channelRecordToConfig(rec)
    switch rec.Type {
    case "telegram": return registerTelegramChannels(cc, mb, chanMgr, hot)
    case "discord":  return registerDiscordChannels(cc, mb, chanMgr, hot)
    case "slack":    return registerSlackChannels(cc, mb, chanMgr, hot)
    case "line":     return registerLINEChannels(cc, mb, chanMgr, hot)
    case "feishu":   return registerFeishuChannels(cc, mb, chanMgr, hot)
    case "wecom":    return registerWeComChannels(cc, mb, chanMgr, hot)
    case "wechat":
        // wechat 适配器 on-expired 回调签名当前接受 ConfigRecord；
        // 改一处签名让它直接接受 ChannelRecord，避免再合成 ConfigRecord。
        return registerWeChatChannels(rec, cc, mb, chanMgr, st, hot)
    }
    return nil
}
```

`channelRecordToConfig` 把 `ChannelRecord` 还原成 adapter 需要的 `config.ChannelConfig`：

- 顶层字段直接映射；
- `Accounts` map 写入**只有一项**：`{rec.AccountID: {BotToken, BaseURL, UserID, EncryptKey, UseLongConn}}`，让所有 adapter 走多账号代码路径，消除"老的单 bot 形态"分支。

### 6.3 路由 owner 查找 (`internal/gateway/routing.go`)

`resolveChannelOwner` 改为：

```go
func (g *Gateway) resolveChannelOwner(ctx context.Context, msg bus.InboundMessage) channelOwnerInfo {
    if g.store == nil { return channelOwnerInfo{} }
    ch, err := g.store.LookupChannel(ctx, msg.Channel, msg.AccountID)
    if err != nil || ch == nil {
        if err != nil && !errors.Is(err, store.ErrNotFound) {
            logx.Warn(ctx, "channel lookup failed", "channel", msg.Channel, "error", err)
        }
        return channelOwnerInfo{}
    }
    info := channelOwnerInfo{sharedIdentity: ch.SharedIdentity}
    if ch.UserID != "" { info.ownerID = ch.UserID; return info }
    if ch.AgentID != "" {
        if ar, _ := g.store.GetAgent(ctx, ch.AgentID); ar != nil {
            info.ownerID = ar.UserID
        }
    }
    return info
}
```

`channelOwnerInfo` 同 upstream `35197e9`：携带 `sharedIdentity` 给 `processInbound` 决定是否走身份共享路径。

### 6.4 Bindings 生成 (`internal/gateway/userspace.go`)

`bindingsFromChannelRows` 直接基于 `ChannelRecord` 重写：

```go
func bindingsFromChannelRows(ctx context.Context, st store.Store, userID string, agents []store.AgentRecord) []config.Binding {
    if st == nil { return nil }
    var out []config.Binding
    covered := make(map[string]bool, len(agents))
    for _, ar := range agents {
        covered[ar.ID] = true
        if rows, err := st.ListChannels(ctx, "", ar.ID); err == nil {
            out = append(out, expandChannelRecordBindings(rows)...)
        }
        if userID != "" {
            if rows, err := st.ListChannels(ctx, userID, ar.ID); err == nil {
                out = append(out, expandChannelRecordBindings(rows)...)
            }
        }
    }
    // 反向：用户绑到非自己拥有的 agent
    if userID != "" {
        if rows, err := st.ListChannelsByUser(ctx, userID); err == nil {
            for _, ch := range rows {
                if ch.AgentID == "" || covered[ch.AgentID] { continue }
                out = append(out, config.Binding{
                    AgentID: ch.AgentID,
                    Match:   config.Match{Channel: ch.Type, AccountID: ch.AccountID},
                })
            }
        }
    }
    return out
}
```

`expandChannelBindings(rows []store.ConfigRecord, ...)` 删除。

## 7. Setup 层改动

### 7.1 `internal/setup/handlers_agent_channels.go`

所有 `handleConnectAgent<Channel>` 把这一段：

```go
if err := scope.SaveChannel(r.Context(), s.dataStore, uid, aid, "telegram", credKey, true, cc); err != nil { ... }
...
if rec, _ := s.dataStore.LookupChannelByCredential(r.Context(), "telegram", credKey); rec != nil {
    s.hotRegisterChannel(*rec)
}
```

替换为：

```go
if err := s.saveChannelRecord(r.Context(), uid, aid, "telegram", username, true, cc); err != nil { ... }
if ch, _ := s.dataStore.LookupChannel(r.Context(), "telegram", username); ch != nil {
    s.hotRegisterChannel(*ch)  // 改签名收 ChannelRecord
}
```

新增 `saveChannelRecord` 内联在该文件：

```go
func (s *Server) saveChannelRecord(ctx context.Context, userID, agentID, chType, accountID string,
    enabled bool, cc config.ChannelConfig) error {
    if s.dataStore == nil { return nil }
    ch := &store.ChannelRecord{
        UserID:    userID,
        AgentID:   agentID,
        Type:      chType,
        AccountID: accountID,
        Enabled:   enabled,
        BotToken:  cc.BotToken,
        AppToken:  cc.AppToken,
    }
    if acct, ok := cc.Accounts[accountID]; ok {
        if ch.BotToken == "" { ch.BotToken = acct.BotToken }
        ch.BaseURL = acct.BaseURL
        ch.PlatformUserID = acct.UserID
        ch.EncryptKey = acct.EncryptKey
        ch.UseLongConn = acct.UseLongConn
    }
    return s.dataStore.SaveChannel(ctx, ch)
}
```

### 7.2 列表 `handleListAgentChannels`

```go
func (s *Server) handleListAgentChannels(w http.ResponseWriter, r *http.Request) {
    // ... 鉴权略
    caller := s.effectiveUserID(r)
    out := make([]channelOut, 0)
    if caller != "" {
        if rows, err := s.dataStore.ListChannels(r.Context(), caller, id); err == nil {
            out = append(out, flattenChannelRecords(rows, "agent")...)
        }
    }
    if rows, err := s.dataStore.ListChannels(r.Context(), "", id); err == nil {
        out = append(out, flattenChannelRecords(rows, "agent")...)
    }
    jsonResponse(w, http.StatusOK, map[string]any{"channels": out})
}
```

`flattenChannelRows(rows []store.ConfigRecord, ...)` 整个删除，新增 `flattenChannelRecords(rows []store.ChannelRecord, source string)`。

### 7.3 删除 `handleDisconnectAgentChannel`

老逻辑要解 JSON、patch `Accounts`、决定 "drop row vs rewrite row"。新逻辑：

```go
func (s *Server) handleDisconnectAgentChannel(w http.ResponseWriter, r *http.Request) {
    // ... 鉴权
    ch, err := s.dataStore.LookupChannel(r.Context(), channelType, accountID)
    if err != nil || ch == nil {
        jsonResponse(w, http.StatusNotFound, map[string]any{"error": "binding not found"})
        return
    }
    // 权限校验：ch.UserID 必须等于 uid 或 caller 是 platform admin
    if ch.UserID != uid && !isPlatformAdmin {
        jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your binding"})
        return
    }
    if err := s.dataStore.DeleteChannel(r.Context(), ch.ID); err != nil { ... }
    s.invalidateOwner(ch.UserID, ch.AgentID)
    s.hotUnregisterChannel(channelType, accountID)
    jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}
```

### 7.4 `internal/setup/handlers_scoped.go`

`handleCreateScopedChannel` / `handleUpdateScopedChannel` / `handleDeleteScopedChannel` 三个里所有 `scope.SaveChannelByScope` / `listConfigsByScope(..., KindChannel, ...)` 替换为直接对 `s.dataStore.SaveChannel` / `ListChannels` 操作 + `OwnershipFromScope` 转 `(uid, aid)`。

`rec.Kind != store.KindChannel` 这种校验全部删掉（不再混表）。

### 7.5 `hotRegisterChannel` 收口

`internal/setup/handlers_scoped.go` 里 `hotRegisterChannel(rec store.ConfigRecord)` 改签名为 `hotRegisterChannel(rec store.ChannelRecord)`；`apiResolver.RegisterChannelFromConfig` → `RegisterChannel(rec store.ChannelRecord)`（`cmd/fastclaw/main.go`）。

## 8. Scope 包改动

### 8.1 `internal/scope/scope.go`

删除：
- `Channels(ctx, st, userID, agentID)` 函数
- `SaveChannel(...)` / `SaveChannelByScope(...)` 函数
- `channelToConfig(r ConfigRecord) ChannelConfig`
- 包注释里 `kind="channel"` 那一段

`Setting` / `SaveSetting` / `Providers` / `SaveProvider` 保留不动。

### 8.2 反向影响

`scope.Channels` 之前的调用方：搜索后只在 gateway 边界使用，全部已经被新表 `ListChannels` / `ListAllChannels` 取代。

## 9. 渠道 adapter 改动

**原则：adapter 内部不动。** 适配器读的是 `config.ChannelConfig`（带 `Accounts` map），我们在 `channelRecordToConfig` 里聚合好再传入。

唯一需要微调：

- `registerWeChatChannels(rec store.ConfigRecord, cc, mb, chanMgr, st, hot)` 的第一个参数改为 `store.ChannelRecord` —— 因为 on-token-expired 回调里要拿 `rec.ID` 去更新行；新表里 `id` 字段语义不变，签名替换即可。

## 10. 一次性切换清单

按以下顺序提交（单 PR 拆 commit 也行）：

1. **Schema + Store**
   - `internal/store/store.go`：加 `ChannelRecord` + 7 个接口方法、删 `LookupChannelByCredential`。
   - `internal/store/database.go`：加 `channels` 表 DDL + 索引；实现 7 个方法（dialect-aware 占位符 + bool→int）。
   - 移除 `migrateChannelsFromConfigs` 之类的代码（不存在则跳过）。
   - 测试：`internal/store/channels_test.go` —— upsert / unique 冲突 / bool 字段往返 / ListChannels 过滤。

2. **Scope 清理**
   - `internal/scope/scope.go`：删 `Channels` / `SaveChannel` / `SaveChannelByScope` / `channelToConfig`。
   - 包注释更新。

3. **Gateway**
   - `internal/gateway/channels.go`：`registerChannelInstance` → `registerChannelFromRecord`；新增 `channelRecordToConfig`；删 `decodeChannelConfig`。
   - `internal/gateway/gateway.go`：`registerChannelsFromStore` 改读 `ListAllChannels`；删 `allChannelRows`。
   - `internal/gateway/routing.go`：`resolveChannelOwner` 改用 `LookupChannel`，返回 `channelOwnerInfo`。
   - `internal/gateway/userspace.go`：`bindingsFromChannelRows` + `expandChannelRecordBindings` 重写。
   - `internal/gateway/reload.go`：`RegisterChannelFromConfig` → `RegisterChannel(rec ChannelRecord)`。

4. **Setup**
   - `internal/setup/handlers_agent_channels.go`：connect 7 个 handler、disconnect、list、flatten 全部切到新表；删 `appendBinding`/`removeBinding` 的 noop（如已是空壳就保留，否则一并清掉）。
   - `internal/setup/handlers_scoped.go`：channel CRUD 切到新表；`hotRegisterChannel` 签名改 `ChannelRecord`。
   - `cmd/fastclaw/main.go`：`apiResolver.RegisterChannelFromConfig` → `RegisterChannel`。

5. **测试 / 文档**
   - `internal/gateway/channels_test.go`、`internal/setup/handlers_admin_gateway_test.go` 等更新 mock store。
   - 全跑 `go vet ./... && go test ./...`。

## 11. 验收

- [ ] `grep -rn "KindChannel\|LookupChannelByCredential\|kind = 'channel'" internal/` 仅在删除性 commit 之外无残留。
- [ ] `grep -rn "scope.SaveChannel\|scope.Channels" internal/` 全空。
- [ ] `channels` 表新建后能正常 connect Telegram / Discord / Slack / LINE / WeChat / Feishu / WeCom，全部 7 个 IM 走完一遍连接 + 收消息 + 断开。
- [ ] 二次 connect 同一个 bot 到不同 agent 返回 409（DB 层 `UNIQUE(type, account_id)` 触发）。
- [ ] PostgreSQL 后端：`enabled = false` 写入 + 读出后值仍是 `false`（验证 bool→int 双向）。

## 12. 不做的事

- **不做迁移**：项目未上线，`configs` 表的 `kind='channel'` 行如果存在直接 `DELETE FROM configs WHERE kind = 'channel'`（一次手工脚本即可），不写代码迁移路径。
- **不做双写**：upstream 第一版双写是为了线上零停机回滚保险，我们没这个约束。
- **不保留旧路径兜底读**：所有读路径直接走新表；找不到就是 `ErrNotFound`。
- **不改 `configs` 原表结构**：`configs` 表与 `scope` 包对 provider / setting 仍是合适的载体。本次只停止 channel 使用 `configs`，不删除 `user_id` / `agent_id` / `credential_key`，不调整 `configSelectCols`。

## 13. 参考

- upstream `51c38fa` refactor(channels): extract channel bindings from configs into dedicated channels table
- upstream `35197e9` feat(channels): add shared_identity toggle for cross-channel session/memory sharing
- upstream `fb7d32c` refactor(channels): single-write to channels table, remove configs dual-write
- upstream `47255ef` fix(channels): convert Enabled bool to int for PostgreSQL INTEGER column
- upstream `ee806d8` fix(security): deny admin access on IM channels without admins config
- upstream `416970b` refactor(configs): add scope_id column merging user_id + agent_id
- upstream `07cc69d` refactor(configs): drop user_id, agent_id, credential_key columns
