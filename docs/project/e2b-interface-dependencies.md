# E2B 接口依赖梳理

本文档按“本项目作为 E2B 使用方”的视角，整理当前代码对 E2B 的调用依赖、入参、返回值和触发场景。

范围说明：

- 只覆盖当前代码真实调用到的 E2B / envd HTTP 接口，不覆盖 E2B 完整产品 API。
- 当前实现没有引入 E2B SDK，直接使用 `net/http` 调用 E2B 控制面和 sandbox 内的 envd 服务。
- 主要依据：`internal/sandbox/e2b_executor.go`、`internal/gateway/userspace.go`、`internal/config/config.go`、`internal/config/env.go`、`internal/setup/handlers.go`、`internal/setup/handlers_admin.go`、`web/src/api/config.ts`。

## 1. 依赖总览

### 1.1 项目侧能力依赖

| 能力 | 项目内抽象 | E2B 依赖 |
| --- | --- | --- |
| 创建远端 sandbox | `ExecutorPool.Get()` 懒创建 | `POST https://api.e2b.dev/sandboxes` |
| 执行 shell 命令 | `Executor.Exec()` | `POST https://49983-{sandboxID}.e2b.app/process.Process/Start` |
| 读取 sandbox 文件 | `Executor.ReadFile()` | `GET https://49983-{sandboxID}.e2b.app/files` |
| 写入 sandbox 文件 | `Executor.WriteFile()` / hydrate 上传 | `POST https://49983-{sandboxID}.e2b.app/files` |
| 列目录 | `Executor.ListDir()` | 通过命令执行 `ls -la`，不依赖独立 list API |
| 同步 `/workspace` 回项目存储 | `WorkspaceSnapshotter.SnapshotWorkspace()` | 通过命令执行 `tar | base64` |
| 释放远端 sandbox | `Executor.Close()` / pool release | `DELETE https://api.e2b.dev/sandboxes/{sandboxID}` |

### 1.2 生命周期

1. 系统配置启用 sandbox，且 `sandbox.backend = "e2b"`。
2. gateway 启动时创建系统级 `E2BExecutorPool`，不会立刻创建 E2B sandbox。
3. agent 第一次需要执行 sandbox 工具时，按 `(agentID, projectID, sessionID)` 懒创建一个 E2B sandbox。
4. 创建成功后进行 hydrate：上传技能目录和 workspace 快照，创建 `/skills`、`/workspace` 并修正权限。
5. 每次执行命令后，若执行器支持 `WorkspaceSnapshotter`，会把 `/workspace` 快照同步回项目持久化 workspace。
6. sandbox 空闲释放、显式释放或 gateway 关闭时，调用 E2B 删除接口。
7. 命令执行、读文件、写文件遇到 HTTP `404` / `502` 时，当前实现会重建 sandbox 后重试一次。

## 2. 项目配置入口

### 2.1 运行时配置字段

`config.SandboxCfg` 当前与 E2B 相关的字段：

| 字段 | JSON 字段 | 说明 |
| --- | --- | --- |
| `Enabled` | `enabled` | 是否启用 sandbox。 |
| `Backend` | `backend` | E2B 场景必须为 `e2b`。 |
| `Image` | `image` | 历史兼容字段；E2B 场景作为 template fallback。 |
| `E2BTemplate` | `e2bTemplate` | E2B template id 或 template name，优先级高于 `image`。 |
| `E2BKey` | `e2bKey` | E2B API Key，项目侧持久化配置。 |

E2B 创建 pool 时的解析优先级：

| 配置项 | 解析逻辑 |
| --- | --- |
| API Key | 优先 `sandbox.e2bKey`，为空时读进程环境变量 `E2B_API_KEY`。 |
| Template | 优先 `sandbox.e2bTemplate`，为空时使用 `sandbox.image`，仍为空时默认 `base`。 |
| Timeout | 当前固定传入 `30 * time.Minute`，创建 E2B sandbox 时转为秒。 |

### 2.2 环境变量

| 环境变量 | 作用 |
| --- | --- |
| `FASTCLAW_SANDBOX_ENABLED` | 启用或关闭 sandbox。 |
| `FASTCLAW_SANDBOX_BACKEND` | 设置为 `e2b` 时启用 E2B 后端；设置 backend 会隐式认为 sandbox enabled。 |
| `FASTCLAW_SANDBOX_IMAGE` | E2B 场景可作为 template id/name 的历史兼容来源。 |
| `E2B_API_KEY` | E2B 控制面 API Key；当数据库配置未提供 `e2bKey` 时使用。 |

