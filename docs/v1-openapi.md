# V1 OpenAPI 调用方接入文档

本文面向外部系统调用方，描述 `/v1` 下可调用接口的请求头、请求参数、响应格式和错误格式。

## 1. 基础约定

### 1.1 Base Path

所有 HTTP 接口都以 `/v1` 为前缀。

### 1.2 认证

所有接口都需要 API Key：

```http
Authorization: Bearer <api-key>
```

管理类接口要求 `type=admin` 的 API Key。`type=agent` API Key 主要用于 chat 调用，并会按绑定 agent 做访问限制。

### 1.3 目标用户标识

涉及“某个用户的数据”的接口，不要求调用方传系统用户 ID，而是传业务侧工号：

```http
x-subject-workcode: W001
```

服务端会根据该工号定位目标用户。如果工号未同步到本系统，接口返回 `404 subject_not_found`。

需要 `x-subject-workcode` 的接口包括：

- `GET /v1/agents/{agent_id}/sessions`
- `PATCH /v1/agents/{agent_id}/sessions/{session_id}`
- `DELETE /v1/agents/{agent_id}/sessions/{session_id}`
- `GET /v1/agents/{agent_id}/sessions/{session_id}/messages`
- `GET/PUT/DELETE /v1/agents/{agent_id}/markdown/USER.md`
- `GET/PUT/DELETE /v1/agents/{agent_id}/markdown/MEMORY.md`
- `GET /v1/agents/{agent_id}/workspace/files`
- `POST /v1/agents/{agent_id}/workspace/files/upload`
- `GET /v1/agents/{agent_id}/workspace/files/content`
- `GET /v1/agents/{agent_id}/workspace/files/download`

`SOUL.md` 等 agent 级 markdown 文件不需要目标用户头。

### 1.4 错误格式

错误统一返回 OpenAI 风格 envelope：

```json
{
  "error": {
    "message": "subject workcode is required",
    "type": "invalid_request_error",
    "code": "subject_required"
  }
}
```

常见错误码：

- `admin_api_key_required`：需要 admin API Key
- `subject_required`：缺少 `x-subject-workcode`
- `subject_not_found`：工号没有映射到可用用户
- `agent_not_found`：agent 不存在或调用方无权访问
- `session_not_found`：会话不存在或不属于目标用户
- `filename_not_allowed`：markdown 文件名不在允许列表内

## 2. Chat Completions

### POST /v1/chat/completions

OpenAI Chat Completions 兼容入口，底层由 agent runtime 执行。

请求示例：

```http
POST /v1/chat/completions
Authorization: Bearer <api-key>
x-agent-id: agt_xxx
x-session-key: session_abc
Content-Type: application/json
```

```json
{
  "model": "gpt-4o",
  "messages": [
    { "role": "user", "content": "你好" }
  ],
  "stream": false,
  "user": "external-user-123",
  "params": {},
  "images": [
    "https://example.com/photo.png"
  ],
  "attachments": [
    { "path": "uploads/photo.png" },
    { "url": "https://example.com/report.pdf", "name": "report.pdf" }
  ]
}
```

字段说明：

