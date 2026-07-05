# 技能包（Skill Pack）设计

> 目的：把当前"单一 global skill 集合"泛化为**多个具名、可被 agent 多选、对 agent 只读的技能集合**。`global` 从"唯一的全局层"退化为"这套机制里的一个默认特例"。
> 需求三项决策（已确认）：
> 1. 一个包里**只装技能集合**（不含 env / prompt 片段 / 工具策略）——边界最清晰。
> 2. 冲突规则：**后选覆盖 + agent 可遮蔽**——包之间按 agent 的选择顺序，后者盖前者；agent 自有 skill 高于任何包。
> 3. 作者权限：**仅平台管理员**可创建 / 编辑包；agent owner 只能"选用"。

---

## 0. 命名

**Skill Pack（技能包）**，代码标识 `skillpack` / `pack`。

为什么不叫别的：
- **不叫 "bundle"**：`internal/skills` 里 `bundle` 已经是"单个 skill 打成一个归档"的既有概念（`PublishSkillBundle`、`BundleSource`、`skillBundlesKeyPrefix`）。复用这个词会和存储层撞车。
- **不叫 "template"**：template 暗示"复制出一份可改的副本"。这里恰恰相反——包是**活引用、对 agent 只读**，agent 选中的是包本身而不是它的拷贝。用户话术里的"模板/扩展"落到产品文案即可，代码层用 pack 更准。

**保留 id：`global`** = 默认包。它直接指向今天的全局 skill 位置（见 §5 迁移），不搬数据。这就是"global 只是这个机制的一个默认特例"的字面实现。

---

## 1. 现状盘点（基于实际代码）

设计前先钉地基。以下都在当前分支核对过：

- **"global" 今天是单一 managed 层**：磁盘 `~/.fastclaw/skills/`（`config.SkillsDir` — [roots.go:49](/home/hoodee/fastclaw/internal/config/roots.go)），多副本一致性靠 workspace-store owner `_global`（[objectstore.go:32](/home/hoodee/fastclaw/internal/skills/objectstore.go)）。对**所有 agent 可见**，只有平台管理员能写（`CanInstallGlobal = ident.CanAdminPlatform()` — [handlers_skills.go:415](/home/hoodee/fastclaw/internal/setup/handlers_skills.go)）。
- **加载靠分层 map 覆盖**（`LoadSkillsContext` — [skills.go:235-315](/home/hoodee/fastclaw/internal/agent/skills.go)），低→高：`extraDirs` < managed/global < user(`homeDir/skills`) < team < personal(`users/<uid>/skills`) < agent(`agents/<id>/skills`)。同名 skill **后写入者覆盖**先写入者，最后按名字排序稳定输出。
- **owner 命名空间已为泛化预留**：`_global`、`_user_<uid>` 都以下划线打头（[objectstore.go:26-38](/home/hoodee/fastclaw/internal/skills/objectstore.go)），真实 agentID 是"小写字母 + 连字符"，永不与下划线前缀冲突。**再加一类 `_pack_<id>` 完全同构。**
- **多副本一致性**靠 `HydrateSkillsDown(owner, dir)`（store→本地磁盘 — [objectstore.go:126](/home/hoodee/fastclaw/internal/skills/objectstore.go)）。per-user 层额外做 `MirrorSkillsUp`（本地→store），因为用户会在 chat 里现装 skill；**global 是 hydrate-down-only（只读缓存）**。
- **agent 只读性本就成立**：agent 侧写入只解析出 `user` / `agent` 两个 scope（[skill_install_target.go](/home/hoodee/fastclaw/internal/agent/tools/skill_install_target.go)），**根本没有指向 global 的写路径**。global 只能被 admin HTTP 改。→ 这是本设计"agent 不可修改包"能零成本继承的关键。
- **agent 选择已有落点**：`AgentEntry.Skills []string`（[config.go:482](/home/hoodee/fastclaw/internal/config/config.go)）。包选择另起一个字段，不复用它。
- **per-agent 覆盖模式**：`AgentEntries[agentID][skillName]`（[skills.go:369-395](/home/hoodee/fastclaw/internal/agent/skills.go)）已支持"每个 agent 独立开关某 skill"，包机制要与它可组合。

