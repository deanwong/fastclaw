# Database Store Split Design

Author: wwj

## Status

Requirement design proposal. This document defines how to split the oversized
`internal/store/database.go` file while preserving the existing `store` package,
public methods, SQL behavior, and tests. Implementation is intentionally out of
scope for this document.

## Context

`internal/store/database.go` currently contains about 4,500 lines. It mixes:

- SQL driver setup and `DBStore` lifecycle methods.
- DDL and migration orchestration.
- Dialect-specific schema helpers.
- DML implementations for users, sessions, agents, files, channels, configs,
  cron jobs, leases, projects, and goals.
- Shared scan, pagination, ID, and SQL helper functions.

The file is hard to review because unrelated changes appear in the same large
diff. DDL changes and business query changes also sit next to each other, which
makes it easier to accidentally touch migration code while editing a DML method.

The repository already keeps related SQL implementations in separate files such
as `workspace_fs_usage_sql.go`, `workspace_fs_quota_sql.go`, and
`system_lease.go`. The split should follow that same package-local pattern
instead of introducing a new import path.

## Goals

1. Keep the Go package path unchanged: all split files remain in
   `internal/store` with `package store`.
2. Isolate DDL and migrations from DML methods.
3. Split DML by domain module so future edits usually touch one focused file.
4. Preserve all exported APIs, method receivers, SQL statements, and runtime
   behavior.
5. Keep the change reviewable as a mechanical move first, not a semantic
   refactor.
6. Stay within project file-size guidance for newly produced files where
   practical.

## Non-Goals

1. Creating a new `internal/store/database` subpackage.
2. Changing the `Store` interface.
3. Changing table schemas, indexes, migration order, or DDL contents.
4. Rewriting SQL, adding query builders, or changing transaction boundaries.
5. Renaming exported records or store methods.
6. Moving already separated files such as `system_lease.go` or
   `workspace_fs_usage_sql.go`.

## Recommended Approach

Use same-package file splitting. Keep `DBStore` in `internal/store`, and move
functions into focused `database_*.go` files. This creates a database package in
the practical Go sense: a set of cohesive files under the existing `store`
package, without changing import paths or call sites.

This is preferred because it gives most of the readability benefit with the
lowest behavior risk. The implementation can be verified by `gofmt` and the
existing store tests because method sets and package-level helpers remain
available across files.

## Alternatives Considered

### Alternative A: Three Large Files

Split into `database_core.go`, `database_schema.go`, and `database_dml.go`.

Pros:

- Smallest mechanical move.
- Lowest chance of misplacing helpers.

Cons:

- `database_dml.go` would still be very large.
- Future user/session/cron/config changes would continue to collide.
- It only partially solves the current maintainability problem.

This is not recommended.

### Alternative B: Same Package, Module-Level DML Files

Keep `package store`, isolate schema code, and split DML by domain module.

Pros:

- No import path or API changes.
- Clear DDL/DML boundary.
- Review diffs become domain-local.
- Consistent with existing package-local SQL files.

Cons:

- More files than the current layout.
- Requires careful helper placement so shared functions do not drift into
  module files.

This is the recommended approach.

### Alternative C: New `internal/store/database` Subpackage

Move `DBStore` and SQL implementations into a child package.

Pros:

- Stronger package boundary.
- Could make `internal/store` purely interface/types in the long term.

Cons:

- Requires import-path changes and more wiring.
- Risks import cycles because records and interfaces currently live in
  `internal/store`.
- Expands scope beyond a mechanical split.

This is not recommended for the first pass.

## Target File Layout

### Core

`internal/store/database_core.go`

Owns database construction and receiver-independent core helpers:

- `DBStore`
- `NewDBStore`
- `DB`
- `Dialect`
- `Close`
- `driverName`
- `ph`
- `isUniqueViolation` if no narrower file needs to own it

This file should remain small and should not contain table-specific DDL or DML.

### Schema and Migration

`internal/store/database_schema.go`

Owns all DDL, schema compatibility, and migration helpers:

- `Migrate`
- all `migrate*` methods currently in `database.go`
- `migrationSQL`
- `tableExists`
- `tableHasColumn`
- `sqliteSingleColumnPrimaryKey`
- `quoteSQLIdent`

This file is the only place that should contain `CREATE TABLE`, `CREATE INDEX`,
`ALTER TABLE`, and schema rebuild logic unless a future migration is deliberately
split into a dedicated migration file.

### Shared Query Helpers

`internal/store/database_helpers.go`

Owns helpers shared across multiple DML modules:

- `normalizePaging`
- `queryPage`
- `scanErr`
- `parseTimeString`
- generic row scanner interfaces if needed by multiple modules
- small conversion helpers used by several modules

Helpers that are used by only one module should stay in that module's file.

### Users and Auth

`internal/store/database_users.go`

Owns user records and user administration DML:

- `scanUser`
- `CreateUser`
- `GetUser`
- `GetUserByLogin`
- `GetUserByExternal`
- `ListUsers`
- `ListUsersPage`
- `UpdateUser`
- `DeleteUser`
- `CountUsers`

`internal/store/database_auth.go`

Owns login-session, external-identity, and API-key DML:

- `scanExternalIdentity`
- `GetExternalIdentity`
- `GetExternalIdentityByUser`
- `UpsertExternalIdentity`
- `CreateWebSession`
- `GetWebSession`
- `DeleteWebSession`
- `DeleteExpiredWebSessions`
- `ListAPIKeys`
- `GetAPIKey`
- `CreateAPIKey`
- `DeleteAPIKey`
- `RotateAPIKey`
- `LookupAPIKeyByHash`
- `SetAPIKeyAgents`
- `ListAPIKeyAgents`
- `APIKeyCanAccessAgent`

External identities are grouped here because they are part of authentication
lookup behavior, even though they reference users.

### Agents, Groups, and ACL

`internal/store/database_agents.go`

Owns agent, group, and ACL DML:

- `normalizeAgentRecord`
- `ListGroups`
- `GetGroup`
- `SaveGroup`
- `DeleteGroup`
- `ListGroupMembers`
- `SetGroupMembers`
- `UserInGroup`
- `ListAgentACL`
- `ReplaceAgentACL`
- `UserCanAccessAgentACL`
- `ListAgents`
- `GetAgent`
- `SaveAgent`
- `DeleteAgent`
- `ListAllAgents`
- `scanAgents`

Groups and ACLs stay with agents because their storage methods exist to control
agent access.

### Sessions

`internal/store/database_sessions.go`

Owns session, session message, session event, and session archive DML:

- `GetSession`
- `SaveSession`
- `ListSessions`
- `ListSessionOwnerPairs`
- `ListAdminChatSessionsPage`
- `LookupSessionOwner`
- `LookupSessionTriple`
- `LookupSessionProject`
- `ResolveActiveSessionKey`
- `GetSessionArchive`
- `SaveSessionArchive`
- `ListSessionArchiveCandidates`
- `scanSessionArchive`
- `DeleteSession`
- `AppendSessionMessage`
- `AppendSessionEvent`
- `ListSessionEventsSince`
- `LatestSessionEventSeq`
- `ListSessionMessages`
- `CountChatterUserMessages`
- `RenameSession`
- `MoveSession`

This file may be one of the larger DML files, but keeping archive/messages/events
with sessions avoids splitting tightly coupled session-key logic across several
files.

### Agent Files

`internal/store/database_agent_files.go`

Owns agent identity and memory file DML:

- `GetAgentFile`
- `GetAgentFileExact`
- `SaveAgentFile`
- `DeleteAgentFile`
- `ListAgentFiles`

### Channels and Configs

`internal/store/database_channels.go`

Owns dedicated channel table DML:

- `ListChannels`
- `ListAllChannels`
- `ListChannelsByUser`
- `GetChannel`
- `SaveChannel`
- `DeleteChannel`
- `LookupChannel`
- `randomChannelID`
- `boolToInt` if it remains channel-only
- `scanChannelRow`
- `scanChannels`