fresh sandbox 创建时还会把部分运行期环境变量透传到 E2B `envs`：

| 环境变量 | 来源 |
| --- | --- |
| `AGENTOS_ENV` | host env |
| `AGENTOS_SERVICE` | host env |
| `AGENTOS_GATEWAY` | host env |
| `TALENTS_HUB_SERVER` | host env |
| `HTSKILL_WORKDIR` | host env |
| 其他通过 `WithProvisionEnv` / `WithProvisionEnvResolver` 注入的变量 | request context |

### 2.3 HTTP 配置接口

#### GET `/api/config`

用于 Runtime 设置页读取当前配置。

返回中与 E2B 相关的结构：

```json
{
  "sandbox": {
    "enabled": true,
    "backend": "e2b",
    "image": "fastclaw-sandbox",
    "dockerImage": "thinkany/fastclaw-sandbox:latest",
    "e2bTemplate": "fastclaw-sandbox",
    "e2bKey": "e2b_..."
  }
}
```

当前实现会 mask provider API key 和 skill env，但没有单独 mask `sandbox.e2bKey`。

#### POST `/api/config`

用于 Runtime 设置页保存 E2B 配置。请求采用 patch 语义：只传 `sandbox` 时不会清空其他配置块。

请求示例：

```json
{
  "sandbox": {
    "enabled": true,
    "backend": "e2b",
    "image": "fastclaw-sandbox",
    "e2bTemplate": "fastclaw-sandbox",
    "e2bKey": "e2b_xxx"
  }
}
```

成功返回：

```json
{ "ok": true }
```

#### POST `/api/onboard`

首次初始化时也可以配置 E2B。请求字段当前是 onboarding 专用命名：

| 字段 | 说明 |
| --- | --- |
| `sandboxEnabled` | 是否启用 sandbox。 |
| `sandboxBackend` | E2B 场景传 `e2b`。 |
| `sandboxImage` | E2B 场景作为 template id/name 写入历史 `image` 字段。 |
| `sandboxE2BKey` | E2B API Key，写入系统级 `sandbox.e2bKey`。 |

成功返回：

```json
{
  "ok": true,
  "user": {},
  "agentId": "agt_xxx"
}
```

## 3. E2B 控制面接口

### 3.1 创建 sandbox

需求背景：

项目需要为 agent 的工具执行提供隔离的远端运行环境，尤其是在 k8s / 多 pod 部署中不能依赖本机 Docker daemon 或本机文件系统。E2B sandbox 是按需创建的 session/project 级执行环境，承载后续命令执行、文件读写、技能目录 hydrate、workspace hydrate 和浏览器技能预热。

为什么需要这个接口：

- `ExecutorPool.Get()` 采用懒创建策略，只有 agent 第一次真正需要 sandbox 工具时才创建 E2B sandbox，避免纯聊天请求产生远端资源成本。
- 创建返回的 `sandboxID` 是后续 envd URL 的唯一定位信息；没有它无法执行命令或读写文件。
- 创建返回的 `envdAccessToken` 是后续访问 envd `/process.Process/Start` 和 `/files` 的鉴权凭证。
- `templateID` 决定 sandbox 内预装的 Python、Node、技能依赖、浏览器能力等运行时基础；项目需要通过该字段切换 `base` 或自定义模板。
- `envs` 用于把 fresh sandbox 必需的运行期变量注入远端环境，例如 AgentOS / SkillHub 相关变量和请求上下文中解析出的临时 token。

```http
POST https://api.e2b.dev/sandboxes
Content-Type: application/json
X-API-Key: <E2B_API_KEY>
```

请求体：

```json
{
  "templateID": "fastclaw-sandbox",
  "timeout": 1800,
  "envs": {
    "AGENTOS_ENV": "prod"
  }
}
```

参数说明：

| 参数 | 类型 | 必填 | 当前来源 | 说明 |
| --- | --- | --- | --- | --- |
| `templateID` | string | 是 | `sandbox.e2bTemplate` / `sandbox.image` / `base` | 字段名必须是 camelCase `templateID`。 |
| `timeout` | number | 是 | 当前固定 30 分钟 | 单位秒。 |
| `envs` | object | 否 | `ProvisionEnvFromContext(ctx)` | fresh sandbox 的环境变量。无变量时不传。 |

成功状态码：

- `201 Created`
- `200 OK`

成功返回：

```json
{
  "sandboxID": "sandbox_id",
  "envdAccessToken": "token"
}
```

项目侧依赖：

