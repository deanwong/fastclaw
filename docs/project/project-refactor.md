**结论**
当前"进入每个 project session 的 workspace 后，默认显示一个以 `session id` 为名字的文件夹"，从后端存储命名空间角度是合理的，但从产品展示角度不合理。它把内部实现细节暴露给用户了：当前系统把 project 共享文件放在 `projects/<projectId>/`，把 session 私有文件放在 `projects/<projectId>/<sessionId>/`，所以前端按原始 `path` 构建目录树时自然会显示一个 `session id` 文件夹。

这个现状只适合当前唯一模式，也就是"project 共享根目录 + session 私有子空间"。如果要支持两种 project 模式，必须把"workspace mode"提升为后端数据模型和 API 的一等概念，不能只在前端靠 URL 或目录名猜。

正确方向：让后端返回 mode-aware 的 workspace 语义，前端按 section 展示；物理路径继续可以用 session id 隔离，但产品层不再暴露它。

---

**本次评审修订的关键决策**
下面几条是相对初稿收紧或修正的地方，实现时以这里为准：

1. workspace scope resolver 不使用臃肿的多字段结构体。核心只表达 *(展示意图) + (模式) → (存储 key)*，其余字段全部派生，避免调用方读错字段。
2. `shared` 模式下宿主机文件系统的并发写入是模式二的**定义性约束**，不是第三阶段脚注。并发方案必须同时覆盖 HTTP API 路径和 agent 工具/容器挂载写入路径。
3. project 模式在 v1 **创建后不可修改**。迁移能力落到第三阶段之前，不开放改模式的口子。
4. 上传落错空间的 bug 拆成**独立前置任务（阶段 0）**，先于整个模式重构单独发布。
5. `shared` 模式下 agent-tree 聚合视图需要显式处理（project-session 文件不再存在）。
6. 上传 `io.ReadAll` 全量读入内存的问题与 workspace 模式正交，**移出本次重构**，单独跟踪。

---

**当前实现逻辑**
当前 project 模型已经接近"模式一"。

`projects` 表目前只有 `user_id / agent_id / project_id / name / description / created_at / updated_at`，没有 workspace 模式字段，见 [internal/store/database.go](/home/hoodee/fastclaw/internal/store/database.go:1752) 和 [internal/store/store.go](/home/hoodee/fastclaw/internal/store/store.go:586)。

文件视图解析在 [internal/setup/handlers_agents.go](/home/hoodee/fastclaw/internal/setup/handlers_agents.go:1060)。逻辑是：

- 请求带 `sessionId` 时，后端先解析 session。
- 如果这个 session 属于某个 project，则返回 `ViewKindProjectTree + ProjectID + SessionID`。
- 如果只带 `projectId`，返回 `ViewKindProjectTree + ProjectID`，即 project 根目录视图。
- 如果 session 不属于 project，则返回普通 session workspace。

DirectFS 存储层在 project session 视图下会把 project 根目录文件和 session 私有文件合并展示，关键逻辑在 [internal/workspace/directfs_list.go](/home/hoodee/fastclaw/internal/workspace/directfs_list.go:106)。其中 session 私有文件被挂到 `sessionID/...` 下：

```go
files, err := s.listScope(agentID, projectID, sessionID, path.Join(prefix, sessionID))
```

catalog 路径映射也有同样语义，project session 文件在 project tree 视图中会 materialize 成 `sessionID/logicalPath`，见 [internal/workspace/pathmap.go](/home/hoodee/fastclaw/internal/workspace/pathmap.go:110)。

前端 `WorkspacePanel` 目前用 `path` 构建目录树，所以会直接显示这个 `sessionID` 文件夹。虽然 API 已经返回了 `logicalPath` 和 `scopeKind`，见 [internal/setup/workspace_files.go](/home/hoodee/fastclaw/internal/setup/workspace_files.go:73)，但前端当前没有用它们做"共享区 / 本 session 区"的产品化展示。

**是否应该显示 session-id 文件夹**
不建议继续这样显示。

原因有三个：

