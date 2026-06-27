# DirectFS 改造合理性评估 & CatalogStoreBackend 清理收口建议

Author: wwj

## Status

评估报告 + 清理计划。基于 `2026-06-24-directfs-workspace-store-design.md` 与
`2026-06-27-directfs-skill-priority-design.md` 两份设计文档,审视最近两周
DirectFS-first 改造的提交是否合理,并为后续 `CatalogStoreBackend` 清理给出
分阶段收口路线,目标是把清理 PR 压缩到「净删除」形态、零业务回归。

本版本已按当前决策更新:

- DirectFS 是 primary store。
- `catalog` 是 deprecated 兼容/回滚分支。
- 不再为了 archive、fs usage、DirectFS 主链路给 catalog 补新能力。
- catalog 的能力缺口必须显式降级和可观测,不能静默失效。
- 当前阶段只做 catalog store 收口,不删除 catalog 实现。

## Context

最近两周(`bc12d04` 引入 DirectFS 起,至 `452bb7c` log root 拆分)累计十余次提交
推动 DirectFS 取代 `CatalogBackedStore` 成为默认 workspace 存储:

- `bc12d04` / `f05a651`:DirectFSStore 落地
- `e1e92f7`:SkillStorageMode 分流 hydrate/mirror/publish
- `5bc8bbd`:`migrate-workspace-store` 迁移命令
- `69812fe`:DirectFS 会话归档
- `0cf63b0` / `54f98ad`:DirectFS 用量计量
- `7786dd5`:默认 `FASTCLAW_WORKSPACE_STORE_TYPE=directfs`

设计文档 `2026-06-24` 明确 Phase 1 目标是「让 `workspace.Store` 成为业务边界、
catalog 和 directfs 互相可替换的实现」,Phase 2 才实现 DirectFS。第二份设计文档
`2026-06-27` 进一步把 skill 同步路径从 workspace bundle 切到 `FASTCLAW_HOME`
共享目录。

本评估关心两个问题:

1. 这些提交是否真的把 `Store` 抽象立住了?
2. 当我们准备删除 `CatalogBackedStore` 时,哪些副作用应该提前收口?

## 当前收口结果

本轮已经完成的收口动作:

- setup/HTTP 层不再散落直接访问 `s.workspace.Files`,统一收敛到
  `catalogWorkspaceFiles()` helper。
- 文件下载、删除的通用路径优先走 `workspace.Store`;catalog fileID 只保留为
  明确的 catalog-only fallback。
- 文件重命名在 DirectFS/Store-only 场景下走 `Store.Get + Put + Delete`,不再因为
  `Files == nil` 直接 501。
- `File Delta` 仍保持 catalog-only,DirectFS 下显式 501。
- 启动日志明确区分 `backend=directfs` 与 `backend=catalog deprecated=true`,并标出
  archive / fs usage scanner 在 catalog 下 disabled。
- Docker workspace-runtime GC 已标记为 deprecated catalog materialized-runtime
  only;DirectFS 下即使配置开启也不会创建 GC worker。

这些动作不会删除 catalog store,但会把 catalog-only 依赖集中在少数 helper 和
legacy API 上。后续删除 catalog 时,主要删除这些隔离点和底层实现,而不是在业务主
路径里逐个拆散落引用。

## 一、改造方向合理性评估

### 方向合理的部分

| 提交 | 行为 | 与设计契合度 |
|------|------|------|
| `7786dd5` | 默认切 directfs,`cfg.Type` 空值/`directfs` 都走新路径,仅显式 `catalog` 走老路径 | 与设计「DirectFS-first」一致 |
| `e1e92f7` | 通过 `SkillStorageModeProvider` 接口 + `UsesSharedHomeSkills(ws)` 收口 hydrate/mirror/publish | 完全对应第二份设计 Alternative B |
| `5bc8bbd` | `migrate-workspace-store` 默认 dry-run、SHA-256 校验、冲突需 `--overwrite` | 设计虽未要求迁移,但给运维留口子价值高 |
| `0cf63b0` + `54f98ad` | `DirectFSUsageScanner` + `SessionScoper` 接口,按目录扫描而非读 catalog 表 | 与「filesystem 是 source of truth」一致 |
| `69812fe` | 通过 `SessionScoper` 抽象,DirectFS 实现归档/恢复对象到 ObjectStore | 让 directfs 在不动其语义的前提下补回「冷数据下沉」能力 |
| `452bb7c` | 把 log 从 `FASTCLAW_HOME` 拆到 runtime-root | 配合 NAS 共享部署,directfs 需要明确分层 |

