# Docker Stable Workspace Runtime Design

Author: wwj

## Status

Draft written for review before implementation.

## Context

FastClaw currently has three related workspace concepts:

- `workspace.Store`: durable catalog-backed source of truth used by UI, signed URL, and persistence.
- `workspace-materialized`: revisioned local cache built from catalog state, such as `session_view/<agent>/<session>/<revision>`.
- sandbox `/workspace`: runtime filesystem visible to tools and agent code.

For Docker sandboxes, `DockerExecutorPool.Get` currently materializes the current workspace view and bind-mounts that revisioned materialized directory into the container:

```text
/app/crew/workspace-materialized/session_view/agt_xxx/s-xxx/35 -> /workspace
```

The Docker executor is cached by `(agentID, projectID, sessionID)`, not by materialized revision. Once a container is created, its bind mount remains fixed.

The workspace materializer and snapshot worker are allowed to advance revisions and prune old artifacts. The configured retention is currently `retainSnapshotsPerView = 3`, which keeps only the latest materialized snapshot revisions for a view. Revision numbers in `workspace_scope_events` are continuous, but materialized directories are not expected to be continuous because the async snapshot worker coalesces pending updates and only materializes the latest revision it processes.

This creates a bad coupling:

```text
Docker live /workspace -> revisioned materialized cache -> snapshot prune lifecycle
```

When a long-lived Docker container still points at an older materialized revision and that revision is pruned or becomes stale, workspace operations inside the container can fail or observe old content. The observed `workspace hydrate: sandbox write failed ... exit status 126` and later subagent tool failures are consistent with this class of stale mount failure.

## Goals

1. Decouple Docker live `/workspace` from revisioned materialized cache directories.
2. Preserve long-lived Docker containers across catalog revision changes when possible.
3. Keep `/workspace` writable and stable for the lifetime of a Docker sandbox.
4. Keep `workspace.Store` as the durable source of truth.
5. Preserve existing E2B and Boxlite behavior; do not force remote sandboxes into a host-runtime-directory model.
6. Make hydrate failures visible and prevent failed hydrates from being recorded as successful.
7. Add enough logging and probes to diagnose sandbox workspace health with `request_id` and `turn_id`.
8. Keep the hot path efficient: no full materialize, full directory copy, or container probe on every tool call.
9. Support production deployments where `FASTCLAW_HOME` is placed on NAS and shared by multiple FastClaw nodes.

## Non-Goals

1. Changing the workspace catalog schema.
2. Changing `workspace_scope_events` revision semantics.
3. Replacing `workspace-materialized`; it remains useful as a deterministic snapshot/cache layer.
4. Reworking E2B or Boxlite remote filesystem behavior in this iteration.
5. Solving cross-node Docker container migration. Docker remains a local-host runtime unless a later design introduces distributed runtime workspace storage.
6. Migrating historical runtime directories or old revision-mounted containers. The project has not launched, so implementation may switch directly to the new layout and let existing development containers be recreated.
7. Sharing one live Docker runtime directory across active containers on different nodes. Load-balancer `IP_HASH` is useful affinity, but it is not a storage ownership lock.

## Decision Summary

Introduce a stable Docker runtime workspace root and stop mounting revisioned materialized roots into Docker containers.

Docker should mount a runtime path derived from the same `(agentID, projectID, sessionID)` scope tuple that is used for the executor pool key.

The runtime base is configurable:

```text
FASTCLAW_WORKSPACE_RUNTIME_ROOT=/var/lib/fastclaw/workspace-runtime
```

If unset, it defaults to `FASTCLAW_HOME/workspace-runtime` for development compatibility. In production with NAS-backed `FASTCLAW_HOME`, the recommended setting is a host-local path such as `/var/lib/fastclaw/workspace-runtime` or `/mnt/local/fastclaw/workspace-runtime`. This keeps Docker live bind mounts on the node that owns the Docker daemon while still allowing catalog, blobs, skills, and `workspace-materialized` to live on NAS.

| Scope input | View kind | Runtime root | Container workdir |
| --- | --- | --- | --- |
| `agentID` only | `agent_tree` | `<runtime-root>/docker/agent_tree/<agentID>` | `/workspace` |
| `agentID + sessionID` | `session_view` | `<runtime-root>/docker/session_view/<agentID>/<sessionID>` | `/workspace` |
| `agentID + projectID` | `project_tree_view` | `<runtime-root>/docker/project_tree_view/<agentID>/<projectID>` | `/workspace` |
| `agentID + projectID + sessionID` | `project_tree_view` | `<runtime-root>/docker/project_tree_view/<agentID>/<projectID>/<sessionID>` | `/workspace/<sessionID>` |

There is no separate `session-slot` concept. The final path segment for a project chat is the real `sessionID`, matching the existing materialized project tree behavior where project-root files live at `/workspace/<path>` and project-session files live at `/workspace/<sessionID>/<path>`.

Docker runtime paths do not include `nodeID`. The configured `FASTCLAW_WORKSPACE_RUNTIME_ROOT` is the ownership boundary: in production it should point to a host-local directory, or to a manually node-specific directory if an operator deliberately places it on shared storage.

The important invariant is:

> A Docker container must bind-mount a stable runtime directory, not `workspace-materialized/.../<revision>`.

`workspace-materialized` remains the deterministic cache used to build current catalog views. Docker may use it as an input for initial sync, but not as the live mount target.

E2B and Boxlite continue to hydrate by packaging the current materialized workspace into a tar bundle and extracting it into the remote `/workspace`. They do not use the new Docker runtime root.

## Multi-Node and NAS Semantics