- `session id` 是技术标识，不是用户语义。用户看到 `s-1783144799384-ku4lky` 这类名字，不知道它代表"当前会话私有文件"。
- 它会误导用户以为这是 project 根目录下真的有一个业务文件夹，而不是 workspace scope 的隔离边界。
- 后续支持"模式二：全部共享 project workspace"后，session-id 文件夹在产品语义上完全不应该出现，否则用户会以为每个 session 仍然有独立空间。

最佳做法是：后端继续可以用 session id 做物理隔离，但 API/前端展示层必须抽象成明确的 section，例如 `Project shared` 和 `This session`，不要直接把 `sessionID` 当目录展示。

**推荐产品/技术模型**
新增一个显式字段：`projects.workspace_mode`。

枚举建议：

```ts
type ProjectWorkspaceMode = "isolated_sessions" | "shared";
```

含义：

- `isolated_sessions`：模式一。project 有共享根目录，每个 session 也有自己的私有空间。session 视图看到"共享区 + 自己的私有区"。
- `shared`：模式二。project 下所有 session 共用同一个 workspace。点击 project 或任何 session，看到的文件完全一致。

现有 project 应默认迁移为 `isolated_sessions`，因为这和当前行为最兼容，不会改变老数据语义。

**模式可变性（v1 决策）**
project 创建后 `workspace_mode` **不可修改**。理由：

- 改模式会导致存储 key 语义变化（session 私有目录是否存在），已有文件需要迁移，不是简单 update 字段。
- 迁移能力是第三阶段的内容。在迁移机制存在之前开放改模式，会产生无法安全恢复的中间状态。
- `PATCH /api/agents/:id/projects/:projectId` 显式拒绝修改 `workspaceMode`，返回明确错误。第三阶段落地受控迁移后再重新评估是否放开。

**后端设计：统一 scope resolver**
把 workspace scope 解析集中成一个统一 helper，替换当前各 handler 自己判断的逻辑。

关键：不要设计臃肿的多字段结构体（初稿里的 `ResolvedWorkspaceScope` 同时带 `ProjectID/SessionID`、`StorageProjectID/StorageSessionID`、`ViewKind`、`DisplayMode`，四种重叠表示，调用方极易读错字段）。resolver 只表达 *(展示意图) + (模式) → (存储 key + 展示 section)*，其余派生：

```go
// 输入：调用方的展示意图（用户点了 project 还是 session）+ project 的 mode
// 输出：存储层真正该用的 scope，以及展示层该归到哪个 section
type WorkspaceResolution struct {
    Scope   ScopeRef              // 存储层唯一真相：读写落到哪里
    Section WorkspaceSection      // 展示层唯一真相：归到哪个 section
}

type WorkspaceSection string

const (
    SectionProjectShared   WorkspaceSection = "project_shared"
    SectionSessionPrivate  WorkspaceSection = "session_private"
    SectionProjectWorkspace WorkspaceSection = "project_workspace" // shared 模式
)
```

`ViewKind` 由 `Scope` 派生，不单独存字段。

核心规则（存储 key 的落点）：

- 普通 session：scope = `session/<sessionID>`。
- `isolated_sessions` project landing：scope = `project_root/<projectID>`。
- `isolated_sessions` project session：读=project_root ∪ project_session，写=`project_session/<projectID>/<sessionID>`。
- `shared` project landing：scope = `project_root/<projectID>`。
- `shared` project session：scope = `project_root/<projectID>`，即读写都落 project root，**不再使用 session 私有目录**。

这块替换当前 [workspaceViewForRequest](/home/hoodee/fastclaw/internal/setup/handlers_agents.go:1060) 和 [workspaceScopeForUpload](/home/hoodee/fastclaw/internal/setup/handlers_agents.go:1082) 的固定判断逻辑。所有 list/read/upload/download/rename/delete 都走这一个 resolver。

Project API 需要调整：

- `POST /api/agents/:id/projects` 支持 `workspaceMode`（缺省 `isolated_sessions`）。
- `GET /api/agents/:id/projects` 返回 `workspaceMode`。
- `PATCH /api/agents/:id/projects/:projectId` **拒绝**修改 `workspaceMode`（见上文可变性决策）。