| 返回字段 | 用途 |
| --- | --- |
| `sandboxID` | 拼接 envd URL：`https://49983-{sandboxID}.e2b.app`；释放 sandbox 时作为 path 参数。 |
| `envdAccessToken` | 后续调用 envd `/process.Process/Start` 和 `/files` 时作为 `X-Access-Token`。 |

错误处理：

- 非 `200/201`：读取响应体并返回 `e2b create sandbox: HTTP {status}: {body}`。
- HTTP 请求错误：返回 `e2b create sandbox: {error}`。
- 创建请求自身设置 60 秒超时。

### 3.2 删除 sandbox

需求背景：

E2B sandbox 是远端计费和资源占用对象，项目侧的 executor 生命周期结束时必须释放。当前 pool 按 `(agentID, projectID, sessionID)` 缓存 executor，空闲淘汰、显式 release、gateway 关闭、hydrate 失败或健康检查失败都会进入释放路径。

为什么需要这个接口：

- 防止远端 sandbox 泄漏，避免 gateway 重启、session 空闲或创建失败后继续占用 E2B 资源。
- 当 hydrate 或 `/workspace` 可写探针失败时，项目会立即关闭该 sandbox，避免把不可用执行环境缓存进 pool。
- 多 pod 部署下 sandbox executor 是进程内状态，pod 退出时需要尽量销毁本 pod 创建的远端实例。
- sandbox 过期或不可达后重建时，旧 sandbox 不再应被继续持有。

```http
DELETE https://api.e2b.dev/sandboxes/{sandboxID}
X-API-Key: <E2B_API_KEY>
```

路径参数：

| 参数 | 类型 | 说明 |
| --- | --- | --- |
| `sandboxID` | string | 创建 sandbox 返回的 `sandboxID`。 |

返回值：

- 当前实现不解析响应体。
- 当前实现只返回 HTTP client 层错误；没有检查非 2xx 状态码。

触发场景：

- `Executor.Close()`
- `E2BExecutorPool.Release()`
- `E2BExecutorPool.CloseAll()`
- hydrate 或健康检查失败后的清理

## 4. E2B envd 接口

envd base URL：

```text
https://49983-{sandboxID}.e2b.app
```

其中 `49983` 是当前固定端口，`sandboxID` 来自创建 sandbox 返回。

### 4.1 执行命令

需求背景：

命令执行是项目使用 E2B 的核心能力。agent 的 `exec` 工具、目录列表、hydrate 后的权限修正、workspace 健康检查、workspace 快照导出和浏览器 daemon 预热都通过 envd 的进程启动接口完成。项目没有把这些操作落到宿主机执行，是为了保持云端 / hosted 模式下的租户隔离和可回收的执行环境。

为什么需要这个接口：

- `exec` 工具需要在 sandbox 内运行任意 shell 命令，不能在 gateway 宿主机上执行用户/模型生成的命令。
- 远端 sandbox 的 `/workspace` 不和宿主机 bind mount，共享状态必须通过 sandbox 内命令和后续 snapshot 同步完成。
- E2B 当前实现没有在项目中使用独立 list/snapshot API，`ListDir()` 和 `SnapshotWorkspace()` 都复用命令执行接口。
- hydrate 需要在 sandbox 内执行 `sudo mkdir/chown/tar`，保证 `/skills` 和 `/workspace` 存在并归 `user` 可写。
- 接口返回的是流式 Connect frame，项目必须解析 stdout/stderr/end frame，确认命令真的退出，避免响应截断被误判为成功。

```http
POST https://49983-{sandboxID}.e2b.app/process.Process/Start
Content-Type: application/connect+json
Connect-Protocol-Version: 1
Connect-Timeout-Ms: <timeout_ms>
X-Access-Token: <envdAccessToken>
```

请求体不是裸 JSON，而是 Connect protocol envelope：

```text
[1 byte flags][4 bytes big-endian payload length][payload JSON]
```

payload JSON：

```json
{
  "process": {
    "cmd": "/bin/bash",
    "args": ["-c", "cd /workspace && <command>"]
  }
}
```

参数说明：

| 参数 | 类型 | 当前来源 | 说明 |
| --- | --- | --- | --- |
| `process.cmd` | string | 固定 `/bin/bash` | 所有命令通过 bash 执行。 |
| `process.args` | string[] | `["-c", command]` | agent 普通 exec 会自动加 `cd /workspace &&` 前缀。 |
| `Connect-Timeout-Ms` | header number | tool timeout | 单位毫秒。HTTP request context 额外加 30 秒 slack。 |
| `X-Access-Token` | header string | 创建返回 `envdAccessToken` | envd 访问令牌。 |