**核心洞见**：`_global` / `_user_<uid>` 这套"下划线 owner + 分层 hydrate + 只读/可写按 owner 区分"的机制，本身就是一个**只有一个成员（global）的包系统**。本需求不是新建体系，而是**把 owner 从两个固定值扩成一个可枚举集合**。

---

## 2. 概念模型

```
Skill Pack
├─ id           稳定标识（如 "global"、"data-science"、"legal-cn"）
├─ title        展示名（"数据科学包"）
├─ description  一句话说明
└─ skills[]     隐式 = 包目录下所有含 SKILL.md 的子目录
```

- 包内容**不需要显式清单**——和 global 今天一样，包的技能集 = 它目录里扫到的 SKILL.md（`scanSkillsDir` — [handlers_skills.go:640](/home/hoodee/fastclaw/internal/setup/handlers_skills.go)）。决策 #1"只装技能集合"让数据模型就这么薄。
- **`global` 是保留 id 的默认包**，物理上就是今天的 `~/.fastclaw/skills/` + owner `_global`。
- Agent 通过一个**有序的 pack id 列表**选用 N 个包。未设置时默认 `["global"]`（向后兼容：今天所有 agent 都看得到 global）。

---

## 3. 数据模型

### 3.1 存储：每个包一个 owner 命名空间（复用现有机制）

```
workspace-store owner        本地磁盘目录                       说明
────────────────────────────────────────────────────────────────────
_global (保留)               ~/.fastclaw/skills/               默认包 global，不搬
_pack_<id>                   ~/.fastclaw/packs/<id>/skills/    新增包
_user_<uid> (现有)           ~/.fastclaw/users/<uid>/skills/   per-user，不动
<agentID> (现有)             ~/.fastclaw/agents/<id>/skills/   agent 私有，不动
```

- 新增包走 `_pack_<id>` + `packs/<id>/skills/`，与 `_global` **同构**。`PublishSkillBundle` / `HydrateSkillBundles` / `DeleteSkillBundle` 全部按 owner 参数化，**无需改动**，只是多喂一个 owner 值。
- `config.PackSkillsDir(id)` 新增：`id == "global"` → 返回 `SkillsDir()`（复用旧路径，零迁移）；否则返回 `<root>/packs/<id>/skills`。
- `skills.PackSkillOwner(id)` 新增：`id == "global"` → `GlobalSkillOwner`（`_global`）；否则 `"_pack_" + id`。两个特例都收在这一个函数里，调用方无感。

### 3.2 包注册表：平台级配置

包的元数据（title / description）是**平台全局**的，放进现有的全局 `SkillsCfg`（[config.go:652](/home/hoodee/fastclaw/internal/config/config.go)）：

```go
type SkillsCfg struct {
    Install      SkillsInstallCfg
    Entries      map[string]SkillEntryCfg
    AgentEntries map[string]map[string]SkillEntryCfg
    Load         SkillsLoadCfg
    AlwaysLoad   []string
    Packs        map[string]SkillPackCfg  // 新增：包注册表
}

type SkillPackCfg struct {
    Title       string `json:"title,omitempty"`
    Description string `json:"description,omitempty"`
}
```

- `global` 无需在 `Packs` 里显式登记（它是隐式保留 id）；登记了也行（可给它配个 title）。
- 决策 #1 让这个结构极薄——不放 env / alwaysLoad / disabled，那些仍走现有的 `Entries` / `AgentEntries` / `AlwaysLoad`，**在 skill-name 粒度上与包正交组合**（见 §4.3）。

### 3.3 agent 的包选择：per-agent 配置

```go
type AgentEntry struct {
    // ...existing...
    Skills     []string  // 现有，语义不变
    SkillPacks *[]string `json:"skillPacks,omitempty"` // 新增
}
```