### 存在的不一致与隐患

#### 隐患 1:抽象层泄漏 — `WorkspaceRuntime.Files` 在 DirectFS 模式下为 nil,多个调用点仍直接访问

设计 Phase 1 「Step 7: Preserve Store-Based Call Sites」明确说要把这类调用迁回
`workspace.Store`,历史代码里 setup 层曾有大量裸访问 `*FileService`:

```go
// internal/setup/handlers_agents.go:1071
if s.workspace.Files == nil {
    jsonResponse(w, http.StatusNotImplemented, map[string]any{
        "error": "workspace file delta is available only for catalog workspace backend"})
    return
}
revision, events, err := s.workspace.Files.Delta(...)
```

历史涉及位置:

- `handleWorkspaceFileDelta`(`handlers_agents.go:1071`)
- `handleAgentFileRename`(`handlers_agents.go:1516-1520`)
- `handleAgentFileDelete` 兜底逻辑(`handlers_agents.go:1565-1569`)
- 文件下载兜底链路(`handlers_agents.go:1300-1330`)
- `refineCatalogWorkspaceFileItem` / `fillCatalogWorkspaceFileID` / `resolveCatalogWorkspaceFile`
  (`workspace_files.go:61/103/115`)

当前已收口:

- 通用 list/open/upload/delete/rename 路径走 `workspace.Store`。
- catalog fileID 能力被收敛到 `catalogWorkspaceFiles()` 相关 helper。
- `File Delta` 保持 catalog-only,DirectFS 下显式 501。

剩余风险是 `WorkspaceRuntime.Files` 字段仍暴露在 runtime 结构体上。它不是 DirectFS
主链路阻塞,但会让后续代码误用 catalog-only API。最终清理 catalog 时应删除该字段。

#### 隐患 2:catalog 模式不实现 DirectFS 新能力,必须显式降级

```go
// internal/workspace/directfs_archive_scope.go
var _ SessionScoper = (*DirectFSStore)(nil)
```

`CatalogBackedStore` 没有 `SessionScopeDir` 方法,结果:

- `SessionArchiveManager` 在 catalog 模式下因为 scoper 类型断言失败被静默禁用
- `DirectFSUsageScanner` 在 catalog 模式下根本无法构造(构造函数要求 scoper 非 nil)

当前决策是不为 catalog 补 `SessionScoper`:

- archive / fs usage scanner 是 DirectFS-first 能力。
- catalog 是 deprecated 兼容分支,不应继续扩展新能力。
- 启动日志必须明确 `session_archive=false`、`fs_usage_scanner=false`。

这样比给 catalog 借用 materialized root 做一个“看起来可用”的 scoper 更安全,因为
catalog 的真实 source of truth 仍是 SQL catalog + BlobStore,不是 materialized tree。

#### 隐患 3:catalog-flavored 命名遗留

`persistence_policy.go:139` 的函数名仍叫 `ShouldPersistPathToCatalog`,sandbox 层
7 处调用。DirectFS 模式下这个名字语义错配 —— 实际它问的是「这个路径要不要持久化」,
不是「要不要写 catalog」。

设计文档 Phase 2 明确点出:

> the comments and log messages that currently say `catalog` should be
> updated where they describe generic durable workspace behavior

但 rename 还没做。类似的还有 `docker_runtime_state` 里的 `LastCatalogRevision`
字段。

#### 隐患 4:Docker 运行时双分支负担

