# DirectFS Skill Priority Design

Author: wwj

## Status

Design proposal. This document extends the DirectFS workspace-store design by
separating workspace file ownership from skill file ownership when DirectFS is
the preferred storage mode.

## Context

The current skill synchronization model was built for the catalog/object-store
workspace backend. In that model, local skill directories may be pod-local, so
FastClaw mirrors installed, uploaded, or edited skills into `workspace.Store`
as remote bundles and drafts:

- published skill bundle:
  `skill-bundles/<skill>/bundle.tar.gz`
- published skill manifest:
  `skill-bundles/<skill>/manifest.json`
- active skill draft:
  `skill-drafts/<skill>/...`

The workspace-store owner is synthetic for non-agent scopes:

- `_global` for platform/global skills
- `_user_<uid>` for per-user skills
- `<agentID>` for per-agent skills

This is useful when `workspace.Store` is the only shared storage layer.
However, in DirectFS deployments the operator can place `FASTCLAW_HOME` itself
on the same shared filesystem as the runtime pods. In that deployment,
FastClaw already has shared authoritative skill directories:

```text
$FASTCLAW_HOME/skills
$FASTCLAW_HOME/users/<uid>/skills
$FASTCLAW_HOME/agents/<agentID>/agent/skills
```

If these directories are shared across pods, then the `_global`,
`_user_<uid>`, and agent-owned `skill-bundles` trees under
`FASTCLAW_WORKSPACE_STORE_ROOT` are no longer the natural source of truth.
Keeping them active creates a second representation of the same skills:
expanded directories under `FASTCLAW_HOME`, and archive/draft objects under
DirectFS workspace storage.

## Problem

DirectFS is intended to make filesystem state authoritative. But current skill
code still treats `workspace.Store` as the cross-pod skill synchronization
channel even in DirectFS mode. That causes these issues:

1. `FASTCLAW_WORKSPACE_STORE_ROOT/agents/_user_<uid>/...` appears even though
   user skills already live under `$FASTCLAW_HOME/users/<uid>/skills`.
2. Install/upload/publish flows may write a local expanded skill and then also
   publish `skill-bundles` into DirectFS.
3. Skill editing writes local draft files and may also persist
   `skill-drafts` through workspace store.
4. Each skill load path may hydrate or mirror bundles even when
   `$FASTCLAW_HOME` is already shared.
5. The boundary between "workspace files" and "skill files" becomes unclear:
   DirectFS workspace storage starts carrying skill synchronization metadata
   that is not user workspace output.

This does not usually mean every edit repacks a bundle. Current behavior is
more limited:

- editing a skill file writes draft objects, not a published bundle;
- publishing a draft creates a bundle once;
- installing or uploading a skill creates a bundle once;
- `MirrorSkillsUp` only packages local skill directories that are absent from
  remote workspace store.

Even so, the bundle/draft path is redundant in DirectFS-first deployments and
should not be the default DirectFS behavior.

## Goals

1. Make DirectFS mode prefer filesystem skill directories under
   `FASTCLAW_HOME`.
2. Stop writing `_global`, `_user_<uid>`, and agent skill bundle/draft objects
   into `FASTCLAW_WORKSPACE_STORE_ROOT` when DirectFS owns workspace storage.
3. Keep catalog mode behavior unchanged.
4. Preserve existing skill precedence:
   agent skills > per-user skills > team skills > managed/global skills >
   extra dirs.
5. Preserve existing workspace file behavior for uploaded files, generated
   artifacts, session/project files, and sandbox workspace I/O.
6. Keep the design backend-neutral enough that DirectFS can be backed by
   a distributed filesystem, NFS, EFS, local disk, or another POSIX-like
   filesystem.

## Non-Goals

1. Removing skill bundle support globally.
2. Removing catalog-backed skill synchronization.
3. Changing where non-skill workspace files live in DirectFS.
4. Changing agent, user, session, config, auth, or provider database storage.
5. Migrating existing `_global` or `_user_<uid>` DirectFS skill bundle trees.
6. Redesigning the skill package format or skill runtime API.

