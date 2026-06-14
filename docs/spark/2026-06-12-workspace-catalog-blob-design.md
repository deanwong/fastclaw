# Workspace Catalog + Blob + Materializer Design

## Status

Draft accepted in conversation and written for implementation planning.

## Context

FastClaw currently treats workspace files as object-store paths:

- upload writes directly to `workspace.Store.Put(...)` with the user-visible filename
- list calls `workspace.Store.List(...)`
- download calls `workspace.Store.Get(...)`
- sandbox hydrate lists the scope and then fetches each object

This model has several problems:

1. It cannot support object stores that reject non-ASCII object names.
2. It couples file identity, display name, scope layout, and blob storage key.
3. It makes rename and session/project move behave like storage rewrites.
4. It keeps list and hydrate coupled to object-store prefix scans.
5. It makes multi-node failover depend on reconstructing state from blob layout rather than from a catalog.

The project has not launched yet, so this is the right time to replace the model rather than layering compatibility hacks on top of it.

## Goals

1. Make `file_id` the stable external identity for workspace files.
2. Keep runtime-visible workspace paths aligned with the logical workspace layout the agent and sandbox expect.
3. Support object stores whose keys must be ASCII-safe and opaque.
4. Preserve current project behavior:
   - project root shared files
   - per-project-chat private subdirectories
5. Support stateless nodes and sandbox failover with deterministic re-hydration.
6. Keep the design compatible with both SQLite and PostgreSQL.
7. Avoid relying on object-store `ListObjects` in hot paths.
8. Keep the design compatible with the existing single-host `local` storage mode without introducing a separate workspace model.

## Non-Goals

1. Storing blob bytes in the relational database.
2. Preserving backward compatibility with path-keyed internal storage semantics.
3. Keeping the current `/api/agents/{id}/files/{path}` API shape as the long-term model.
4. Solving full content search in this iteration.

## Decision Summary

Adopt a three-layer workspace architecture:

- `WorkspaceCatalog`: relational metadata store
- `BlobStore`: immutable blob + snapshot store
- `WorkspaceMaterializer`: deterministic hydrator for local caches and sandboxes

External file resources use `file_id` as the primary identifier.

User-visible and agent-visible paths remain logical paths. `file_id` must never leak into materialized workspace directory names.

The same model must apply to both:

- local single-host deployments
- S3-compatible multi-node deployments

Only the blob and snapshot storage backends change. The workspace semantics must not diverge by deployment mode.

## Core Concepts

### File Identity

Every workspace file has a stable `file_id`.

`file_id` survives:

- rename
- move between scopes
- content replacement

`file_id` does not encode path or scope.

### Logical Path

Each file has a current `logical_path`, which is the user-visible and runtime-visible path relative to its owning scope.

Examples:

- `report.md`
- `images/cover.png`
- `notes/today.md`

Logical paths may contain Unicode.

### Blob Identity

File content is stored in immutable blobs. Blob storage keys are opaque ASCII-safe identifiers, for example:

- `ws/blob/<blob_id>`
- `ws/blob/<sha256>`

Blob storage keys must not encode display name, scope, or logical path.

For the local backend, the same opaque key concept still applies, but the bytes live on local disk instead of object storage. The implementation may map `storage_key` onto a filesystem path under a managed blob root.

### Ownership Scope

Ownership scope stays aligned with current FastClaw behavior:

- `agent_root`
- `session`
- `project_root`
- `project_session`

The ownership scope decides where a file logically belongs.

### Materialized View

A materialized view is the exact directory tree a sandbox or local cache should see for a given runtime context.

Examples:

- loose chat session view
- project chat view
- agent-wide admin view

Materialized views are derived from catalog state and identified by a revision.

## Path Semantics

This is a hard invariant:

> For any given materialized view revision, the hydrated local directory tree must be identical across nodes and must match the logical workspace layout represented in the catalog.

`file_id` is never used in hydrated directory names.

### Loose Chat

For a loose chat session:

- session-owned files materialize to `/workspace/<logical_path>`
- sandbox cwd is `/workspace`

### Project Chat

For a project chat:

