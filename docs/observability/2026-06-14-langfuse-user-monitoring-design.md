# Langfuse 用户监控设计文档（重新设计版）

> 版本: v2.0 · 日期: 2026-06-14 · 分支: gru-cx

---

## 0. 为什么 v1.0 设计是错的

v1.0 的核心思路是"一个 Langfuse 项目 + 服务端 tag 过滤 + 生成带 filter 参数的深链 URL"。  
这个方案在以下两点上有根本性缺陷：

1. **直接访问 Langfuse 时无法隔离**：Langfuse 的权限边界是 **Project**，不是 tag。只要拿到某个 Project 的 publicKey/secretKey，就可以看到该 Project 下 **所有** trace，不受 tag filter 限制。一旦用户直接打开 Langfuse UI，filter 参数只是一个 URL 查询串，可以任意修改。

2. **服务端代理绕不过直接访问**：FastClaw 服务端虽然可以代理 Langfuse API 并做权限过滤，但只要用户知道 Langfuse 地址，就可以绕过 FastClaw 直接访问。要求真正的权限隔离，必须依靠 Langfuse 自身的认证机制。

**结论：必须用"每个 Agent Owner 对应一个独立的 Langfuse Project"的模型来实现严格隔离。**

---

## 1. 目标与范围

| 目标 | 描述 |
|------|------|
| 严格权限隔离 | 用户在 Langfuse UI 里**只能看到自己权限范围内的** trace，即使直接访问 Langfuse 也不例外 |
| 与 Langfuse RBAC 原生对齐 | 不依赖"tag 过滤"等应用层手段，而是使用 Langfuse 的 Project 边界 + User 成员体系 |
| 自动化 Provisioning | FastClaw 创建用户时自动在 Langfuse 创建对应 Project 并邀请用户，无需人工操作 |
| 覆盖所有访问类型 | Agent Owner、Chatter（使用者）、API Key 调用方、Public Agent 访客 |

---

## 2. Langfuse 数据模型回顾

```
Langfuse Instance
└── Organization（单个，对应整个 FastClaw 部署）
    ├── Project A  ←── publicKey_A / secretKey_A（仅能看 Project A 的 trace）
    │   └── Traces（ingestion 时绑定到本 project 的 API Key 上）
    ├── Project B  ←── publicKey_B / secretKey_B
    │   └── Traces
    └── ...
```

- **Organization-scoped API Key**（org key）：可以 `POST /api/public/projects` 创建新 project、管理成员。
- **Project-scoped API Key**（project key）：只能读写本 project 的 trace/observation/prompt 等数据。
- **User（Langfuse 账号）**：可以被邀请为某个 Project 的成员，角色为 `VIEWER`/`MEMBER`/`ADMIN`/`OWNER`。用户在 Langfuse UI 中**只能看到自己是成员的 project**。

**关键结论**：只要把每个 FastClaw User 对应到一个独立的 Langfuse Project，并把这个 FastClaw User（用其 email）邀请为该 Project 的 `VIEWER`，就实现了原生隔离。

---

## 3. FastClaw → Langfuse 实体映射

### 3.1 核心映射表

| FastClaw 实体 | Langfuse 实体 | 映射关系 | 说明 |
|---------------|--------------|----------|------|
| FastClaw 部署（整个实例） | Langfuse Organization | 1:1 | 整个 FastClaw 实例共享一个 Langfuse Org |
| **FastClaw User（Agent Owner）** | **Langfuse Project** | 1:1 | 每个有 owned agent 的用户对应一个独立 Project |
| FastClaw User（纯 Chatter） | 无专属 Project | — | 其 trace 写入 agent owner 的 project，通过 langfuse.user.id 标注 |
| FastClaw Agent | Langfuse tag `agent:<id>` | n:1 | 同一 owner 的多个 agent 在同一 Project 内，用 tag 区分 |
| FastClaw Session | Langfuse sessionId | 1:1 | `langfuse.session.id` = FastClaw `session_key` |
| FastClaw Chatter | Langfuse `userId` on trace | n:m | `langfuse.user.id` = ChatterUserID，Owner 可以看到所有使用者 |