Production may run multiple FastClaw nodes with `FASTCLAW_HOME` mounted from NAS. The load balancer may use `IP_HASH`, so requests from the same user/chat are likely to reach the same node for a short period. This improves Docker container reuse, but it is not a correctness guarantee. Requests can still move to another node during node restart, rolling deployment, load-balancer rebalance, source IP change, or IM platform callback routing changes.

The design therefore separates shared cache from node-owned live runtime:

| Path | NAS sharing | Semantics |
| --- | --- | --- |
| `workspace-materialized/.../<revision>` | shared across nodes | deterministic cache derived from catalog; safe to rebuild |
| `workspace-materialized/locks/...` | shared across nodes | guards concurrent materialize for the same view revision |
| `<runtime-root>/docker/...` | node-owned by configuration | mutable live Docker mount for one node's containers |
| `<runtime-root>/state/docker/...` | node-owned by configuration | runtime metadata for that node's live mounts |
| `workspace.Store` / catalog / blob store | shared durable truth | authoritative data visible to all nodes |

This gives the expected production behavior:

- If `IP_HASH` keeps traffic on node A, node A reuses its Docker container and configured runtime directory.
- If traffic moves to node B, node B creates a new Docker container and reconciles from shared catalog/materialized cache into node B's configured `<runtime-root>/docker/...`.
- Files synced to catalog are recoverable across nodes.
- Live process state inside node A's Docker container is not migrated to node B.
- Unsynced files written by long-running background processes may not be visible on node B until a sync path captures them.

`workspace-materialized` is the right layer to share through NAS because it is revisioned and deterministic. Docker runtime roots should normally stay on host-local storage. If an operator deliberately puts `FASTCLAW_WORKSPACE_RUNTIME_ROOT` on NAS, the configured path must still be unique per node, such as `/mnt/data/fastclaw-runtime/<node-name>`. FastClaw should not silently make a shared NAS runtime root safe by appending `nodeID`; an accidentally shared live runtime root should be treated as a deployment misconfiguration.

The implementation should log `runtime_root` in Docker create, reconcile, probe, and sync lines. When `FASTCLAW_NODE_ID` is configured or resolved for master node selection, also log `node_id` so cross-node behavior can be diagnosed.

Shared `workspace-materialized` also needs multi-node-safe construction. A fixed temp directory such as `root + ".tmp"` is not safe on NAS when two nodes materialize the same revision concurrently. The implementation should use either a per-revision materialize lock or a unique temp directory plus atomic publish:

- Check `materializedReady(root)` before doing work.
- Acquire `workspace-materialized/locks/<view>/<revision>.lock` or create a unique temp root such as `<root>.tmp.<nodeID>.<pid>.<rand>`.
- Check `materializedReady(root)` again after acquiring the lock.
- Build or hydrate into the unique temp root.
- Publish with same-directory atomic rename.
- Mark ready only after publish succeeds.
- Clean stale temp roots best-effort by age.

Global single-owner jobs should use a shared master-node selector. Add:

```text
FASTCLAW_MASTER_NODE_ID=fastclaw-node-a
```

The first use case is `workspace-materialized` prune. Only the node whose resolved `FASTCLAW_NODE_ID` equals `FASTCLAW_MASTER_NODE_ID` may run shared materialized prune. All other nodes can materialize and read shared revisions, but must skip prune. If `FASTCLAW_MASTER_NODE_ID` is unset, keep the current behavior for local development and single-node deployments; production NAS deployments should set it explicitly.

Even on the master node, materialized prune must remain conservative:

- Never prune a revision that is not marked ready.
- Never prune a revision with an active materialize build lock.
- Prefer pruning by revision retention and age, not by scanning for arbitrary unknown directories.
- Leave unique stale temp roots to a separate age-based cleanup path.

This avoids distributed prune races without introducing a complex cross-node lease service. The remaining race class is a master node deleting a ready revision while another node is using it as a reconcile source. The stable Docker runtime root makes this less dangerous than the current live bind mount problem because materialized roots are short-lived inputs, not live mounts. If needed, the reconcile path can copy from the materialized source under a per-revision read marker or simply retry materialization when the source disappears.

## Considered Approaches

### Approach A: Increase Materialized Retention

Increase `retainSnapshotsPerView` from `3` to a larger number, such as `10` or `20`.

This reduces the chance that a running Docker container points at a pruned directory, but it does not fix stale content. A container mounted to revision `35` still cannot see revision `58` unless it is recreated or manually synchronized.

This is acceptable only as a temporary development mitigation.

### Approach B: Recreate Docker Executor on Revision Change

Store the materialized revision on each `DockerExecutor`. On every `Get`, materialize the latest view and recreate the container when the revision differs.

This fixes stale mounts, but it couples container lifetime to catalog updates. Frequent file writes can restart the sandbox often, killing useful long-lived processes such as browser daemons, local servers, Python kernels, and warm caches. It also still treats a cache directory as the live runtime filesystem.

This is a reasonable fallback or safety check, but not the preferred long-term model.

### Approach C: Stable Docker Runtime Workspace

Mount a stable runtime directory into Docker and synchronize it with `workspace.Store`.

This separates responsibilities:

- `workspace-materialized`: revisioned cache for deterministic views
- `workspace-runtime`: live Docker filesystem
- `workspace.Store`: durable source of truth

This is the recommended approach because it preserves long-lived Docker sandboxes and avoids snapshot prune breaking live mounts.

## Architecture

### Directory Layers

```text
FASTCLAW_HOME/
  workspace-materialized/
    session_view/<agent>/<session>/<revision>/
    project_tree_view/<agent>/<project>/<revision>/

FASTCLAW_WORKSPACE_RUNTIME_ROOT/
  docker/
    session_view/<agent>/<session>/
    project_tree_view/<agent>/<project>/<session>/
    project_tree_view/<agent>/<project>/
    agent_tree/<agent>/
  state/
    docker/
      <scope-key>.json
```

