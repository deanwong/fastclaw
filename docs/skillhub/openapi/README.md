# SkillHub OpenAPI 备注

当前目录下的 OpenAPI JSON 来自 SkillHub 服务导出，里面部分接口展示了 `userId` query/body 字段。

实际接入时先按 Java 服务端网关鉴权约定处理：

- FastClaw 不把工号作为 query 参数传递。
- FastClaw 不把工号放进 request body 的 `userId` 字段。
- FastClaw 通过 HTTP header 传递当前用户工号：

```text
X-User-Id: <workcode>
```

原因：SkillHub 服务端的 `userId` 很可能由注解、拦截器或网关上下文注入，实际来源是 header 或其他请求上下文，而不是 OpenAPI 中展示的普通业务参数。

如果后续 SkillHub 明确要求其他 header 名称，只需要调整 FastClaw SkillHub client 中的 `skillHubUserIDHeader` 常量。

搜索接口的 OpenAPI 中展示了外层 `request` 字段，但实际 Java 服务端很可能是 `@RequestBody SkillListRequest request` 这种参数名导致的文档展开。FastClaw 调用时按 `SkillListRequest` 本体发送，不包外层 `request`：

```json
{
  "keyword": "天气",
  "env": "all",
  "page": 1,
  "pageSize": 20,
  "sort": "downloads",
  "order": "desc"
}
```

下载接口还要求传 `clientId`，FastClaw 固定传：

```json
{
  "requestBody": {
    "clientId": "FASTCLAW"
  }
}
```