### 3.2 Trace 归属原则（Owner-Centric）

每一条 `agent.turn` trace 归属到 **Agent Owner 的 Langfuse Project**，理由：
- Agent owner 创建并运行 agent，是 trace 数据的所有者
- Chatter 是使用者，其 identity 通过 `langfuse.user.id` 标注在 trace 上
- Owner 可以看到所有在其 project 上的 chatter 的 trace（用于监控、调试）
- Chatter **不能**直接看到 owner 的 project（除非也是 owner 自己在聊）

```
FastClaw turn (owner=Alice, chatter=Bob)
  ↓  OTLP → Alice 的 Langfuse Project
  trace:
    langfuse.user.id   = Bob's FastClaw UID  ← Langfuse userId 字段
    fastclaw.owner_user_id = Alice's UID
    tags = [..., "agent:agt_xxx", "owner:Alice_UID"]
```

### 3.3 Public Agent 的映射

Public Agent（is_public=true）：可由任意已登录用户访问，但必须保证不同 chatter 之间的数据不可见。

- 写入策略：所有由 public agent 产生的 trace 仍然归属于 Agent Owner 的 Langfuse Project（便于 Owner 汇总与调试）。
- 身份标注：trace 必须包含 `langfuse.user.id`（必须是已登录用户的 FastClaw UID，系统不默认使用匿名 ID）。
- 读取策略：普通 chatter（无 owner membership）**不能直接在 Langfuse UI 查看 Owner 的 project**；只能通过 FastClaw 后端代理接口按 `langfuse.user.id` 或 `sessionId` 精确查询并返回其有权查看的记录。
- 不暴露凭据：绝不在前端暴露任何 project-scoped key 或可直接访问 Langfuse 的可操作凭证。只有 Owner/Admin 通过被邀请的 Langfuse 帐号或受控代理访问其 Project。

这样即使所有 trace 写入同一 project，FastClaw 后端代理仍能保证：已登录的访客 A 只能看到匹配其 userId/sessionId 的 trace；访客 B 看不到 A 的数据。

### 3.4 API Key 访问的映射

| API Key 类型 | `langfuse.user.id` 设置 | Trace 归属 |
|-------------|------------------------|-----------|
| `type=admin`（平台管理员 key） | key 的 ownerUID | admin 的 Langfuse project（如有），否则 system project |
| `type=user`（用户 key，ACL 限定 agent 范围） | key 的 ownerUID | key owner 的 Langfuse project |
| `type=agent`（单 agent key） | agent 的 ownerUID | agent owner 的 Langfuse project |
| X-Fastclaw-End-User（end-user 透传） | end_user_id | 对应 agent 的 owner project；end_user_id 作为 `langfuse.user.id` |

---

## 4. 系统架构