When `FASTCLAW_WORKSPACE_RUNTIME_ROOT` is unset, the runtime root is `FASTCLAW_HOME/workspace-runtime`, so the physical layout is `FASTCLAW_HOME/workspace-runtime/docker/...`. When it is set, the physical layout is `<FASTCLAW_WORKSPACE_RUNTIME_ROOT>/docker/...`.

`<runtime-root>/docker/...` is node-owned runtime state because the runtime root is configured per node. It is not a catalog snapshot and should not be pruned by `Materializer.pruneOldArtifacts`.

`<runtime-root>/state/docker/...` is host-only metadata. It must not be mounted into the container. It records the last catalog revision reconciled into a runtime root and per-file metadata needed for safe incremental reconcile.

When `FASTCLAW_HOME` is on NAS, production should set `FASTCLAW_WORKSPACE_RUNTIME_ROOT` to host-local storage. Node A and node B can then share materialized cache files while keeping live Docker mount directories local to the node that owns the Docker daemon. If the runtime root is also placed on NAS, the operator must configure a different runtime root path for each node.

The runtime directory can be deleted when the Docker executor is released only after a successful final sync, or kept as a warm cache and reconciled on next sandbox creation. The first implementation should prefer correctness: sync before release, then allow cleanup by lifecycle code if needed.

Because historical data does not need compatibility, the implementation does not need a reader for the old Docker mount layout. New Docker sandboxes should immediately use `<runtime-root>/docker/...`; old development sandboxes can be released and recreated.

### Docker Flow

When `DockerExecutorPool.Get(ctx, agentID, projectID, sessionID)` needs to create a new executor:

1. Resolve the relevant workspace `ViewRef`.
2. Materialize the current catalog view into `workspace-materialized`.
3. Resolve the stable Docker runtime directory for the same scope.
4. Reconcile the runtime directory from the current materialized view, under the per-scope runtime lock.
5. Create the Docker container with runtime directory mounted at `/workspace`.
6. Run a `/workspace` probe before caching the executor.
7. Cache the executor by `(agentID, projectID, sessionID)` as today.

On cache hit:

1. Return the existing executor.
2. Let `LifecyclePool.getInner` continue to decide whether workspace rehydrate is needed based on workspace revision or watermark.
3. Rehydrate into the stable runtime directory through the executor or host-side sync, not by changing the mount target.
4. Do not rematerialize or recopy the whole workspace unless catalog revision or the fallback workspace watermark says catalog state changed.

### E2B and Boxlite Flow

E2B and Boxlite keep their existing model:

1. Create remote sandbox.
2. Build a tar bundle from skills and current materialized workspace.
3. Extract into remote `/skills` and `/workspace`.
4. Sync changed files back to `workspace.Store` after tool execution through `WorkspaceSnapshotter`.

They do not use `workspace-runtime` because they do not have a host bind mount. Their remote `/workspace` is already a stable runtime filesystem for the lifetime of the remote sandbox.

## Component Changes

### Runtime Workspace Resolver

Add a Docker-local helper responsible for mapping `(agentID, projectID, sessionID)` to a stable host directory.

The helper should live near Docker sandbox code, not in the generic workspace materializer, because this path is a Docker runtime concern.

Expected responsibilities:

- Build deterministic paths under the configured runtime root.
- Use path segments derived from `ViewRef` and scope IDs.
- Create parent directories with safe permissions.
- Avoid using catalog revision in the path.

Runtime root resolution:

1. Use `FASTCLAW_WORKSPACE_RUNTIME_ROOT` when set.
2. Otherwise use `filepath.Join(FASTCLAW_HOME, "workspace-runtime")`.
3. Create `docker` and `state/docker` below that root.
4. Log the resolved runtime root during gateway startup and Docker sandbox creation.

`nodeID` is still useful for master node selection, materialized temporary directory names, and logs. It is not used to build Docker runtime paths.

1. Use `FASTCLAW_NODE_ID` when set.
2. Otherwise use `os.Hostname()` as a development and single-node fallback.
3. Sanitize the value for filesystem path use.
4. Log the resolved value during gateway startup.

Production NAS deployments that enable `FASTCLAW_MASTER_NODE_ID` should set `FASTCLAW_NODE_ID` explicitly on every node instead of relying on hostname fallback.

### Catalog Revision API

Add an explicit lightweight revision API so Docker cache-hit freshness does not fall back to filesystem mtime or broad watermark checks.

Preferred interface near the existing workspace catalog/listing boundary:

```go
type ViewRevision struct {
    ViewKind  string
    AgentID   string
    ProjectID string
    SessionID string
    Revision  int64
    Watermark time.Time
}

type RevisionProvider interface {
    CurrentViewRevision(ctx context.Context, ref workspace.ViewRef) (ViewRevision, error)
}
```

`CurrentViewRevision` should use the same view resolution logic as `FileService.ListView`, but it should not materialize files and should not read blob contents. It should return the latest catalog revision for the requested view plus the existing watermark timestamp as a fallback diagnostic field.

Callers:

- `LifecyclePool.getInner` uses `CurrentViewRevision` before returning a cached Docker executor.
- Docker runtime reconcile compares `ViewRevision.Revision` with `dockerRuntimeState.LastCatalogRevision`.
- If the revision is newer, run host-side reconcile before the next tool operation.
- If the API returns an error, return the error to the tool call rather than silently treating the cached Docker runtime as fresh.