DB 变更：

```sql
ALTER TABLE projects
ADD COLUMN workspace_mode TEXT NOT NULL DEFAULT 'isolated_sessions';
```

同时 `ProjectRecord` 增加：

```go
WorkspaceMode string `json:"workspaceMode"`
```

`SaveProject / GetProject / ListProjects` 都要读写这个字段。

**前端展示设计**
Project 列表需要用 `workspaceMode` 区分 logo。

建议：

- `isolated_sessions`：使用"分支/隔离空间"语义图标，例如 folder + split 或 folder-lock 风格。
- `shared`：使用"共享空间"语义图标，例如 folder + users/globe。
- 图标颜色要走系统 token，例如 `text-muted-foreground`、`text-primary`、`bg-muted`，不要硬编码突兀颜色。

Workspace panel 展示要按模式分流，并且基于后端返回的 `workspaceSection` 分组，而不是基于原始 `path` build tree。

`isolated_sessions`：

- 点击 project 标题：只显示 `Project shared`，内容来自 project root。
- 点击 session：显示两个 section。
  - `Project shared` section 展示 `section=project_shared` 的文件。
  - `This session` section 展示 `section=session_private` 的文件。
- 不显示原始 `sessionID` 文件夹。
- 文件树内部仍按 `logicalPath` 展示。

`shared`：

- 点击 project 或 session：都显示同一个 `Project workspace` section（`section=project_workspace`）。
- 请求 scope 最终都解析到 project root。
- 不显示 `This session`，不显示任何 `sessionID` 文件夹。
- UI 明确标注"Shared project workspace"，让用户知道所有 session 都会互相影响。

后端应直接返回 `workspaceSection`，mode 语义由后端决定，前端只负责展示。API 字段：

```ts
interface WorkspaceFile {
  id: string;
  path: string;
  logicalPath: string;
  displayName: string;
  scopeKind: "project_root" | "project_session" | "session" | "agent_root";
  workspaceSection: "project_shared" | "session_private" | "project_workspace";
}
```

**聚合 agent-tree 视图**
`ViewKindAgentTree`（"agent 全部文件"视图）通过 [pathmap.go](/home/hoodee/fastclaw/internal/workspace/pathmap.go:99) materialize，其中有一个 `ScopeKindProjectSession` 分支把文件挂到 `projects/<pid>/<sid>/...`。

在 `shared` 模式下，project 不再产生 project-session 文件，因此该分支对 shared project 是死路径。实现时需要：

- 聚合视图按 project 的 mode 决定 materialize 规则。
- `shared` project 的文件统一 materialize 到 `projects/<pid>/logicalPath`，不出现 session 子目录。
- 保证 agent-tree 的反向解析（[workspace_files.go](/home/hoodee/fastclaw/internal/setup/workspace_files.go:92) 的 resolve 逻辑）与之一致，避免聚合视图和 project 视图对同一文件给出不同路径。

**Sandbox/Agent 运行设计**
当前 sandbox 的 project session 逻辑是：project 挂载到 `/workspace`，session 的工作目录是 `/workspace/<sessionId>`，见 [internal/sandbox/docker_executor.go](/home/hoodee/fastclaw/internal/sandbox/docker_executor.go:317)。这和当前模式一匹配。

模式一保持：

- mount：`projects/<projectId>` -> `/workspace`
- workdir：`/workspace/<encodedSessionId>`
- 相对写入默认进入 session 私有空间。
- 读取可以看到 project shared。
- 如果要让 agent 写共享区，应该通过明确路径或工具语义实现，不要让模型猜 `../xxx`。

模式二调整为：

- mount：`projects/<projectId>` -> `/workspace`
- workdir：`/workspace`
- 所有 session 的读写都进入 project root。
- sandbox pool 仍按 `agent + project + session` 建容器，避免多个 session 共享 shell 状态、环境变量、进程状态。
- 但 workspace storage key 必须按 `project root`，不能把 `sessionID` 传入 workspace scope。

