# DirectFS Workspace Store Design

Author: wwj

## Status

Phase 1 abstraction is implemented. Phase 2 DirectFS backend is implemented in
code with focused unit coverage; broader end-to-end deployment validation is
still required before treating `directfs` as production default.

Implemented Phase 2 scope:

- `DirectFSStore` implements `workspace.Store` and `WorkspaceBackend`.
- `FASTCLAW_WORKSPACE_STORE_TYPE=directfs` is wired through
  `NewRuntimeFromConfig`.
- DirectFS mode does not construct `FileService`, `BlobStore`,
  `Materializer`, or the snapshot worker.
- DirectFS metadata and bytes live under `FASTCLAW_WORKSPACE_STORE_ROOT`.
- DirectFS tests assert that workspace catalog tables stay empty for DirectFS
  file writes.
- Docker runtime accepts `RuntimeViewDirect`, bind-mounts the authoritative
  DirectFS tree, skips materialized reconciliation, and does not delete
  authoritative DirectFS files through workspace-runtime cleanup.

Still requiring end-to-end validation:

- full setup UI upload/download paths against a deployed DirectFS root
- skill install/upload/publish/hydrate/delete flows against DirectFS
- remote sandbox bundle/sync behavior against DirectFS
- real Docker exec smoke with a mounted shared filesystem

## Context

FastClaw currently persists workspace file metadata through the catalog-backed
workspace model:

- `workspace.Store` is implemented by `CatalogBackedStore`.
- `CatalogBackedStore` delegates file semantics to `FileService`.
- `FileService` stores workspace metadata in SQL tables such as
  `workspace_files`, `workspace_blobs`, `workspace_scope_heads`,
  `workspace_scope_events`, and `workspace_snapshots`.
- File bytes live behind `BlobStore`, which can be local disk or
  S3-compatible object storage.
- Skills use the same `workspace.Store` surface for shared published bundles
  and drafts.

This model is correct for object storage, but it duplicates work when the
deployment already has an authoritative shared filesystem. A mounted
POSIX-like filesystem already provides directory, stat, rename, and delete
semantics, and may itself be backed by JuiceFS, NFS, EFS, local disk, or
another deployment choice. In that mode, FastClaw should let the filesystem own
workspace file metadata directly instead of persisting workspace file state in
the SQL catalog.

This design intentionally keeps the existing catalog backend. It adds a second
direct workspace backend and a shared abstraction layer so the runtime can
switch between:

- `CatalogBackedStore`: SQL catalog metadata + blob bytes
- `DirectFSStore`: directory tree as the authoritative metadata and byte
  store

## Goals

1. Add a workspace storage mode that bypasses workspace catalog tables entirely.
2. Preserve the existing `workspace.Store` behavioral contract for tools,
   attachments, skills, UI file reads, and sandbox hydration.
3. Make `CatalogBackedStore` and `DirectFSStore` runtime-selectable through
   bootstrap config.
4. Keep DirectFS workspace file metadata in the filesystem, not in SQL catalog
   tables.
5. Keep skill install, upload, publish, hydrate, and delete working through the
   same store interface.
6. Preserve tenant and owner isolation across agent, user, global skill, project,
   and session scopes.
7. Keep sandbox runtime workspace resolution compatible with both backends
   without forcing every backend to build a materialized copy.
8. Avoid migration planning in this design.

## Non-Goals

1. Removing the existing catalog-backed workspace implementation.
2. Migrating historical catalog-managed workspace files into DirectFS.
3. Changing agent/session/user/config database storage.
4. Replacing filesystem deployment, mount, CSI, or operations tooling. FastClaw
   expects a mounted POSIX-like filesystem path. JuiceFS is only one supported
   deployment option behind that path.
5. Adding signed URL support for DirectFS in the first iteration.
6. Preserving catalog-specific soft-delete history in DirectFS mode.
7. Reworking E2B or Boxlite remote sandbox storage semantics beyond consuming
   the shared `RuntimeView` abstraction.

## Decision Summary

Implement the work in two phases.

Phase 1 introduces a backend-neutral workspace runtime abstraction. The goal is
not to implement DirectFS yet, but to make the current catalog backend obey an
explicit contract that a second backend can also satisfy.

Phase 2 implements `DirectFSStore` as a direct filesystem-backed
`WorkspaceBackend` and wires it into the new abstraction.

The key rule is:

> `workspace.Store` remains the business boundary. Catalog and DirectFS are
> interchangeable implementations behind that boundary.

DirectFS has one hard invariant:

- The filesystem tree under `FASTCLAW_WORKSPACE_STORE_ROOT` is the only
  workspace source of truth in `directfs` mode.
- DirectFS must not read, write, reconcile, hydrate, diff, or decide runtime
  workspace state from any SQL table whose name starts with `workspace_`.
- Existing `workspace_*` tables may remain in the database for catalog mode,
  but DirectFS mode ignores them.
- DirectFS must not create or manage a separate workspace-runtime cache tree
  for Docker, and must not participate in the catalog workspace-runtime GC
  strategy. The authoritative filesystem tree is the runtime tree for local
  Docker execution.
- DirectFS may still use non-workspace database tables for agents, users,
  sessions, auth, config, and other non-file domain state.

## Configuration

Add a workspace store selector separate from the existing object-store selector:

```text
FASTCLAW_WORKSPACE_STORE_TYPE=directfs
FASTCLAW_WORKSPACE_STORE_ROOT=/mnt/directfs/fastclaw/workspace
```

Allowed values:

- `directfs`: direct directory tree backend, default
- `catalog`: deprecated compatibility behavior, using SQL catalog metadata and
  `BlobStore`

`FASTCLAW_OBJECT_STORE_*` remains catalog-backend configuration only. In
`directfs` mode, workspace files and skill bundles do not use
`BlobStore`.

If `FASTCLAW_WORKSPACE_STORE_ROOT` is unset in DirectFS mode, FastClaw uses
`$FASTCLAW_HOME/workspace-store`. A configured root must point to an existing
writable filesystem path or to a parent directory FastClaw can create.

## Phase 1: Workspace Runtime Abstraction

### Objective

Make the existing storage layer explicitly pluggable while preserving current
runtime behavior. This phase should be reviewable independently and should not
change the default storage behavior.

### New Runtime Interfaces

Introduce a backend-neutral storage interface in `internal/workspace`.
Materialization becomes one possible backend strategy, not a required layer for
every backend:

```go
type RuntimeViewMode string

const (
	RuntimeViewMaterialized RuntimeViewMode = "materialized"
	RuntimeViewDirect       RuntimeViewMode = "direct"
)

type RuntimeView struct {
	View      ViewRef
	Root      string
	Workdir   string
	Revision  int64
	Watermark time.Time
	Mode      RuntimeViewMode
}

type WorkspaceBackend interface {
	Store

	RuntimeView(ctx context.Context, view ViewRef) (RuntimeView, error)
	CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (ViewRevision, error)
	BackendName() string
	Close() error
}
```

`workspace.Store` remains the durable file API:

```go
type Store interface {
	Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error
	Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error)
	Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*ObjectInfo, error)
	List(ctx context.Context, agentID, projectID, sessionID string) ([]ObjectInfo, error)
	Delete(ctx context.Context, agentID, projectID, sessionID, path string) error
	Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error
	SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error)
}
```

Refactor `WorkspaceRuntime` so it no longer assumes catalog internals:

```go
type WorkspaceRuntime struct {
	Backend WorkspaceBackend
	Store   Store
	Files   *FileService
}
```

`Files` is retained only for code that still needs catalog-specific direct
access. New generic runtime paths must use `Backend.RuntimeView` and `Store`.

#### Interface Boundary Note

The phase 1 `WorkspaceBackend` embeds `Store` as a compatibility-preserving
shortcut, not as the final clean boundary. This means `WorkspaceRuntime` has
two ways to reach file operations:

- `WorkspaceRuntime.Store`
- `WorkspaceRuntime.Backend` because `WorkspaceBackend` embeds `Store`

Callers should still use the smallest interface they need:

- ordinary workspace file operations should use `Store`
- sandbox/runtime code that needs filesystem views should use `Backend`

The cleaner long-term shape is to split the interfaces:

```go
type WorkspaceRuntimeBackend interface {
	RuntimeView(ctx context.Context, view ViewRef) (RuntimeView, error)
	CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (ViewRevision, error)
	BackendName() string
	Close() error
}

type WorkspaceRuntime struct {
	Store   Store
	Backend WorkspaceRuntimeBackend
}
```

Phase 1 deliberately does not make this split because it would force a wider
call-site migration while the first goal is to remove direct dependencies on
catalog internals. Keeping `Backend` as `Store + runtime capabilities` lets
`CatalogBackedStore` and the future DirectFS implementation share one contract
for the initial switch. After DirectFS is implemented and the real call-site
boundaries are validated, a follow-up refactor can move to the split
`Store`/`WorkspaceRuntimeBackend` shape without changing storage semantics.

The distinction between the two runtime modes is important:

- `RuntimeViewMaterialized`: the returned root is a derived cache. This is how
  the catalog backend works because SQL catalog rows and blob objects must be
  projected into a directory tree.
- `RuntimeViewDirect`: the returned root is the backend's authoritative
  filesystem tree. This is how DirectFS works. There is no workspace snapshot
  table, no workspace head table, no separate materialized copy, and no
  workspace-runtime GC ownership for this view.

### Runtime Factory

Add a single gateway-facing constructor:

```go
func NewRuntimeFromConfig(
	ctx context.Context,
	st store.Store,
	cfg config.WorkspaceStoreCfg,
	objectStoreCfg config.ObjectStoreCfg,
	homeDir string,
) (*WorkspaceRuntime, error)
```

Factory behavior:

- `catalog`: construct `CatalogStorageBackend` with `BlobStore`, `FileService`,
  SQL revision heads, and the current catalog materializer.
- `directfs`: construct `DirectFSStorageBackend` in phase 2. Its
  `RuntimeView` returns direct filesystem paths.

During phase 1, only `catalog` needs to be implemented. Unknown values should
fail startup with a clear error.

### Contract Tests

Create backend-neutral store contract tests that both implementations must pass.
These tests should exercise behavior through `workspace.Store`, not through
catalog internals.

Required cases:

1. Put, get, stat, list, overwrite, and delete a session file.
2. Project root list returns project-root files.
3. Project session list returns project-root files and the session subdirectory
   shape expected by current tools.
4. `Get` path resolution preserves existing project-session fallback behavior:
   project-session file first, then project-root file.
5. Agent-tree list includes root, session, project root, and project-session
   paths with the same legacy path shape as today.
6. `Move` refuses to overwrite a non-empty destination and returns
   `ErrMoveDestinationExists`.
7. Skill bundle paths under `skill-bundles/` and draft paths under
   `skill-drafts/` round-trip through `Put/List/Get/Delete`.
8. Dangerous relative paths, absolute paths, and path traversal attempts are
   rejected consistently.

