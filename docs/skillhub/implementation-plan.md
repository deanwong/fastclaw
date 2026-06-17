# SkillHub 接入方案

## 目标

将 FastClaw 当前技能市场从公共来源切到公司内部 SkillHub。

第一版原则：

- 复用现有技能管理页面，不新做 SkillHub 专属页面。
- 保留已安装技能列表、zip 上传、删除、配置、workspace mirror、agent reload。
- Web 页面和 Agent 内置工具只接 SkillHub。
- 暂不改 legacy CLI：`fastclaw skill ...`。
- SkillHub 网关 `baseURL` 第一版先写死，不做 dev/sit/uat/oprd 环境切换。
- 不新增 `FASTCLAW_SKILLHUB_USER_ID`，SkillHub `userId` 从企业工号映射中获取。

## 涉及代码

前端：

- `web/src/app/skills/page.tsx`
- `web/src/app/agents/[id]/skills/page.tsx`
- `web/src/lib/api.ts`

后端 Web API：

- `internal/setup/server.go`
- `internal/setup/skill_install.go`
- `internal/setup/handlers_skills.go`

技能安装/registry：

- `internal/skills/skillssh.go`
- `internal/skills/install.go`
- `internal/skills/github.go`
- `internal/skills/clawhub.go`
- 新增：`internal/skills/skillhub.go`

Agent 工具：

- `internal/agent/tools/skill_install.go`
- `internal/agent/tools/registry.go`
- `internal/agent/manager.go`

企业认证/工号映射：

- `internal/auth/auth.go`
- `internal/enterpriseauth/enterpriseauth.go`
- `internal/enterpriseauth/sync.go`

## 当前链路

```mermaid
flowchart LR
  A["Web 技能页"] --> B["GET /api/skills/search?source=skillssh"]
  A --> C["POST /api/skills/install source=skillssh"]
  B --> D["skills.sh"]
  C --> D

  E["Agent search_skills / install_skill"] --> F["skills.InstallAuto"]
  F --> D
  F --> G["clawhub.ai"]
```

现状问题：

- Web 技能页默认搜索 `skills.sh`。
- Agent 工具描述和逻辑里也包含 `skills.sh` / `clawhub.ai`。
- `CLAWHUB_REGISTRY` 只覆盖旧 ClawHub client 链路，不能完整替换当前 Web UI 和 Agent 工具。

## SkillHub 接口

OpenAPI 文件已放到：

- `docs/skillhub/openapi/Skill分页列表查询_OpenAPI.json`
- `docs/skillhub/openapi/查询 Skill 详情_OpenAPI.json`
- `docs/skillhub/openapi/下载技能包_OpenAPI.json`

真实接口：

```text
POST /ai_skillhub_service/api/v1/market/skills
GET  /ai_skillhub_service/api/v1/market/skills/{name}?version=
POST /ai_skillhub_service/api/v1/skills/download/{skillName}/{version}
```

同事文档：

- `docs/req/skillhub-api.md`

处理方式：

- OpenAPI 是真实外部接口。
- `docs/req/skillhub-api.md` 可作为 FastClaw 内部期望的抽象参考。
- 前端不直接理解 SkillHub OpenAPI，统一由 Go 后端适配。

## 目标交互

```mermaid
sequenceDiagram
  participant UI as Web 技能页
  participant API as FastClaw /api/skills
  participant Auth as auth.Identity
  participant Store as external_identities
  participant Hub as SkillHub
  participant FS as skills 目录

  UI->>API: 搜索技能 q
  API->>Auth: 读取当前 FastClaw user_id
  API->>Store: provider=corp_gateway, user_id -> workcode
  Store-->>API: workcode
  API->>Hub: POST /market/skills，X-User-Id=workcode，body.keyword=q
  Hub-->>API: SkillHub 技能列表
  API-->>UI: 兼容现有页面的搜索结果

  UI->>API: 安装技能 name/version/agent
  API->>Store: user_id -> workcode
  API->>Hub: POST /skills/download/{name}/{version}，X-User-Id=workcode，body.clientId=FASTCLAW
  Hub-->>API: 技能包
  API->>FS: 解压到目标 skills 目录
  API->>FS: 校验 SKILL.md
  API-->>UI: 安装结果
```

Agent 工具链路：

```mermaid
flowchart LR
  A["Agent 工具 search_skills / install_skill"] --> B["registry.chatterUserIDFor(ctx)"]
  B --> C["FastClaw 内部 user_id"]
  C --> D["WorkcodeResolver"]
  D --> E["external_identities 反查 workcode"]
  E --> F["SkillHub Client"]
  F --> G["搜索 / 下载技能包"]
  G --> H["安装到 user 或 agent skills 目录"]
```

## 工号获取

SkillHub 要求传 `userId`，这里使用公司工号。

现有企业认证会把 EIP 工号同步到本地映射表：

