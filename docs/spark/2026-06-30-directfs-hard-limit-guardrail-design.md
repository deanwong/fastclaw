# DirectFS Hard Limit And Guardrail Design

Author: wwj

## Status

Requirement design proposal. This document extends
`2026-06-27-directfs-quota-usage-design.md` from non-blocking usage visibility
to application-level hard limit enforcement.

The first version does not depend on filesystem-level quota. It therefore
cannot guarantee that one running `exec` command never temporarily exceeds the
limit. The system goal is to reject known-size writes before they happen and to
freeze later writes after an `exec` or other indirect write path is observed to
exceed the configured limit.

## Context

DirectFS is the primary workspace storage backend. Active workspace bytes live
under the DirectFS workspace root, and `workspace_fs_usage_session` stores
session-level scanner snapshots that can be rolled up by user.

The previous quota model was informational only:

- `workspace_fs_usage_session` records observed hot bytes.
- `workspace_fs_quota_user.soft_limit_bytes` exists only as a retained schema
  column for compatibility.
- write paths were not blocked before hard-limit enforcement.

Operators now need a first version of hard limit control. The design should stay
small at the data layer and use reusable application-layer enforcement because
future guardrail capabilities will cover more than disk quota, such as dangerous
shell commands.

## Goals

1. Add user-level DirectFS hard limit configuration.
2. Keep data-layer changes minimal by extending `workspace_fs_quota_user`.
3. Build a reusable guardrail layer where filesystem quota is only one rule
   family.
4. Enforce known application writes through `Store.Put`.
5. Handle `exec` writes through before/after session usage comparison.
6. Preserve DirectFS-first behavior and avoid catalog-specific assumptions.
7. Make the limitation explicit: this is application-level enforcement, not a
   kernel/filesystem hard quota.

## Non-Goals

1. Implementing filesystem, JuiceFS, cgroup, or kernel quota in the first
   version.
2. Preventing a single already-running `exec` command from temporarily exceeding
   the limit.
3. Introducing per-session hard limit policy in the first version.
4. Creating a separate quota state table before the current model needs it.
5. Blocking S3 archive objects; archived bytes do not count against DirectFS hot
   quota.
6. Replacing the existing async usage scanner.

## Data Layer

Use `workspace_fs_quota_user` as the single user-level quota configuration and
current enforcement state table.

Existing fields:

```text
workspace_fs_quota_user
  user_id TEXT PRIMARY KEY
  soft_limit_bytes BIGINT NOT NULL
  updated_at TIMESTAMP NOT NULL
  updated_by TEXT NOT NULL DEFAULT ''
```

`soft_limit_bytes` is retained in the table for schema compatibility only. It is
not read by runtime quota checks, APIs, or UI.

Add minimal hard-limit fields:

```text
hard_limit_bytes BIGINT NOT NULL DEFAULT 0
enforcement_mode TEXT NOT NULL DEFAULT 'off'
state TEXT NOT NULL DEFAULT 'ok'
last_evaluated_bytes BIGINT NOT NULL DEFAULT 0
last_evaluated_at TIMESTAMP
blocked_at TIMESTAMP
blocked_reason TEXT NOT NULL DEFAULT ''
```

Field semantics:

- `hard_limit_bytes = 0`: no hard limit.
- `enforcement_mode = off`: do not evaluate or block.
- `enforcement_mode = monitor`: evaluate and update state, but do not block.
- `enforcement_mode = block`: reject write-like operations when the user is over
  the hard limit.
- `state = ok`: latest evaluation is below the hard limit.
- `state = over_hard`: latest evaluation is above the hard limit, but mode is
  not blocking.
- `state = blocked`: latest evaluation is above the hard limit and write-like
  operations should be rejected.
- `last_evaluated_bytes`: latest user-level hot-byte rollup snapshot.
- `last_evaluated_at`: time of that rollup.
- `blocked_at`: time the user entered `blocked`.
- `blocked_reason`: operator- and user-facing reason.

`workspace_fs_usage_session` remains the session-level observation table. It
does not store enforcement state. The source of truth for bytes remains
DirectFS; SQL rows are snapshots and control state.

### Data Access Layer

The schema change must be paired with explicit read/write logic in the store
layer. Adding columns alone is not enough because guardrail, `Store.Put`, exec
checks, admin APIs, and scanner-driven reevaluation all need one stable
interface.

Extend the existing quota model:

```go
type WorkspaceFSUserQuota struct {
    UserID             string
    HardLimitBytes     int64
    EnforcementMode    string
    State              string
    LastEvaluatedBytes int64
    LastEvaluatedAt    *time.Time
    BlockedAt          *time.Time
    BlockedReason      string
    UpdatedAt          time.Time
    UpdatedBy          string
}
```

Required store operations:

```go
GetWorkspaceFSUserQuota(ctx, userID)
SetWorkspaceFSUserQuota(ctx, quota)
GetWorkspaceFSUserQuotaForUpdate(ctx, userID) // optional for transaction paths
EvaluateWorkspaceFSUserQuota(ctx, userID)
SetWorkspaceFSUserQuotaState(ctx, userID, state, evaluatedBytes, reason)
```

`SetWorkspaceFSUserQuota` is the admin configuration write path. It updates
`hard_limit_bytes`, `enforcement_mode`, `updated_at`, and `updated_by`. It may
insert `soft_limit_bytes = 0` only to satisfy the retained NOT NULL column.
After changing hard-limit fields, it should trigger a lightweight reevaluation
or mark the row so the next quota check reevaluates before blocking.

`EvaluateWorkspaceFSUserQuota` is the canonical state refresh path. It rolls up
`workspace_fs_usage_session.hot_size_bytes` for the user, compares the result
with the hard limit, and writes `state`, `last_evaluated_bytes`,
`last_evaluated_at`, `blocked_at`, and `blocked_reason`.

`SetWorkspaceFSUserQuotaState` is a narrower helper for paths that already
computed usage, such as exec post-scan. It must still centralize state
transitions so every caller uses the same `ok / over_hard / blocked` semantics.

When no row exists for a user:

- reads should return an unlimited default quota object, not a hard error, for
  enforcement callers
- admin detail APIs may still distinguish between explicit and default quota if
  the UI needs it
- writes should upsert the row

All store methods must support both SQLite and Postgres, following the existing
`DBStore` dialect pattern.

## Quota Evaluation

User usage is evaluated by rolling up hot bytes from
`workspace_fs_usage_session`:

```sql
SELECT COALESCE(SUM(hot_size_bytes), 0)
FROM workspace_fs_usage_session
WHERE user_id = ?
```

Evaluation writes the result back to `workspace_fs_quota_user`:

- update `last_evaluated_bytes`
- update `last_evaluated_at`
- derive `state`
- set or clear `blocked_at` and `blocked_reason` according to the configured
  mode

When an admin changes `hard_limit_bytes` or `enforcement_mode`, the same row is
updated. There is no need to rewrite session rows. A synchronous lightweight
reevaluation is preferred after quota updates; if it fails, the next guardrail,
write, exec, or scanner path can reevaluate.

## Logic Layer

The first version uses three application-layer controls.

### 1. Reusable Guardrail Layer

Introduce a backend-neutral guardrail package, for example `internal/guardrail`.
It should not be a DirectFS-only package.

Guardrail request shape:

```go
type Request struct {
    ToolName  string
    RawArgs   json.RawMessage
    UserID    string
    AgentID   string
    ProjectID string
    SessionID string
}

type Result struct {
    Decision string // allow, deny, warn
    RuleID   string
    Reason   string
}
```

The first integration point is `tools.Registry.Execute`, before invoking the
tool function. This gives a single hook for built-in tools, plugin tools, and
future tool families.

Initial rule families:

- `FSQuotaRule`: deny write-like tools when
  `workspace_fs_quota_user.enforcement_mode = block` and `state = blocked`.
- `DangerousCommandRule`: reject commands like `rm -rf /`, `mkfs`, destructive
  device writes, fork bombs, and obvious root/system path destruction.
- `LargeWriteIntentRule`: reject or warn on `write_file`, `apply_patch`, or
  command arguments that clearly attempt very large writes.
- `WriteBurstRule`: cap per-turn write call count and obvious mass-file
  creation patterns.
- `PathSafetyRule`: reject dangerous non-workspace paths for destructive
  operations.

Guardrail is an intent and argument layer. It reduces risk early, but it is not
the final enforcement boundary.

### 2. Store.Put Write Guard

Known workspace writes should pass through `workspace.Store.Put` or a narrow
wrapper around it.

Before writing:

1. Resolve the quota subject from context: user id, agent id, project id, and
   session id.
2. Load `workspace_fs_quota_user`.
3. If `enforcement_mode = block` and `state = blocked`, reject the write.
4. If `hard_limit_bytes > 0` and the new write size is known, roll up current
   user usage.
5. Estimate the write delta:
   - new file: `new_size`
   - overwrite existing file: `new_size - old_size`
   - unknown existing size: conservative check with `current + new_size`
6. If predicted usage exceeds `hard_limit_bytes`:
   - in `monitor` mode: allow and update state to `over_hard`
   - in `block` mode: update state to `blocked` and reject

After successful writes, either update the current session usage snapshot
synchronously when cheap, or mark the session for urgent scanner refresh. Direct
FS remains source of truth; synchronous counters are only an optimization.

This layer should cover:

- `write_file`
- `edit_file`
- `apply_patch`
- frontend workspace uploads
- agent file uploads
- archive restore writes back into DirectFS
- any internal tool that writes workspace files

### 3. Exec Before/After Comparison

