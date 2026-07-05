# Shared Agents Tab Implementation Plan

Author: wwj
Date: 2026-07-05

## Goal

Add a "Shared with me" tab to the existing Agents management page. The tab shows agents the current user can read but does not own, split into two independent sections:

- Public agents: agents with `visibility = 'public'`.
- Restricted shares: agents with `visibility = 'restricted'` where the current user is granted access directly through `agent_acl(principal_type='user')` or indirectly through a group membership.

The list must reflect ACL, group membership, and visibility changes immediately after the write transaction commits. The design must avoid write amplification for large groups.

## Existing Context

Relevant backend behavior already exists:

- `agents.visibility` supports `private`, `restricted`, and `public`.
- `agent_acl` supports `principal_type = 'user' | 'group'`.
- `group_members` stores user membership in owner-created groups.
- `canReadAgentRecord` already allows public agents and restricted agents when `UserCanAccessAgentACL` matches.
- `GET /api/agents` currently returns owned agents only, so the shared tab needs a new list path instead of changing that endpoint's meaning.

Relevant frontend context:

- `web/src/app/agents/page.tsx` already owns the Agents management UI and has an `own | others` tab concept.
- `web/src/api/agent.ts` contains agent API wrappers and should expose the new shared-list functions.

## Non-Goals

- Do not merge shared agents into `GET /api/agents`; keep owned-agent behavior stable for existing consumers.
- Do not build a user-expanded permission table such as `agent_access_edges(user_id, agent_id)`.
- Do not calculate exact totals by default.
- Do not make public and restricted shares share one global pagination stream.

## API Design

Add two list endpoints:

```http
GET /api/agents/shared/public?offset=0&limit=20
GET /api/agents/shared/restricted?offset=0&limit=20
```

Response shape for both endpoints:

```json
{
  "agents": [
    {
      "id": "agt_xxx",
      "name": "Agent name",
      "description": "Optional description",
      "model": "optional model",
      "avatarUrl": "/api/agents/agt_xxx/files/avatar.png",
      "createdAt": "2026-07-05T00:00:00Z",
      "updatedAt": "2026-07-05T00:00:00Z",
      "userId": "owner_user_id",
      "role": "viewer",
      "visibility": "public",
      "isPublic": true
    }
  ],
  "offset": 0,
  "limit": 20,
  "hasMore": false
}
```

Rules:

- `limit` defaults to `20`.
- `limit` is capped at `100`.
- `offset` defaults to `0` and must be non-negative.
- Return `limit + 1` rows internally to compute `hasMore`, then trim to `limit`.
- Do not return `total` in the first version.
- Exclude agents owned by the current effective user.
- Use `role = 'viewer'` for all returned shared agents.

## Store Design

Add store methods rather than embedding SQL directly in HTTP handlers:

```go
type SharedAgentsQuery struct {
    UserID string
    Offset int
    Limit int
}

ListPublicSharedAgents(ctx context.Context, q SharedAgentsQuery) ([]AgentRecord, bool, error)
ListRestrictedSharedAgents(ctx context.Context, q SharedAgentsQuery) ([]AgentRecord, bool, error)
```

`bool` is `hasMore`. Handlers should stay thin: authenticate, validate pagination, call store, map records to response DTOs.

## Query Strategy

Use realtime reads from normalized ACL tables. This gives immediate effect without write amplification.

### Public Agents

```sql
SELECT id, user_id, name, config, visibility, is_public, source_type, source_id, created_at, updated_at
FROM agents
WHERE visibility = 'public'
  AND user_id <> ?
ORDER BY updated_at DESC, id DESC
LIMIT ? OFFSET ?
```

Use `limit + 1` as the SQL limit for `hasMore`.

### Restricted Shared Agents

Use `UNION ALL` for direct and group grants, then deduplicate by `agent_id`.

```sql
WITH shared_ids AS (
  SELECT agent_id
  FROM agent_acl
  WHERE principal_type = 'user'
    AND principal_id = ?
    AND permission = 'chat'

  UNION ALL

  SELECT acl.agent_id
  FROM group_members gm
  JOIN agent_acl acl
    ON acl.principal_type = 'group'
   AND acl.principal_id = gm.group_id
   AND acl.permission = 'chat'
  WHERE gm.user_id = ?
),
dedup AS (
  SELECT DISTINCT agent_id FROM shared_ids
)
SELECT a.id, a.user_id, a.name, a.config, a.visibility, a.is_public, a.source_type, a.source_id, a.created_at, a.updated_at
FROM dedup d
JOIN agents a ON a.id = d.agent_id
WHERE a.visibility = 'restricted'
  AND a.user_id <> ?
ORDER BY a.updated_at DESC, a.id DESC
LIMIT ? OFFSET ?
```