也就是说，模式二不是"所有 session 共享同一个容器"，而是"每个 session 可以有独立容器，但文件系统共享同一个 project workspace"。这更符合多 session 并发和隔离实践。

需要同步调整这些位置：

- [internal/agent/loop.go](/home/hoodee/fastclaw/internal/agent/loop.go:184) 的 `bindSession`，不能永远把 `workspaceSessionID` 作为 workspace scope。
- [internal/agent/loop.go](/home/hoodee/fastclaw/internal/agent/loop.go:341) 的 `scopeWorkingDir`，要按 project mode 选择 workdir。
- [internal/workspace/directfs_store.go](/home/hoodee/fastclaw/internal/workspace/directfs_store.go:196) 的 `RuntimeView` / `runtimeViewWorkdir`，模式二不能返回 session 子目录。
- [internal/sandbox/docker_executor.go](/home/hoodee/fastclaw/internal/sandbox/docker_executor.go:336) 创建 runtime view 时要使用 mode-aware scope。

**并发写入设计（模式二的定义性约束）**
模式二的并发风险明显高于模式一，而且**不只是应用层问题**：sandbox pool 按 session 建容器，但把同一个 project 目录读写挂载进多个容器，意味着宿主机文件系统上存在并发 POSIX 写入。因此并发方案必须**同时覆盖两条写入路径**：

1. HTTP API 路径（前端编辑/上传/重命名/删除）。
2. Agent 工具 / 容器挂载路径（多个 sandbox 通过 `/workspace` 直接写同一个文件）。

只在 API 层加 revision/ETag 无法防住第 2 条路径，这是模式二最主要的风险，不是次要脚注。

分三层处理：

- UI/API 层使用 revision/ETag。文件编辑、重命名、删除、覆盖上传时带 `baseRevision` 或 `If-Match`，后端发现 revision 不一致时返回 `409 Conflict`，前端提示用户刷新或另存为冲突副本。
- Agent/tool 写入层使用 per-file CAS 或 advisory lock。写入 `README.md` 这类共享路径前检查当前 revision；冲突时生成 `README.conflict.<session-short-id>.md` 或把冲突反馈给模型。**这一层是模式二特有的必需项，不能省。**
- 存储层保证单文件原子写。DirectFS 应继续使用临时文件 + rename；catalog/blob 后端应以 DB transaction 管 revision/event。跨 pod 时不能用本机 mutex，应该用 DB 条件更新、Postgres advisory lock，或 Redis Cluster 兼容锁。

对模式一：

- session 私有区冲突较少。
- project shared 区仍可能被多个 session 写，仍需要同样的 revision/lock 策略。
- 展示层必须明确哪些文件来自 shared，哪些来自 private，否则用户无法判断并发影响范围。

对模式二：

- 所有文件都是 shared。
- UI 明确标注"Shared project workspace"，让用户知道所有 session 都会互相影响。
- agent prompt 也需要说明当前 project 是共享 workspace，多个 session 可能并发修改文件，写入前应检查现有内容并避免覆盖。

**当前已有 bug/风险**
第一个真实问题（阶段 0 独立修复）是 project 内新草稿 session 上传文件可能落错空间。前端上传函数只传 `sessionId`，不传 `projectId`，见 [web/src/api/chat.ts](/home/hoodee/fastclaw/web/src/api/chat.ts:354) 和调用处 [web/src/components/chat-screen.tsx](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx:704)。后端上传时只从 session row 反查 project，见 [internal/setup/handlers_agents.go](/home/hoodee/fastclaw/internal/setup/handlers_agents.go:1450)。如果 project 内新 chat 还没 `SaveSession`，后端可能无法反查 project，于是文件会落到普通 `sessions/<sid>/`，不是 `projects/<pid>/<sid>/`。这是数据正确性 bug，且与模式重构互相独立，应最先单独修复并发布。