These tests define the common semantics. Catalog-specific tests can remain, but
callers outside the catalog implementation should not depend on SQL rows.

### Existing Catalog Backend Alignment

Phase 1 should keep `CatalogBackedStore` behavior intact while making the shared
semantics visible:

- Keep current path normalization behavior.
- Keep existing logical path compatibility helpers.
- Keep catalog revision semantics.
- Keep the existing snapshot worker and materializer.
- Ensure Docker runtime uses `WorkspaceBackend.RuntimeView`, not concrete
  `*Materializer` or catalog-only fields.

### Call Sites to Keep Backend-Neutral

The following call paths must continue to depend only on `workspace.Store` or
the new generic runtime interfaces:

- attachment persistence in `internal/agent/attachments.go`
- file tool read/write/edit/list/delete/apply-patch paths
- `workspace_sync.go`
- skill bundle publish, hydrate, mirror, draft publish, and delete
- setup handlers that download workspace files
- agent/session project move paths
- Docker runtime view/reconcile
- E2B and Boxlite hydration paths

Any direct `rt.Files` usage outside catalog tests should be treated as a
compatibility gap unless there is a catalog-specific reason to keep it.

### File Operation Coverage

Phase 1 must account for every current file operation route, not just direct
workspace UI reads.

| Entry point | Current route | Store dependency |
| --- | --- | --- |
| `read_file` workspace path | `workspaceStore.Get`, fallback to sandbox in sandbox mode when store read misses | `Get` |
| `write_file` workspace path | `workspaceStore.Put` before sandbox fallback for workspace-routed paths | `Put` |
| `edit_file` workspace path | `workspaceStore.Get` then `workspaceStore.Put`; fallback to sandbox RMW in sandbox mode on store miss | `Get`, `Put` |
| `list_dir` workspace path | `workspaceStore.List` filtered into directory-shaped output; fallback to sandbox list on store error in sandbox mode | `List` |
| `apply_patch` workspace add/update/delete | backend helpers route workspace files to store even when sandbox exists | `Get`, `Put`, `Delete` |
| host/no-sandbox `exec` | command runs in materialized working dir, then syncs files back | `Put` through `syncWorkingDirToWorkspaceStore` |
| background shell polling/kill | shell working dir is synced back on poll, exit, and kill | `Put` through `syncWorkingDirToWorkspaceStore` |
| attachment upload | durable store write succeeds before local/sandbox visibility copies | `Put`, rollback via `Delete` |
| workspace file download handler | decodes aggregate path and reads through store | `Get` |
| project move | moves a session workspace between project scopes | `Move` |

System identity files are intentionally outside this workspace abstraction and
remain handled by `systemFileStore`. Host filesystem routes remain host
filesystem routes. The pluggable workspace backend only owns paths that
`Registry.isWorkspacePath` classifies as workspace artifacts.

### Sandbox I/O Coverage

Sandbox-visible files currently reach the durable workspace through several
paths. Both catalog and DirectFS modes must preserve these semantics:

1. Initial sandbox hydrate reads the durable workspace and copies it into the
   live sandbox when the executor is not self-hydrating.
2. Docker asks the backend for `RuntimeView`. Catalog mode receives a
   materialized cache root. DirectFS mode receives the authoritative
   directory for that view.
3. E2B and Boxlite cannot mount DirectFS directly. They must bundle files from
   the backend runtime view into the remote sandbox.
4. `lazyExecutor.WriteFile` mirrors `/workspace/...` writes back to
   `workspace.Store.Put`.
5. `lazyExecutor.Exec` snapshots the sandbox after execution and syncs changed
   files back with `Put`; when deletion is safe, it uses `Delete`.
6. Idle eviction and shutdown call the same snapshot sync path before releasing
   the sandbox.
7. Host/no-sandbox exec and background shell sessions sync their working
   directory back through `syncWorkingDirToWorkspaceStore`.

For `directfs`, a Docker sandbox may write directly into the authoritative
DirectFS runtime view. In that mode, post-write and post-exec sync must be
idempotent and may be skipped for direct-mounted paths. For remote sandboxes and
host/no-sandbox execution, the authoritative write still goes through
`workspace.Store`.

### Skill Operation Coverage

The skill system has four distinct entry paths that must remain backend-neutral:

| Entry point | Local staging behavior | Store behavior |
| --- | --- | --- |
| Admin/API registry install (`POST /api/skills/install`) | install into target skill dir, commit staged swap | `PublishSkillBundle` writes archive + manifest |
| Admin/API zip upload (`POST /api/skills/upload`) | validate/extract zip, commit staged swap | `PublishSkillBundle` writes archive + manifest |
| Chat tool `install_skill` | install into user or agent skill dir | `PublishSkillBundle` writes archive + manifest |
| Chat `skills/<name>/...` file edits | write editable local draft | `WriteSkillDraftFile` persists draft file and manifest |
| Chat tool `publish_skill` | copy active draft to published local skill dir | `PublishSkillDraft`, then `PublishSkillBundle`, then draft cleanup |
| Skill hydration/reload | hydrate published bundles back to pod-local skill dirs | `List`, `Get`; stale local skills pruned from remote view |
| Skill delete | delete published bundle and active draft | `List`, `Delete` |

These flows already use `workspace.Store`, so phase 1 should lock the contract
down with tests rather than introduce a separate skill storage abstraction.
Phase 2 must ensure every path above lands under the DirectFS owner root and
does not write workspace catalog rows.

### Phase 1 Exit Criteria