`internal/store/database_configs.go`

Owns config-table DML and legacy channel compatibility:

- `ListConfigs`
- `ListConfigsByUser`
- `QueryAllConfigs`
- `GetConfig`
- `GetConfigByName`
- `SaveConfig`
- `DeleteConfig`
- `LookupChannelByCredential`
- `randomConfigID`
- `configRowID`
- `scanConfigRow`
- `scanConfigs`
- `channelRecordToLegacyConfig`

The legacy channel compatibility bridge stays with configs because it returns a
`ConfigRecord`.

### Cron and Channel Leases

`internal/store/database_cron.go`

Owns cron job DML:

- `ListCronJobsByOwner`
- `ListCronJobsByAgent`
- `GetCronJob`
- `SaveCronJob`
- `DeleteCronJob`
- `GetDueCronJobs`
- `ClaimDueCronJobs`
- `getDueCronJobsLimit`
- `LockCronJob`
- `UpdateCronJobRun`
- `IncrementCronJobFailure`
- `GetNextDueTime`
- `scanCronJobs`

`internal/store/database_channel_leases.go`

Owns channel lease DML currently in `database.go`:

- `AcquireChannelLease`
- `RenewChannelLease`
- `ReleaseChannelLease`

`system_lease.go` should remain separate because it is already focused.

### Projects and Goals

`internal/store/database_projects.go`

Owns project DML:

- `ListProjects`
- `GetProject`
- `SaveProject`
- `DeleteProject`
- `CountProjectSessions`

`internal/store/database_goals.go`

Owns goal DML:

- `CreateGoal`
- `GetGoalBySession`
- `UpdateGoal`
- `DeleteGoal`
- `scanGoal`

## Migration Strategy

The implementation should be a mechanical move:

1. Create the target `database_*.go` files with `package store`.
2. Move functions without changing function bodies unless needed for imports.
3. Keep import lists minimal per file after the move.
4. Run `gofmt` on touched Go files.
5. Verify the package builds and tests.

No SQL statements, exported names, method receivers, or call sites should change
in this pass.

## Import and Helper Rules

- Every new file should import only what its functions need.
- Prefer package-private helpers in the narrowest file that uses them.
- If two or more module files need the same helper, place it in
  `database_helpers.go`.
- Do not introduce a new abstraction layer or repository type during this split.
- Do not change `Store` interface ordering as part of the split.

## Risks and Controls

### Risk: Hidden Behavior Change From Accidental SQL Edits

Control: Treat the split as move-only. Review should check that SQL strings and
method bodies are unchanged except imports and formatting.

### Risk: Helper Misplacement Causes Compile Failures

Control: Compile after the split. Same-package files can reference unexported
helpers, so failures should be direct missing-symbol or unused-import errors.

### Risk: DDL Order Changes

Control: Keep `Migrate` and `migrationSQL` contents in `database_schema.go`
without reordering statements or migration calls.

### Risk: New Files Become Too Large

Control: If a module file would exceed the project size guidance, split by a
natural subdomain while preserving this design's top-level grouping. For example,
session methods may later split into `database_sessions.go`,
`database_session_messages.go`, and `database_session_archive.go` if needed.

## Validation

Minimum validation after implementation:

```sh
go test ./internal/store
```

If the mechanical split touches imports used by cross-package tests or reveals a
package-level build issue, expand validation to:

```sh
go test ./internal/...
```

The expected result is identical test behavior before and after the split.

## Acceptance Criteria

1. `internal/store/database.go` no longer contains mixed DDL and DML
   responsibilities.
2. DDL and migration logic live in `database_schema.go`.
3. DML methods are distributed by module according to the target file layout.
4. External callers still use `store.NewDBStore` and `*store.DBStore` unchanged.
5. `var _ Store = (*DBStore)(nil)` still passes.
6. Store tests pass with no schema or query behavior changes.