`docker_runtime.go` 里 `isDirectRuntimeView` 在 9 处 if 分支跳过 reconcile/GC。
这是设计 Phase 2 Step 8 要求的,但分支密度高 —— 一旦 catalog 真正被清掉,这
9 处分支都要逆向回收,且容易遗漏。

#### 隐患 5:workspace-runtime GC 是 catalog 专属配套,不能再表现为通用能力

Docker workspace-runtime GC 清理的是 catalog 模式下的 derived runtime cache:

- catalog source of truth:SQL catalog + BlobStore
- materialized view:由 catalog 生成的本地 cache
- runtime tree:Docker 挂载的可写 cache

DirectFS 下 `/workspace` 直接挂 authoritative filesystem tree,不存在“可丢弃 runtime
cache”。因此 workspace-runtime GC 在 DirectFS 下不能启用,否则有误删 authoritative
workspace 的风险。

当前已收口:

- DirectFS 下即使设置 `FASTCLAW_RUNTIME_GC_ENABLED=true`,也不创建 GC worker。
- GC 启用日志标记为 deprecated catalog materialized-runtime only。
- `env.example` 明确该配置只用于 legacy catalog rollback cleanup。

## 二、CatalogStoreBackend 清理收口策略

清理一个被 5 个包、约 30+ 调用点引用的存储后端,副作用主要来自三类「隐性耦合」:
泄漏到外层的内部类型、模式间的能力差异、术语遗留。建议按以下顺序收口。

### 阶段 A:把契约外的 catalog 访问全部迁回 Store 接口(立即可做)

| 当前直接访问 `s.workspace.Files` 的位置 | 改造方案 |
|-----------------|--------|
| `handlers_agents.go:1071` File Delta API | 已经是 501,可以删除整个路由;或在 `Store` 接口加 `Delta`(默认 `ErrNotSupported`) |
| `handlers_agents.go:1516` File rename | 改为 `Store.Move` 单文件版,或显式 deprecate 并提示前端切换 |
| `handlers_agents.go:1300-1330` 兜底用 fileID 打开 | catalog 专属能力,DirectFS 走 logicalPath 直接经 Store,整段可以删 |
| `workspace_files.go:60-127` refine/resolve fileID | 同上,DirectFS 不存在 fileID 概念,可以直接 noop |

**关键收益**:删完后 `WorkspaceRuntime.Files` 就可以从结构体字段下沉到 catalog
实现内部,外层包不再需要 import `*FileService` 类型。这是清理 catalog 的最大阻塞。

### 阶段 B:显式能力降级,不补 catalog 新能力(短期)

不再给 `CatalogBackedStore` 补 `SessionScoper`。catalog 是 deprecated branch,不应该
继续追平 DirectFS 新能力。需要做的是:

- 启动日志明确 catalog 的能力降级。
- archive / fs usage scanner 只在 DirectFS 下启用。
- UI/API 如展示相关能力,必须以 backend capability 为准,不能假设 catalog 可用。
- release notes 明确 catalog 不再接收新 workspace 能力。

这能避免把 materialized tree 当成 catalog source of truth,也避免为后续删除制造新的
兼容债务。

### 阶段 C:术语收口(短期)

把 catalog-flavored 名字改成 backend-neutral:

| 现名 | 建议名 | 影响范围 |
|------|------|------|
| `ShouldPersistPathToCatalog` | `ShouldPersistPath` | sandbox 7 处 + workspace 2 处 |
| `LastCatalogRevision`(`docker_runtime_state`) | `LastBackendRevision` | 状态文件需迁移逻辑 |
| `workspaceHeadScopeForView` | 保留但加注释「catalog-only」 | setup 包 |
| `dockerRuntimeFileSourceCatalog` | `dockerRuntimeFileSourceBackend` | docker_runtime |

这一步本身不动行为,但消除「日后看代码的人误以为 directfs 仍然依赖 catalog」的
歧义。

### 阶段 D:明确启动期校验(短期)

在 `NewRuntimeFromConfig` 启动日志里清晰打一行:

```
backend=directfs root=/mnt/nas/.../workspace-store
  skill_storage=shared_home
  session_archive=enabled
  fs_usage_scanner=enabled
```

或:

```
backend=catalog (DEPRECATED, removal targeted for vX.Y)
  skill_storage=workspace_bundles
  session_archive=disabled (catalog scope not implemented)
  fs_usage_scanner=disabled
```

让运维和后续开发者一眼看见「catalog 模式是降级路径」。

### 阶段 D2:标记 workspace-runtime GC 为 catalog-only deprecated(短期)

将 runtime GC 从“通用 Docker workspace-runtime 管理能力”改成明确的 catalog 专属
deprecated 能力:

- DirectFS 下禁止创建 GC worker。
- `FASTCLAW_RUNTIME_GC_*` env 示例标记为 deprecated catalog rollback cleanup。
- GC 日志使用 `logx.Warn`,包含 `deprecated=true` 和
  `scope=catalog_materialized_runtime`。
- 保留旧 GC 实现,供 catalog 回滚期清理 runtime cache。

这一步做完后,DirectFS 的 authoritative workspace 不会被 workspace-runtime GC 误管。

### 阶段 E:保留期 + 迁移期(中期)

- `migrate-workspace-store` 命令保留至少一个版本周期
- catalog 模式保留 2-3 个版本周期作为回滚通道(与设计文档「Rollback should be
  a config rollback」一致)
- 期间禁止任何新功能进 catalog 分支,新功能强制只在 directfs 实现
- 在 release notes 中标记 `catalog` 为 deprecated,给出明确 removal 版本

### 阶段 F:清理(长期)

清理顺序(从外往里,每步独立 PR)。每一步都要求 DirectFS tests 先绿,再删代码。

#### F1:移除 catalog-only HTTP/API surface

- 删除 `File Delta` 路由或保留为固定 410/501 deprecated 响应。
- 删除 catalog fileID fallback:
  - `openCatalogWorkspaceFileByID`
  - `deleteCatalogWorkspaceFileByID`
  - `catalogWorkspaceFiles`
  - `refineCatalogWorkspaceFileItem`
  - `fillCatalogWorkspaceFileID`
  - `resolveCatalogWorkspaceFile`
- API 响应中的 `id` 统一退化为 path-based id,不再暴露 catalog file id。
- 删除 `WorkspaceRuntime.Files` 字段。

验收:

- `rg "workspace\\.Files|FileService" internal/setup internal/gateway internal/agent`
  无通用调用。
- 文件 list/open/upload/delete/rename 全部只依赖 `workspace.Store`。

#### F2:移除 catalog runtime/materialized view 适配

- 删除 `RuntimeViewMaterialized` 的 catalog 适配路径。
- 删除 `Materializer`、`snapshotWorker` 和 materialized prune 相关测试。
- 删除 Docker runtime 的 materialized reconcile 分支:
  - `reconcileIfStale`
  - `reconcileRuntimeRoot`
  - `LastCatalogRevision` / `LastCatalogWatermark` 状态字段兼容逻辑
  - `dockerRuntimeFileSourceCatalog`
- 删除 workspace-runtime GC:
  - `docker_runtime_gc.go`
  - `docker_runtime_gc_worker.go`
  - `FASTCLAW_RUNTIME_GC_*` env 示例

验收:

- Docker runtime 只处理 `RuntimeViewDirect`。
- `FASTCLAW_WORKSPACE_RUNTIME_ROOT` 只保留为非 DirectFS 临时兼容时才需要的配置;
  如无其他用途,同步删除。

#### F3:移除 catalog-backed workspace store 实现

- 删除:
  - `CatalogBackedStore`
  - `FileService`
  - `CatalogStore`
  - workspace catalog event/snapshot/head 相关类型
  - workspace 用途的 `BlobStore` 封装
- `NewRuntimeFromConfig` 不再接受 `catalog`。
- `FASTCLAW_WORKSPACE_STORE_TYPE=catalog` 改为启动失败,错误信息指向迁移命令和
  removal 说明。