1. Default `catalog` mode behaves the same as before.
2. `WorkspaceRuntime` no longer forces all runtime users through
   catalog-specific materializer types.
3. Store contract tests pass for `CatalogBackedStore`.
4. File tool contract tests cover read, write, edit, list, apply-patch add,
   apply-patch update, and apply-patch delete through `workspace.Store`.
5. Sandbox sync tests cover initial hydrate, post-write mirror, post-exec
   snapshot sync, safe delete, and host/no-sandbox working-dir sync.
6. Skill operations still pass using the current catalog backend, including API
   install, API upload, chat install, draft write, publish, hydrate, and delete.
7. Docker runtime tests pass through the generic `RuntimeView` interface.
8. No DirectFS implementation is required in this phase.

### Phase 1 Implementation Plan

Phase 1 was implemented as compatibility-preserving refactors. The original
phase-1 plan kept the startup default on `catalog`; the current product
direction is DirectFS-first, so an unset `FASTCLAW_WORKSPACE_STORE_TYPE` now
selects `directfs` while explicit `catalog` remains available for deprecated
compatibility.

#### Step 1: Capture Current Coupling

Create a short implementation checklist before editing code. It should list
every current dependency on catalog-only concepts:

- `WorkspaceRuntime.Files`
- `WorkspaceRuntime.Materializer`
- `workspace.MaterializedStore`
- `CatalogBackedStore.MaterializeScope`
- Docker runtime calls to `m.ws.Materializer.Materialize`
- tests that manually construct `FileService`, `Materializer`, and
  `CatalogBackedStore`
- comments and logs that use `catalog` when they mean durable workspace state

This is the refactor comparison baseline. The goal is not to remove catalog
internals from the catalog backend; the goal is to stop generic runtime users
from requiring them.

#### Step 2: Add Backend-Neutral Runtime Types

Add the backend-neutral runtime types in `internal/workspace`, preferably in a
small new file such as `runtime_view.go`:

- `RuntimeViewMode`
- `RuntimeView`
- `WorkspaceBackend`
- helper methods for `RuntimeView` path joining and workdir interpretation if
  that reduces duplication in sandbox code

Keep the existing `Store` interface stable. Do not force file tools, skills,
attachments, or setup handlers to change their durable file API.

#### Step 3: Adapt Catalog as a WorkspaceBackend

Extend the existing catalog-backed implementation rather than introducing a
parallel catalog type too early:

- `CatalogBackedStore` implements `WorkspaceBackend`.
- `RuntimeView(ctx, view)` calls the existing `Materializer.Materialize`.
- `RuntimeView` returns `Mode=RuntimeViewMaterialized`.
- `RuntimeView.Root` is the materialized root returned by the materializer.
- `RuntimeView.Workdir` is `""` for agent/session/project root views and
  `<sessionID>` for project chat views.
- `CurrentViewRevision` continues to delegate to `FileService`.
- `BackendName()` returns `catalog`.
- `Close()` closes the snapshot worker through the runtime wrapper, not through
  call sites.

`WorkspaceRuntime` should become:

```go
type WorkspaceRuntime struct {
	Backend WorkspaceBackend
	Store   Store
	Files   *FileService
}
```

`Files` remains available only for catalog-specific tests and transitional code.
Generic runtime code should use `Backend` and `Store`.

#### Step 4: Add Runtime Factory Without Changing Defaults

Introduce a gateway-facing factory that selects the backend from config:

```go
func NewRuntimeFromConfig(
	ctx context.Context,
	st store.Store,
	cfg config.WorkspaceStoreCfg,
	objectStoreCfg config.ObjectStoreCfg,
	homeDir string,
) (*WorkspaceRuntime, error)
```

Phase 1 factory behavior:

- empty store type or `catalog`: construct the existing catalog runtime.
- `directfs`: phase 1 originally returned a clear "not implemented" startup
  error; phase 2 now constructs `DirectFSStore`.
- any other value: fail startup with a clear validation error.

Keep `NewRuntime(...)` as a catalog-only compatibility wrapper until all tests
and call sites have moved to the new factory.

#### Step 5: Move Docker Runtime to RuntimeView

Refactor `internal/sandbox/docker_runtime.go` so it no longer calls
`m.ws.Materializer.Materialize` directly.

For phase 1:

- `prepareRuntime` calls `m.ws.Backend.RuntimeView(ctx, view)`.
- `reconcileIfStale` uses `m.ws.Backend.CurrentViewRevision`.
- `RuntimeViewMaterialized` follows the current behavior: reconcile the Docker
  runtime root from `RuntimeView.Root`.
- `RuntimeViewDirect` can return a defensive "unsupported until phase 2" error
  if reached during phase 1.
- Docker runtime state fields that currently say `LastCatalogRevision` may stay
  temporarily if renaming them would expand the diff too much, but new code and
  logs should call the value a backend revision.

This step is the main phase 1 risk. It should land with focused Docker runtime
tests proving catalog behavior is unchanged.

#### Step 6: Move Remote Sandbox Bundling to RuntimeView

Refactor `internal/sandbox/workspace_bundle.go` so remote sandbox bundling can
consume a runtime view instead of requiring `workspace.MaterializedStore`.

Phase 1 behavior:

- if `ws` is a `WorkspaceBackend`, call `RuntimeView`.
- for `RuntimeViewMaterialized`, bundle from `RuntimeView.Root`.
- for `RuntimeViewDirect`, bundle from `RuntimeView.Root` and honor
  `RuntimeView.Workdir` when phase 2 enables it.
