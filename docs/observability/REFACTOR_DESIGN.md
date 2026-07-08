# 可观测体系重构设计文档

> 目标：解耦可观测层、补全埋点、增加开关、按 GRU Langfuse 文档接入环境，并实现「每建一个 agent 同步创建一个 Langfuse project」。
> 状态：设计稿（未改代码）。最后更新：2026-07-07。

---

## 一、现状 Review

### 1.1 现有结构

`internal/observability/` 已经是一个相对独立的包，核心抽象是 `RuntimeTracer` 接口（`tracer.go`），有 `otelTracerImpl`（真实）和 `noopTracer`（空实现）两套实现。主程序通过接口调用，耦合面比想象中小：

- 启动入口：`gateway.New()` → `buildObservabilityConfig()` → `observability.Bootstrap()`（`gateway.go:410`）。
- 分发链路：`Gateway.tracer` → `UserSpace` → `agent.Manager`（`WithRuntimeTracer`）→ 每个 `Agent.SetRuntimeTracer()`。
- Provider 埋点：`observability.WrapProvider()` 装饰 `provider.Provider`（`manager.go:244`）。
- 直接 import 该包的主程序文件共 **11 个**（agent 循环 6 个 + gateway 2 个 + main + bundled_skills + 自身）。

### 1.2 埋点覆盖评估

已覆盖（较全）：

| Span | 位置 |
|------|------|
| `agent.turn`（根） | `turn.go:217` |
| `context.prepare` | `turn_exec.go:235` |
| `react.iteration` | `turn_exec.go:743` |
| `llm.generation` | `provider.go`（Chat / ChatStream） |
| 工具调用 span | `sdkbridge.go:135` |
| `subagent.run` / `subagent.iteration` | `subagent.go` |
| `post_turn` | `loop.go:1642` |
| skill 安装/刷新事件 | `bundled_skills.go` |

覆盖面基本够用。缺口主要是：**MCP 工具调用**、**session/记忆读写**、**沙箱执行**这几类外部 IO 目前没有独立 span（可作为二期补充，非本次重点）。

### 1.3 关键问题（按严重度排序）

**P0 — 单一全局 Provider 与「每 agent 一个 project」根本冲突（本次重构的主轴）**

`Bootstrap()` 里 `otel.SetTracerProvider(tp)`（`bootstrap.go:94`）注册了**一个进程级全局** TracerProvider，凭证来自 env/DB 里**一套** Langfuse public/secret key。而 Langfuse 的 OTLP 端点是**按 project 鉴权**的——`Authorization: Basic base64(publicKey:secretKey)` 决定 span 落到哪个 project。

需求「每个 agent 一个 project、各自一套 key」意味着**不同 agent 的 span 必须用不同凭证发往不同 project**。单一全局 exporter/provider 做不到。这是整个重构的核心：需要从「全局单 provider」改为「**按 project 的 provider 注册表**」。

**P1 — 配置装配逻辑臃肿且耦合在 gateway**

`buildObservabilityConfig()`（`gateway.go:1211-1312`，100 行）把 DB 读取、env 覆盖、exporter 自选、capture 默认值全糅在 gateway 包里。可观测的配置解析应内聚到 observability 包，gateway 只负责「取 DB + env 两个来源交给它」。

**P2 — 开关语义不清晰**

当前 `Enabled` 会被多处「隐式打开」：只要 env 设了 `LangfuseBaseURL` 就 `cfg.Enabled = true`（`gateway.go:1279`），凑齐三件套又强制 `Enabled = true`（`gateway.go:1294`）。用户无法用一个明确的开关关掉可观测。需要一个**显式、单一、最高优先级**的总开关。

**P3 — 环境配置与 GRU 文档不匹配**