The implementation can be backed by `FileService.ListView` internals or by a new `workspace.Store.CurrentRevision(ctx, ViewRef)` method, but the public call site should be this explicit revision lookup. The first implementation should avoid a design where "revision unavailable" silently downgrades to watermark-only freshness for Docker cache hits.

### Runtime State

Add a small Docker-local runtime state file per scope. It is not a new database table and does not need cross-node compatibility.

The state should record:

```go
type dockerRuntimeState struct {
    ViewKind           string
    AgentID            string
    ProjectID          string
    SessionID          string
    LastCatalogRevision int64
    LastCatalogWatermark time.Time
    Files              map[string]runtimeFileState
}

type runtimeFileSource uint8

const (
    runtimeFileSourceUnknown runtimeFileSource = iota
    runtimeFileSourceCatalog
    runtimeFileSourceSandbox
)

type runtimeFileState struct {
    Size                 int64
    ModTimeUnix          int64
    CatalogRevision      int64
    Source               runtimeFileSource
    DeletedFromCatalog   bool
    DeletedAtRevision    int64
    TombstoneSize        int64
    TombstoneModTimeUnix int64
}
```

`Source=runtimeFileSourceCatalog` means the file was last written by catalog reconcile. `Source=runtimeFileSourceSandbox` means the file appeared or changed through sandbox execution and has not yet been proven to match catalog state. `CatalogRevision` is the view revision that last proved the file existed in catalog.

`DeletedFromCatalog=true` is a local tombstone used to prevent UI/catalog deletes from being re-uploaded by the next post-exec sync. `DeletedAtRevision` is the catalog revision where the runtime path was first observed absent from catalog and deleted from runtime. Tombstone size/mtime records the runtime file metadata at deletion time, so a later sandbox rewrite at the same path can be distinguished from an unchanged ghost file.

The state file should be updated atomically by writing a temporary file and renaming it into place after a successful reconcile or sync decision.

### Runtime Scope Key

Runtime state and optional lock files must use a deterministic, collision-free scope key.

Use the same normalized scope tuple as the Docker executor pool key:

```text
<view-kind>/<agent-id>/<project-id-or-_>/<session-id-or-_>
```

Then encode it for filenames:

```text
scopeKey = base32(no-padding, sha256(scopeTuple)) + ".json"
```

The state file should be stored as:

```text
<runtime-root>/state/docker/<scopeKey>
```

Optional filesystem locks should use:

```text
<runtime-root>/state/docker/locks/<scopeKey>.lock
```

The unhashed `scope_tuple` should also be recorded inside `dockerRuntimeState` and included in debug logs. This keeps filesystem names short and path-safe while still making collisions practically impossible. Directly using raw IDs in filenames is not recommended because IDs can contain path separators in future integrations and because project/session-empty cases are easy to collide without a view-kind prefix.

### Concurrency Model

Docker runtime reconcile is per-scope serialized.

`DockerExecutorPool.Get` already holds the pool mutex while creating a missing executor, so two goroutines cannot create and reconcile the same cached executor concurrently through the normal path. Rehydrate can also be triggered from `LifecyclePool.getInner`, so the design should add a separate per-scope runtime lock around host-side reconcile and runtime state writes.

Locking rule:

- acquire pool mutex to read/create executor cache entries
- acquire runtime scope lock before mutating runtime root or runtime state
- never hold the runtime scope lock while waiting on long Docker exec calls except the create-time probe

This keeps same-scope filesystem mutations serial and avoids blocking unrelated agent/session scopes.

Process-local locks are enough only if each runtime root is owned by a single FastClaw process. If multiple FastClaw processes can run on the same node with the same runtime root, add a filesystem lock file under `<runtime-root>/state/docker/locks/<scopeKey>.lock` around reconcile and state writes. The lock must be best-effort bounded by context timeout so a stale lock cannot block turns indefinitely.

### Runtime Directory Reconcile

Add a small reconcile function that copies the current materialized tree into the Docker runtime tree before container creation and during explicit rehydrate.

The first implementation should be conservative and deterministic. It should operate only on regular files and directories. Symlinks, devices, sockets, FIFOs, and other special files should be skipped with a warning because workspace catalog objects represent file bytes, not host filesystem links or devices.

Basic rules:

| Case | Action |
| --- | --- |
| materialized has file, runtime missing | copy file into runtime and mark `Source=runtimeFileSourceCatalog` |
| materialized has file, runtime has regular file and runtime state matches the same catalog revision/size/modtime | skip |
| materialized has file, runtime has regular file whose state differs and state says `Source=runtimeFileSourceCatalog` | overwrite from materialized |
| materialized has file, runtime has regular file whose state differs and state says `Source=runtimeFileSourceSandbox` | keep runtime file, log conflict, do not overwrite until post-exec sync has reconciled it |
| materialized has file, runtime path is directory or special file | move the conflicting runtime path aside to a conflict path, then copy catalog file |
| materialized missing file, runtime has file marked `Source=runtimeFileSourceCatalog` | remove only during fresh mirror or when catalog deletion is confirmed by revision/state |
| materialized missing file, runtime has file marked `Source=runtimeFileSourceSandbox` | keep and let post-exec sync upload or classify it |
| path is `.fastclaw-materialized-ready`, `.session-marker`, or another materializer marker | skip |

Deletion handling must avoid erasing files the sandbox created but has not yet synced back to catalog and must avoid resurrecting files the user deleted from catalog.

Deletion rules:

- On a fresh empty runtime directory, mirror the materialized tree exactly.
- On an existing runtime directory, delete a runtime file that is absent from materialized only if runtime state proves the file was last sourced from catalog and the current catalog revision is newer than the state revision that contained the file.
- When deleting such a file, record `DeletedFromCatalog=true` in runtime state until the next successful post-exec sync confirms it was not reintroduced by the sandbox.
- Remove empty directories after file deletion, but never remove the runtime root itself.
- Never delete a file marked `Source=runtimeFileSourceSandbox` during reconcile.