This query scales with:

- the number of groups the current user belongs to;
- the number of agents granted to those groups;
- the number of direct grants for the current user.

It does not scale with total group member count, so a large all-staff group does not cause per-user write expansion.

## Indexes

Existing useful indexes:

```sql
idx_agent_acl_principal ON agent_acl (principal_type, principal_id, permission, agent_id)
idx_group_members_user ON group_members (user_id, group_id)
idx_agents_user ON agents (user_id)
```

Add one index for shared-list sorting:

```sql
CREATE INDEX IF NOT EXISTS idx_agents_visibility_updated
ON agents (visibility, updated_at, id);
```

This supports public listing and reduces work after restricted IDs join back to `agents`.

Optional later index if owner exclusion or admin filters become hot:

```sql
CREATE INDEX IF NOT EXISTS idx_agents_user_visibility
ON agents (user_id, visibility);
```

Do not add it in the first version unless `EXPLAIN` shows a need.

## Frontend Design

On `web/src/app/agents/page.tsx`, keep the existing owned-agent management area and add a "Shared with me" tab. Inside that tab, render two independent sections:

- Public agents
- Restricted shares

Each section:

- loads independently;
- has its own `offset` and `limit`;
- uses a compact agent row/card consistent with the existing page;
- links to the existing agent chat/settings entry points allowed for readable agents;
- does not show owner-only edit/delete/share actions.

Recommended frontend API functions in `web/src/api/agent.ts`:

```ts
export interface SharedAgentsPage {
  agents: AgentDetail[];
  offset: number;
  limit: number;
  hasMore: boolean;
}

export async function getPublicSharedAgents(offset = 0, limit = 20): Promise<SharedAgentsPage>
export async function getRestrictedSharedAgents(offset = 0, limit = 20): Promise<SharedAgentsPage>
```

Keep the two sections independent so one slow or empty section does not block rendering the other.

## Permissions And Consistency

The list endpoint is a discovery endpoint only. All existing agent detail, chat, skill, file, project, channel, and cron endpoints must continue to enforce `requireAgentReadable` or stricter owner checks.

Immediate effect behavior:

- `visibility` changed to `public`: appears in public section after commit.
- `visibility` changed away from `public`: disappears from public section after commit.
- ACL entry added for current user: appears in restricted section after commit.
- ACL entry removed for current user: disappears after commit.
- User added to a granted group: appears after commit.
- User removed from a granted group: disappears after commit.

No cache should be added on the first version. If frontend uses SWR later, use normal revalidation after ACL or group writes.

## Testing Plan

Backend tests:

- Public endpoint returns public agents owned by other users and excludes own public agents.
- Restricted endpoint returns directly shared agents.
- Restricted endpoint returns group-shared agents when current user is a group member.
- Restricted endpoint deduplicates an agent shared both directly and through a group.
- Restricted endpoint excludes private agents even if ACL rows exist.
- Restricted endpoint excludes agents owned by the current user.
- Pagination returns stable `offset`, `limit`, `hasMore`.
- Invalid `offset` or `limit` returns `400`.

Store tests:

- SQLite query tests for public and restricted methods.
- Verify large unrelated group membership does not affect a user's restricted result.

Frontend checks:

- Owned tab still loads from `GET /api/agents`.
- Shared tab loads public and restricted sections independently.
- Shared rows do not expose edit/delete/share actions.
- Empty states are section-specific.

Manual verification:

- Create public agent as user A, confirm user B sees it in Public.
- Create restricted ACL user grant from A to B, confirm B sees it in Restricted.
- Create restricted ACL group grant, add B to group, confirm B sees it immediately.
- Remove B from group, refresh tab, confirm B no longer sees it.

## Implementation Order

1. Add store query types and methods.
2. Add database index migration for `idx_agents_visibility_updated`.
3. Add HTTP handlers and routes for the two shared list endpoints.
4. Add backend tests for direct, group, public, dedup, exclusion, and pagination.
5. Add frontend API wrappers.
6. Update Agents page tab structure and shared sections.
7. Run focused Go tests and frontend lint/type checks for touched code.

## Open Decision

The first version should use English keys and existing i18n labels for display text. If product wording should be Chinese-only, add labels to `web/src/i18n/locales/zh-CN.ts` and matching English strings to `en.ts` in the same change.
