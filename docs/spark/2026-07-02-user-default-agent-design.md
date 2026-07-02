# User Default Agent Design

## Context

Today users can create and delete agents through `/api/agents`. The dashboard
lists agents owned by the current effective user, and `agent_quota` controls
whether a non-admin user may self-create agents.

The desired product behavior is:

- when a user first enters the agent experience, the system creates one personal
  default agent for that user;
- the default agent uses the user's display name as the agent display name;
- the default agent is stable and recognizable as the user's default;
- the user's default agent cannot be deleted.

This design keeps the source of truth in the backend. The frontend may improve
the experience by hiding buttons, but it must not be the enforcement point.

## Goals

- Provide an idempotent backend path to ensure one default agent per user.
- Use `user.display_name || user.username || user.id` as the default agent name.
- Mark the default agent in a user-scoped, durable way.
- Return `isDefault` in agent list/detail responses so the UI can render the
  correct affordances.
- Reject deletion of the user's default agent in `DELETE /api/agents/{id}`.
- Respect existing auth, ownership, and `agent_quota` semantics.
- Work correctly under concurrent requests and multi-pod deployments.

## Non-Goals

- Do not create a new agents table or a dedicated default-agent table in the
  first phase.
- Do not make `agents.name` unique. Agent names are display names and can repeat.
- Do not rely on frontend-only "if list empty then create" behavior.
- Do not recreate a default agent automatically after the user or an admin
  intentionally removes the default marker in a future admin/maintenance flow.
- Do not change public/restricted agent sharing semantics.

## Recommended Approach

Add a backend ensure operation:

```text
POST /api/agents/default/ensure
```

The handler ensures the current effective user has a default agent marker. If no
marker exists, it creates the default agent and writes the marker. If the marker
already exists, it returns the marked agent when it still exists.

The dashboard calls this endpoint once before loading `/api/agents`, or the app
shell calls it after login before routing into the agent experience.

This is preferred over creating from `GET /api/agents` because `GET /api/agents`
is used by multiple pages and API-key workflows. Keeping GET side-effect-free
makes creation explicit, easier to test, and easier to reason about.

The first version uses lazy creation only. User registration, onboarding, admin
user creation, and app-user provisioning should not create the default agent
directly. If those flows need eager creation later, they should call the same
ensure helper instead of duplicating creation logic.

## Alternatives Considered

### Frontend Creates When List Is Empty

The frontend could call `GET /api/agents` and then `POST /api/agents` when the
list is empty.

This is rejected because it is not safe under concurrent tabs, cannot
distinguish "never created" from "created then deleted", and does not provide a
hard backend rule preventing default-agent deletion.

### Create During User Creation Only

User creation flows could create the default agent immediately.

This is useful as an optimization, but it is not sufficient alone. Users may
already exist, app-user lazy provisioning has several entry points, and creation
can fail transiently. The ensure endpoint remains the canonical repairable path.

### GET `/api/agents` Auto-Creates

The list endpoint could ensure the default agent before returning the list.

This is rejected because GET would mutate state and because many consumers call
`/api/agents` for selection or admin UI purposes where surprise creation is not
expected.

## Data Model

Use the existing `configs` table as the durable marker.

```text
kind = setting
user_id = <owner user id>
agent_id = ""
name = "agents.default"
enabled = true
data = {
  "agentId": "<agent id>",
  "createdBy": "system",
  "createdAt": "<RFC3339 timestamp>"
}
```

The natural unique key on `configs(kind, user_id, agent_id, name)` makes this one
marker per user.

The agent row remains a normal `agents` row:

```text
agents.id = generated id
agents.user_id = <owner user id>
agents.name = user display name fallback
agents.visibility = private
agents.is_public = false
```

### Agent ID

Use a deterministic id derived from the user id:

```text
agt_user_<short stable hash of user id>
```

Reasons:

- concurrent ensure calls naturally converge on the same agent id;
- the id does not leak the raw user id;
- retries can safely call `SaveAgent` for the same id;
- the marker still remains the authoritative way to tell whether the default
  agent has already been provisioned.

If the deterministic id unexpectedly exists for another owner, the ensure call
must fail with HTTP 409 instead of reusing or reassigning the row.

## Ensure Flow

`POST /api/agents/default/ensure`:

1. Resolve the effective user id from auth context.
2. Load the user row.
3. Check `Identity.CanCreateAgent()`.
4. Read the user-scoped `agents.default` marker.
5. If marker exists and points to an existing agent owned by the user, return it.
6. If marker exists but the agent is missing, return HTTP 409 with a clear error.
   This preserves the "do not recreate after intentional deletion" rule and
   avoids silently changing historical state.
7. If marker does not exist, enforce `agent_quota` using the same semantics as
   `POST /api/agents`.
8. Create the deterministic private agent.
9. Write the marker.
10. Invalidate the user's UserSpace cache.
11. Return the agent payload.

### Concurrency

Two concurrent ensure calls can both see no marker. The implementation should be
safe even without a process-local lock:

- both calls compute the same deterministic agent id;
- `SaveAgent` is idempotent for the same agent id;
- `SaveConfig` upserts the same marker natural key;
- the final state is one agent row and one marker row.

The handler should still validate ownership after loading any existing
deterministic agent row.

### Quota

Default-agent creation is self-service creation and must respect `agent_quota`.

- `agent_quota = -1`: allowed.
- `agent_quota = 0`: ensure returns HTTP 403. These users are admin-provisioned.
- `agent_quota = N`: ensure returns HTTP 403 when the user already owns `N` or
  more agents and no default marker exists.

If a marker already exists and the agent exists, ensure returns the existing
default even if the current quota would otherwise be exceeded.