- keep the old `MaterializedStore` fallback during phase 1 only if needed to
  keep tests or transitional call sites small.

E2B and Boxlite should still hydrate by bundling files. They should not require
a long-lived materialized tree once DirectFS is available.

#### Step 7: Preserve Store-Based Call Sites

Audit these call paths and keep them on `workspace.Store`:

- `internal/agent/tools/file.go`
- `internal/agent/tools/apply_patch.go`
- `internal/agent/tools/workspace_sync.go`
- `internal/agent/attachments.go`
- `internal/setup/skill_install.go`
- `internal/agent/tools/skill_install.go`
- `internal/skills/bundles.go`
- setup download handlers
- project move paths in agent loop

Do not introduce DirectFS-specific branches into these call sites. If a call
site needs local filesystem access, route that through `RuntimeView` or a small
backend-neutral helper rather than type-switching on DirectFS.

#### Step 8: Add Contract Tests Before DirectFS

Add backend-neutral contract tests that run against `CatalogBackedStore` first.
Use a helper shape such as:

```go
func runWorkspaceStoreContract(t *testing.T, newStore func(t *testing.T) workspace.Store)
```

The first implementation should cover:

- put/get/stat/list/overwrite/delete
- project root and project session fallback reads
- agent-tree aggregate path shape
- `Move` conflict behavior
- skill bundle and skill draft paths
- path traversal rejection
- file tool read/write/edit/list/apply-patch routes
- sandbox hydrate and post-exec sync through `workspace.Store`

These tests become the phase 2 acceptance suite for `DirectFSStore`.

#### Step 9: Phase 1 Verification

Run the affected package tests at minimum:

```bash
go test ./internal/workspace ./internal/sandbox ./internal/agent/tools ./internal/agent ./internal/setup ./internal/skills
```

If the repo test runtime is too high, split the command by package and record
the package that failed or was skipped. Do not proceed to phase 2 until catalog
mode is green through the new abstraction.

#### Phase 1 Change Boundaries

Phase 1 must not:

- add a functional DirectFS backend
- create DirectFS directory layout
- change default runtime behavior
- remove catalog tables or catalog materializer code
- change skill bundle formats
- change external workspace API response shapes

The rollback boundary is simple: revert the abstraction refactor and keep
`workspace.NewRuntime` plus `WorkspaceRuntime.Materializer` as the only runtime
path.

## Phase 2: DirectFSStore Implementation

### Objective

Implement `directfs` as a direct filesystem-backed `workspace.Store` whose
metadata source of truth is the directory tree.

In this mode, the filesystem itself is the only source of truth for workspace
files. DirectFS must not use any `workspace_*` SQL table to discover current
files, compute revisions, hydrate sandboxes, reconcile writes, or decide what a
runtime view contains.

No workspace file should be inserted into or read from:

- `workspace_files`
- `workspace_blobs`
- `workspace_scope_heads`
- `workspace_scope_events`
- `workspace_snapshots`

### Directory Layout

Use a deterministic directory layout under `FASTCLAW_WORKSPACE_STORE_ROOT`.
This tree is both the authoritative store and, for Docker/no-sandbox local
execution, the direct runtime view:

```text
<root>/
  agents/
    <owner>/
      <agent-root-files>
      sessions/
        <session>/
          <files>
      projects/
        <project>/
          <project-root-files>
          <session>/
            <project-session-files>
  tmp/
  locks/
```

There is no long-lived `materialized/` directory in `directfs` mode.
The point of the layout is that the scoped filesystem tree can directly satisfy
the runtime view shape expected by current sandboxes:

- loose session runtime root: `agents/<owner>/sessions/<session>/`
- project runtime root: `agents/<owner>/projects/<project>/`
- project chat workdir: `agents/<owner>/projects/<project>/<session>/`
- agent root/admin runtime root: `agents/<owner>/`

Project root files live directly in `projects/<project>/`. Per-session project
files live directly under `projects/<project>/<session>/`. This makes the
project view naturally match the existing runtime view:

```text
projects/<project>/
  <project-root-file>
  <session>/
    <project-session-file>
```

This avoids building a second materialized tree just to adapt path shape.
`RuntimeView.Workdir` still belongs in the phase 1 interface so each backend can
state the sandbox working directory explicitly. For DirectFS project chats it is
`<session>` relative to `RuntimeView.Root`.

The directories `sessions` and `projects` are reserved under each owner root.
Within a project, real session IDs are reserved as direct child directories.
This matches the existing materialized project tree behavior and should be
documented as a workspace path constraint for project-root files.

`owner` is the `agentID` argument passed to `workspace.Store`. This is also how
existing skill code identifies global and user skill buckets:

- `_global`
- `_user_<uid>`
- real agent id

Every owner, project, and session directory segment must be encoded with a
reversible segment encoding. Do not reuse lossy normalization that can collapse
distinct IDs into the same directory name.

### Path Safety

All file paths accepted by the store must pass through one resolver:

```go
func resolveUserPath(scopeRoot, logicalPath string) (string, error)
```

Required checks:

- trim leading slashes and normalize separators
- reject empty paths for file operations
- reject `..` traversal
- reject absolute paths
- reject symlink escapes after resolving the final path parent
- ensure the absolute target remains under the scope root

Directory walking must skip FastClaw internal marker files and temporary files.

### Scope Mapping

Map `workspace.Store` arguments to directories as follows:

| Arguments | Physical scope root |
| --- | --- |
| `agentID` only | `agents/<agent>` |
| `agentID + sessionID` | `agents/<agent>/sessions/<session>` |
| `agentID + projectID` | `agents/<agent>/projects/<project>` |
| `agentID + projectID + sessionID` | `agents/<agent>/projects/<project>/<session>` |

`scopeAndLogicalPathFromStorePath` compatibility must be preserved so legacy
agent-tree paths such as `sessions/<session>/file` and
`projects/<project>/file` continue to route to the intended scope.

### Store Operation Semantics

#### Put

`Put` writes directly to the filesystem:

1. Resolve the target path under the scope root.
2. Create parent directories.
3. Write to a same-directory temp file.
4. `fsync` the file when practical.
5. Rename the temp file over the target.
6. Best-effort cleanup temp files on error.

The caller-provided `contentType` is not stored in SQL. `Stat/List` should infer
content type from extension or return empty content type where inference is not
reliable.

#### Get

`Get` resolves the file according to the same scope and fallback rules as the
catalog backend.

Project tree lookup must preserve current behavior:

1. If the path explicitly starts with `<sessionID>/`, read from that project
   session scope.
2. Otherwise try project session scope first when a session is present.
3. Fall back to project root scope.

#### Stat

`Stat` returns:

- logical path in the same shape as `List`
- file size from `os.FileInfo`
- mod time from filesystem metadata
- content type inferred from path when available

#### List

`List` walks the relevant directories and returns the same logical path
shape as the catalog backend.

Agent-tree list includes:

```text
<root-file>
sessions/<session>/<file>
projects/<project>/<file>
projects/<project>/<session>/<file>
```

Project-tree list includes:

```text
<project-root-file>
<session>/<project-session-file>
```

Session list includes:

```text
<session-file>
```

#### Delete

`Delete` removes the file from the filesystem. Missing files should behave like
`ErrNotFound` where existing callers rely on not-found detection. Empty parent
directories may be removed best-effort.

There is no soft delete in `directfs` mode.

#### Move

`Move` moves a whole session workspace between project scopes:

- compute source and destination scope roots
- refuse if destination exists and is non-empty
- create destination parent
- use same-filesystem rename where possible
- return `ErrMoveDestinationExists` for destination conflicts

This operation needs a scoped lock because multiple pods can move or write the
same session concurrently.

#### SignedURL

Return `ErrSignedURLUnsupported` in the first implementation. Gateway download
handlers can continue to stream through `Get`.

### Locking

Use directory creation as the cross-process lock primitive:

```text
<root>/locks/<scope-hash>.lock/
  owner
  created_at
```

Lock scope:

- `Move`: lock source and destination in stable sorted order.
- `Delete`: lock the target scope when removing trees or pruning parent dirs.
- `Put`: atomic rename is enough for single-file replacement; no lock required
  unless future requirements add compare-and-swap behavior.
- direct runtime view resolution does not need a materialization lock.

Locks should have a stale TTL and include enough owner metadata for diagnostics.
Stale lock stealing should log the previous owner and age.

### Runtime View and Revision

`directfs` cannot use SQL revision counters and does not use
`workspace_scope_heads` or `workspace_snapshots`. Its revision must be derived
from filesystem metadata when a caller needs a change token.

Implement `CurrentViewRevision` by reading filesystem metadata for the runtime
view and computing a fingerprint:

```text
revision = hash(relative_path, size, modtime_unix_nano, mode)
watermark = max(modtime)
```

Convert the hash to a positive `int64` for compatibility with the existing
runtime state model. This revision is content-tree-derived, not a monotonic
counter. Callers must treat it as an opaque change token.

`RuntimeView` for DirectFS should return direct paths:

| View | Runtime root | Workdir |
| --- | --- | --- |
| agent root | `agents/<agent>` | root |
| loose session | `agents/<agent>/sessions/<session>` | root |
| project | `agents/<agent>/projects/<project>` | root |
| project chat | `agents/<agent>/projects/<project>` | `<session>` |

This is the main difference from catalog mode. Catalog mode needs
`RuntimeViewMaterialized` because blob layout is not the runtime layout.
DirectFS mode should return `RuntimeViewDirect` because the filesystem layout is
already the runtime layout.

E2B and Boxlite cannot mount the DirectFS path directly. For those backends, the
sandbox bundler should package files from `RuntimeView.Root` and respect
`RuntimeView.Workdir`; it should not require a persistent materialized copy.

### Skill Behavior

Existing skill bundle code should work unchanged through `workspace.Store`.

Published bundles live under the owner root:

```text
agents/<owner>/skill-bundles/<skill>/manifest.json
agents/<owner>/skill-bundles/<skill>/bundle.tar.gz
```

Drafts live under:

```text
agents/<owner>/skill-drafts/<skill>/draft.json
agents/<owner>/skill-drafts/<skill>/files/...
```

The current skill flows should remain backend-neutral:

- install from registry
- upload skill archive
- publish draft
- hydrate skills down to pod-local discovery directories
- mirror newly created local user skills up
- delete published bundle and active draft

No skill metadata should be written to workspace catalog tables in
`directfs` mode.

### Sandbox and Host Execution Behavior

`directfs` must preserve the current distinction between durable workspace
state and live execution state:

- The DirectFS store is the authoritative workspace state.
- Docker can bind-mount `RuntimeViewDirect.Root` directly. For project chats it
  should set the container workdir to the backend-provided workdir, such as
  `/workspace/<session>`.
- Remote sandboxes hydrate by bundling the backend runtime view.
- No-sandbox host exec runs in a local working directory and syncs changed files
  back through `workspace.Store.Put`.