**为什么是 `*[]string` 而不是 `[]string`**：要区分"运营没碰过"（→ 默认 `["global"]`，向后兼容）与"运营显式清空"（→ 一个包都不要，包括 global）。这正是代码库里 `SplitReplies *bool` / `AutoPersist *bool`（[config.go:503](/home/hoodee/fastclaw/internal/config/config.go)）解决"unset vs explicit"用的同一套指针语义，沿用即可。

- `nil` → 生效为 `["global"]`。
- `&[]string{"global","data-science"}` → 依次加载这两个包。
- `&[]string{}` → 不加载任何包（agent 只剩 user/personal/自有 skill）。

同样落进 `ResolvedAgent`，并在 DB `KindSetting` 里以 `skills.packs` key 持久化（与现有 `skills.entries` — [handlers_skills.go:319](/home/hoodee/fastclaw/internal/setup/handlers_skills.go) 同法）。

---

## 4. 加载与优先级

### 4.1 分层：包层替换掉今天的单一 global 层

新的优先级（低→高），改动只在把原"managed/global"一层换成"按 agent 选择展开的 N 个包层"：

```
1. extraDirs
2. skill packs        ← 原 global 层的位置，展开为 agent.SkillPacks 顺序的多层
3. user (homeDir/skills)
4. team
5. personal (users/<uid>/skills)
6. agent (agents/<id>/skills)   ← 最高，可遮蔽任何包 skill（决策 #2）
```

### 4.2 包内顺序：后选覆盖（决策 #2）

在第 2 层内部，**按 `SkillPacks` 列表顺序**写入 `skillsMap`，后者盖前者：

```go
// LoadSkillsContext，替换现有 "Layer 3: managed skills" 那一段
packIDs := sl.effectivePackIDs()  // nil → ["global"]
for _, pid := range packIDs {      // 列表顺序 = 覆盖顺序，后者胜
    dir := config.PackSkillsDir(pid)
    for name, skill := range discoverSkillsEnhanced(dir, "pack:"+pid) {
        if !disabled[name] {
            skillsMap[name] = skill   // 后一个包的同名 skill 覆盖前一个
        }
    }
}
```

- `Layer` 打成 `pack:<id>`，让 `skillSetFingerprint`（[skills.go:27](/home/hoodee/fastclaw/internal/agent/skills.go)）与日志能区分技能来自哪个包，也让 UI 能 badge 出来源。
- 之后 user/team/personal/agent 各层照旧写入，天然实现"agent 可遮蔽包"（第 6 层最后写，胜出）。

### 4.3 与现有 disable / env 机制正交组合

- **禁用某个包内 skill**：现有 `DisabledSkillsForAgent`（[skills.go:369](/home/hoodee/fastclaw/internal/agent/skills.go)）按 **skill name** 生效，对包 skill 一样管用——admin 全局禁、或 agent 单独禁某个名字，都在包展开后继续过滤。无需为包新造禁用维度。
- **给包 skill 注入 env**：`SkillEnvVars`（[skills.go:488](/home/hoodee/fastclaw/internal/agent/skills.go)）按 skill name 查 `Entries`/`AgentEntries`，与来源层无关，包 skill 自动受益。决策 #1 把 env **排除在包元数据之外**正是为了不和这套 name 粒度的机制打架。

---

## 5. 不可修改性：如何保证 agent 改不动包

"agent 的 skill 不允许修改"是**结构性保证**，不是运行时检查——没有任何写路径能落到包目录：

1. **agent 工具侧无包写 scope**。`skillInstallTarget`（[skill_install_target.go:18](/home/hoodee/fastclaw/internal/agent/tools/skill_install_target.go)）只解析 `user` / `agent`；file-tool 的 store scope resolver 只认 agent home / user root。包目录既不是这两者，`write_file` / `edit_file` / skill-install 落不进去——**和今天 agent 改不动 `_global` 完全同源**。
2. **包是 hydrate-down-only**。`refreshSkillsFromStore`（[agent_skills.go:22](/home/hoodee/fastclaw/internal/agent/agent_skills.go)）对包 owner 只做 `HydrateSkillsDown`，**不做 `MirrorSkillsUp`**（后者只给 per-user 用）。本地包目录纯粹是只读缓存；prune 步骤会把本地多出来的东西清掉，agent 即便设法在容器里写了也会被下轮 hydrate 覆盖。
3. **唯一写入口是 admin HTTP**（§7），受 `CanAdminPlatform()` 门禁（决策 #3）。