## Recommended Approach

Introduce an explicit workspace backend capability:

```go
type SkillStorageMode string

const (
	SkillStorageWorkspaceBundles SkillStorageMode = "workspace_bundles"
	SkillStorageSharedHome       SkillStorageMode = "shared_home"
)
```

The workspace runtime exposes the effective mode:

- catalog backend: `SkillStorageWorkspaceBundles`
- DirectFS backend: `SkillStorageSharedHome`

This is intentionally a capability, not a hardcoded type check. The rest of
the code should not need to know whether the backend is `DirectFSStore`; it
only needs to know whether skill synchronization should use workspace bundles
or shared `FASTCLAW_HOME` directories.

## Alternatives Considered

### Alternative A: Keep Current Bundle Sync Everywhere

This is the smallest implementation. DirectFS continues to contain
`_global`, `_user_<uid>`, and agent skill bundle owners.

Pros:

- lowest code churn
- catalog and DirectFS keep identical skill-sync paths
- existing tests continue to describe both backends

Cons:

- DirectFS root contains duplicate skill state
- user-scope skills look like agent workspace owners
- install/publish still performs unnecessary bundle writes
- DirectFS is no longer a clean workspace-file store

This is not recommended for DirectFS-first deployments.

### Alternative B: Disable Workspace Bundle Sync in DirectFS Mode

DirectFS uses `FASTCLAW_HOME` skill directories as the source of truth.
Catalog continues to use workspace bundles.

Pros:

- matches the deployment model where `FASTCLAW_HOME` is shared
- removes `_user_` and `_global` skill metadata from DirectFS workspace root
- avoids unnecessary archive generation and hydrate/mirror passes
- keeps catalog behavior intact

Cons:

- requires skill code to branch on backend capability
- requires tests for both skill-storage modes
- assumes DirectFS deployments mount `FASTCLAW_HOME` consistently across pods

This is the recommended approach.

### Alternative C: Move DirectFS Skills Into Expanded Workspace Tree

DirectFS could store skills under
`FASTCLAW_WORKSPACE_STORE_ROOT/skills/...` as expanded directories instead of
under `FASTCLAW_HOME`.

Pros:

- one DirectFS root can hold both workspace files and skill files
- avoids tar bundle format

Cons:

- duplicates existing `FASTCLAW_HOME` skill path conventions
- requires broad changes to sandbox mounts, SkillsLoader, setup handlers, and
  skill tools
- blurs workspace artifact storage and runtime skill installation again

This is not recommended for the current architecture.

## Target Ownership Model

DirectFS-first mode should use these authoritative roots:

| Domain | Authoritative Root |
| --- | --- |
| Workspace files | `FASTCLAW_WORKSPACE_STORE_ROOT/agents/<agentID>/...` |
| Project/session runtime files | `FASTCLAW_WORKSPACE_STORE_ROOT/agents/<agentID>/projects/...` and `sessions/...` |
| Global skills | `$FASTCLAW_HOME/skills/<skill>/...` |
| User skills | `$FASTCLAW_HOME/users/<uid>/skills/<skill>/...` |
| Agent skills | `$FASTCLAW_HOME/agents/<agentID>/agent/skills/<skill>/...` |

DirectFS-first mode should not create these skill sync paths:

```text
FASTCLAW_WORKSPACE_STORE_ROOT/agents/_global/skill-bundles/...
FASTCLAW_WORKSPACE_STORE_ROOT/agents/_global/skill-drafts/...
FASTCLAW_WORKSPACE_STORE_ROOT/agents/_user_<uid>/skill-bundles/...
FASTCLAW_WORKSPACE_STORE_ROOT/agents/_user_<uid>/skill-drafts/...
FASTCLAW_WORKSPACE_STORE_ROOT/agents/<agentID>/skill-bundles/...
FASTCLAW_WORKSPACE_STORE_ROOT/agents/<agentID>/skill-drafts/...
```

Catalog mode keeps those workspace bundle paths because catalog deployments may
not have a shared `FASTCLAW_HOME`.