Conflict path rule:

```text
.fastclaw-conflicts/<timestamp>-<basename>
```

Conflict files are runtime-only diagnostics. They should not be uploaded to catalog unless the sandbox later explicitly moves or writes them under normal workspace paths.

This avoids destructive cleanup during a live or recently live sandbox while still allowing UI/catalog deletes to remove catalog-owned files from the runtime view.

The reconcile implementation should use catalog metadata before reading file bytes. `workspace.Store.List` already exposes `Path`, `Size`, and `ModTime`; `FileService.ListView` also returns the view revision. Runtime `os.Stat` is useful for detecting sandbox-side changes, but materialized file host mtime must not be treated as catalog mtime unless the materializer explicitly preserves it. The common path should skip files only when runtime state proves the file already matches the same catalog revision or catalog metadata. Content reads and writes should be limited to changed or missing files.

If materialized files do not preserve catalog `ModTime`, reconcile should compare the catalog metadata returned by `ListView` or `workspace.Store.List`, not the materialized file's host mtime. Size-only comparison is acceptable as a fast skip only when runtime state also says the path was last sourced from the same catalog revision. Otherwise, copy from materialized or fetch from store.

`freshRuntimeRoot` is true only when both conditions hold:

1. No runtime state file exists for the scope.
2. The runtime root is absent or contains no user-visible files after excluding internal directories such as `.fastclaw-conflicts` and probe leftovers.

If a runtime directory contains files but the state file is missing or unreadable, treat it as an existing unknown runtime, not a fresh root. In that case reconcile may copy missing catalog files in, but it must not mirror-delete extra runtime files because they may be unsynced sandbox output.

Pseudo-flow:

```text
lock(scope)
currentRevision, materializedRoot = Materialize(ctx, view)
state = loadRuntimeState(scope)
sourceIndex = walk regular files under materializedRoot, excluding internal files
targetIndex = walk regular files under runtimeRoot, excluding conflict/internal files

for each source file:
  if target missing:
    copy source -> target via temp file + rename
    state.files[path] = catalog metadata
  else if state.files[path] matches source catalog revision/size/modtime:
    keep
  else if state.files[path].Source == runtimeFileSourceSandbox:
    log conflict and keep target
  else:
    copy source -> target via temp file + rename
    state.files[path] = catalog metadata

for each target file missing from source:
  if freshRuntimeRoot:
    delete target
  else if state proves Source == runtimeFileSourceCatalog and catalog revision advanced:
    delete target and mark DeletedFromCatalog
  else:
    keep target

state.LastCatalogRevision = currentRevision
save state atomically
unlock(scope)
```

### Docker Executor Metadata

`DockerExecutor` should record enough metadata for diagnostics:

- host runtime root
- initial materialized revision
- view kind
- agent/project/session

This metadata should appear in create/probe logs, not in the public `Executor` interface.

### Workspace Probe

After Docker create/start and before caching the executor, run a small probe inside the container:

```sh
set -e
probe_dir=/workspace/.fastclaw-probe
probe_file="$probe_dir/write-test"
mkdir -p "$probe_dir"
printf ok > "$probe_file"
test "$(cat "$probe_file")" = ok
rm -f "$probe_file"
rmdir "$probe_dir" 2>/dev/null || true
```

The probe must perform an actual write and read. `test -d /workspace && test -w /workspace` is not enough because a broken or stale bind mount can still leave a writable empty directory inside the container.

If the probe fails:

- close/remove the container
- do not cache the executor
- return a clear error
- log with `logx` using the request context

On cache hit, a lightweight probe can be used when the previous operation failed with a workspace-like error, but it should not run on every tool call unless debugging shows it is necessary.

### Hydrate Result

Change `hydrateWorkspace` from fire-and-forget logging to returning a result:

```go
type hydrateResult struct {
    Total  int
    Copied int
    Failed int
}
```

`LifecyclePool.getInner` should not call `markHydrated` when hydrate failed completely. A reasonable rule:

- `Total == 0` with a successful workspace list/materialized view: mark hydrated with current watermark.
- materialization/list error or nil result: do not mark hydrated; return or surface the error.
- `Failed == 0`: mark hydrated.
- `Copied > 0 && Failed > 0`: mark hydrated only up to the known watermark but log partial failure loudly.
- `Total > 0 && Copied == 0`: do not mark hydrated and return or log a hard warning depending on caller policy.

For Docker, once stable runtime root exists, prefer host-side reconcile for initial creation and reserve executor `WriteFile` hydrate for backends that need remote writes.

### Catalog Update Detection

Stable runtime roots solve stale bind mounts, but the live Docker container still needs to observe catalog changes made outside the container, such as UI uploads, UI deletes, or another API path writing to `workspace.Store`.

The cache-hit path should use this rule:

1. `LifecyclePool.getInner` calls `CurrentViewRevision(ctx, ref)` before returning a cached Docker executor.
2. If current revision equals the runtime state's `LastCatalogRevision`, return the cached executor without reconcile.
3. If current revision is newer, run host-side reconcile into the stable runtime root under the per-scope lock.
4. Update `LastCatalogRevision` only after reconcile succeeds.

The existing workspace watermark can remain a diagnostic and compatibility fallback for non-Docker backends, but Docker cache hits should not use watermark-only freshness. If `CurrentViewRevision` fails, the Docker tool call should fail or recreate/reconcile conservatively rather than silently continuing with a possibly stale runtime.