- `messages` 必填；服务端以最后一条 `role="user"` 消息作为本轮输入。
- `stream` 为 `true` 时返回 SSE。
- `user` 可选；API Key 调用时用于绑定下游 app-user。
- `agent_id` 可放在 body，也可用请求头 `x-agent-id`，body 优先。
- `session_key` 只通过请求头 `x-session-key` 传入；body 不支持 `session_key` 字段。
- `x-session-key` 可选；传入时必须是当前 subject + agent 下已有的 `api` channel session，否则返回 `404` 或 `409`。
- 不传 `x-session-key` 时，服务端自动创建一个 `api` channel session，并在响应体 `session_key` 与响应头 `x-session-key` 中返回真实会话主键。后续续聊、workspace upload、messages 查询都继续使用这个 header 值。
- `x-end-user` 可选；API Key 调用时用于绑定下游 app-user。若 body 中同时传 `user`，以 body 为准。
- `attachments[].path` 用于引用已经通过 workspace upload 接口上传的文件，服务端会在 prompt 中以 `/workspace/...` 形式关联。
- 使用 `attachments[].path` 时，建议先创建 session 或使用自动创建返回的 `session_key`，再将 workspace upload 和 chat 绑定到同一个 session。
- `images` / `imageUrls` 支持 HTTP/HTTPS 图片 URL，会作为视觉输入传给模型，并写入当前 session workspace。
- `attachments[].url` 支持 HTTP/HTTPS 文件 URL，会写入当前 session workspace，并在 prompt 中以 `/workspace/...` 形式关联。
- `images` / `imageUrls` / `attachments[].url` 不支持 `data:` URL；如需传本地文件内容，先调用 `POST /v1/agents/{agent_id}/workspace/files/upload` 上传，再通过 `attachments[].path` 引用。
- `tools` / `tool_choice` 在协议层接收；工具执行由目标 agent 的工具配置决定。

非流式响应示例：

```json
{
  "id": "chatcmpl-123",
  "object": "chat.completion",
  "created": 1730000000,
  "model": "gpt-4o",
  "session_key": "s-1730000000000-abc123",
  "choices": [
    {
      "index": 0,
      "message": {
        "role": "assistant",
        "content": "处理完成",
        "tool_calls": [
          {
            "id": "call_1",
            "type": "function",
            "function": {
              "name": "read_file",
              "arguments": "{\"path\":\"SOUL.md\"}"
            }
          }
        ],
        "tool_outputs": [
          {
            "tool_call_id": "call_1",
            "name": "read_file",
            "content": "file content"
          }
        ]
      },
      "finish_reason": "stop"
    }
  ],
  "usage": {
    "prompt_tokens": 0,
    "completion_tokens": 0,
    "total_tokens": 0
  }
}
```

流式响应会同时在 HTTP header `x-session-key` 返回会话主键，并在首个 SSE chunk 中返回 `session_key`。

说明：

- `tool_calls` 是标准 OpenAI tool call 声明。
- `tool_outputs` 是 FastClaw 扩展字段，表示服务端 agent 已执行工具后的结果。
- `usage` 字段保留；不返回真实 token 统计时为 0。

流式响应使用 SSE，终止帧为：

```text
data: [DONE]
```

工具调用会通过 `choices[].delta.tool_calls` 输出；服务端工具结果通过扩展字段 `choices[].delta.tool_outputs` 输出。

## 3. Agent 管理

Agent 管理接口要求 admin API Key。通过 `/v1` 创建的 agent 归属于当前 API Key；调用方不能传 `source`，响应中也不会返回 `source`。

### GET /v1/agents

列出目标 subject 可用的 agent，同时包含当前 API Key 通过 `/v1` 创建的 agent。