## Required Backend Capability

Add a small interface in `internal/workspace`:

```go
type SkillStorageMode string

const (
	SkillStorageWorkspaceBundles SkillStorageMode = "workspace_bundles"
	SkillStorageSharedHome       SkillStorageMode = "shared_home"
)

type SkillStorageModeProvider interface {
	SkillStorageMode() SkillStorageMode
}
```

Expected implementations:

- `CatalogBackedStore.SkillStorageMode()` returns
  `SkillStorageWorkspaceBundles`.
- `DirectFSStore.SkillStorageMode()` returns `SkillStorageSharedHome`.

Callers should use a helper:

```go
func UsesSharedHomeSkills(ws workspace.Store) bool
```

The helper should default to `false` for unknown stores, preserving existing
bundle-sync behavior unless a backend explicitly opts into shared-home skills.

## Call Sites To Change

### SkillsLoader

Current behavior:

- hydrates global skills from workspace store
- hydrates agent skills from workspace store
- hydrates user skills from workspace store
- mirrors new local user skills back up to workspace store

DirectFS shared-home behavior:

- skip all `HydrateSkillsDown` calls
- skip `MirrorSkillsUp`
- scan the normal local/shared `FASTCLAW_HOME` directories directly

Catalog behavior remains unchanged.

### Gateway UserSpace Loading

Current behavior in `internal/gateway/userspace.go` hydrates agent and global
skills before constructing the manager.

DirectFS shared-home behavior:

- do not hydrate agent/global skills from workspace store
- rely on `$FASTCLAW_HOME/agents/<agentID>/agent/skills` and
  `$FASTCLAW_HOME/skills`

Catalog behavior remains unchanged.

### Setup Skill Install And Upload

Current behavior:

- install/upload writes the expanded skill into the selected local directory
- then publishes a bundle into workspace store
- if bundle publish fails, local install may be rolled back

DirectFS shared-home behavior:

- install/upload writes the expanded skill into the selected
  `FASTCLAW_HOME` directory
- do not publish a workspace bundle
- do not roll back a successful local install because of skipped bundle sync

Catalog behavior remains unchanged.

### Agent Skill Tools

Current behavior:

- `install_skill` publishes a workspace bundle after install
- `publish_skill` publishes the draft as a workspace bundle
- file writes under `skills/<name>/...` write through
  `WriteSkillDraftFile`, which persists draft files into workspace store

DirectFS shared-home behavior:

- install writes to the shared user or agent skill directory only
- `publish_skill` should publish local draft into the local expanded skill
  directory only
- draft file writes should persist only under the local `.skill-drafts`
  directory, not through workspace store

Catalog behavior remains unchanged.

### Skill File Download / Preview

Current behavior:

- checks local skill files first
- may check remote workspace store with `hasRemoteSkill`
- may hydrate from workspace store before reading

DirectFS shared-home behavior:

- check only local/shared `FASTCLAW_HOME` skill directories
- do not use `hasRemoteSkill`
- do not hydrate before reading

Catalog behavior remains unchanged.

### Skill List And Delete APIs

Current behavior:

- list paths may hydrate from workspace store
- delete paths delete local skill directories and remote bundle/draft objects

DirectFS shared-home behavior:

- list from local/shared `FASTCLAW_HOME` directories
- delete local/shared directories and local drafts
- do not delete workspace-store bundle/draft objects for `_global`,
  `_user_<uid>`, or agent skill owners

Catalog behavior remains unchanged.

## Data Flow

### Catalog Mode

```text
install/upload/edit/publish
  -> local pod skill dir
  -> workspace.Store skill-bundles / skill-drafts
  -> other pods HydrateSkillsDown
  -> local pod skill dirs
```

### DirectFS Shared-Home Mode

```text
install/upload/edit/publish
  -> shared FASTCLAW_HOME skill dir
  -> all pods see the same filesystem tree
```

No DirectFS workspace-store bundle object is required.

## Error Handling

Catalog mode should keep current error behavior:

- install/upload should fail if the workspace bundle publish fails after local
  commit, and the local commit should roll back when possible.
- hydrate errors should be logged and should not necessarily block all skill
  loading.

DirectFS shared-home mode should treat local filesystem writes as authoritative:

- install/upload fails only if the local shared skill directory write fails.
- skipped bundle publishing is not an error.
- skipped hydrate/mirror is not logged as a warning.
- if `FASTCLAW_HOME` is not shared across pods, that is an operator
  deployment error; the system should document the requirement rather than
  silently falling back to workspace bundle sync.

## Configuration

No new user-facing configuration is required for the first implementation.
The effective mode is derived from the workspace backend:

```text
FASTCLAW_WORKSPACE_STORE_TYPE=catalog
  -> skill storage mode: workspace_bundles

FASTCLAW_WORKSPACE_STORE_TYPE=directfs
  -> skill storage mode: shared_home
```

Operational requirement for DirectFS shared-home mode:

```text
FASTCLAW_HOME must be mounted on shared persistent storage if multiple pods
need to share installed or edited skills.
```

If an operator intentionally wants DirectFS workspace files but pod-local
skills, that is a separate deployment mode and should be introduced with an
explicit config flag later. It should not be the default DirectFS behavior.

## Backward Compatibility

Existing DirectFS roots may already contain `_global` or `_user_<uid>` skill
bundle data from earlier builds. The first implementation should ignore those
paths in DirectFS shared-home mode; it does not need to delete them.

This avoids destructive cleanup and allows rollback to older builds if needed.
A separate cleanup command can be added later after operators confirm that
`FASTCLAW_HOME` contains the expected expanded skill directories.

Catalog mode continues to read and write the existing workspace bundle data.

## Testing Strategy

Add focused tests for capability and behavior:

1. `CatalogBackedStore` returns `workspace_bundles`.
2. `DirectFSStore` returns `shared_home`.
3. `SkillsLoader` in shared-home mode does not call hydrate or mirror.
4. setup install/upload in shared-home mode commits local files without
   writing `skill-bundles`.
5. agent `install_skill` and `publish_skill` skip `PublishSkillBundle` in
   shared-home mode.
6. skill draft file writes in shared-home mode do not create
   `skill-drafts` objects in workspace store.
7. skill preview/download in shared-home mode reads from local/shared skill
   directories without checking remote workspace store.
8. catalog mode tests continue to assert bundle/draft writes.

Add one integration-style DirectFS test:

- configure `FASTCLAW_WORKSPACE_STORE_TYPE=directfs`
- set `FASTCLAW_HOME` and `FASTCLAW_WORKSPACE_STORE_ROOT` to different temp
  directories
- install or publish a user skill
- assert files exist under `$FASTCLAW_HOME/users/<uid>/skills`
- assert no `_user_<uid>/skill-bundles` or `_user_<uid>/skill-drafts` paths are
  created under `FASTCLAW_WORKSPACE_STORE_ROOT`

## Rollout Plan

1. Add skill storage mode capability to workspace backends.
2. Gate hydrate/mirror/publish/draft remote writes on the capability.
3. Keep catalog behavior unchanged.
4. Add DirectFS shared-home tests.
5. Document the DirectFS operational requirement that `FASTCLAW_HOME` is shared
   when multi-pod skill sharing is required.
6. Deploy with no automatic deletion of existing `_user_` or `_global`
   DirectFS skill paths.

## Open Follow-Up

A future cleanup command can remove DirectFS skill bundle/draft owners after a
successful shared-home validation:

```text
FASTCLAW_WORKSPACE_STORE_ROOT/agents/_global
FASTCLAW_WORKSPACE_STORE_ROOT/agents/_user_<uid>
FASTCLAW_WORKSPACE_STORE_ROOT/agents/<agentID>/skill-bundles
FASTCLAW_WORKSPACE_STORE_ROOT/agents/<agentID>/skill-drafts
```

That cleanup should be explicit, dry-run by default, and separate from the
behavioral change in this design.