成功状态码：

- `200 OK`

响应体也是 Connect stream frame。项目当前解析的业务 JSON frame 结构：

```json
{
  "event": {
    "start": {
      "pid": 123
    }
  }
}
```

```json
{
  "event": {
    "data": {
      "stdout": "base64-encoded bytes",
      "stderr": "base64-encoded bytes"
    }
  }
}
```

```json
{
  "event": {
    "end": {
      "exited": true,
      "status": "exit status 0"
    }
  }
}
```

项目侧返回给上层：

| 条件 | 返回 |
| --- | --- |
| `stdout` / `stderr` frame | base64 解码后拼接，先 stdout 后 stderr，并 `TrimSpace`。 |
| `end.exited = true` 且 exit code 为 0 | 返回拼接后的输出和 `nil` error。 |
| exit code 非 0 | 返回输出和 `exit code N` error；若无输出则返回 `Process exited with code N`。 |
| 没有收到 `exited=true` end frame | 返回输出和 `e2b exec did not exit cleanly...` error。 |
| HTTP 非 200 | 返回 `e2b exec HTTP {status}: {body}`。 |
| 读取响应体失败 | 返回已读到的部分 body 和 `e2b exec body read...` error。 |

当前通过命令执行实现的项目能力：

| 项目能力 | 实际命令 |
| --- | --- |
| 普通 agent exec | `cd /workspace && <command>` |
| hydrate 解压和权限修正 | `sudo mkdir -p /skills /workspace; sudo chown...; sudo tar...` |
| workspace 健康检查 | `touch /workspace/.fc-health && rm -f /workspace/.fc-health && echo ok` |
| list dir | `ls -la <path>` |
| snapshot workspace | `tar -czf - -C /workspace . 2>/dev/null | base64 -w0` |
| camoufox 预热 | `cd /workspace && camoufox-cli open about:blank` |

### 4.2 读取文件

需求背景：

agent 的文件工具需要读取 sandbox 内文件内容，尤其是远端 E2B 环境中运行命令后产生或修改的文件。由于 E2B workspace 不在 gateway 本机文件系统上，不能直接用本地 `os.ReadFile` 读取远端路径。

为什么需要这个接口：

- 支撑 `read_file` 等文件读取工具在 sandbox 路由下读取远端文件。
- 当文件位于 `/workspace`、`/skills` 或 sandbox 内临时路径时，gateway 只能通过 envd 文件接口取回内容。
- 与命令执行相比，读取文件接口可以直接返回文件 bytes，避免为了读文件再拼 shell 命令。
- 读取遇到 `404` / `502` 时可触发 sandbox 重建并重试，覆盖远端 sandbox 被回收或 envd 暂不可达的场景。

```http
GET https://49983-{sandboxID}.e2b.app/files?path=<url-escaped-path>&username=user
X-Access-Token: <envdAccessToken>
```

Query 参数：

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `path` | string | 是 | sandbox 内文件路径，URL escaped。 |
| `username` | string | 是 | 当前固定为 `user`。 |

成功状态码：

- `200 OK`

成功返回：

- 响应体按原始文件内容读取。
- 项目当前转换为 string 返回。

错误处理：

- 非 `200`：返回 `e2b read HTTP {status}: {body}`。
- HTTP 请求错误：返回 `e2b read: {error}`。
- `404` / `502`：上层 `ReadFile()` 会重建 sandbox 后重试一次。

### 4.3 写入文件

需求背景：

项目需要把宿主侧准备好的内容写入远端 E2B sandbox，包括用户通过文件工具写入的内容，以及 fresh sandbox hydrate 时打包出的技能目录和 workspace 初始内容。远端 sandbox 没有本地 bind mount，因此这些内容必须通过 envd 上传。

为什么需要这个接口：

- 支撑 `write_file` 等文件写入工具在 sandbox 路由下把内容写到远端文件系统。
- hydrate 会先把技能目录和 materialized workspace 打成 tar.gz，再通过该接口上传到 `/tmp/fc-hydrate.tar.gz`，随后由命令执行接口解压到 `/skills` 和 `/workspace`。
- 大 payload 不适合塞进 `bash -c` 参数；当前实现改用 multipart `/files` 上传，避免 Connect exec 响应被大 base64 参数触发截断。
- 上传目标路径由 query `path` 指定，multipart filename 只是元数据，这让项目可以精确写入 sandbox 内任意目标路径。
- 写入遇到 `404` / `502` 时可触发 sandbox 重建并重试，覆盖远端 sandbox 失效场景。