```
┌───────────────────────────────────────────────────────────────────┐
│ FastClaw 服务                                                      │
│                                                                    │
│  ① 用户注册/创建时                                                  │
│    handleCreateUser → LangfuseProvisioner.ProvisionUser(email)    │
│      → POST /api/public/projects  (org key)  → 创建 Project        │
│      → POST /api/public/projects/{id}/apiKeys → 生成 project keys  │
│      → POST /api/public/scim/Users  → 创建 Langfuse 用户            │
│      → PUT  /api/public/projects/{id}/memberships → 邀请为 VIEWER   │
│      → 存入 FastClaw DB: user_langfuse_config                      │
│                                                                    │
│  ② 每次 agent.turn trace 导出时                                     │
│    PerUserRoutingExporter                                          │
│      → 读 span 的 fastclaw.owner_user_id                           │
│      → 查 DB 得到 owner 的 project publicKey/secretKey             │
│      → OTLP HTTP → 该 project 的 OTLP 端点                         │
│                                                                    │
│  ③ FastClaw Traces UI（/admin/traces）                              │
│    → 服务端代理 Langfuse API                                        │
│      Owner:  用 owner 的 project key 查 traces（自动权限隔离）       │
│      Chatter: 用 owner 的 project key，但服务端在返回前**强制**按 `langfuse.user.id` 或 `sessionId` 过滤，仅返回 caller 有权查看的记录 │
│    → 不暴露 Langfuse credentials 到浏览器                           │
│                                                                    │
│  ④ 跳转到 Langfuse UI（直接访问）                                   │
│    → FastClaw 提供 /api/observability/langfuse-sso 端点            │
│    → 生成指向用户自己 Project 的 Langfuse URL                        │
│    → 用户用自己的 Langfuse 账号登录，只能看到自己的 Project           │
└───────────────────────────────────────────────────────────────────┘
                          │
                          ▼ 按 owner 路由
┌───────────────────────────────────────────────────────────────────┐
│ Langfuse Organization                                             │
│  ├── Project(Alice)  ←── OTLP(Alice's agents' traces)            │
│  │   └── Alice 是 VIEWER，只能看到 Project(Alice)                  │
│  ├── Project(Bob)    ←── OTLP(Bob's agents' traces)              │
│  │   └── Bob 是 VIEWER，只能看到 Project(Bob)                      │
│  └── Project(_system) ←── 无 owner 的 trace（cron/heartbeat等）   │
└───────────────────────────────────────────────────────────────────┘
```

---

## 5. 核心组件设计

### 5.1 FastClaw DB 新增表：`user_langfuse_config`

```sql
CREATE TABLE user_langfuse_config (
    user_id         TEXT PRIMARY KEY,    -- FastClaw user ID
    lf_project_id   TEXT NOT NULL,       -- Langfuse project UUID
    lf_public_key   TEXT NOT NULL,       -- project-scoped public key
    lf_secret_key   TEXT NOT NULL,       -- project-scoped secret key (加密存储)
    lf_user_id      TEXT,                -- Langfuse user UUID（用于 UI 跳转）
    provisioned_at  TIMESTAMP,
    status          TEXT DEFAULT 'active' -- active / error / pending
);
```

存储在现有 `system_settings` 表（按 namespace `langfuse.user.<uid>.*`）或独立表，后者更清晰。

### 5.2 LangfuseProvisioner（internal/observability/provisioner.go）

```go
type LangfuseProvisioner struct {
    OrgPublicKey  string  // org-scoped key（LANGFUSE_ORG_PUBLIC_KEY 环境变量）
    OrgSecretKey  string  // org-scoped secret key
    BaseURL       string
}

// ProvisionUser 在 Langfuse 为该 FastClaw 用户创建隔离的 Project 和账号。
// 幂等：如果已存在则跳过，返回已有数据。
func (p *LangfuseProvisioner) ProvisionUser(ctx context.Context, userID, email string) (*UserLangfuseConfig, error)
```

执行步骤：
1. `POST /api/public/projects` → `{"name": "fc-user-<uid>"}` → 得到 `projectId`
2. `POST /api/public/projects/{projectId}/apiKeys` → `{"note": "fastclaw-ingest"}` → 得到 `publicKey`, `secretKey`
3. `POST /api/public/scim/Users` → `{"userName": email, "name": {...}}` → 得到 Langfuse `userId`
4. `PUT /api/public/projects/{projectId}/memberships` → `{"userId": lf_userId, "role": "VIEWER"}`
5. 写入 FastClaw DB

### 5.3 PerUserRoutingExporter（internal/observability/routing_exporter.go）

替换当前的固定单一 OTLP exporter，实现按 `fastclaw.owner_user_id` 路由：

```go
type PerUserRoutingExporter struct {
    provisioner  *LangfuseProvisioner
    store        UserLangfuseStore    // 读 user_langfuse_config
    systemCfg    Config               // fallback: 当前全局 config，用于无 owner 的 span
    exporterPool sync.Map             // userID → *otlptracehttp.Exporter（懒初始化 + TTL 缓存）
}

// ExportSpans 按 span 里的 fastclaw.owner_user_id 分组，路由到各自的 OTLP 端点。
// 没有 owner 的 span 路由到 system project（当前全局配置）。
func (e *PerUserRoutingExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error
```