→ 无需新增"只读锁"逻辑；只要**不给包接任何 agent 侧写路径**，只读性自动成立。

---

## 6. 权限模型（决策 #3）

| 动作 | 门禁 | 复用现有 |
|---|---|---|
| 创建 / 编辑 / 删除包及其 skill | `ident.CanAdminPlatform()` | 同 `CanInstallGlobal` |
| 上传 / 下载包内 skill | `CanAdminPlatform()` | 同 global 上传路径 |
| **给 agent 选用 / 取消包**（改 `SkillPacks`） | agent owner 或 admin | 同 `callerOwnsAgent` |
| 读取包列表（供选择） | 任意可读用户 | 同 list skills |

关键区分：**"创建包"是 admin-only（决策 #3），"选用包"是 agent-owner** ——因为选用不修改包本身，只改 agent 自己的一个设置项，风险等级低。v1 **不做 per-pack 可见性**（public/team/private 是当时没选的第三选项）：所有包对所有 agent owner 可选，和 global 今天对所有 agent 可见一致，保持简单。

---

## 7. API / UI 表面

### 7.1 包管理（platform-admin gated），镜像现有 global skill CRUD

```
GET    /api/skillpacks                     列出所有包 (id,title,description,skillCount)
POST   /api/skillpacks                     创建包 (id,title,description)
PUT    /api/skillpacks/{id}                改元数据
DELETE /api/skillpacks/{id}                删包（含其 skill）
POST   /api/skillpacks/{id}/skills         上传/安装 skill 进包
DELETE /api/skillpacks/{id}/skills/{name}  删包内 skill
GET    /api/skillpacks/{id}/skills/{name}/download
```

实现上把现有的 skill scope 枚举（`skillInstallScopeGlobal` 等）加一个 `pack`，`installedSkillDownloadDir` / delete / upload 等分支复用同一套 `HydrateSkillsDown(owner, dir)` 逻辑，owner 换成 `PackSkillOwner(id)`、dir 换成 `PackSkillsDir(id)`。`global` 走保留分支落到旧路径。

### 7.2 agent 选包

```
GET /api/agents/{id}/skillpacks   返回 {available:[...所有包], selected:[...id 有序]}
PUT /api/agents/{id}/skillpacks   写 SkillPacks（agent-owner gated），写完 ReloadWorkspaceFiles 热生效
```

### 7.3 agent skill 弹窗：把包 skill 标为只读

`installedSkillLayers`（[handlers_skills.go:335](/home/hoodee/fastclaw/internal/setup/handlers_skills.go)）在 user/global 之间插入按 agent 选择展开的**包层**，每层 `scope = "pack:<id>"`。`installedSkillInfo`：
- `CanDelete = false`、`CanConfigure = false`（除非调用者是 admin，可跳去包管理页）。
- badge 显示"来自：<包 title>"，让用户看得见这条 skill 是包带进来的、本 agent 改不动。

---

## 8. 多副本一致性

`refreshSkillsFromStoreWithContext`（[agent_skills.go:22](/home/hoodee/fastclaw/internal/agent/agent_skills.go)）每回合开头：现在对 `_global` 一个 owner 做 hydrate，改成**对 agent 选中的每个包 owner 依次 hydrate**：

```go
for _, pid := range loader.effectivePackIDs() {
    owner := skills.PackSkillOwner(pid)
    dir   := config.PackSkillsDir(pid)
    keep  := BundledSkillNames()          // 仅 global 需要保护 bundled；其他包传空
    if pid != "global" { keep = nil }
    skills.HydrateSkillsDown(ctx, ws, owner, dir, keep...)
}
```

- 一个副本上 admin 新装的包 skill，其他副本在 agent 下条消息 hydrate 时即可见，无需重启（沿用 global 今天的行为）。
- 包是 hydrate-down-only，无 mirror-up，无并发写回冲突。

---

## 9. 迁移