## API Contract

### Ensure Default Agent

Request:

```http
POST /api/agents/default/ensure
```

Response `200 OK` when existing:

```json
{
  "agent": {
    "id": "agt_user_ab12cd34",
    "userId": "usr_123",
    "name": "王小明",
    "model": "",
    "config": {},
    "isDefault": true
  },
  "created": false
}
```

Response `201 Created` when newly created:

```json
{
  "agent": {
    "id": "agt_user_ab12cd34",
    "userId": "usr_123",
    "name": "王小明",
    "model": "",
    "config": {},
    "isDefault": true
  },
  "created": true
}
```

Errors:

- `401`: unauthenticated.
- `403`: caller cannot create agents, or quota blocks creation.
- `409`: marker or deterministic id conflicts with current state.
- `500`: unexpected store/runtime failure.

### Agent List

Extend `GET /api/agents` response items:

```json
{
  "id": "agt_user_ab12cd34",
  "name": "王小明",
  "description": "",
  "model": "",
  "avatarUrl": "/api/agents/agt_user_ab12cd34/files/avatar.png",
  "createdAt": "2026-07-02T00:00:00Z",
  "userId": "usr_123",
  "role": "owner",
  "visibility": "private",
  "isPublic": false,
  "isDefault": true
}
```

For other agents, `isDefault` must be `false`. Lists must keep returning an empty
array when no agents exist and ensure has not been called.

### Agent Detail

Extend `GET /api/agents/{id}` response:

```json
{
  "agent": {
    "...": "...",
    "isDefault": true
  }
}
```

The flag is computed relative to the owner marker for that agent's owner, not
relative to a foreign viewer. A shared public agent does not become the viewer's
default just because the viewer can access it.

### Delete Agent

`DELETE /api/agents/{id}` must reject deletion when `id` matches the owning
user's `agents.default.agentId`.

Response:

```http
409 Conflict
```

```json
{
  "error": "default agent cannot be deleted"
}
```

Use HTTP 409 because the caller is authenticated and may own the agent, but the
resource is protected by state.

## Frontend Behavior

On the `/agents` page:

1. Call `POST /api/agents/default/ensure` when the page loads, unless
   `agentQuota === 0`.
2. Then call `GET /api/agents`.
3. Render the default agent with a small "Default" label.
4. Hide or disable the delete button for `isDefault === true`.
5. If deletion still returns 409, show the backend error and refresh the list.

The frontend should not infer default status from the agent name or from list
position.

## Backend Components

Add helper functions in `internal/setup/handlers_agents.go` or a small adjacent
file if the handler file grows too large:

- `defaultAgentMarkerName = "agents.default"`
- `defaultAgentNameForUser(u *store.UserRecord) string`
- `defaultAgentIDForUser(userID string) string`
- `readDefaultAgentID(ctx, userID string) (string, bool, error)`
- `ensureDefaultAgentForUser(ctx, userID string) (*store.AgentRecord, bool, error)`
- `isDefaultAgent(ctx, ownerUserID, agentID string) (bool, error)`

The helpers should use `store.GetConfigByName` and `store.SaveConfig` rather
than raw SQL.

`ensureDefaultAgentForUser` should be a real service-style helper, not a thin
HTTP-only block inside the handler. The API handler should only handle request
authentication, response status mapping, and JSON rendering; all default-agent
creation, marker reading/writing, quota enforcement, and cache invalidation
should live behind the helper. This keeps the direct API path and any later
internal caller on the same behavior.

## Multi-Tenant Rules

- The marker is keyed by owner `user_id`; never derive default status from the
  caller when the caller is viewing someone else's public or restricted agent.
- Delete protection checks the agent owner's marker, not the requester's marker.
- Super admin should not bypass default-agent deletion protection through the
  normal delete endpoint. If maintenance needs to remove a default agent, it
  should have an explicit administrative repair flow that first removes or
  changes the marker.
- API-key callers follow the same effective-user rules as existing agent
  endpoints.

## Testing

Backend tests:

- ensure creates a default agent and marker for a normal user;
- second ensure returns the same agent with `created=false`;
- concurrent ensure calls leave one marker and one default agent;
- ensure respects `agent_quota=0`;
- `GET /api/agents` marks only the default agent with `isDefault=true`;
- `GET /api/agents/{id}` returns `isDefault=true` for the owner's default;
- deleting the default agent returns 409 and does not delete the row;
- deleting a non-default owned agent still works;
- super admin cannot delete another user's default agent through the normal
  delete endpoint;
- public/restricted foreign viewers do not see their own default status applied
  to the owner's agent.

Frontend checks:

- default agent delete action is hidden or disabled;
- 409 from delete displays an error and refreshes the list;
- quota-locked users do not call ensure from the dashboard.

## Rollout

This feature is backward-compatible for existing users:

- existing users have no marker until they enter the agent experience;
- existing agents are not renamed or reassigned;
- no migration is required for existing data;
- adding `isDefault` is an additive response-field change.

If product later wants to make an existing first agent the default instead of
creating a new one, that should be a separate migration/repair command. The
first version should keep runtime behavior explicit and deterministic.

## Decisions Confirmed

- Default-agent creation is lazy. The canonical entry point is the explicit
  ensure flow, exposed through `POST /api/agents/default/ensure`.
- User creation, onboarding, admin-created users, and app-user lazy provisioning
  do not create default agents in this version.
- The ensure helper must stay encapsulated and reusable so the API endpoint and
  any later internal caller share one implementation.
- The default agent name is initialized from the user's display-name fallback
  once. This version does not track later user display-name or username changes.
