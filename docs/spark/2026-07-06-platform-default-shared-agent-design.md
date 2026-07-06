# Platform Default Shared Agent Design

Author: wwj
Date: 2026-07-06

## Goal

Provide one admin-managed platform default shared agent with a stable ID across
SIT and PRD:

```text
agt_platform_assistant
```

The admin should be able to enable and manage sharing through the UI, including
public or restricted visibility. The stable ID is the important invariant so
links, scripts, docs, and environment checks can reference the same agent in
every environment.

## Existing Context

The repository already has the primitives needed for this feature:

- `agents.id` is caller-controlled in CLI/admin provisioning paths and globally
  unique.
- `agents.visibility` supports `private`, `restricted`, and `public`.
- `agent_acl` stores restricted sharing grants for users and groups.
- System groups are the intended way to model admin-provisioned broad access
  without expanding ACL rows per user.
- Existing shared-agent reads use the normal visibility and ACL checks.
- Existing user default agent design is user-scoped and private; this platform
  default agent is separate and should not replace the per-user default marker.

## Non-Goals

- Do not add a second sharing permission model.
- Do not make this agent auto-created for every user.
- Do not clone the platform agent into each user's account.
- Do not rely on manual SQL/data import as the primary product path.
- Do not make the agent ID environment-specific.
- Do not allow normal agent deletion to remove this fixed platform slot.

## Recommendation

Use an admin UI flow backed by a backend-only fixed ID and a system marker.

The product path is:

1. A super admin opens the Admin UI platform assistant page.
2. The UI calls an admin-only ensure endpoint.
3. The backend creates or returns `agt_platform_assistant`.
4. The admin configures `visibility = public` or `visibility = restricted`.
5. Restricted sharing uses the existing ACL/group UI and APIs.

The backend, not the frontend, owns the fixed ID invariant.

## Data Model

The agent row remains a normal agent row:

```text
agents.id = "agt_platform_assistant"
agents.user_id = <platform owner user id>
agents.name = "Platform Assistant"
agents.visibility = "private" | "restricted" | "public"
agents.is_public = visibility == "public"
```

Add a system-scoped setting marker:

```text
kind = setting
scope = system
scope_id = ""
name = "agents.platformDefault"
enabled = true
data = {
  "agentId": "agt_platform_assistant",
  "createdBy": "<admin user id>",
  "updatedAt": "<RFC3339 timestamp>"
}
```

The marker is not the authorization source. Authorization continues to come
from `agents.visibility` and `agent_acl`. The marker lets backend and UI
distinguish the platform default slot from an ordinary agent that happens to
have a similar name.

## API Design

Add focused admin endpoints:

```http
GET /api/admin/agents/platform-assistant
POST /api/admin/agents/platform-assistant/ensure
PATCH /api/admin/agents/platform-assistant
```

All endpoints require `super_admin` platform permission and a writable
identity.

### GET Platform Assistant

Returns the current platform assistant state if initialized.

Response when present:

```json
{
  "agent": {
    "id": "agt_platform_assistant",
    "name": "Platform Assistant",
    "description": "",
    "visibility": "restricted",
    "isPublic": false,
    "userId": "usr_admin"
  },
  "initialized": true
}
```

Response when the marker and agent do not exist:

```json
{
  "agent": null,
  "initialized": false
}
```

Return `409` if the marker exists but points to a different agent ID.

### Ensure Platform Assistant

Request:

```http
POST /api/admin/agents/platform-assistant/ensure
```

Optional request body:

```json
{
  "visibility": "private"
}
```

Rules:

- Default visibility is `private`; admin explicitly opens sharing after review.
- Accepted visibility values are `private`, `restricted`, and `public`.
- `restricted` may be set by ensure, but ACL grants should be configured by the
  existing ACL path or the patch endpoint.

Flow:

1. Load `agents.platformDefault`.
2. If the marker exists and `agentId != "agt_platform_assistant"`, return
   `409`.
3. If the marker points to `agt_platform_assistant`, load and return that agent.
4. If the marker points to `agt_platform_assistant` but the agent is missing,
   return `409`; do not silently recreate a deleted fixed slot.
5. If no marker exists, check whether `agt_platform_assistant` exists.
6. If the agent already exists without the marker, return `409`; do not assume
   the row is safe to adopt automatically.
7. Otherwise create `agt_platform_assistant` and write the marker.
8. Invalidate relevant user/agent runtime caches.
9. Return the agent and `created = true`.