`env.example` 默认 `https://cloud.langfuse.com`，且 OTLP 路径在 `bootstrap.go:112` 写死为 `/api/public/otel/v1/traces`。而 GRU 文档里 OTel 上报地址是**完整独立的 URL**（如 `http://10.102.82.43:8080/connect/langfuse-otel/api/public/otel/v1/traces`），与 API 地址（`{LANGFUSE_API_URL}/api/public/htgru/projects`）是**两个不同的 host/path**。现有「用 base URL 拼 OTLP 路径」的假设不成立。需要区分 **API URL**（建 project）和 **OTLP endpoint**（上报）两个配置项，并支持按环境（eipsit/eiplite/prod）预设。

**P4 — 凭证安全**

现在 secret key 直接以明文放在 `ObservabilityCfg`（DB system_settings JSON）里。文档明确要求 secretKey **加密保存**、**不得打印日志/返回前端**。每 agent 的 secret 更需要加密落库。

**P5 — 无 project 生命周期管理**

目前没有「建 agent → 建 project → 存凭证」的链路，也没有对应的数据模型。

---

## 二、目标架构

```
                         ┌─────────────────────────────────────┐
   建 agent (HTTP)  ───►  │  handleCreateAgent                   │
                         │   1. 建 AgentRecord (未落库)          │
                         │   2. 若总开关 ON:                     │
                         │      同步调 LangfuseProjectProvisioner │──► POST {API_URL}/api/public/htgru/projects
                         │      成功拿到 projectId + keys         │◄── 201 {projectId, apiKey{...}}
                         │   3. 落库 AgentRecord                 │
                         │   4. 加密存 agent_langfuse 凭证        │
                         │  (project 建失败 ⇒ agent 建失败, 回滚) │
                         └─────────────────────────────────────┘

   agent 跑 turn  ───►  Manager.buildAgent
                         │  查该 agent 的 langfuse 凭证
                         │  ├─ 有凭证 & 总开关 ON ⇒ 从 ProviderRegistry 取/建该 project 的 TracerProvider
                         │  │                        用它构造 RuntimeTracer 注入 agent
                         │  └─ 无凭证 或 开关 OFF  ⇒ 注入 noopTracer (跳过该 agent 上报)
                         ▼
                   RuntimeTracer (per-agent, 绑定到某个 project 的 provider)
```

核心变化：**TracerProvider 从「进程级单例」下沉为「per-project 实例」，由一个 `ProviderRegistry` 按 projectId 缓存复用。** 每个 agent 根据自己的凭证拿到对应 project 的 tracer。

---

## 三、分需求详细设计

### 需求 1：解耦 + 埋点评估

**解耦措施：**

1. **把配置解析搬进 observability 包。** 新增 `observability.ResolveConfig(dbCfg, envCfg)`，把 `gateway.go:1211-1312` 的逻辑整体迁入。gateway 只调用一次，不再懂 exporter 自选/capture 默认这些细节。
2. **明确包边界。** observability 包对外只暴露：`ResolveConfig`、`Bootstrap`（改造后返回 `TracerFactory`）、`RuntimeTracer`、`WrapProvider`、`TurnMeta`、以及新增的 project 供应器接口。主程序不再直接 import OTel SDK。
3. **agent 拿 tracer 的方式不变**（仍是 `SetRuntimeTracer`），只是 tracer 的**来源**从全局单例改为 per-agent 解析。这样 agent 循环里的 6 个文件**一行都不用改**——耦合面天然收敛。

**埋点结论：** 现有 8 类 span 覆盖主链路已足够，本次不扩埋点，只在 P2 缺口（MCP/session/sandbox）记入二期 backlog，避免 scope 膨胀。

### 需求 2：开关 + 环境配置

**单一总开关。** 定义唯一的显式开关 `FASTCLAW_OBSERVABILITY_ENABLED`（env）/ `observability.enabled`（DB）：

- 移除所有「设了 URL 就隐式 enable」的副作用（`gateway.go:1279/1294`）。
- 开关 OFF ⇒ `Bootstrap` 返回一个只产 noop tracer 的 factory，**且建 agent 时不调 project 创建接口**（见需求 4）。
- 开关 ON 是「允许上报」的前提，但具体某 agent 是否真上报，取决于它有没有凭证。

**按环境预设。** 新增 `FASTCLAW_OBSERVABILITY_ENV_PROFILE`（值：`eipsit` / `eiplite` / `prod`），映射到文档里的三组地址：