```http
POST https://49983-{sandboxID}.e2b.app/files?path=<url-escaped-path>&username=user
Content-Type: multipart/form-data; boundary=...
X-Access-Token: <envdAccessToken>
```

Query 参数：

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `path` | string | 是 | sandbox 目标路径，URL escaped。 |
| `username` | string | 是 | 当前固定为 `user`。 |

Form 字段：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `file` | file | 是 | 文件内容。multipart filename 使用 `path.Base(sandboxPath)`，目标路径以 query `path` 为准。 |

成功状态码：

- `200 OK`
- `201 Created`

项目侧返回给上层：

```text
Wrote <bytes> bytes to <path>
```

错误处理：

- 非 `200/201`：返回 `e2b upload HTTP {status}: {body}`。
- HTTP 请求错误：返回 `e2b upload: {error}`。
- `404` / `502`：上层 `WriteFile()` 会重建 sandbox 后重试一次。

当前使用场景：

| 场景 | 目标 path |
| --- | --- |
| `WriteFile()` | 调用方传入的 sandbox path |
| hydrate 上传 tar 包 | `/tmp/fc-hydrate.tar.gz` |

## 5. Template / 镜像要求

当前项目依赖 E2B template 满足以下运行时约束：

| 要求 | 原因 |
| --- | --- |
| sandbox 内存在 `/bin/bash` | 命令执行固定使用 `/bin/bash -c`。 |
| 默认执行用户为 `user` 或至少支持 `username=user` 的文件 API 语义 | 文件读写 API 固定传 `username=user`。 |
| `user` 可以 passwordless sudo，或 template 预先创建并授权 `/skills`、`/workspace` | hydrate 会执行 `sudo mkdir/chown/tar`。 |
| 具备 `tar`、`gzip`、`base64` | hydrate 和 workspace snapshot 依赖 tar.gz/base64。 |
| `/workspace` 对 `user` 可写 | agent 普通 exec 默认 `cd /workspace`，并且后续文件同步依赖该目录。 |
| 如启用浏览器技能，需有 `camoufox-cli` | fresh sandbox 创建后会 best-effort 执行 `camoufox-cli open about:blank` 预热。 |
| E2B template 启动命令不能阻塞 provisioning snapshot | 当前 `deploy/docker/sandbox/e2b.Dockerfile` 覆盖为 `CMD ["sleep", "infinity"]`。 |

当前仓库提供的 E2B template 文件：

| 文件 | 内容 |
| --- | --- |
| `deploy/docker/sandbox/e2b.toml` | template name 为 `fastclaw-sandbox`，template id 为 `95m23hiiqsx9u65ayuvo`，dockerfile 为 `e2b.Dockerfile`。 |
| `deploy/docker/sandbox/e2b.Dockerfile` | 基于 `thinkany/fastclaw-sandbox:latest`，`WORKDIR /workspace`，`CMD ["sleep", "infinity"]`。 |

## 6. 当前不依赖的 E2B 能力

| 能力 | 当前状态 |
| --- | --- |
| E2B SDK | 未使用。 |
| 独立目录列表 API | 未使用；通过 `ls -la` 实现。 |
| E2B snapshot API | 未使用；workspace 同步通过命令 `tar | base64`。 |
| 后台进程管理 API | 未使用；`run_in_background` 在 sandbox 模式下不支持，提示用户用 `tmux`。 |
| 文件删除 API | 未作为 E2B API 使用；需要删除时通过命令执行 `rm`。 |

## 7. 风险与注意事项

| 项 | 当前行为 |
| --- | --- |
| Secret 返回 | `GET /api/config` 当前没有单独 mask `sandbox.e2bKey`。 |
| 删除 sandbox 响应 | `DELETE /sandboxes/{sandboxID}` 当前不校验 HTTP 状态码。 |
| envd stream 完整性 | 当前要求收到 `end.exited=true`，否则视为失败，避免截断响应被误判成功。 |
| 大文件同步 | hydrate 使用 `/files` 上传 tar 包，避免把大 base64 塞进 bash 参数；workspace snapshot 仍通过 exec stdout 返回 base64。 |
| 多 pod | sandbox pool 是进程内 lazy pool；远端 sandbox 生命周期需要按 pod 内 executor 生命周期重新建立。 |
| 权限 | fresh sandbox 创建后必须 hydrate 并通过 `/workspace` 可写探针，否则立即关闭 sandbox 并返回错误。 |