```http
GET /v1/agents?pageno=1&pagesize=50&sort_field=created_at&sort_order=desc
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

响应为传统分页：

```json
{
  "pager": {
    "total": 1,
    "pageno": 1,
    "pagesize": 50,
    "hasnext": false,
    "sort_option": {
      "field": "created_at",
      "order": "desc"
    },
    "data": [
      {
        "id": "agt_xxx",
        "name": "Sales Assistant",
        "description": "Handles sales questions",
        "model": "openai/gpt-4o",
        "visibility": "private",
        "is_public": false,
        "created_at": 1730000000,
        "updated_at": 1730000100
      }
    ]
  }
}
```

说明：

- `pageno` 默认 1，从 1 开始。
- `pagesize` 默认 50，最大 200。
- `sort_field` 默认 `created_at`；支持 `created_at`、`updated_at`、`id`、`name`。
- `sort_order` 默认 `desc`；支持 `asc`、`desc`。
- 默认按 `created_at DESC, id DESC` 排序。
- 返回当前 API Key 创建的 agent，以及目标 subject 自己拥有、公开或 ACL 授权可访问的 agent。

### POST /v1/agents

创建 agent。

```http
POST /v1/agents
Authorization: Bearer <admin-key>
Content-Type: application/json
```

```json
{
  "name": "Sales Assistant",
  "description": "Handles sales questions",
  "model": "openai/gpt-4o"
}
```

响应：

```json
{
  "agent": {
    "id": "agt_xxx",
    "name": "Sales Assistant",
    "description": "Handles sales questions",
    "model": "openai/gpt-4o",
    "visibility": "private",
    "is_public": false,
    "created_at": 1730000000,
    "updated_at": 1730000000
  }
}
```

### GET /v1/agents/{agent_id}

查询单个 agent。

```http
GET /v1/agents/agt_xxx
Authorization: Bearer <admin-key>
```

响应：

```json
{
  "agent": {
    "id": "agt_xxx",
    "name": "Sales Assistant",
    "description": "Handles sales questions",
    "model": "openai/gpt-4o",
    "visibility": "private",
    "is_public": false,
    "created_at": 1730000000,
    "updated_at": 1730000100
  }
}
```

### PATCH /v1/agents/{agent_id}

更新 agent 元数据。

```json
{
  "name": "Sales Assistant v2",
  "description": "Updated description",
  "model": "openai/gpt-4.1",
  "visibility": "private",
  "is_public": false
}
```

说明：

- PATCH 语义：未传字段保持不变。
- `source` 不允许更新。
- markdown 内容不通过该接口更新。

## 4. Session 管理

Session 管理接口都需要：

```http
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

内部调用也可在启用 `FASTCLAW_OPENAPI_ALLOW_SUBJECT_USER_ID=true` 后传：

```http
x-subject-user-id: u_xxx
```

会话可由 `POST /v1/chat/completions` 自动创建，也可先通过 Session 创建接口显式创建。

### POST /v1/agents/{agent_id}/sessions

创建一个目标用户在指定 agent 下的 `api` channel 会话。

```http
POST /v1/agents/agt_xxx/sessions
Authorization: Bearer <admin-key>
x-subject-workcode: W001
Content-Type: application/json
```

```json
{
  "title": "Q3 report review",
  "project_id": "proj_xxx"
}
```

响应：

```json
{
  "session": {
    "id": "s-1730000000000-abc123",
    "title": "Q3 report review",
    "agent_id": "agt_xxx",
    "user_id": "u_xxx",
    "channel": "api",
    "chat_id": "s-1730000000000-abc123",
    "project_id": "proj_xxx"
  }
}
```

说明：

- `channel` 固定为 `api`。
- `id` 是后续 workspace upload、chat、messages API 使用的 `session_id`。
- 在 `POST /v1/chat/completions` 中，续聊时需要把这个值放到请求头 `x-session-key`，而不是 body。
- `title` 可选。
- `project_id` 可选；传入时必须属于当前 subject + agent。

### GET /v1/agents/{agent_id}/sessions

列出某个目标用户在某个 agent 下的会话。

```http
GET /v1/agents/agt_xxx/sessions?pageno=1&pagesize=50&sort_field=updated_at&sort_order=desc
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

响应为传统分页：

```json
{
  "pager": {
    "total": 1,
    "pageno": 1,
    "pagesize": 50,
    "hasnext": false,
    "sort_option": {
      "field": "updated_at",
      "order": "desc"
    },
    "data": [
      {
        "id": "session_abc",
        "title": "Q3 report review",
        "agent_id": "agt_xxx",
        "user_id": "u_xxx",
        "channel": "api",
        "account_id": "",
        "chat_id": "session_abc",
        "project_id": "",
        "message_count": 10,
        "updated_at": 1730000300
      }
    ]
  }
}
```

说明：

- `pageno` 默认 1，从 1 开始。
- `pagesize` 默认 50，最大 200。
- `sort_field` 默认 `updated_at`；支持 `updated_at`、`id`、`message_count`。
- `sort_order` 默认 `desc`；支持 `asc`、`desc`。
- 默认按 `updated_at DESC, id DESC` 排序。

### PATCH /v1/agents/{agent_id}/sessions/{session_id}

重命名会话。

```http
PATCH /v1/agents/agt_xxx/sessions/session_abc
Authorization: Bearer <admin-key>
x-subject-workcode: W001
Content-Type: application/json
```

```json
{
  "title": "Renamed session"
}
```

响应：

```json
{
  "session": {
    "id": "session_abc",
    "title": "Renamed session",
    "agent_id": "agt_xxx",
    "user_id": "u_xxx"
  }
}
```

### DELETE /v1/agents/{agent_id}/sessions/{session_id}

删除会话。

```http
DELETE /v1/agents/agt_xxx/sessions/session_abc
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