| Profile | API URL (建 project) | OTLP Endpoint (上报) | orgId |
|---------|---------------------|---------------------|-------|
| eipsit | `http://langfuseapi.sit.saas.htsc/ai-langfuse/htgy/langfuse` | `http://10.102.82.43:8080/connect/langfuse-otel/api/public/otel/v1/traces` | `cmr9b3iid0000i407m2io7gxz` |
| eiplite | `http://168.63.65.40:8090/ai-langfuse/htgy/langfuse` | `http://168.63.65.40:8090/fst-observe-pipeline/connect/langfuse-otel/api/public/otel/v1/traces` | 待填写 |
| prod | `http://168.9.88.8:8085/ai-langfuse/htgy/langfuse` | `http://168.9.88.8:8085/fst-observe-pipeline/connect/langfuse-otel/api/public/otel/v1/traces` | 待填写 |

预设值放在 observability 包内的一张 `map[Profile]EnvProfile` 表；任何单项仍可被显式 env（`FASTCLAW_LANGFUSE_API_URL` / `FASTCLAW_OBSERVABILITY_OTLP_ENDPOINT` / `FASTCLAW_LANGFUSE_ORG_ID`）覆盖。建 project 用的固定 Bearer token（`bGFuZ2Z1c2UtaHRzYwo=`）也做成可配置项（`FASTCLAW_LANGFUSE_PROVISION_TOKEN`），默认取文档值。

**配置项梳理（最终形态）：**

| 配置 | 用途 | 来源 |
|------|------|------|
| `enabled` | 总开关 | env / DB |
| `env_profile` | 选择 eipsit/eiplite/prod 预设 | env / DB |
| `langfuse_api_url` | 建 project 接口 base | profile 默认，可覆盖 |
| `otlp_endpoint` | OTLP 上报完整 URL | profile 默认，可覆盖 |
| `langfuse_org_id` | 建 project 传的 orgId | profile 默认，可覆盖 |
| `provision_token` | 建 project 的 Bearer | 默认文档值，可覆盖 |
| `sample_ratio` / `environment` / `service_name` | 原有 | env / DB |
| `capture.*` / `redaction.*` | 原有 | env / DB |

> 注意：全局 `langfuse_public_key` / `langfuse_secret_key` 这两个**进程级凭证**从上报路径中移除——上报凭证改为 per-agent。它们可保留作为「无 project 老 agent 的 fallback」，但按决策（老 agent 跳过上报）本次**不做 fallback**，故直接废弃这两个全局字段。

### 需求 3：仍用 OTel 接入

保持 OTel SDK + `otlptracehttp`。改动仅在于**不再有全局 provider**：

- 新增 `observability.ProviderRegistry`：`Get(creds LangfuseProjectCreds) (*sdktrace.TracerProvider, error)`，按 `projectId` 缓存 provider（含各自的 exporter，凭证不同 ⇒ Authorization header 不同）。
- `Bootstrap` 改为返回一个 `TracerFactory`，它持有 registry + resolved config。`TracerFactory.TracerForAgent(creds)` 返回绑定该 project 的 `RuntimeTracer`；无凭证时返回 noop。
- 不再调 `otel.SetTracerProvider()`（全局单例语义已不适用）；tracer 直接持有自己的 provider 引用。
- 进程退出时 `TracerFactory.Shutdown()` 遍历 flush 所有缓存的 provider。

exporter 构造逻辑（`bootstrap.go:45-57`）基本复用，只是 endpoint 用 `otlp_endpoint`（完整 URL，不再拼路径），header 用**该 project 的** key 对。

### 需求 4：建 agent 同步建 project

**Provisioner。** 新增 `internal/observability/langfuse/provisioner.go`：

```go
type ProjectProvisioner interface {
    CreateProject(ctx, req CreateProjectRequest) (*CreateProjectResult, error)
}
type CreateProjectRequest struct { OrgID, Name, OwnerID, OwnerName string }
type CreateProjectResult struct {
    ProjectID, PublicKey, SecretKey, DisplaySecretKey string
}
```