第二个问题是前端 workspace scope 表达不完整。`WorkspacePanel` 在 project landing 时传 `projectId`，在 project session 中只传 `sessionId`，见 [web/src/components/chat-screen.tsx](/home/hoodee/fastclaw/web/src/components/chat-screen.tsx:2101)。当前靠后端反查还能工作，但后续要支持 mode-aware 展示时，前端缺少明确的 `projectId + sessionId + workspaceMode` 上下文。

第三个问题是当前 UI 直接按 `path` 建树，会把 `sessionID` 当目录显示。API 已有 `logicalPath/scopeKind`，但前端没有利用，这是造成截图问题的直接原因。

第四个问题是 project/session 移动文件和 DB 更新不是事务。代码注释已经说明 move workspace 和更新 `sessions.project_id` 之间有 crash window，见 [internal/agent/web_sessions.go](/home/hoodee/fastclaw/internal/agent/web_sessions.go:191)。如果后续加 workspace mode 或迁移能力，这块不能继续扩大使用，应该引入可恢复迁移任务或迁移状态表。

第五个问题（移出本次重构，单独跟踪）是上传接口会 `io.ReadAll` 整个 multipart 文件，见 [internal/setup/handlers_agents.go](/home/hoodee/fastclaw/internal/setup/handlers_agents.go:1475)。这对大文件和多 pod 内存稳定性不理想。它和 workspace 模式正交，不应混入本次重构的 scope，单独开 issue 处理大文件流式上传。

第六个问题是 project 创建后没有模式字段，前端无法在列表中用可靠方式展示不同 logo，也无法决定 workspace panel 的展示方式。这个必须从 DB/API 补，而不是前端硬编码猜测。

**推荐落地顺序**

> 进度标记：`[x]` 已完成，`[ ]` 待办。截至 2026-07-04，阶段 0 / 一 / 二 全部完成，阶段三从 #1（文件 API revision/ETag）开始待办。

阶段 0（独立前置，先发布）：

1. [x] 修复新草稿 project session 上传落错空间的 bug：前端上传同时传 `projectId + sessionId`，后端优先信任显式 `projectId`，不再单纯依赖 session row 反查。

第一阶段先修语义和显示，不做大迁移：

1. [x] 给 `projects` 增加 `workspace_mode`，默认 `isolated_sessions`；`ProjectRecord` 加字段；`SaveProject/GetProject/ListProjects` 读写。
2. [x] Project API：创建支持 `workspaceMode`，列表返回 `workspaceMode`，PATCH 拒绝改模式。
3. [x] Project 创建弹窗增加两种模式选择。
4. [x] Project 列表返回并展示模式 logo。
5. [x] 后端返回 `workspaceSection`；`WorkspacePanel` 改成基于 `workspaceSection` 分 section，不再显示 raw `sessionID`。

第二阶段实现 `shared` 模式运行语义：

1. [x] 新增统一的后端 workspace scope resolver（精简结构：scope + section，其余派生）。
2. [x] 所有 list/read/upload/download/rename/delete 都走 resolver。
3. [x] `shared` 模式下 session 请求解析到 project root。
4. [x] sandbox/runtime workdir 按 mode 切换，`shared` 使用 `/workspace`，`isolated_sessions` 使用 `/workspace/<sessionId>`。
5. [x] 聚合 agent-tree 视图按 mode materialize，`shared` project 不出现 session 子目录。
6. [x] 前端 project/session workspace 视图按 `workspaceMode` 展示一致或分区。

第三阶段补并发和迁移能力：

1. [ ] 文件 API 引入 revision/ETag 和 `409 Conflict`。
2. [ ] shared/project-root 写入增加 per-file CAS 或分布式锁，**同时覆盖 API 路径和 agent 工具/容器挂载路径**。
3. [ ] 对 project mode 变更提供受控迁移方案（在此之前 v1 禁止改模式）。
4. [ ] 把 session 移动和 workspace 文件迁移改成可恢复任务，避免 DB 和文件状态不一致。

单独跟踪（不在本次 scope）：

- [ ] 上传接口大文件流式处理，替换 `io.ReadAll` 全量读入。
