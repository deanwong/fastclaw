# DirectFS Quota Usage Design

Author: wwj

## Status

Requirement design proposal. This document defines non-blocking DirectFS
filesystem usage metering for session workspaces. It intentionally stops at the
requirements and design level; implementation planning is out of scope for this
document.

## Context

FastClaw is moving workspace files to a DirectFS-first model. In this mode the
filesystem tree under the configured workspace store root is the source of truth
for active workspace bytes. Catalog-backed workspace storage remains deprecated
compatibility behavior.

DirectFS capacity is finite. Operators need visibility into which sessions and
users consume workspace disk space, similar to the existing token usage
dashboard. The first useful management unit is the session: session usage can be
rolled up into user, agent, and global views without introducing a separate
authoritative counter per user.

This design measures DirectFS hot data only. Archived session tarballs in S3 are
not counted against DirectFS quota. Archived bytes may be displayed separately in
the future, but they must not affect DirectFS usage totals.

## Goals

1. Track active DirectFS filesystem usage at session granularity.
2. Roll session usage up to user, agent, and global views.
3. Give super admins a management view similar to token usage.
4. Keep the first version non-blocking: quota is observational, not an
   enforcement gate.
5. Support later user-facing self-service views where normal users can inspect
   their own session filesystem usage.
6. Work correctly in multi-node deployments where DirectFS is mounted as a
   shared filesystem.
7. Avoid direct filesystem walking on dashboard/API requests.

## Non-Goals

1. Blocking uploads, tool writes, sandbox writes, or restores when a quota is
   exceeded.
2. Counting S3 archive objects as DirectFS usage.
3. Building a full billing system for workspace storage.
4. Replacing token usage metering.
5. Adding per-file usage history in the first version.
6. Making DirectFS session usage perfectly real-time.

## Definitions

- `hot_bytes`: bytes currently present under DirectFS session directories.
- `archived_bytes`: bytes stored in archive objects, usually S3; not counted in
  DirectFS quota.
- `session usage`: the latest scanner snapshot for one
  `(user_id, agent_id, session_id)` tuple.
- `soft quota`: a configured limit or threshold used for display, sorting,
  warning, and operations decisions. It does not block writes.

## Recommended Approach

Use an asynchronous scanner that walks DirectFS session directories in batches
and writes session-level snapshots into SQL. Queries read the SQL snapshot table
instead of walking the filesystem.

This follows the shape of the existing token usage system:

- record or refresh usage into SQL
- query totals, top users, top sessions, and scoped detail views
- enforce permissions at the API layer

The scanner approach is preferred over request-time filesystem walking because
DirectFS directories may be large, and super admin dashboards need stable query
latency. It is also preferred over write-path incremental accounting for the
first version because DirectFS can be modified by several paths: uploads,
sandbox execution, restore, move, and direct mounted filesystem writes.

## Alternatives Considered

### Alternative A: Request-Time Filesystem Walk

Admin or user APIs walk DirectFS directories when the page is opened.

Pros:

- minimal storage schema
- newest possible data

Cons:

- dashboard latency depends on filesystem size
- top users and top sessions require expensive global walks
- repeated admin refreshes can overload the shared DirectFS mount

This is not recommended.

### Alternative B: Async Session Snapshot Scanner

A background job scans session directories and stores the latest usage snapshot
per session.

Pros:

- stable API latency
- easy rollups by user and agent
- works with later user-facing views
- resilient to write paths that bypass app-level hooks

Cons:

- data is eventually consistent
- requires scan scheduling, lease ownership, and stale snapshot handling

This is the recommended first version.

### Alternative C: Incremental Write Accounting With Periodic Reconcile

Every write/delete/move updates counters, and a scanner periodically corrects
drift.

Pros:

- fresher usage for app-mediated writes
- lower scan load after the initial pass

Cons:

- easy to miss DirectFS changes from sandbox writes, restores, or mounted
  filesystem access
- higher implementation risk for the first version

This can be a later optimization after the snapshot model is proven.

## Data Model

Add a session-level usage snapshot table:

```text
workspace_fs_usage_session
  user_id TEXT NOT NULL
  agent_id TEXT NOT NULL
  session_id TEXT NOT NULL
  project_id TEXT NOT NULL DEFAULT ''
  state TEXT NOT NULL DEFAULT 'hot'
  hot_size_bytes INTEGER NOT NULL DEFAULT 0
  file_count INTEGER NOT NULL DEFAULT 0
  dir_count INTEGER NOT NULL DEFAULT 0
  scanned_at TIMESTAMP NOT NULL
  last_seen_at TIMESTAMP NOT NULL
  error_message TEXT NOT NULL DEFAULT ''
  updated_at TIMESTAMP NOT NULL
  PRIMARY KEY (user_id, agent_id, session_id)
```

State values:

- `hot`: DirectFS directory exists and was scanned successfully.
- `not_present`: session exists in SQL, but no DirectFS directory currently
  exists. This covers archived or never-created workspaces.
- `scan_failed`: scanner could not read the directory. The previous usage
  should not be trusted as current.

Indexes:

- `(user_id, hot_size_bytes DESC)` for user drill-down.
- `(agent_id, hot_size_bytes DESC)` for agent views.
- `(hot_size_bytes DESC)` for global top sessions.
- `(scanned_at)` for stale scan scheduling.

Archived bytes can be derived from `session_archive` when needed. It should not
be copied into this table unless a UI needs a single joined response.

## Scanner Design

The scanner runs periodically inside gateway processes, but only one process
should run the global scan at a time.

### Multi-Node Lease

DirectFS is a shared mount, so all nodes see the same directory tree. To prevent
duplicate scan IO, scanners must acquire a SQL lease before doing work.

Lease behavior:

- lease name: `directfs_usage_scan`
- holder: gateway instance id
- TTL: configurable, default 5 minutes
- renew interval: shorter than TTL, for example 1 minute
- if a node crashes, another node takes over after lease expiry

The lease can reuse the existing channel-lease pattern or be implemented as a
small generic system lease table. The requirement is SQL-backed ownership with
expiry; in-memory locks are not sufficient in multi-node deployments.

### Batch Scanning

The scanner should not walk the whole DirectFS root in one pass. It should scan
sessions in bounded batches:

1. Select candidate sessions from the `sessions` table.
2. Prefer sessions whose usage row is missing or stale.
3. Skip or deprioritize sessions already marked archived in `session_archive`.
4. Resolve the DirectFS session scope.
5. Walk the directory and sum regular file sizes.
6. Upsert the usage snapshot.
7. Continue until the batch limit or time budget is reached.

Recommended defaults:

- batch size: 100 sessions per scanner iteration
- scan interval: 5 minutes
- stale threshold: 30 minutes
- max per-iteration wall time: configurable, default 2 minutes

These values are operational defaults, not hard requirements. They should be
configurable for large installations.

### Directory Semantics

The scanner counts only durable user-visible workspace files:

- count regular files under the session scope
- skip DirectFS internal files and lock files
- skip runtime-only scratch files already excluded by DirectFS helpers
- do not follow symlinks outside the DirectFS root
- treat permission or traversal errors as `scan_failed`

When a directory is missing:

- write `state = not_present`
- set `hot_size_bytes = 0`
- set `file_count = 0`

When a restored archive recreates a directory, the next scan should update the
row back to `hot`.

## Query Model

All quota and usage APIs read SQL snapshots, not DirectFS directly.

Super admin views:

- global totals: sum `hot_size_bytes`, file count, session count
- top users by `hot_size_bytes`
- top agents by `hot_size_bytes`
- top sessions by `hot_size_bytes`
- drill down by user, agent, and session
- stale scan visibility through `scanned_at`

Future normal user views:

- current user's total DirectFS hot bytes
- current user's sessions sorted by hot bytes
- session detail for sessions owned by the current user

Permission model:

- super admin can query all rows
- agent owner can query agent-scoped rows where existing agent ownership checks
  allow it
- normal user can query only rows where `user_id` equals the effective user id
- app users and API-key-created users follow the same effective-user scoping as
  session ownership

## Quota Model

The original usage visibility model was advisory. The current DirectFS-first
quota model keeps usage observation separate from write enforcement, and uses a
user-level hard limit when enforcement is enabled.

Possible configuration layers:

- global default per-user hard quota
- per-user override managed by super admin
- optional per-agent or per-session threshold later

The table keeps `soft_limit_bytes` only as a retained compatibility column.
Runtime quota logic, APIs, and UI should use `hard_limit_bytes` and
`enforcement_mode`:

```text
workspace_fs_quota_user
  user_id TEXT PRIMARY KEY
  soft_limit_bytes INTEGER NOT NULL
  hard_limit_bytes INTEGER NOT NULL DEFAULT 0
  enforcement_mode TEXT NOT NULL DEFAULT 'off'
  state TEXT NOT NULL DEFAULT 'ok'
  last_evaluated_bytes INTEGER NOT NULL DEFAULT 0
  last_evaluated_at TIMESTAMP
  blocked_at TIMESTAMP
  blocked_reason TEXT NOT NULL DEFAULT ''
  updated_at TIMESTAMP NOT NULL
  updated_by TEXT NOT NULL
```

If no row exists, the user has no explicit DirectFS hard quota. A global default
can be added later or stored in config.

Quota status is derived from the hard limit:

- `ok`: usage < 80% of hard limit
- `warning`: usage >= 80% of hard limit
- `over`: usage >= hard limit
- `unlimited`: no hard limit configured

Write enforcement depends on `enforcement_mode`: `off` disables checks,
`monitor` updates state without blocking, and `block` rejects supported
write-like operations when the user is over the hard limit.

## API Shape

Admin APIs should mirror the existing token usage shape.

Suggested endpoints:

```text
GET /api/admin/workspace-usage?range=current&limit=20
GET /api/admin/workspace-usage/users
GET /api/admin/workspace-usage/users/{userId}/sessions
GET /api/admin/workspace-usage/agents/{agentId}/sessions
PUT /api/admin/workspace-usage/users/{userId}/quota
```

Future user-facing APIs:

```text
GET /api/workspace-usage/me
GET /api/workspace-usage/me/sessions
```

Response fields should include:

- `hotSizeBytes`
- `fileCount`
- `sessionCount`
- `scannedAt`
- `scanState`
- `hardLimitBytes`
- `enforcementMode`
- `quotaState`
- `quotaStatus`

The API should make freshness explicit. A stale snapshot is still useful, but
callers should see `scannedAt` and `scanState`.

## Interaction With Session Archive

Session archive reduces DirectFS hot data. It should not increase DirectFS
quota usage.

Rules:

- archived S3 objects do not count toward DirectFS quota
- after archive cleanup, scanner should mark the session `not_present` or zero
  bytes
- after restore, scanner should count the restored DirectFS directory again
- archive manager does not need to update quota synchronously in the first
  version

This keeps archive and quota loosely coupled: archive manages lifecycle, quota
observes current DirectFS pressure.

## Operational Behavior

The scanner should be observable:

- log lease acquire, renew, release, and takeover
- log batch size, duration, scanned count, failed count, and total bytes updated
- expose scan freshness in SQL/API
- avoid noisy per-file logs

Failure handling:

- one bad session must not stop the batch
- scan errors are recorded per session
- lease loss stops the current batch after the current session scan completes
- database write failure aborts the current batch and retries later

## Testing Strategy

Focused tests should cover:

1. session directory size and file count calculation
2. missing directory becomes `not_present` with zero hot bytes
3. archive rows do not count S3 bytes into DirectFS totals
4. restored directory is counted again on the next scan
5. scanner skips DirectFS internal/runtime-only files
6. scanner rejects symlink escape during walk
7. SQL rollups produce user, agent, and global totals
8. normal user query cannot read another user's usage
9. super admin query can read all usage
10. multi-node lease allows only one active scanner holder
11. expired lease can be acquired by another node

## Open Decisions For Implementation Planning

1. Whether to reuse the existing channel lease table or introduce a generic
   `system_leases` table.
2. Whether user soft quota lives in a dedicated table or in the existing config
   namespace.
3. Whether scanner should be enabled automatically in all DirectFS deployments
   or gated by an explicit environment/config switch.
4. Whether project-level session directories need a separate rollup column for
   project usage views.

These decisions do not change the core requirement: the first version is
session-level, non-blocking, DirectFS-hot-only usage metering.