**性能考虑**：
- Exporter 按 userID 缓存（`sync.Map`），TTL 1 小时自动刷新
- 每个 Exporter 内部维护 batch export buffer，复用 OTel SDK 的 batch processor
- Fallback：如果 owner 无 Langfuse project（未 provision），路由到 system project

### 5.4 FastClaw Traces UI 服务端代理

FastClaw `/admin/traces` 页面用服务端代理 Langfuse API：
- 读取 caller 的 `user_langfuse_config`，用 **caller 自己的 project key** 调 Langfuse
- 返回数据前过滤，移除不属于 caller 的 trace（双重保险，实际上 project 隔离已经保证）
- **不暴露** publicKey/secretKey 到浏览器，也不传直接可用的 Langfuse URL

### 5.5 服务端代理 API（实现细节与示例）

为保证 public-agent 的 chatter 隔离，建议实现以下后端代理端点：

- `GET /api/observability/traces?owner_id={owner}&user_id={user}&session_id={session}&limit=...`
  - 描述：返回 caller（由请求的 auth token 标识）有权查看的 traces。实现必须：
    1. 校验 caller 身份（session 登录用户或 API key 调用方），并把 caller 的可见范围与 owner 关联（owner 为 agent 的 owner）。
    2. 用 owner 的 project key 调用 Langfuse 公共 API（或用内部路由导出器按 owner 路由），但在返回给前端前**强制**按 `langfuse.user.id` 或 `sessionId` 过滤。
  - 请求示例：

```
GET /api/observability/traces?owner_id=alice&user_id=bob&limit=50
Authorization: Bearer <fastclaw-session-token>
```

 - 响应示例（简化）：

```
200 OK
{
  "data": [ { "id": "t-1", "sessionId": "s-xxx", "userId": "bob", "name": "agent.turn", ... } ]
}
```

- `GET /api/observability/langfuse-url?owner_id={owner}&session_id={session}`
  - 描述：仅为 Owner 或已被邀请的用户返回一个安全的、只读提示链接（不包含 keys）。若 caller 不是 owner 的成员，返回 403 或空结果。
  - 返回示例：{ "url": "https://langfuse.example/project/<id>/traces?filter=...", "projectId": "...", "note": "请使用已邀请的 Langfuse 帐号登录" }

实现要点：
- 服务端必须从 caller 的 FastClaw 身份派生出可查看的 `langfuse.user.id`，并将其作为查询条件。
- 不要把 project keys 返回给浏览器；浏览器仅能看到过滤后的数据或提示链接。


### 5.6 API Key 映射（记录调用用户）

在 FastClaw 中应把 API Key 和调用上下文清晰记录并写入 trace，便于审计与按调用者过滤。基于当前代码实现（`internal/users/apikey.go` 与 `internal/auth/auth.go`），API key 类型为 `admin|user|agent`，不引入额外 `app` 类型。

- API Key 元数据（存 DB）: 每个 key 包含 `id`, `type` (admin|user|agent), `owner_user_id` 等；其中 `agent` 类型有显式 ACL（`apikey_agents`），`user/admin` 类型由 owner 身份与权限规则决定作用域。
- 请求时行为：
  - 使用 `user` 或 `agent` 类型 API key：将 `fastclaw.api_key_id=<key_id>` 写入 trace，`fastclaw.caller_user_id` 设为 key owner（`Identity.UserID`），默认 `langfuse.user.id` 也设为该 caller uid。
  - 使用 `admin` 类型 API key：同样写入 `fastclaw.api_key_id` 与 `fastclaw.caller_user_id`；当其调用具体 agent 时，trace 仍归属该 agent owner 的 project，`langfuse.user.id` 默认可记录为 admin caller uid。
  - 透传最终用户（不新增 key 类型）：当任意 API key 请求携带 `X-Fastclaw-End-User: <end_user_id>` 时，后端把 `fastclaw.end_user_id=<end_user_id>` 写入 trace，并将 `langfuse.user.id` 置为该 `end_user_id`，用于最终用户维度过滤与展示。