This means a user upload or delete made between two tool calls is visible to the next `Exec`, `ReadFile`, `WriteFile`, or `ListDir` for that scope.

### Catalog Delete and Ghost File Prevention

Catalog deletes need explicit handling because a conservative runtime directory can otherwise re-upload a deleted file during post-exec sync.

Rules:

- When reconcile sees a catalog-owned runtime file that is absent from the current materialized view, delete it from runtime and set a local tombstone `DeletedFromCatalog=true`.
- `syncSnapshot` must ignore tombstoned paths. A tombstoned path should not be uploaded back to catalog merely because it exists in the runtime snapshot.
- If the sandbox later writes the same path after the tombstone was created, detect it by comparing runtime mtime/size against the tombstone state. Treat that as a new sandbox write and allow upload.
- After a successful sync cycle where the tombstoned path is absent from runtime, remove the tombstone from state.
- Delete protection after failed exec still applies: failed exec should not convert missing runtime files into catalog deletes.
- `syncSnapshot` must also ignore `.fastclaw-conflicts/` and runtime metadata files. Conflict diagnostics are not user workspace content unless the sandbox explicitly moves them into a normal workspace path.

This preserves user intent for UI/catalog deletes while still allowing an agent to intentionally recreate a file by writing it again after the delete.

## Performance Design

The performance-sensitive paths are Docker cache hits, post-exec sync, and workspace rehydrate checks. The design should keep expensive filesystem and catalog work away from every tool call.

### Docker Cache Hit Path

For an already-created Docker executor, `DockerExecutorPool.Get` should remain O(1) under normal conditions:

- look up executor by pool key
- return it
- avoid `Materializer.Materialize`
- avoid runtime directory reconcile
- avoid Docker probe

Workspace freshness should continue to be handled by `LifecyclePool.getInner` using the workspace watermark. If the watermark has not advanced, no hydrate or reconcile work should run.

Preferred freshness signal is catalog revision, not wall-clock mtime. The watermark remains a fallback only when revision is not available through the current abstraction.

### Initial Create Path

Initial Docker creation can pay the cost of materializing and reconciling the current workspace because it happens once per sandbox lifecycle.

Even there, copying should be bounded:

- use the shared materialized tree as the source to avoid per-file `workspace.Store.Get` calls
- walk source and destination once each
- skip unchanged files by catalog revision/metadata recorded in runtime state
- copy file contents only for missing or changed paths
- create parent directories lazily
- skip internal materializer marker files
- write changed files through temp file + rename so partial copy failure does not leave truncated target files

On NAS, the first node to materialize a revision pays the catalog/blob read cost. Other nodes should be able to reuse that revisioned materialized tree and only reconcile changed files into their own configured runtime root.

### Rehydrate Path

When the workspace watermark advances while a Docker sandbox is alive, rehydrate should be incremental.

The first implementation can use a metadata-based reconcile:

1. List catalog objects to get current `Path`, `Size`, `ModTime`, and ideally the view revision.
2. Stat matching runtime files.
3. Fetch or copy only missing/changed files.
4. Avoid destructive deletion during live rehydrate unless the existing `catalogFileSafeToDelete` watermark rules prove it is safe.
5. Preserve tombstones for catalog-deleted files so post-exec sync does not re-upload them.

If this becomes a bottleneck, a later pass can use catalog revision/event deltas instead of listing the whole view. That is deliberately out of scope for the first implementation because `ListView` is already the project’s existing workspace freshness primitive.

### Post-Exec Sync

The current `syncSnapshot` walks the sandbox workspace and compares file size with the catalog before uploading. That remains acceptable for small and medium workspaces, but the stable runtime directory makes it more important to avoid unnecessary uploads.

The implementation should preserve or improve the existing dedup behavior:

- skip catalog `Put` when size matches
- keep delete protection after failed exec
- log written/deleted counts
- avoid reading large unchanged files when metadata proves they do not need upload
- ignore tombstoned catalog-deleted paths unless the sandbox changed the file after the tombstone
- ignore `.fastclaw-conflicts/` and runtime metadata files

If large binary workspaces become common, add a follow-up design for content hashes or journaled change tracking rather than adding full hashing to every exec in this iteration.

### NAS Considerations

NAS helps reduce repeated blob downloads and local snapshot rebuilds, but it also makes metadata operations slower than local disk. The implementation should avoid adding extra full-tree NAS walks to the hot path.

Practical constraints:

- Use catalog revision as the first freshness check before walking NAS directories.
- Reuse materialized revision directories across nodes.
- Prefer host-local Docker runtime directories; if runtime root is placed on shared storage, configure a unique runtime root per node to avoid cross-node write contention.
- Avoid per-tool-call filesystem locks on NAS when revision has not changed.
- Run materialized prune only on the configured master node.
- Keep prune operations conservative; skip build-locked or not-ready revisions and retry materialization if a source revision disappears during reconcile.

### Probe Cost

Docker `/workspace` probe should run after create and after explicit recovery from a suspected bad executor. It should not run before every `Exec`, `ReadFile`, `WriteFile`, or `ListDir`.

The probe exists to prevent caching a broken executor, not to become a hot-path health check.

## Data Flow

### Initial Docker Sandbox Creation

```text
workspace.Store
  -> workspace.Materializer.Materialize(ctx, view)
  -> workspace-materialized/.../<revision>
  -> reconcile to <runtime-root>/docker/.../<scope>
  -> docker create -v runtimeRoot:/workspace:rw
  -> probe /workspace
  -> cache DockerExecutor
```

### Docker Tool Execution