Response when created:

```json
{
  "agent": {
    "id": "agt_platform_assistant",
    "name": "Platform Assistant",
    "visibility": "private",
    "isPublic": false
  },
  "created": true
}
```

Response when existing:

```json
{
  "agent": {
    "id": "agt_platform_assistant",
    "name": "Platform Assistant",
    "visibility": "public",
    "isPublic": true
  },
  "created": false
}
```

### Patch Platform Assistant

Request:

```http
PATCH /api/admin/agents/platform-assistant
```

Supported fields:

```json
{
  "name": "Platform Assistant",
  "description": "Shared assistant for all users",
  "visibility": "restricted",
  "acl": [
    {
      "principalType": "group",
      "principalId": "grp_all_staff"
    }
  ]
}
```

Rules:

- The endpoint always resolves the agent by the fixed ID.
- It must reject requests if `agents.platformDefault.agentId` is not
  `agt_platform_assistant`.
- `visibility = public` clears ACL requirements for read access but does not
  need to delete ACL rows.
- `visibility = restricted` requires normal ACL validation.
- `visibility = private` disables sharing while keeping the fixed ID and marker.

The implementation may reuse existing agent update and ACL helpers internally,
but the admin endpoint should centralize fixed-ID and marker validation.

## UI Design

Add an Admin UI entry such as "Platform Assistant" under agent administration.

States:

- Not initialized: show a create/initialize action.
- Initialized/private: show the agent with sharing off.
- Initialized/public: show public access enabled.
- Initialized/restricted: show ACL/group grants.
- Conflict: show a blocking message instructing admin to fix the ID/marker
  conflict before continuing.

The UI should not allow changing the fixed ID. It can link to the normal agent
management pages for model, files, skills, and chat testing after the ensure
flow succeeds.

## Permission Model

Only `super_admin` may:

- initialize `agt_platform_assistant`;
- update its platform-default marker;
- change its sharing visibility through the platform assistant admin endpoint;
- manage ACLs for the platform assistant from this admin flow.

Users consume access through the existing shared-agent behavior:

- public users see it through public shared-agent listing;
- restricted users see it when a direct or group ACL grants access;
- private visibility hides it from non-admin users.

## Delete And Reset

Normal delete should reject deletion of `agt_platform_assistant` while the
system marker points to it.

The supported way to disable the feature is:

```text
visibility = private
```

If a hard reset is ever needed, add a separate admin maintenance command that
explicitly clears the marker and deletes the row after confirmation. Do not make
that part of the first product UI.

## Environment Consistency

The following values must be identical in SIT and PRD:

```text
agent_id = agt_platform_assistant
system marker = agents.platformDefault
chat URL = /agents/agt_platform_assistant/chat/
```

The following may differ by environment:

- provider credentials;
- selected model;
- ACL group membership;
- whether sharing is currently public, restricted, or private;
- operational test content.

This split keeps references stable while still allowing safe production
configuration.

## Error Handling

Return clear conflicts instead of guessing:

- `401`: unauthenticated.
- `403`: caller is not a writable super admin.
- `404`: platform assistant requested directly before initialization.
- `409`: marker points to a different agent ID, fixed ID is already occupied by
  an incompatible row, or the marker points to a missing agent.
- `500`: unexpected storage/runtime error.

Conflict responses should include enough detail for admin troubleshooting
without leaking unrelated user data.

## Validation Plan

Backend tests:

- ensure creates `agt_platform_assistant` and writes `agents.platformDefault`;
- repeated ensure is idempotent;
- non-admin ensure returns `403`;
- marker pointing to another ID returns `409`;
- existing incompatible fixed-ID row returns `409`;
- `public`, `restricted`, and `private` visibility map to existing sharing
  behavior;
- normal delete rejects the marked platform assistant;
- private visibility removes non-admin read access.

Frontend checks:

- not-initialized state renders the initialize action;
- initialized state shows fixed ID and visibility;
- public/restricted/private toggles call the admin endpoint with the expected
  payload;
- conflict state is blocking and does not offer a destructive auto-fix.

## Open Implementation Notes

- Prefer a backend constant for the fixed ID:

```go
const PlatformAssistantAgentID = "agt_platform_assistant"
```

- If a deploy wants to override the ID later, that should be a deliberate
  configuration design. The first version should keep one hard-coded canonical
  ID to avoid environment drift.
- Use `logx` for any new runtime logs.
- No new environment variable is required for the first version.