**零数据迁移。** 默认包 `global` 直接复用今天的 owner `_global` 与目录 `SkillsDir()`——`PackSkillOwner("global")` / `PackSkillsDir("global")` 的保留分支就指向那里。

向后兼容：所有现存 agent 的 `SkillPacks` 都是 `nil` → 生效 `["global"]` → 行为与今天逐字节一致。运营不碰任何设置，升级后没有任何可观察变化；只有当 admin 建了新包、agent owner 主动选用时才出现新行为。

---

## 10. 落地顺序

**阶段 1 — 存储与解析地基（对 agent 透明）**
1. `config.PackSkillsDir(id)` / `skills.PackSkillOwner(id)`（含 `global` 保留分支）。
2. `SkillsCfg.Packs` + `AgentEntry.SkillPacks *[]string` + `ResolvedAgent` 透传 + DB `skills.packs` 持久化。
3. `LoadSkillsContext` 把单一 global 层替换为按 `effectivePackIDs()` 展开的多包层（§4.2），`nil → ["global"]`。
4. `refreshSkillsFromStore` 按选中包逐个 hydrate（§8）。
   → 此时不建任何新包，所有 agent 仍只有 global，**行为不变**，可单独上线验证零回归。

**阶段 2 — admin 包管理**
5. `/api/skillpacks` CRUD + 上传/下载/删除（复用 scope 机制，加 `pack` 分支）。
6. admin UI：包列表页 + 包内 skill 管理（复刻 global skill 管理页）。

**阶段 3 — agent 选包**
7. `/api/agents/{id}/skillpacks` 读写 + `ReloadWorkspaceFiles` 热生效。
8. agent 设置页：多选包（有序）；agent skill 弹窗把包 skill 标只读 + 标来源（§7.3）。

**阶段 4 — 打磨（可选）**
9. 悬挂引用处理：agent 选了后来被删的包 → loader 跳过缺失目录（`scanSkillsDir` 对不存在目录返回 nil，天然安全），UI 给"该包已删除"提示。
10. 包内 skill 数、被哪些 agent 选用的反查，供 admin 删包前评估影响面。

---

## 11. 边界情况与风险

- **同名 skill 跨包**：按 `SkillPacks` 列表顺序，后者胜（§4.2），确定性来自"按列表顺序写 map"。UI 可在包 skill 上提示"被 <后一个包> 的同名 skill 覆盖"。
- **包被删但 agent 仍引用**：选择列表里留一个悬挂 id 无害（loader 跳过），阶段 4 补 UI 提示。删包前建议做被引用反查。
- **`global` 被显式从某 agent 移除**：合法（`SkillPacks = &[]string{...不含 global}`）。这是"每个 agent 可选择性关掉默认包"的能力，符合"global 只是一个特例"的定位。
- **bundled skills 保护**：`InstallBundledSkills` 仍只装进 global（`managedSkillsDir`），hydrate 的 keep-list 也只对 global 传 `BundledSkillNames()`；其他包不承载 bundled skill。
- **禁用维度不膨胀**：包不引入新的 enable/disable 维度，继续用 name 粒度的 `Disabled`/`AgentEntries`（§4.3），避免"包级开关 × skill 级开关"的组合爆炸。
- **命名冲突**：pack id 需校验为"小写字母/数字/连字符"，且不与 `_` 前缀、真实 agentID 撞（沿用 `agentNameRE` 规则），`global` 为唯一保留字。

---

## 12. 一句话总结

> `_global` / `_user_<uid>` 这套"下划线 owner + 分层 hydrate + 按 owner 区分读写"的机制，本质就是一个**只有一个成员的包系统**。本设计把 owner 从固定两值扩成可枚举集合（`_pack_<id>`），让 `global` 成为保留 id 的默认包（零迁移）：agent 通过有序 `SkillPacks` 列表多选包，**后选覆盖、agent 自有 skill 可遮蔽**（决策 #2）；包**只装技能集合**（决策 #1），env/禁用仍走正交的 name 粒度机制；写入口**仅 admin HTTP**（决策 #3），agent 侧因"根本没有指向包的写路径"而天然只读。