```text
external_identities.provider = "corp_gateway"
external_identities.external_id = <workcode>
external_identities.user_id = <FastClaw 内部 user_id>
```

Web API：

```text
auth.Identity.UserID
-> external_identities 反查 workcode
-> SkillHub userId = workcode
```

Agent 工具：

```text
registry.chatterUserIDFor(ctx)
-> external_identities 反查 workcode
-> SkillHub userId = workcode
```

如果查不到工号映射，返回明确错误：

```text
当前用户没有企业工号映射，无法访问 SkillHub
```

说明：

- 不重新解 EIP header。
- 不修改 `auth.Identity`。
- 不新增 `FASTCLAW_SKILLHUB_USER_ID`。
- Agent 工具没有 HTTP request，但可以从 tool context / registry 拿当前 FastClaw user id。

## 实现方案

### 1. 新增 SkillHub Client

新增：

```text
internal/skills/skillhub.go
```

职责：

- 写死 SkillHub `baseURL`。
- 搜索 SkillHub。
- 查询详情，必要时获取版本信息。
- 下载技能包。
- 解压并安装到目标目录。
- 将 SkillHub metadata 映射成 FastClaw 现有搜索/安装结构。

建议函数：

```go
func SearchSkillHub(ctx context.Context, query string, workcode string) ([]SkillHubResult, error)
func InstallFromSkillHub(ctx context.Context, name string, version string, workcode string, targetDir string) (*Result, error)
```

### 2. Web API 切到 SkillHub

修改 `internal/setup/skill_install.go`：

- `/api/skills/search` 默认走 SkillHub。
- `/api/skills/install` 的 `source=""`、`source="auto"`、`source="skillhub"` 走 SkillHub。
- 第一版 Web 路径不再展示或主动使用 `skillssh` / `clawhub`。

保留现有逻辑：

- 安装目标目录解析。
- 全局安装 admin 权限。
- Agent 安装 owner 权限。
- workspace store mirror。
- 安装后 reload agent。
- zip 上传功能。

### 3. 前端最小改动

修改：

- 搜索 source：`skillssh` -> `skillhub`
- 安装 source：`skillssh` -> `skillhub`
- 文案：`skills.sh` -> `SkillHub`
- 去掉公共市场外链。

搜索结果字段尽量兼容现有 UI：

```text
id          <- skillName
skillId     <- skillName
name        <- displayName / skillNameCn / skillName
description <- descriptionCn / description
source      <- "skillhub"
installs    <- downloadCount
version     <- version / latestVersion
```

### 4. Agent 工具切到 SkillHub

修改：

```text
internal/agent/tools/skill_install.go
```

行为：

- `search_skills` 搜索公司 SkillHub。
- `install_skill` 从公司 SkillHub 下载并安装。
- 保持 `scope=user|agent` 不变。
- 保持安装后 workspace mirror 和 reload 行为。

实现方式：

- 给 Agent 工具注册时注入一个小的 `WorkcodeResolver`。
- 工具执行时用 `r.chatterUserIDFor(ctx)` 拿 FastClaw 内部 user id。
- Resolver 用 store 反查 `corp_gateway` 工号。
- 再调用 SkillHub Client。

### 5. 技能包校验

下载后的技能包必须满足：

- 最终安装为一个 skill 目录。
- skill 根目录存在 `SKILL.md`。
- 拒绝空包。
- 拒绝路径穿越。

可复用/参考：

- `internal/skills/install.go`
- `internal/skills/tarball.go`
- `internal/setup/skill_install.go` 的 zip upload 逻辑

## 测试计划

Go 测试：

- SkillHub 搜索成功。
- SkillHub API 错误响应。
- SkillHub 下载并安装成功。
- 无 `corp_gateway` 工号映射时报错。
- 全局安装仍需 platform admin。
- Agent 安装仍需 agent owner。
- 安装后仍 mirror 到 workspace store。
- Agent-scoped 安装后仍 reload agent。
- Agent 工具使用 SkillHub 文案和逻辑。

涉及测试：

- `internal/skills/skillhub_test.go`
- `internal/setup/skill_install_test.go`
- `internal/agent/tools/skill_install_test.go`

最终验证：

```text
go test ./internal/skills ./internal/setup ./internal/agent/tools
make build
```

## 实施顺序

1. 新增 `internal/skills/skillhub.go` 和单元测试。
2. 新增 user id -> workcode 反查 helper。
3. 将 Web 搜索和安装切到 SkillHub。
4. 修改前端 source 和文案。
5. 将 Agent `search_skills` / `install_skill` 切到 SkillHub。
6. 跑相关测试和 `make build`。

## 暂不处理

- 不重做技能管理页面。
- 不新增 SkillHub 专属页面。
- 不修改 legacy `fastclaw skill ...` CLI。
- 不做 dev/sit/uat/oprd baseURL 环境切换。
- 不新增 `FASTCLAW_SKILLHUB_USER_ID`。
