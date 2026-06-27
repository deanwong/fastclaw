# DirectFS Session Archive Design

Author: wwj

## Status

Design proposal. This document updates the workspace direction to
DirectFS-first and adds an asynchronous session archive path for inactive
workspaces.

## Context

The current workspace strategy has already moved toward DirectFS as the
authoritative storage model for runtime files. The catalog-backed workspace
store remains available for compatibility, but it should be treated as a
deprecated fallback rather than the primary direction.

The missing piece is session lifecycle management for inactive workspaces.
Today, session workspaces remain on DirectFS indefinitely unless manually
removed. That keeps the runtime path simple, but it can leave cold sessions on
disk long after they are no longer active.

This design adds an explicit archive lifecycle:

- detect inactive sessions based on `last_active_at`
- archive the full session workspace as one tar.gz object in S3
- remove the DirectFS session directory after a successful upload
- transparently restore archived sessions on access before normal handling

The archive path is intended for session workspaces only. It does not change
project, agent, user, or skill storage rules.

## Goals

1. Keep DirectFS as the preferred storage direction for runtime workspaces.
2. Mark catalog-backed workspace storage as deprecated in the design and
   operational guidance.
3. Add an asynchronous archive manager for inactive sessions.
4. Store archived sessions in S3 as whole-session tar.gz objects.
5. Delete the DirectFS session directory only after archive upload succeeds.
6. Restore archived sessions on access before the normal session handling
   path continues.
7. Keep archiving fully disabled behind a global switch.
8. Keep the design backend-neutral enough that the session archive metadata
   lives in SQL even when workspace bytes live in DirectFS.

## Non-Goals

1. Reintroducing catalog-backed workspace metadata as the primary runtime path.
2. Archiving individual files instead of the full session directory.
3. Changing agent, user, auth, channel, or config storage models.
4. Adding per-session partial restore or selective file restore.
5. Migrating historical catalog workspace data into the new archive path.

## Direction

The long-term system direction is:

- DirectFS-first for workspace files
- catalog-backed workspace storage marked deprecated
- session archive lifecycle handled as a separate concern

The archive feature is an operational lifecycle layer, not a replacement for
DirectFS. It exists to reduce steady-state DirectFS footprint for inactive
sessions while keeping the active path filesystem-native.

## High-Level Architecture

### Workspace Direction

DirectFS remains the authoritative store for active session files:

- `FASTCLAW_WORKSPACE_STORE_ROOT/.../sessions/<session_id>/...`
- sandbox and UI reads use DirectFS paths directly
- no catalog workspace rows are required for DirectFS workspace bytes

Catalog-backed workspace storage remains supported for compatibility, but the
design should describe it as deprecated.

### Session Archive Layer

Introduce a new `session_archive` table keyed by
`(user_id, agent_id, session_id)`.

This table holds archive lifecycle state, not the workspace bytes themselves.
Suggested fields:

- `session_id`
- `agent_id`
- `user_id`
- `archive_status` (`pending`, `archiving`, `archived`, `restoring`, `failed`)
- `archive_key`
- `archive_bucket`
- `archive_size_bytes`
- `archive_sha256`
- `last_active_at`
- `archived_at`
- `restored_at`
- `error_message`
- `updated_at`

The session table itself only needs the minimum required fields to indicate
whether a session is archived and to support routing. The archive table owns
the operational state.

### ArchiveManager

Add an asynchronous archive manager with two responsibilities:

1. scan for sessions whose `last_active_at` is older than the configured
   threshold
2. archive and clean up those sessions when archiving is enabled

The manager should archive the whole session directory as one tar.gz, upload
it to S3, and only then remove the DirectFS directory.

## Configuration

Add a global archive switch and threshold configuration:

```text
FASTCLAW_SESSION_ARCHIVE_ENABLED=false
FASTCLAW_SESSION_ARCHIVE_IDLE_DAYS=7
```

Rules:

- if the switch is `false`, archiving and restore behavior are fully disabled
- when disabled, no automatic archive jobs run
- when disabled, manual archive / restore actions are also rejected
- the idle threshold is configurable and defaults to 7 days

The global switch is intentionally coarse. It avoids a split-brain mode where
some code paths archive and others do not.

## Archive Storage Layout

Archived session objects are stored in S3 using encoded path segments:

```text
<workspace-root>/<encoded_user_id>/<encoded_agent_id>/sessions/<encoded_session_id>.tar.gz
```

This object contains the entire session workspace directory, not individual
files.

The encoded form is intentional because API callers can provide arbitrary
session keys, including `/`, non-ASCII text, or other characters that are unsafe
as literal object-key path segments.

The tar should preserve relative paths within the session scope so restore can
recreate the exact directory tree.

## Archive Flow

### Automatic Archive

1. ArchiveManager selects sessions where:
   - archiving is enabled
   - `last_active_at < now - idle_days`
   - `archive_status` is not already archived or archiving
2. Mark the row as `archiving`
3. Pack the whole session directory into a tar.gz
4. Upload the object to S3
5. Update `session_archive` to `archived`
6. Delete the DirectFS session directory
7. Mark the row as `archived_at = now`

### Manual Archive

Manual archive uses the same flow and state machine, but is triggered by a
user or admin action rather than the periodic scanner.

### Restore On Access

When a user opens a session:

1. read session metadata
2. consult `session_archive`
3. if archived, download the tar.gz from S3
4. extract it back into the DirectFS session directory
5. allow existing files to be overwritten during extraction
6. mark the session as restored
7. continue through the normal session handling logic

If the archive feature is disabled, restore is not attempted.

## Error Handling

- archive upload failure must not delete the DirectFS session directory
- restore failure must fail closed and keep the session marked archived
- a partially restored directory must not be treated as active
- archive state transitions should be idempotent so retries are safe

State machine guidance:

- `pending -> archiving -> archived`
- `archived -> restoring -> active`
- `archiving` and `restoring` should be retryable if interrupted
- `failed` should record the last error and allow manual retry

## Compatibility Notes

1. DirectFS is the preferred runtime path.
2. Catalog-backed workspace storage should be documented as deprecated.
3. The archive layer must not reintroduce catalog dependency for workspace
   bytes.
4. Session archive metadata is stored in SQL because it is lifecycle state,
   not runtime file data.

## Testing Strategy

Add focused tests for:

1. archive eligibility based on `last_active_at`
2. disabled global switch short-circuiting automatic and manual archive paths
3. archive upload producing a single tar.gz object
4. DirectFS cleanup after successful archive upload
5. restore downloading and extracting archived session data
6. restore overwriting existing files in the target session directory
7. failure rollback when upload fails before cleanup
8. idempotent re-run of archive / restore transitions

## Rollout Plan

1. Add `session_archive` schema and archive state transitions.
2. Add ArchiveManager and S3 tar.gz packing/extraction helpers.
3. Add restore-on-access gating to session open paths.
4. Keep the global switch off by default during rollout.
5. Enable gradually after validating archive/restore correctness.

## Open Questions

1. Whether manual archive / restore should be exposed in admin UI immediately
   or only via backend/API initially.
2. Whether the archive object should include a small manifest sidecar in
   addition to tar.gz, or whether SQL metadata is sufficient.
3. Whether the DirectFS restore path should refuse restore when the target
   directory already has unrelated files, or always overwrite on best effort.