响应：

```json
{
  "deleted": true,
  "id": "session_abc"
}
```

## 5. Session 消息

### GET /v1/agents/{agent_id}/sessions/{session_id}/messages

读取会话内历史消息。

```http
GET /v1/agents/agt_xxx/sessions/session_abc/messages?limit=100
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

查询参数：

- `limit`：默认 50，最大 200。
- `cursor`：上一页返回的 seq cursor。
- `order`：支持 `created_asc` 表示正序；其他值默认倒序。
- `include_internal`：是否包含系统注入消息，默认 `false`。

响应：

```json
{
  "items": [
    {
      "id": 56,
      "role": "assistant",
      "content": "hi",
      "content_parts": null,
      "tool_calls": null,
      "tool_call_id": "",
      "name": "",
      "metadata": {},
      "thinking": "",
      "origin": "",
      "turn_id": "turn_xxx",
      "created_at": 1730000001,
      "cursor": 56
    }
  ],
  "next_cursor": 56
}
```

分页规则：

- 消息列表使用 seq cursor 分页，调用方传上一页返回的 `next_cursor`。
- 不带 `cursor` 时，默认返回最近的 `limit` 条消息。
- 默认返回最新消息在前。

## 6. Agent Markdown 文件

允许文件名：

- `SOUL.md`
- `IDENTITY.md`
- `AGENTS.md`
- `BOOTSTRAP.md`
- `TOOLS.md`
- `HEARTBEAT.md`
- `USER.md`
- `MEMORY.md`

作用域：

- Agent 级：`SOUL.md`、`IDENTITY.md`、`AGENTS.md`、`BOOTSTRAP.md`、`TOOLS.md`、`HEARTBEAT.md`。
- 用户级：`USER.md`、`MEMORY.md`，必须传 `x-subject-workcode`。

### GET /v1/agents/{agent_id}/markdown/{name}

读取文件。

Agent 级示例：

```http
GET /v1/agents/agt_xxx/markdown/SOUL.md
Authorization: Bearer <admin-key>
```

用户级示例：

```http
GET /v1/agents/agt_xxx/markdown/USER.md
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

响应：

```json
{
  "agent_id": "agt_xxx",
  "name": "USER.md",
  "scope": "user",
  "content": "# User\n..."
}
```

如果没有覆盖内容，返回：

```json
{
  "agent_id": "agt_xxx",
  "name": "USER.md",
  "scope": "user",
  "content": ""
}
```

### PUT /v1/agents/{agent_id}/markdown/{name}

整体替换文件内容。

```json
{
  "content": "# User\n..."
}
```

响应：

```json
{
  "updated": true,
  "agent_id": "agt_xxx",
  "name": "USER.md",
  "scope": "user"
}
```

### DELETE /v1/agents/{agent_id}/markdown/{name}

删除覆盖行，不是写入空字符串。

```json
{
  "deleted": true,
  "agent_id": "agt_xxx",
  "name": "USER.md",
  "scope": "user"
}
```

## 7. Workspace Files

### GET /v1/agents/{agent_id}/workspace/files

按 project 或 session 作用域懒加载目录树。每次只返回 `parent` 下的一层目录和文件。