`exec` can write directly through the mounted DirectFS workspace and bypass
`Store.Put`. The first version controls it with aggregate before/after checks.

Before `exec`:

1. Run guardrail command checks.
2. Load user quota state.
3. If already blocked in `block` mode, reject write-risky `exec`.
4. Scan the current session directory and upsert `workspace_fs_usage_session`.
5. Roll up user bytes and update `workspace_fs_quota_user`.
6. If the user is now over hard limit in `block` mode, reject the command.

After `exec`:

1. Scan the current session directory again, regardless of command success.
2. Upsert `workspace_fs_usage_session`.
3. Roll up user bytes.
4. Update `workspace_fs_quota_user.state`.
5. If over hard limit in `block` mode, set `state = blocked` and return a clear
   quota warning in the tool result.

This is intentionally a lightweight aggregate snapshot, not a per-file diff.
It is acceptable for the first version because it avoids expensive snapshot
bookkeeping and still blocks subsequent writes.

## Enforcement Coverage

The implementation must cover all known write-like entry points:

- tool calls: `write_file`, `edit_file`, `apply_patch`, `exec`, `host_exec`
- sandbox file writes through `executor.WriteFile`
- workspace HTTP upload endpoints
- agent file upload and zip upload endpoints
- archive restore extraction into DirectFS
- file move, rename, delete, and archive cleanup reevaluation
- plugin or future tool writes that can modify workspace files

Delete, move, archive cleanup, and restore should trigger reevaluation because
they can move a user out of or into blocked state.

Background exec needs special handling. First version should either reject
background exec in `block` mode or require an explicit lifecycle hook that
performs post-scan when the background process exits. Silent untracked
background writes would weaken the hard limit.

## Multi-Node Behavior

DirectFS is a shared mount. Multiple gateway nodes can evaluate and write at the
same time.

The first version is best-effort application-level enforcement:

- `Store.Put` checks reduce obvious over-limit writes.
- `exec` post-scan freezes future writes after overage is observed.
- concurrent writes can still race and exceed the hard limit before state is
  updated.

For stricter multi-node enforcement, a later version can add one of:

- SQL per-user reservation rows around writes
- Redis or SQL distributed locks per user
- filesystem/native quota
- staging writes with commit after quota check

These are intentionally out of scope for the first version.

## User And Admin Behavior

Admin quota update:

- setting `hard_limit_bytes = 0` disables hard limit for that user
- setting `enforcement_mode = off` clears blocking behavior
- raising hard limit should not require touching session rows
- lowering hard limit should reevaluate and may immediately block the user

User-visible behavior:

- blocked writes should return a clear error:
  `workspace quota exceeded; delete or archive files, or contact an admin`
- read, list, and download should remain available
- delete and archive cleanup should remain available so users can recover
- restore may be rejected if it would exceed hard limit, unless admin bypass is
  explicitly added

## Observability

Use `logx` for new logs.

Required events:

- guardrail deny or warn, with rule id
- `Store.Put` quota reject
- exec pre-scan and post-scan summary
- user enters or leaves blocked state
- quota admin update
- scanner-driven state refresh failures

Logs should include user id, agent id, session id, evaluated bytes, hard limit,
mode, and rule id where applicable. Avoid per-file noisy logs.

## Testing Strategy

Focused tests should cover:

1. quota row defaults keep existing soft quota behavior compatible
2. hard limit disabled allows writes
3. monitor mode records `over_hard` but allows writes
4. block mode rejects `Store.Put` when predicted usage exceeds hard limit
5. block mode rejects later writes when `state = blocked`
6. hard limit raise can clear or reevaluate blocked state without touching
   session rows
7. exec pre-scan rejects when already over limit
8. exec post-scan sets `blocked` after command-created files exceed the limit
9. delete/archive cleanup reevaluates and can unblock a user
10. guardrail blocks dangerous shell commands independently of fs quota
11. guardrail remains reusable for non-quota rules
12. multi-node race behavior is documented and does not rely on in-memory state

## Rollout

1. Add database fields with safe defaults:
   - `hard_limit_bytes = 0`
   - `enforcement_mode = off`
   - `state = ok`
2. Extend store-layer types and SQL read/write methods for the new hard-limit
   fields and state transitions.
3. Add APIs and UI display for hard limit fields, but keep mode default `off`.
4. Add guardrail framework and migrate existing hardcoded dangerous exec checks
   into it.
5. Add `Store.Put` quota guard.
6. Add exec pre/post session scan and quota state update.
7. Enable `monitor` mode for selected users or environments.
8. Enable `block` mode after logs and UI behavior are validated.

## Open Follow-Ups

1. Whether hard limit should have a global default in config.
2. Whether admin bypass is needed for restore operations.
3. Whether background exec should be disabled or lifecycle-tracked in block
   mode.
4. Whether future strict enforcement should use SQL reservations, Redis locks,
   filesystem quota, or staging writes.