- `project_root` files materialize to `/workspace/<logical_path>`
- `project_session` files materialize to `/workspace/<session_id>/<logical_path>`
- sandbox cwd is `/workspace/<session_id>`

This preserves current semantics:

- the chat writes relative files into its own subdirectory
- project shared files remain visible at project root
- sibling session subdirectories are still visible when required

### Agent-Root/Admin View

For agent-wide browsing or admin export, a separate materialized tree may be created, but it is not the default chat cwd.

## Data Model

### Table: `workspace_files`

Represents the stable file identity and current location.

Columns:

- `id TEXT PRIMARY KEY`
- `agent_id TEXT NOT NULL`
- `scope_kind TEXT NOT NULL`
- `project_id TEXT NOT NULL DEFAULT ''`
- `session_id TEXT NOT NULL DEFAULT ''`
- `logical_path TEXT NOT NULL`
- `display_name TEXT NOT NULL`
- `current_blob_id TEXT NOT NULL`
- `created_at INTEGER/TIMESTAMP NOT NULL`
- `updated_at INTEGER/TIMESTAMP NOT NULL`
- `deleted_at INTEGER/TIMESTAMP NULL`

Notes:

- `display_name` is typically the basename users see in UI.
- `logical_path` is the full runtime path relative to scope.
- `current_blob_id` points to the current catalog blob row. Historical content versions are owned by the blob backend, for example S3 object versioning.
- `project_id` and `session_id` remain explicit columns rather than collapsing into a single scope key. This keeps the model aligned with current behavior and simplifies routing and aggregation.

### Table: `workspace_blobs`

Represents the current backend object metadata for a catalog file.

Columns:

- `id TEXT PRIMARY KEY`
- `storage_key TEXT NOT NULL`
- `size_bytes INTEGER NOT NULL`
- `content_type TEXT NOT NULL`
- `sha256 TEXT NOT NULL`
- `etag TEXT NOT NULL DEFAULT ''`
- `backend_version_id TEXT NOT NULL DEFAULT ''`
- `created_at INTEGER/TIMESTAMP NOT NULL`
- `updated_at INTEGER/TIMESTAMP NOT NULL`

Notes:

- `storage_key` preserves the path structure under the conceptual workspace root. Non-ASCII path segments are encoded into an ASCII-safe segment, while the user-facing filename remains in the catalog.
- The final object segment is the file id, so object keys remain ASCII-safe and stable across overwrites.
- Every overwrite writes the same `storage_key`. If the backend returns a version id, it is stored in `backend_version_id` and used for reads.
- The application does not maintain a separate version-history table. S3-compatible version history remains in S3.
- Blob bytes live only in object storage.
- In local mode, blob bytes live only in the managed local blob root.

### Table: `workspace_scope_heads`

Stores current revision counters.

Columns:

- `scope_kind TEXT NOT NULL`
- `agent_id TEXT NOT NULL`
- `project_id TEXT NOT NULL DEFAULT ''`
- `session_id TEXT NOT NULL DEFAULT ''`
- `revision INTEGER NOT NULL`
- `updated_at INTEGER/TIMESTAMP NOT NULL`

Primary key:

- `(scope_kind, agent_id, project_id, session_id)`

Supported scope kinds here include ownership scopes and aggregate scopes:

- `session`
- `project_root`
- `project_session`
- `agent_root`
- `project_tree`
- `agent_tree`

### Table: `workspace_scope_events`

Used for efficient delta reads.

Columns:

- `scope_kind TEXT NOT NULL`
- `agent_id TEXT NOT NULL`
- `project_id TEXT NOT NULL DEFAULT ''`
- `session_id TEXT NOT NULL DEFAULT ''`
- `revision INTEGER NOT NULL`
- `file_id TEXT NOT NULL`
- `event_type TEXT NOT NULL`
- `occurred_at INTEGER/TIMESTAMP NOT NULL`

Supported `event_type` values:

- `upsert`
- `delete`
- `rename`
- `move`

### Table: `workspace_snapshots`

Represents prebuilt materialized view bundles.

Columns:

- `view_kind TEXT NOT NULL`
- `agent_id TEXT NOT NULL`
- `project_id TEXT NOT NULL DEFAULT ''`
- `session_id TEXT NOT NULL DEFAULT ''`
- `revision INTEGER NOT NULL`
- `storage_key TEXT NOT NULL`
- `size_bytes INTEGER NOT NULL`
- `created_at INTEGER/TIMESTAMP NOT NULL`

Primary key:

- `(view_kind, agent_id, project_id, session_id, revision)`

## Indexing Strategy

The design must work on SQLite and PostgreSQL without relying on database-specific index features.

Recommended indexes:

### `workspace_files`

- unique composite index on `(agent_id, project_id, session_id, logical_path, deleted_at)`
- index on `(agent_id, project_id, session_id, updated_at)`
- index on `(agent_id, project_id, session_id, logical_path)`

### `workspace_blobs`

- index on `(sha256)`

### `workspace_scope_events`

- index on `(scope_kind, agent_id, project_id, session_id, revision)`

### `workspace_snapshots`

- index on `(view_kind, agent_id, project_id, session_id, revision)`

Notes:

- No PostgreSQL-only partial indexes are required.
- No PostgreSQL-only notification or JSON indexing features are required.
- SQLite and PostgreSQL implementations should behave the same semantically.

## API Shape

### List Files

- `GET /api/agents/{agentId}/files?sessionId=...`
- `GET /api/agents/{agentId}/files?projectId=...`

Response:

- `headRevision`
- `files[]`
  - `id`
  - `logicalPath`
  - `displayName`
  - `scopeKind`
  - `size`
  - `contentType`
  - `updatedAt`

### Head Revision

- `GET /api/agents/{agentId}/files/head?...`

Returns:

- `viewKind`
- `revision`

### Delta

- `GET /api/agents/{agentId}/files/delta?...&since=<revision>`

Returns:

- `fromRevision`
- `toRevision`
- `events[]`

Each event includes:

- `fileId`
- `eventType`
- file metadata for the new state when applicable

### Download / Preview

- `GET /api/agents/{agentId}/files/{fileId}`

Server resolves `file_id` to the current blob row, then streams `storage_key` at the recorded backend version id when the backend supports versioned reads.

### Upload

- `POST /api/agents/{agentId}/files`

Request includes:

- scope context (`sessionId` or `projectId`)
- `logicalPath`
- content bytes

Response returns the canonical file record including `file_id`.

### Rename / Move

- `PATCH /api/agents/{agentId}/files/{fileId}`

Supported mutations:

- rename within current scope by changing `logicalPath`
- move between scopes by changing `project_id/session_id/scope_kind`

This updates catalog state and revisions. It does not rewrite blob keys.

### Delete

- `DELETE /api/agents/{agentId}/files/{fileId}`

This performs a soft delete by setting `deleted_at` and emitting revision events.

## `/workspace/...` Resolution

The model and chat markdown may continue to refer to files as `/workspace/<path>`.

This remains a logical path reference, not a resource identifier.

Server-side resolution rules:

### Loose Chat

`/workspace/foo.png` resolves against the current `session` scope using `logical_path=foo.png`.

### Project Chat

Resolution order:

1. current `project_session` scope at `logical_path=foo.png`
2. fallback to current `project_root` scope at `logical_path=foo.png`

This preserves existing user expectations while moving all stable identity to `file_id`.

## Backend Compatibility

The design must support at least two blob/snapshot backends behind the same interfaces:

- `LocalBlobStore`
- `S3BlobStore`

### Local Backend

Local mode is not a special-case legacy path. It must implement the same architecture:

- catalog in SQLite
- blobs on local disk
- snapshots on local disk
- materialized workspace trees on local disk

Suggested filesystem layout under `FASTCLAW_HOME`:

- `<agent-or-owner>/<scope-path>/<logical-dir>/<file-id>`
- `workspace-snapshots/<view>/<scope>/<revision>.tar.zst`
- `workspace-materialized/<view>/<scope>/<revision>/...`

The exact filenames may differ, but the key properties must hold:

1. blob storage object keys preserve the workspace-relative scope/path hierarchy where possible
2. snapshot storage is separate from live materialized trees
3. materialized workspace trees are disposable caches
4. runtime-visible workspace paths are generated from catalog state, not reused as blob storage layout

### S3-Compatible Backend

S3-compatible mode uses the same catalog and materializer logic, but stores:

- blobs at stable object keys, overwritten in place so S3-compatible object versioning owns content history
- snapshots as immutable objects

It must not use object-store prefix layout as the source of truth for runtime file semantics. Catalog remains authoritative for display names, logical paths, and the current backend version id.

## Revision Model

### Ownership Heads

Each ownership scope has its own head revision:

- `session`
- `project_root`
- `project_session`
- `agent_root`

### Aggregate Heads

Two aggregate heads are also maintained:

- `project_tree`
- `agent_tree`

On mutation:

- the directly affected ownership head increments
- all relevant aggregate heads increment

Examples:

- loose chat write
  - increment `session`
  - increment `agent_tree`
- project root write
  - increment `project_root`
  - increment `project_tree`
  - increment `agent_tree`
- project session write
  - increment `project_session`
  - increment `project_tree`
  - increment `agent_tree`

## Delta Strategy

Hot paths should not do full catalog listings on every interaction.

Expected usage:

- UI reads `head`
- if unchanged, it skips reload
- if changed, it fetches `delta`
- full `list` is used only for first load, explicit refresh, or cache miss

This replaces the current pre-turn/post-turn full listing behavior.

## Snapshot Strategy

Snapshots are built for materialized views, not for raw ownership rows.

Recommended view kinds:

- `session_view`
- `project_tree_view`
- optional `agent_tree_view`

Snapshot contents must already reflect the final hydrated directory layout.

For a project chat snapshot:

- `project_root` files are packed as `workspace/<logical_path>`
- `project_session` files are packed as `workspace/<session_id>/<logical_path>`

This guarantees deterministic hydrate behavior across nodes and sandbox backends.

### Snapshot Build Timing

Snapshot generation is asynchronous.

Write transactions do not wait for snapshot construction. They only:

1. write catalog state
2. bump revisions
3. append scope events
4. enqueue snapshot rebuild work

For local mode, snapshots may be stored as local compressed archives rather than object-store objects. This does not change the revision or hydrate contract.

## Materializer

`WorkspaceMaterializer` is responsible for:

1. resolving a requested runtime view
2. materializing the exact directory tree for a given revision
3. caching it on node-local storage
4. hydrating local Docker mounts or remote sandboxes from the cached tree or snapshot

This component must be the single path-construction authority for both local and remote backends. No caller should synthesize workspace directory layout on its own.

### Node-Local Cache Key

Cache key:

- `(view_kind, agent_id, project_id, session_id, revision)`

For any given key, the output tree must be deterministic.

In single-host local mode, this cache may also serve as the long-lived workspace directory mounted into Docker sandboxes, but it still remains a materialized view derived from catalog state rather than a separate source of truth.

### Hydrate Order

When a node needs a view:

1. fetch current head revision
2. check local materialized cache
3. if missing:
   - prefer snapshot download and extract
   - fallback to catalog enumeration + blob fetch
4. register local cache as serving that revision

## Sandbox Integration

The current `hydrated bool` model in sandbox lifecycle is insufficient.

Sandbox state must track:

- `view_kind`
- `revision`

On reuse:

- if revision matches, reuse sandbox/cache
- if revision differs, re-materialize and rehydrate

### Docker

Docker should bind-mount the materialized local directory for the requested view.

For project chats:

- mount the project tree materialized root
- set cwd to `/workspace/<session_id>`

This rule applies in both local and multi-node deployments. Docker should not retain a separate legacy local-workspace layout once this design is implemented.

### E2B / Boxlite

Remote sandboxes should receive the same materialized layout as Docker.

That means:

- project chat hydrate must populate `/workspace/<session_id>` and project-root shared files exactly as Docker sees them
- backend-specific cwd behavior must be aligned with Docker semantics

This removes backend drift in relative-path behavior.

## Media and Attachment Semantics

Current runtime features rely on stable materialized paths:

- markdown image/link references to `/workspace/...`
- agent attachments
- workspace file reads in channel adapters
- sandbox exec output files

Therefore:

- runtime path semantics stay logical-path-based
- server resolution maps those logical paths to the current `file_id`
- file download and preview APIs use `file_id`

## Performance Evaluation

The design deliberately keeps PostgreSQL and SQLite responsible only for metadata.

Relational DB hot reads are:

- scope head lookup
- list page lookup
- delta event lookup
- file lookup by `file_id` or logical path within scope

These are all indexed, small-row metadata queries and are suitable for SQLite and PostgreSQL.

The main performance risks are not “metadata in DB”, but:

1. full list on every turn
2. no delta/event stream
3. no snapshots for failover/hydrate
4. large unpaginated project listings

### Required Mitigations

1. revision + delta flow
2. paginated full list
3. async snapshot generation
4. node-local materialized cache

### Optional Later Enhancements

These are explicitly optional, not part of core correctness:

1. in-memory head/list cache with short TTL
2. application-level cache invalidation bus
3. background snapshot worker pool tuning
4. content dedup by blob hash

### Local-Mode Performance Notes

Local mode should generally perform better than remote object-store mode because:

- blob reads are local disk reads
- snapshot reads are local disk reads
- Docker bind-mounts can reuse local materialized trees directly

However, local mode must still use the same revision and materialization protocol so behavior remains identical across deployment types.

## SQLite Compatibility

The implementation must remain fully functional on SQLite.

Constraints:

1. Do not rely on PostgreSQL-only partial indexes.
2. Do not require PostgreSQL-only notifications.
3. Do not require PostgreSQL-only JSON querying.
4. Use standard composite indexes and application-managed async work.

This fits the current project direction, which already treats SQLite as a supported default runtime.

The local blob/snapshot backend should also be implemented without database-specific assumptions. SQLite + local disk must remain a first-class supported combination.

## Migration and Rollout

Because the product has not launched, this should be treated as a clean replacement rather than an incremental compatibility layer.

Recommended implementation order:

1. add schema and repository layer
2. implement blob store abstraction
3. implement catalog-based file APIs
4. switch frontend and markdown/download paths to `file_id`
5. implement materializer + revision-aware sandbox hydrate
6. implement snapshots
7. remove old object-store-path hot paths

When replacing the current local workspace implementation, do not preserve a second path-based storage model in parallel. Migrate local deployments onto the same catalog + blob + materializer architecture used by S3-backed deployments.

## Risks

### Risk: Materialized path drift

If materialized paths diverge from catalog semantics, tools and skill/runtime behaviors will fail.

Mitigation:

- treat path determinism as a hard invariant
- test Docker and remote sandboxes against the same expected workspace tree

### Risk: Revision fanout errors

If aggregate head updates are inconsistent, caches will go stale.

Mitigation:

- centralize revision bump logic in catalog mutation layer
- test revision transitions for each mutation type

### Risk: Snapshot lag

Snapshots may trail the latest revision temporarily.

Mitigation:

- fallback path from snapshot miss to catalog + blob fetch
- snapshot is an optimization, not the only source

### Risk: Over-scanning on first implementation

If UI and hydrate keep doing full listings, PG pressure will be higher than necessary.

Mitigation:

- implement head + delta in the first pass
- treat full list as cold-start/refresh path only

## Testing Requirements

Minimum test coverage should include:

1. logical path resolution in loose and project chats
2. rename preserving `file_id`
3. move preserving `file_id`
4. deterministic materialized tree generation for each view kind
5. Docker vs E2B vs Boxlite path parity for project chats
6. revision bump correctness
7. delta event correctness
8. snapshot fallback behavior
9. SQLite and PostgreSQL migration and query parity

## Final Recommendation

Implement the workspace layer as:

- `file_id`-first externally
- logical-path-first at runtime
- catalog-first for metadata
- blob-first for content storage
- revision/snapshot-first for failover and hydrate

Do not keep path-keyed object storage as the primary model.
Do not make `file_id` part of materialized workspace directory names.
Do not depend on PostgreSQL-only capabilities for correctness.