- 用现有 `internal/httpclient`（`DoJSON`）POST `{api_url}/api/public/htgru/projects`，带 `Authorization: Bearer {provision_token}`。
- 映射错误码：400 参数非法 / 401 鉴权 / 404 orgId 不存在 / 500 服务错误 → 各自明确 error，向上传递。
- **绝不 log secretKey / displaySecretKey / 完整 body。**

**接入点：`handleCreateAgent`（`agents.go:159-205`）。** 改造为：

```
1. 组装 rec (未落库)
2. 若 obsFactory.Enabled():                       // 总开关 ON 才建
     ownerId   = ident.UserID                     // 取当前登录身份
     ownerName = 用户展示名, 回退到 UserID
     res, err = provisioner.CreateProject(ctx, {orgId, name=rec.Name, ownerId, ownerName})
     if err != nil { 返回 502/500, agent 不创建 }   // project 建失败 ⇒ agent 失败
3. store.SaveAgent(rec)                            // 落库
4. 若建了 project: 加密存 agent_langfuse(agentID, projectId, publicKey, enc(secretKey), displaySecretKey)
   若这步失败: 视为创建失败, 删除刚落库的 agent (best-effort 回滚), 返回错误
5. 返回 201
```

要点：
- **同步、强一致**：project 建不成功 agent 就建不成功（决策明确）。
- **总开关 OFF ⇒ 完全不碰 Langfuse**，agent 直接建成，无 project（决策明确）。
- **删 agent 不删 project**（决策 & 需求明确）：`DeleteAgent` 只删 agent + `agent_langfuse` 凭证行，不调 Langfuse。凭证行是否保留可选，倾向一起删（project 在 Langfuse 侧仍在，只是本地不再持有 key）。
- **幂等风险**：文档明确接口不保证幂等，重复调会建多个 project。因此**必须在同步链路里一次成功即落库**，不做自动重试（重试可能产生多个 project）。若网络超时结果未知，返回错误让用户手动确认，不自动重发。

**数据模型（决策：独立表 + 加密）：** 新增表 `agent_langfuse`：

| 列 | 说明 |
|----|------|
| `agent_id` PK/FK | 关联 agents.id，级联删除 |
| `project_id` | Langfuse project id（上报用） |
| `public_key` | 上报 public key |
| `secret_key_enc` | **AES-GCM 加密**的 secret key |
| `display_secret_key` | 展示/排障用（脱敏串） |
| `org_id` | 建时所属 org |
| `created_at` | |

加密复用 `internal/provider/credentials.go` 里的 `encrypt/decrypt` + `deriveKeyForUser` 模式（AES-256-GCM）。store 层新增 `SaveAgentLangfuse` / `GetAgentLangfuse` / `DeleteAgentLangfuse`，走现有 migration 机制（参考 `migrate_idempotent_test.go` 里 `if column/table exists` 的幂等写法）。

**老 agent（开关打开前已存在、无 project）：** 按决策**跳过该 agent 上报**——`buildAgent` 查不到凭证就注入 noop tracer，不影响运行，也不懒创建。

---

## 四、任务分解与排序

按依赖关系排序，每个任务可独立提交、独立测试。

### 阶段 A：配置与开关（无行为破坏，可先合）

- **A1** 在 observability 包新增 `EnvProfile` 预设表（eipsit/eiplite/prod 三组地址 + orgId + token 默认值）。单测：profile 解析、env 覆盖优先级。
- **A2** 新增 `observability.ResolveConfig(dbCfg, envCfg)`，迁移 `buildObservabilityConfig` 逻辑；**移除隐式 enable 副作用**，改为单一显式开关。gateway 改为调用它。单测：开关语义、字段覆盖。
- **A3** 更新 `Config` 结构：拆分 `LangfuseAPIURL` / `OTLPEndpoint` / `LangfuseOrgID` / `ProvisionToken`，废弃全局 public/secret key 字段。更新 `env.example` + DB `ObservabilityCfg`（保持 JSON 兼容，新增字段用 omitempty）。