- Background shell sessions sync on poll, exit, and kill.
- Live sandbox `/workspace/...` writes are mirrored back with `Put`.
- Post-exec and eviction snapshots use `Stat`, `List`, `Put`, and `Delete` to
  reconcile the durable store.

In `directfs` mode, the comments and log messages that currently say
`catalog` should be updated where they describe generic durable workspace
behavior. They should not imply that the SQL catalog is always the source of
truth.

### Error Handling

Map filesystem errors to existing workspace errors:

| Filesystem condition | Workspace error |
| --- | --- |
| missing file | `ErrNotFound` |
| missing directory on list | empty list for known scope, or `ErrNotFound` for direct file lookup |
| destination non-empty on move | `ErrMoveDestinationExists` |
| path escape | normal error with `workspace:` prefix |
| permission denied | wrapped original error |

Do not silently create fallback roots outside the configured DirectFS root.
Startup should fail if the configured root is not usable.

### Observability

Log these fields for storage operations at debug level:

- backend: `directfs`
- owner / agent id
- project id
- session id
- logical path
- physical root
- bytes for writes
- runtime view mode and revision for reconcile

Startup should log the selected workspace store type and root. Secrets are not
involved in the DirectFS config, but the root path can still reveal
deployment layout and should only be logged at normal operational granularity.

### Phase 2 Exit Criteria

1. `FASTCLAW_WORKSPACE_STORE_TYPE=directfs` starts without constructing a
   catalog workspace runtime.
2. Workspace files created through tools and attachments appear in the DirectFS
   directory tree and not in workspace catalog tables.
3. Skill install, upload, publish, hydrate, and delete work through DirectFS.
4. Chat-time `skills/<name>/...` draft writes and `publish_skill` work through
   DirectFS.
5. Sandbox-created files from `write_file`, `exec`, background shell, and idle
   eviction snapshot sync appear in DirectFS.
6. Host/no-sandbox exec-created files sync into DirectFS.
7. Store contract tests pass for both `CatalogBackedStore` and `DirectFSStore`.
8. Docker runtime bind-mounts the direct DirectFS runtime view without requiring
   a persistent materialized copy.
9. DirectFS Docker execution does not register direct runtime views for
   workspace-runtime GC and no GC path can delete authoritative DirectFS files.
10. Project/session path compatibility matches catalog mode.
11. Multi-owner isolation tests cover `_global`, `_user_<uid>`, and normal agent
   owners.

### Phase 2 Implementation Plan

Phase 2 should start only after phase 1 has made catalog mode pass through the
backend-neutral interfaces. Implement DirectFS as a new backend, not as
conditionals inside `CatalogBackedStore` or `FileService`.

#### Step 1: Add DirectFS Package Files

Add DirectFS implementation files under `internal/workspace` with generic
names:

- `directfs_store.go`
- `directfs_resolve.go`
- `directfs_list.go`
- `directfs_scope.go`
- `directfs_paths.go`
- `directfs_lock.go`
- `directfs_revision.go`
- `directfs_store_test.go`

Do not use `JuiceFS` in class, variable, function, file, config enum, or test
names. The code should treat the root as a mounted POSIX-like filesystem.

#### Step 2: Validate Root and Segment Encoding

Implement startup validation before accepting `directfs`:

- resolve `FASTCLAW_WORKSPACE_STORE_ROOT` to an absolute path
- create the root if policy allows parent creation
- verify it is writable
- create required internal directories: `agents`, `tmp`, `locks`
- reject empty root, relative root, and roots that point to files

Implement reversible segment encoding for owner, project, and session IDs.
Every path resolver must use the encoded segment, never raw IDs.

#### Step 3: Implement Scope and User Path Resolution

Implement the directory mapping helpers:

- `scopeRoot(agentID, projectID, sessionID)`
- `viewRoot(view)`
- `runtimeWorkdir(view)`
- `resolveUserPath(scopeRoot, logicalPath)`
- `scopeAndLogicalPathFromStorePath` compatibility reuse or wrapper

Path safety requirements:

- trim leading slashes and normalize separators
- reject empty paths for file operations
- reject absolute paths and `..`
- resolve symlink parents and prevent escapes from the scope root
- skip internal temp and marker files during walks

This step should include unit tests before implementing file operations.

#### Step 4: Implement Read/Write Store Operations

Implement `Put`, `Get`, `Stat`, `List`, and `Delete` against the filesystem:

- `Put` writes to a same-directory temp file, then atomic rename.
- `Get` preserves project-session fallback behavior.
- `Stat` returns catalog-compatible logical path, size, mod time, and inferred
  content type.
- `List` returns the same logical path shape as catalog mode for agent,
  session, project, and project-session views.
- `Delete` removes files and prunes empty parent directories best-effort.

Run the phase 1 store contract tests against both catalog and DirectFS after
this step.

#### Step 5: Implement Move and Cross-Pod Locks

Implement `Move` after basic operations are stable:

- compute source and destination scope roots
- lock source and destination in stable sorted order
- refuse non-empty destination with `ErrMoveDestinationExists`
- use same-filesystem rename where possible
- handle missing source as no-op if it matches catalog behavior

Use directory creation under `<root>/locks/<scope-hash>.lock/` as the
cross-process lock primitive. Include owner metadata and stale-lock diagnostics.

#### Step 6: Implement Direct RuntimeView and Revision

Implement `WorkspaceBackend` methods:

- `BackendName() == "directfs"`
- `RuntimeView(ctx, view)` returns `Mode=RuntimeViewDirect`
- `RuntimeView.Root` points directly at the authoritative filesystem tree
- `RuntimeView.Workdir` is `<sessionID>` for project chat views and empty for
  other views
- `CurrentViewRevision` computes an opaque fingerprint from filesystem metadata

The revision is not monotonic. Runtime code must compare it for equality only.
DirectFS must not read `workspace_scope_heads`, `workspace_snapshots`, or any
other `workspace_*` table for this value.

#### Step 7: Wire Config and Runtime Factory

Enable `FASTCLAW_WORKSPACE_STORE_TYPE=directfs` in `NewRuntimeFromConfig`:

- construct `DirectFSStore` from `FASTCLAW_WORKSPACE_STORE_ROOT`
- do not construct `FileService`, `BlobStore`, `Materializer`, or snapshot
  worker for DirectFS mode
- keep `FASTCLAW_OBJECT_STORE_*` ignored for workspace files in DirectFS mode
- fail startup if required root validation fails

Existing catalog mode must continue to construct the same catalog-backed
runtime as phase 1.

#### Step 8: Enable Docker Direct Mount

Teach Docker runtime to handle `RuntimeViewDirect`:

- bind-mount `RuntimeView.Root` directly as `/workspace`
- set container workdir to `/workspace` plus `RuntimeView.Workdir`
- skip materialized-root reconciliation for direct views
- skip workspace-runtime GC registration, eviction, and cleanup for direct
  views; those files are the authoritative store, not disposable runtime cache
- keep post-exec sync idempotent; if the sandbox wrote directly into the
  authoritative tree, avoid rewriting unchanged files back through `Put`
- keep deletion/tombstone logic compatible with direct-mounted files

This is where DirectFS avoids the catalog backend's three-layer path:
authoritative tree, materialized view, and runtime tree collapse into the same
filesystem view for Docker. Because there is no separate runtime tree, the
existing runtime GC strategy applies only to catalog materialized/runtime
caches, not to DirectFS.

#### Step 9: Verify Remote Sandbox Paths

E2B and Boxlite cannot mount the DirectFS root directly. Verify they still:

- bundle from `RuntimeView.Root`
- preserve `RuntimeView.Workdir`
- write sandbox changes back through `workspace.Store.Put`
- delete through `workspace.Store.Delete` where safe

No remote sandbox should use workspace catalog tables to discover DirectFS
files.

#### Step 10: Verify Skills End to End

Run skill flows against DirectFS:

- admin/API registry install
- admin/API zip upload
- chat `install_skill`
- chat draft writes under `skills/<name>/...`
- `publish_skill`
- hydrate published bundles to local skill directories
- delete published bundle and active draft

Confirm all durable files land under `agents/<owner>/skill-bundles` or
`agents/<owner>/skill-drafts`, and no workspace catalog rows are written.

#### Step 11: Add Invariant Tests

Add DirectFS-specific tests that make the isolation explicit:

- DirectFS startup does not construct catalog workspace runtime components.
- DirectFS operations succeed with a database that contains stale
  `workspace_*` rows.
- DirectFS operations do not insert into `workspace_files`,
  `workspace_blobs`, `workspace_scope_heads`, `workspace_scope_events`, or
  `workspace_snapshots`.
- Deleting or changing stale `workspace_*` rows does not alter DirectFS list,
  get, stat, or runtime view results.

These tests protect the "filesystem is the only workspace source of truth"
decision.

#### Step 12: Phase 2 Verification

Run at minimum:

```bash
go test ./internal/workspace ./internal/sandbox ./internal/agent/tools ./internal/agent ./internal/setup ./internal/skills
```

Then run one local smoke with `FASTCLAW_WORKSPACE_STORE_TYPE=directfs` and a
temporary filesystem root:

- write a workspace file through tool/API path
- list and read it back
- install or upload a skill
- start a Docker sandbox and create a file from `exec`
- confirm files appear under the DirectFS tree
- confirm workspace catalog tables stay unchanged for workspace file state

#### Phase 2 Change Boundaries

Phase 2 must not:

- remove catalog mode
- migrate existing catalog data
- add sidecar metadata unless a current caller demonstrably needs it
- require E2B or Boxlite to mount the DirectFS root
- use `workspace_*` tables for DirectFS runtime state

Rollback should be a config rollback: set `FASTCLAW_WORKSPACE_STORE_TYPE` back
to `catalog`. Because this design does not include migration, data written only
to DirectFS will not automatically appear in catalog mode after rollback.

## Design Risks

### Non-Monotonic Revision Tokens

Catalog revisions are monotonic counters. DirectFS revisions are derived
from directory metadata and are opaque fingerprints. Runtime code must compare
for equality, not assume numeric ordering.

### Metadata Race During Walk

A view can change while `List` or revision fingerprinting walks directories.
The first version can accept eventual consistency at the operation level because
filesystem metadata is the source of truth and subsequent calls will observe the
latest tree. Remote sandbox bundling should retry if a source file changes or
disappears during packaging.

### Content Type Loss

Catalog mode stores content type explicitly. DirectFS mode does not.
Callers that require precise content type should either infer by extension or
store companion metadata in a future version. The first implementation should
not introduce sidecar metadata unless a current caller requires it.

### Symlink Safety

DirectFS is POSIX-like, so symlinks can create path escape risks. The store must
reject symlink escapes when resolving target parents and should not follow
symlinks during directory walks.

## Open Decisions

1. Whether precise content type should be supported with sidecar metadata. The
   initial design avoids sidecar metadata to keep filesystem metadata
   authoritative.