- 推荐写入的 trace 属性（统一字段，便于后端与 Langfuse 过滤）：
  - `fastclaw.api_key_id`
  - `fastclaw.api_key_type`
  - `fastclaw.caller_user_id` (认证用户)
  - `fastclaw.end_user_id` (请求携带 `X-Fastclaw-End-User` 时)
  - `langfuse.user.id` (用于 Langfuse 层面的 user/session 过滤)

- 权限校验/代理：服务端在处理 `/api/observability/traces` 请求时必须根据请求上下文（session token 或 api key）决定是否允许查看请求中指定的 `user_id`/`sessionId`，并在返回前强制只返回 caller 有权查看的记录。

### 5.7 服务端过滤策略与拒绝规则

- 若 caller 请求的 owner 与所访问的 agent 不匹配，返回 403。
- 若查询参数试图绕过 user/session 过滤（例如传入 other_user_id），服务端须以 caller 身份为准，忽略非本人查询条件；若请求带 `X-Fastclaw-End-User`，则以 `end_user_id` 作为过滤主键。
- Owner/Admin 请求可带宽更大的过滤权限，但仍不应在前端暴露 project keys。

---

## 6. 问题解答

### Q1：是否需要在前端增加创建用户时同时调用 Langfuse 接口创建 org 和 project？

**是，需要，但是自动完成，不需要用户感知。**

具体时机：
- FastClaw 用户创建时（handleCreateUser / handleRegister / handleOnboard），异步触发 LangfuseProvisioner.ProvisionUser
- 异步失败不阻断用户创建，进入 status=pending 队列，由后台 cron 重试
- 用户在 /admin/traces 页面时，若 provisioning 未完成，显示"正在准备监控数据…"提示

Org 不需要额外创建——一个 FastClaw 部署只需要一个 Langfuse Org，通过 LANGFUSE_ORG_PUBLIC_KEY + LANGFUSE_ORG_SECRET_KEY 来操作它。

### Q2：Public Agent 的访客如何映射？

| 场景 | Trace 归属 | Chatter 视角 |
|------|-----------|-------------|
| Public agent，已登录 FastClaw 用户 | Agent owner 的 project，`langfuse.user.id=chatter_uid` | 通过 FastClaw 后端代理查看自己发起的 trace（按 userId 过滤） |
| Public agent，通过 API Key 调用且带 `X-Fastclaw-End-User` | Agent owner 的 project，`langfuse.user.id=end_user_id` | 只能通过代理查看；按 end_user_id 过滤 |

关键原则：**chatter 只能通过 FastClaw 代理 API 查看自己的 trace，不能直接访问 Owner 的 Langfuse Project（除非被明确邀请为该 project 成员）。**

### Q3：通过 API Key 访问的如何映射？

| API Key 类型 | 行为 |
|-------------|------|
| `type=admin` | key owner 是 FastClaw super_admin，trace 路由到 owner 的 project；可用 `/admin/traces` 查看全局代理视图 |
| `type=user`（绑定 agent ACL） | trace 路由到 **agent owner** 的 project，`langfuse.user.id` = API key owner UID |
| `type=agent`（单 agent 专用） | trace 路由到 agent owner 的 project，`langfuse.user.id` = API key owner UID |
| `X-Fastclaw-End-User` | 设置为透传的 end_user_id；trace 仍路由到 agent owner project |

### Q4：权限隔离为什么是严格的？

```
用户 Bob 的 Langfuse Project key = pk-lf-xxx / sk-lf-yyy
  → 只能查看 Bob 的 Project 内的 trace
  → 其他用户的 trace 在不同 Project 里，pk-lf-xxx 无法访问

用户 Bob 登录 Langfuse UI
  → 只被邀请进了自己的 Project（VIEWER）
  → 无法看到其他 Project 的数据
  → 即使知道其他 Project 的 ID，无成员资格也无法访问
```

---

## 7. 实体关系图