### 阶段 B：Provider 注册表 + per-agent tracer（架构主轴，依赖 A）

- **B1** 新增 `ProviderRegistry`：按 projectId 缓存 `*sdktrace.TracerProvider`，各自独立 exporter/凭证。单测：同 projectId 复用、不同 projectId 隔离。
- **B2** 改造 `Bootstrap` → 返回 `TracerFactory`（持 registry + config）；新增 `TracerForAgent(creds)`（有凭证返回真 tracer，无凭证/开关 OFF 返回 noop）；`Shutdown` 遍历 flush。移除 `otel.SetTracerProvider` 全局注册。单测：factory 分发、noop 回退、shutdown。
- **B3** 改造分发链路：gateway/userspace/manager 持有 `TracerFactory` 而非单个 tracer；`buildAgent` 里查该 agent 凭证 → `TracerForAgent` → 注入。单测：有/无凭证两条路径注入正确的 tracer 类型。

### 阶段 C：数据模型 + 加密存储（依赖 store，与 B 并行）

- **C1** 新增 `agent_langfuse` 表 + 幂等 migration。单测：fresh install + 已存在表两种路径。
- **C2** store 接口新增 `SaveAgentLangfuse/GetAgentLangfuse/DeleteAgentLangfuse`；secret 用 AES-GCM 加密落库、读取时解密。单测：round-trip 加解密、DeleteAgent 级联删凭证。

### 阶段 D：Provisioner + 建 agent 接入（依赖 A/C，收口）

- **D1** 新增 `langfuse.ProjectProvisioner`（httpclient POST + 错误码映射 + 不 log 密钥）。单测：201 解析、各错误码、超时。用 `httptest.Server` 打桩。
- **D2** 改造 `handleCreateAgent`：开关 ON 时同步建 project → 落库 → 加密存凭证；project 失败则 agent 失败；存凭证失败则回滚 agent。单测：开关 OFF 跳过、建成功全链路、project 失败回滚、owner 取当前身份。
- **D3** 改造 `DeleteAgent` 链路：删 agent 时删本地凭证行，**不调 Langfuse**。单测：确认无外部调用。

### 阶段 E：收尾

- **E1** 更新 `env.example` / RUNBOOK / observability README：新配置项、profile 用法、「删 agent 不删 project」「接口非幂等勿重试」等注意事项。
- **E2** 全量 `go build ./...` + `go test ./internal/observability/... ./internal/store/... ./internal/api/...`；跑一次真实 eipsit 建 project 冒烟（如可连通）。
- **E3** 安全自查：grep 确认 secretKey 不出现在任何 log/response；确认加密字段落库为密文。

### 依赖图

```
A1 ─► A2 ─► A3 ─┬─► B1 ─► B2 ─► B3
                └─► D1
C1 ─► C2 ─────────► D2 ◄─ B3, D1
                    D2 ─► D3 ─► E1 ─► E2 ─► E3
```

关键路径：`A → B`（架构主轴）与 `C → D`（业务接入）可并行推进，在 D2 收口。

---

## 五、风险与开放项

1. **接口非幂等**（文档明示）：网络超时/结果未知时**不自动重试**，返回错误由人工确认，避免重复建 project。是否需要「按 agentName 查重」取决于 Langfuse 侧是否支持——文档未提供查询接口，暂不做。
2. **eiplite/prod 的 orgId 待填写**：预设表里留占位，运行时若选中这两个 profile 但 orgId 为空 ⇒ 启动即报错，避免上线才发现。
3. **加密密钥来源**：复用现有 per-user KEK（机器种子 + userID）。若跨主机迁移 DB，secret 无法解密——与现有 credentials.go 行为一致，属已知限制，文档注明。
4. **回滚一致性**：D2 里「存凭证失败 → 删 agent」是 best-effort，非事务。若删 agent 也失败，会留下一个「有 agent 无凭证」的记录 ⇒ 该 agent 走 noop（不上报），不影响运行，仅需人工清理。可接受。