```http
GET /v1/agents/agt_xxx/workspace/files?scope=session&session_id=session_abc&parent=reports
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

查询参数：

- `scope`：`session` 或 `project`；不传时有 `session_id` 默认为 `session`，否则默认为 `project`。
- `session_id`：session 级目录树必填。
- `project_id`：project 级目录树必填。
- `parent`：可选，相对目录路径；不传表示根目录。

响应：

```json
{
  "agent_id": "agt_xxx",
  "project_id": "proj_xxx",
  "session_id": "session_abc",
  "scope": "session",
  "parent": "reports",
  "lazy_loaded": true,
  "items": [
    {
      "path": "reports/q1.md",
      "name": "q1.md",
      "type": "file",
      "size": 1024,
      "content_type": "text/markdown",
      "updated_at": 1730000000
    },
    {
      "path": "reports/assets",
      "name": "assets",
      "type": "directory",
      "has_children": true
    }
  ]
}
```

### GET /v1/agents/{agent_id}/workspace/files/content

读取 workspace 文件的文本内容。该接口只用于 markdown、txt、代码、JSON/YAML/XML 等文本预览场景，非文本文件请使用下载接口。

```http
GET /v1/agents/agt_xxx/workspace/files/content?scope=session&session_id=session_abc&path=reports/q1.md
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

查询参数：

- `scope`：`session` 或 `project`；不传时有 `session_id` 默认为 `session`，否则默认为 `project`。
- `session_id`：session 级文件必填。
- `project_id`：project 级文件必填。
- `path`：必填，相对文件路径。

响应：

```json
{
  "agent_id": "agt_xxx",
  "project_id": "proj_xxx",
  "session_id": "session_abc",
  "scope": "session",
  "path": "reports/q1.md",
  "content": "# Q1\n",
  "encoding": "utf-8",
  "size": 5,
  "content_type": "text/markdown",
  "download_only": false
}
```

说明：

- 文本预览大小上限为 1 MiB，超出返回 `413 file_too_large`。
- 非文本或不支持预览的文件返回 `415 unsupported_file_preview`。
- HTML 等文本文件以 JSON 字符串返回，不由浏览器直接渲染。

### POST /v1/agents/{agent_id}/workspace/files/upload

上传文件到 workspace。接口使用 `multipart/form-data`，文件字段名固定为 `file`。

```http
POST /v1/agents/agt_xxx/workspace/files/upload?scope=session&session_id=session_abc&path=uploads/photo.png
Authorization: Bearer <admin-key>
x-subject-workcode: W001
Content-Type: multipart/form-data
```

查询参数：

- `scope`：`session` 或 `project`；不传时有 `session_id` 默认为 `session`，否则默认为 `project`。
- `session_id`：session 级文件必填。
- `project_id`：project 级文件必填。
- `path`：可选，workspace 相对文件路径；不传时使用上传文件名。

响应：

```json
{
  "agent_id": "agt_xxx",
  "project_id": "proj_xxx",
  "session_id": "session_abc",
  "scope": "session",
  "path": "uploads/photo.png",
  "name": "photo.png",
  "size": 12345,
  "content_type": "image/png"
}
```

说明：

- `path` 必须是 workspace 内的相对路径，不能包含 `../`。
- 单文件大小上限为 100 MiB。
- 上传成功后，可在 `POST /v1/chat/completions` 的 `attachments[].path` 中引用响应里的 `path`。
- 图片文件如需作为视觉输入，chat 中同时传 `inline=true`。

### GET /v1/agents/{agent_id}/workspace/files/download

下载 workspace 文件。该接口支持任意文件类型，响应体为文件二进制内容。

```http
GET /v1/agents/agt_xxx/workspace/files/download?scope=session&session_id=session_abc&path=reports/assets/chart.png
Authorization: Bearer <admin-key>
x-subject-workcode: W001
```

查询参数：

- `scope`：`session` 或 `project`；不传时有 `session_id` 默认为 `session`，否则默认为 `project`。
- `session_id`：session 级文件必填。
- `project_id`：project 级文件必填。
- `path`：必填，相对文件路径。

响应头：

```http
Content-Type: image/png
Content-Disposition: attachment; filename="chart.png"; filename*=UTF-8''chart.png
X-Content-Type-Options: nosniff
```

说明：

- 下载接口总是以附件形式返回，不在响应体中包装 JSON。
- 文件不存在返回 `404 workspace_file_not_found`。