```text
agent tool call
  -> lazyExecutor.getInner(ctx)
  -> if catalog revision changed, reconcile configured runtime root
  -> DockerExecutor.Exec/ReadFile/WriteFile
  -> files change under runtimeRoot through bind mount
  -> syncSnapshot(ctx, cause=post-exec)
  -> workspace.Store
  -> snapshot worker eventually materializes new revisions
```

The materialized revisions generated after post-exec sync do not affect the live Docker mount.

### Remote Sandbox Tool Execution

```text
agent tool call
  -> E2B/Boxlite remote /workspace
  -> SnapshotWorkspace after exec
  -> workspace.Store
  -> snapshot worker eventually materializes new revisions
```

This remains unchanged.

## Error Handling

Docker creation should fail fast when:

- materialization fails
- runtime directory creation fails
- runtime reconcile fails on fresh create
- Docker create/start fails
- `/workspace` probe fails

Runtime reconcile failure rules:

- A failed file copy must not leave a truncated destination file; copy through a temp file in the same directory and rename only after fsync/close succeeds where practical.
- If reconcile fails before updating runtime state, keep the previous state and do not advance `LastCatalogRevision`.
- If create-time reconcile fails, do not create or cache the Docker executor.
- If cache-hit rehydrate fails, return an error to the tool call rather than letting the sandbox operate on known-stale state.
- Conflict moves should be best-effort and logged; if a conflict path cannot be moved aside, fail the reconcile instead of overwriting unknown runtime data.

Hydrate and reconcile logs must include:

- `agent`
- `project`
- `session`
- `view_kind`
- `runtime_root`
- `materialized_root`
- `revision`
- `copied`
- `failed`
- `request_id` and `turn_id` through `logx` context handling

When post-exec sync sees missing catalog files after a failed exec, the current delete protection should remain: missing files must not be treated as user deletes unless the hydrate watermark proves the sandbox had observed them.

When post-exec sync sees extra runtime files, it must consult runtime state before uploading. Files marked `DeletedFromCatalog=true` are skipped unless their runtime metadata changed after the tombstone was written.

## Migration Plan

### Phase 1: Safety and Observability

- Add Docker `/workspace` read/write probe after create.
- Include materialized root, runtime root, and revision in Docker create logs.
- Change hydrate to return copy/failure counts.
- Prevent all-failed hydrate from marking the sandbox as hydrated.
- Do not support old revision-mounted Docker containers; development containers should be released and recreated.

Expected result: current failures become explicit and easier to diagnose.

### Phase 2: Stable Docker Runtime Root

- Add Docker runtime root resolver.
- Add `FASTCLAW_NODE_ID` / hostname-based node ID resolution for master node selection and diagnostics.
- Add per-scope runtime lock and runtime state file.
- Reconcile current materialized view into runtime root before Docker create.
- Mount runtime root into Docker instead of materialized root.
- Keep existing `LifecyclePool` sync behavior after exec.
- Ensure Docker cache hits do not materialize or reconcile when catalog revision or workspace watermark has not changed.
- Ensure Docker cache hits do reconcile before the next tool call when catalog revision or watermark advances.

Expected result: snapshot prune no longer invalidates Docker `/workspace`.

### Phase 3: Cleanup and Hardening

- Add optional stale runtime cleanup during executor release or idle eviction.
- Add metrics/logs for runtime reconcile duration and file counts.
- Revisit whether `retainSnapshotsPerView` should stay at `3` or increase for developer ergonomics.

Expected result: stable runtime behavior with bounded disk growth.

## Testing Strategy

### Unit Tests

Add focused tests for:

- Runtime root path does not contain revision.
- Runtime root differs across `(agentID, projectID, sessionID)` scopes.
- Runtime root path table matches agent, session, project, and project-session scope inputs.
- Materializer internal marker files are skipped during reconcile.
- Hydrate all-failed result does not mark a sandbox hydrated.
- Existing runtime files created by sandbox are not deleted by non-destructive reconcile.
- Docker cache hit does not call materialize or reconcile when revision/watermark is unchanged.
- Docker cache hit runs reconcile before returning executor when revision/watermark advances.
- Reconcile skips unchanged files by metadata.
- Reconcile serializes same-scope concurrent calls.
- Reconcile handles file-vs-directory conflicts without overwriting unknown runtime data.
- Catalog-deleted runtime files are tombstoned and not re-uploaded by post-exec sync.
- A sandbox rewrite after a tombstone is treated as an intentional new file.
- Concurrent materialize calls for the same shared revision do not share or delete the same temp directory.

### Integration Tests

Add or extend Docker-backed tests where available:

1. Create sandbox at revision `1`.
2. Add files until materialized revisions advance and old revisions are pruned.
3. Verify the existing Docker container can still write and read `/workspace`.
4. Verify post-exec sync writes files back to catalog.

Add a multi-node simulation without real NAS:

1. Use one shared `workspace-materialized` root.
2. Use two different `FASTCLAW_WORKSPACE_RUNTIME_ROOT` values.
3. Verify both nodes reuse the same materialized revision source.
4. Verify each node writes to a different `<runtime-root>/docker/...` root.
5. Verify catalog sync from node A can be reconciled into node B before node B's next tool call.
6. Trigger concurrent materialize for the same view revision and verify the ready root is complete and no stale fixed `.tmp` directory is required.
7. Configure node A as `FASTCLAW_MASTER_NODE_ID` and verify node B skips materialized prune.

### Manual Verification

In a development environment:

1. Start a Docker sandbox for a session.
2. Confirm Docker create log mounts `<runtime-root>/docker/...`, not `workspace-materialized/.../<revision>`.
3. Upload or generate enough files to advance revisions beyond retention.
4. Confirm old materialized directories are pruned.
5. Confirm existing container still passes:

```sh
probe_dir=/workspace/.fastclaw-probe
mkdir -p "$probe_dir" &&
printf ok > "$probe_dir/write-test" &&
test "$(cat "$probe_dir/write-test")" = ok
```

6. Run a normal tool command that writes `/workspace/manual-sync-check.txt` and confirm it appears in the workspace catalog after post-exec sync.
7. Delete a catalog file from the UI/API and confirm the next Docker tool call does not see it and does not re-upload it unless the sandbox writes it again.
8. In a two-node or simulated two-node setup with shared `FASTCLAW_HOME`, confirm Docker create logs include different runtime roots.
9. Confirm only the configured master node logs materialized prune activity.

## Compatibility

### Historical Data

No historical data compatibility is required. The implementation may assume all new Docker sandboxes use the stable runtime root. Existing development containers and old runtime directories can be removed manually or by normal lifecycle cleanup.

### Docker

Docker behavior changes intentionally: live `/workspace` becomes stable across catalog revisions.

This should improve:

- long-running tool sessions
- browser daemon warm state
- local server processes
- generated file visibility after sync

With NAS-backed `FASTCLAW_HOME`, Docker runtime directories should normally be host-local through `FASTCLAW_WORKSPACE_RUNTIME_ROOT` and are still node-owned by path. A node switch recreates the Docker container on the new node and restores files from catalog/materialized cache, but it does not migrate live processes.

### E2B and Boxlite

No behavior change is required.

They continue using materialized workspace only as a source bundle at sandbox creation time. Because they do not bind-mount local materialized directories, snapshot prune does not invalidate their remote `/workspace`.

### Workspace Catalog

No schema or API change is required.

The catalog remains the durable source of truth. Runtime workspace directories are local implementation detail for Docker only.

### NAS Deployment

NAS-backed `FASTCLAW_HOME` is supported with these assumptions:

- `FASTCLAW_NODE_ID` is unique per FastClaw node when master node selection is enabled.
- `FASTCLAW_MASTER_NODE_ID` is set to exactly one node ID in production NAS deployments.
- `FASTCLAW_WORKSPACE_RUNTIME_ROOT` is set to a host-local directory for production Docker runtime mounts, unless the operator explicitly accepts NAS-backed live runtime behavior.
- If `FASTCLAW_WORKSPACE_RUNTIME_ROOT` is placed on NAS, its value is manually unique per node.
- Each node's Docker daemon can mount the runtime root path using the same absolute path visible to the FastClaw process.
- NAS supports atomic rename for files within the same directory.
- NAS permissions allow FastClaw nodes to read shared catalog, blob, skill, and materialized files.
- The runtime root permissions allow the Docker run UID/GID to read and write runtime roots.
- If multiple FastClaw processes share the same runtime root, filesystem locks are enabled for reconcile/state writes.

## Risks

### Runtime Directory Drift

A stable runtime directory can drift from catalog if sync fails. This already exists conceptually for live sandboxes, but the stable directory makes it more visible.

Mitigation:

- keep post-exec sync
- log sync failures with context
- reconcile from catalog on fresh container creation
- avoid destructive deletion during non-fresh reconcile

### Disk Growth

Runtime directories may accumulate files if containers are released without cleanup.

Mitigation:

- sync before release
- delete the runtime directory after successful release for simple correctness
- or keep warm cache with an age-based cleanup policy in a later pass

### NAS Semantics

NAS sharing improves cache reuse but introduces distributed filesystem risks: slower metadata walks, stale client caches, permission drift, and non-local lock behavior.

Mitigation:

- prefer catalog revision checks before NAS walks
- keep live runtime roots host-local or manually node-unique
- use temp file + same-directory rename for state and file replacement
- use unique materialize temp roots or a shared materialize lock
- run shared materialized prune only on `FASTCLAW_MASTER_NODE_ID`
- log `runtime_root` and, when available, `node_id`
- document NAS requirements in deployment config

### Partial Hydrate Ambiguity

If some files copy and some fail, the sandbox may observe a partial workspace.

Mitigation:

- return hydrate counts
- log partial failure
- avoid marking all-failed hydrate as successful
- prefer host-side reconcile for Docker creation where possible

## Acceptance Criteria

1. Docker create logs show `/workspace` mounted from `<runtime-root>/docker/...`, not from `workspace-materialized/.../<revision>`.
2. Existing Docker containers remain usable after materialized snapshot prune.
3. Docker `/workspace` read/write probe failure prevents executor caching.
4. `workspace hydrate: sandbox write failed` cannot be followed by a misleading successful hydrate marker when all files failed.
5. E2B and Boxlite tests or smoke checks still hydrate current workspace content into remote `/workspace`.
6. Logs for create, hydrate, reconcile, probe, and sync carry request and turn context when called from a turn.
7. Docker cache hits avoid full materialize, full runtime reconcile, and Docker probe when catalog revision or workspace watermark is unchanged.
8. Initial and rehydrate reconcile skip unchanged files using metadata before reading or writing file contents.
9. Same-scope concurrent reconcile calls are serialized.
10. UI/API catalog deletes remove catalog-owned runtime files before the next tool call and do not get re-uploaded as ghost files.
11. With shared `FASTCLAW_HOME`, different nodes use host-local or manually node-unique Docker runtime roots under `<runtime-root>/docker/...`.
12. A node switch can recreate Docker from shared catalog/materialized state without depending on the previous node's live runtime directory.
13. Shared `workspace-materialized` construction is safe under concurrent materialize calls from multiple nodes.
14. In NAS mode, only the configured `FASTCLAW_MASTER_NODE_ID` performs materialized prune; other nodes skip prune and log the skip at debug level.