验收:

- `rg "catalog" internal/workspace internal/sandbox internal/setup` 只剩历史迁移、
  release note 或错误提示。
- 默认不配置 env 即 DirectFS。

#### F4:迁移命令保留窗口结束后删除

在一个明确版本窗口后删除:

- `cmd/fastclaw/cmd_migrate_workspace.go`
- `migrate-workspace-store` 相关测试
- catalog source 读取依赖

前置条件:

- release notes 已至少一个版本周期提醒。
- 生产/测试环境已经完成 catalog -> DirectFS 迁移或确认不再需要回滚。

#### F5:数据库 schema 清理

最后处理 DB 表,避免代码先删导致回滚困难:

- `workspace_files`
- `workspace_blobs`
- `workspace_scope_heads`
- `workspace_scope_events`
- `workspace_snapshots`

执行原则:

- 先加只读审计/备份说明。
- 再 drop 表。
- drop 表 PR 单独提交,不与代码删除混合。

#### F6:文档与配置收尾

- 删除 catalog store 配置文档和 env 示例。
- 删除 workspace-runtime GC 文档。
- 更新运维手册:DirectFS root、archive、fs usage scanner、quota scanner 是主路径。
- release notes 标记 catalog removal complete。

## 三、优先级建议

如果只能挑 3 件事先做,按收益排序:

### P0 — 立即清理 setup 层的 `s.workspace.Files` 直接访问(阶段 A)

- 这是最严重的抽象泄漏,是清理 catalog 的最大阻塞
- 副作用:File Delta 仍是 catalog-only;File Rename 已可走 Store 语义。继续收口
  fileID fallback 属于低风险清理
- 影响范围:`handlers_agents.go` + `workspace_files.go`,约 150 行

### P1 — 显式标记 catalog 降级能力与 runtime GC deprecated(阶段 B/D2)

- 不补 catalog archive / fs usage scanner 能力。
- 启动日志与 env 文档明确 catalog 是 deprecated 降级路径。
- DirectFS 下禁止 workspace-runtime GC worker 创建。

### P2 — rename `ShouldPersistPathToCatalog` 等 catalog-flavored 标识(阶段 C)

- 这种名字会让未来的清理者反复猜测「这个函数动不动会破坏 directfs」
- 纯机械重命名,无行为变更
- 一次 PR 即可完成

## 总结

**改造方向合理,但「方向上对了,姿势上欠几步」**:

- 方向正确:DirectFS-first 默认、Skill 路径分流、迁移工具、归档/计量配套 —— 与
  设计完全对齐
- 抽象边界欠落地:Phase 1 设计明确要求的「backend-neutral」抽象边界,setup 层
  从未真正贯彻,是后续清理 catalog 的最大债务
- 能力差异已改为显式降级:新增能力(archive、usage scanner、runtime GC 策略)只在
  DirectFS 或 catalog legacy 场景按设计启用,不再静默伪装成通用能力

**清理副作用降低路线**:

- 先收口接口边界(阶段 A),让 catalog 真正变成「可拔除的实现」
- 再做术语和能力显式化(阶段 B/C/D2),让代码读起来不再像「DirectFS 是 catalog 的
  hack」
- 配合启动日志(阶段 D)让模式与能力可观测
- 进入保留期/迁移期(阶段 E),禁止新功能进 catalog
- 最后才是删代码(阶段 F)

如果阶段 A-D2 能在 1-2 个迭代内完成,catalog 清理 PR 大致能压缩到「净删除」
形态,几乎无业务风险。

## Open Decisions

1. File Delta API 在 DirectFS 模式下是否直接 deprecate 路由?前端是否还有依赖?
2. `migrate-workspace-store` 是否需要再增加增量迁移(只迁某 agent / 某时间段
   之后),还是一次性全量迁移即可满足运维?
3. catalog 模式的废弃版本号是否需要现在就在 release notes 中明确?
4. catalog 最终 removal 的版本窗口是 1 个版本周期还是 2-3 个版本周期?
