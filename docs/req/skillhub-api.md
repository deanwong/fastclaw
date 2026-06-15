你的内部 `skillhub` 最少提供 3 类接口：搜索、详情、下载。FastClaw 侧只需要拿到稳定 skill ID 和可下载 artifact。

**必需接口**
1. 搜索技能

```http
GET /api/skills/search?q=weather&limit=20
```

返回：

```json
{
  "skills": [
    {
      "id": "weather",
      "version": "1.2.0",
      "name": "weather",
      "title": "Weather",
      "description": "Query weather by city",
      "author": "internal",
      "tags": ["weather", "api"],
      "updatedAt": "2026-06-15T10:00:00Z"
    }
  ]
}
```

2. 获取技能详情

```http
GET /api/skills/{id}
```

返回：

```json
{
  "id": "weather",
  "version": "1.2.0",
  "name": "weather",
  "description": "Query weather by city",
  "readme": "...",
  "files": ["SKILL.md", "main.py", "requirements.txt"],
  "checksum": "sha256:abc..."
}
```

3. 下载技能包

```http
GET /api/skills/{id}/download?version=1.2.0
```

返回一个 `.zip` 或 `.tar.gz`。包内结构建议是：

```text
weather/
  SKILL.md
  main.py
  requirements.txt
```

或者无顶层目录也可以，但必须能解出根级 `SKILL.md`。

**强烈建议支持**
4. 版本列表

```http
GET /api/skills/{id}/versions
```

返回：

```json
{
  "versions": [
    {
      "version": "1.2.0",
      "checksum": "sha256:abc...",
      "createdAt": "2026-06-15T10:00:00Z"
    }
  ]
}
```

5. 按版本下载

```http
GET /api/skills/{id}/versions/{version}/download
```

这样 FastClaw 可以固定安装某个版本，避免 “latest” 漂移。

**字段约定**
- `id`：全局稳定 ID，不要只用展示名，例如 `weather` 或 `team/weather`。
- `name`：安装后的目录名，只允许 `[a-zA-Z0-9._-]`，避免路径问题。
- `version`：建议 semver。
- `checksum`：建议 `sha256:<hex>`，FastClaw 下载后可校验。
- `downloadUrl`：可以放在 search/detail 返回里，FastClaw 也可以按约定拼 URL。
- `dependencies`：可选，列出 Python/npm/system 依赖，后续 UI 可提示。

**鉴权**
如果是内网服务，建议至少支持：

```http
Authorization: Bearer <token>
```

FastClaw 配置里放：

```json
{
  "skills": {
    "internalHub": {
      "baseUrl": "https://skillhub.internal",
      "token": "..."
    }
  }
```

**FastClaw 安装流程**
1. UI 搜索调用 FastClaw `/api/skills/search`。
2. FastClaw 转发到内部 skillhub。
3. 用户点击安装，前端传 `id + version + source=internal`。
4. FastClaw 下载 zip/tar。
5. 校验 checksum。
6. 解压到 `~/.fastclaw/agents/<agent>/agent/skills/<name>/`。
7. mirror 到 workspace store/blob。
8. reload agent skills。