```
FastClaw User (Owner Alice)
├── 有 Langfuse Project(Alice)
│   ├── publicKey_A, secretKey_A  (ingest traces)
│   └── Alice 是 VIEWER 成员（可登录 Langfuse UI 看 Project(Alice)）
├── Agent(1), Agent(2), ...  → trace 全部 ingest 到 Project(Alice)
│   └── langfuse.user.id = 各 Chatter UID
└── FastClaw Traces UI → 用 secretKey_A 代理查询，Alice 只看到自己的

FastClaw User (Chatter Bob)
├── 无专属 Langfuse Project（或有，但里面没有 agent.turn trace）
├── 与 Agent(1) 对话 → trace 在 Project(Alice) 里，userId=Bob
└── FastClaw Traces UI → 服务端用 Project(Alice) key + filter userId=Bob
    → Bob 只看到 self 的 trace，看不到 Alice 或其他 chatter 的
```

---

## 8. 新增配置项

```bash
# 必填（启用 per-user isolation 模式）
LANGFUSE_ORG_PUBLIC_KEY=org-pk-lf-xxx   # Organization-scoped API key（公钥）
LANGFUSE_ORG_SECRET_KEY=org-sk-lf-yyy   # Organization-scoped API key（私钥）
LANGFUSE_BASE_URL=http://localhost:3000

# 可选（system/fallback project，用于无 owner 的 span）
LANGFUSE_SYSTEM_PUBLIC_KEY=pk-lf-...
LANGFUSE_SYSTEM_SECRET_KEY=sk-lf-...
```

现有的 `LANGFUSE_PUBLIC_KEY` / `LANGFUSE_SECRET_KEY` 降级为 "system project" 凭据（兼容旧部署）。

---

## 9. 实现计划（分阶段）

### Phase 1 — 基础隔离（可立即实现，不依赖 Langfuse Enterprise）
- 实现 `PerUserRoutingExporter`（读 DB 按 owner 路由 OTLP 端点）
- 管理员可手动创建每个用户的 Langfuse project 并写入 `user_langfuse_config`（Phase1 可选）
- 实现服务端代理端点：
  - `GET /api/observability/traces`（见 5.5 示例）
  - `GET /api/observability/langfuse-url`（只返回非凭据的提示/只读链接）
- 强制写入调用者标识（`fastclaw.api_key_id`/`fastclaw.caller_user_id`/`fastclaw.end_user_id`）并同步到 `langfuse.user.id`
- 所有前端调用均走代理，**不**在浏览器暴露 project keys
- 增加测试：模拟两个不同 chatter 访问同一个 public agent，验证代理返回的数据只包含各自的 trace
- 可立即部署，无需 Langfuse Enterprise

### Phase 2 — 自动 Provisioning（需要 Langfuse Org-scoped API Key）
- 实现 `LangfuseProvisioner`：用户注册时自动创建 Project + API Keys
- 在 FastClaw 用户创建流程中异步触发
- 管理员界面显示各用户的 Langfuse provisioning 状态
- 需要 `LANGFUSE_ORG_PUBLIC_KEY` 环境变量（Organization-scoped key）

### Phase 3 — 直接 Langfuse 访问（需要 Langfuse User 账号管理）
- Provisioning 时通过 SCIM 创建 Langfuse 用户并邀请为 Project VIEWER
- 用户可以用 FastClaw 邮箱登录 Langfuse，直接看自己的 Project
- 严格隔离得到原生 Langfuse 访问控制的保证（无需代理）

---

## 10. 局限性与约束

| 约束 | 说明 |
|------|------|
| Project-level roles（RBAC 精细控制）是 Enterprise 功能 | Phase 2/3 需要 Langfuse Enterprise Edition 或 Self-hosted Enterprise |
| Org-scoped API key 创建需要在 Langfuse UI 手动操作一次 | 管理员在 Langfuse Org Settings 创建，存入 FastClaw 环境变量 |
| 已产生的 trace 无法迁移 | v1.0 数据全在 system project，无法归属到各用户；需要重新建数据 |
| Chatter 无直接 Langfuse 访问 | Chatter 使用 FastClaw 代理 UI；这是预期行为，保护 owner 数据 |
