# Enterprise Gateway Auth Design

## Goal

Add lightweight enterprise-grade unified authentication for employees coming through a trusted upstream gateway.

The gateway authenticates the human and forwards a stable employee identifier (`workcode`) in HTTP headers. FastClaw trusts the gateway's assertion, but only accepts the request if the employee has already been synchronized into the local database. The runtime must stay loosely coupled:

- no new runtime config file system
- no automatic user creation on request
- no reuse of `app_user` for employees
- minimal impact on existing `session` and `apikey` paths

## Non-Goals

- No migration plan for historical installs
- No generic plugin marketplace for auth providers
- No runtime self-registration for enterprise users
- No replacement of existing `apikey` auth for programmatic clients

## Requirements

1. Enterprise employees use the existing `role=user`.
2. Upstream gateway auth is a third auth entrypoint alongside `session` and `apikey`.
3. Request handling must extract a canonical `workcode` before user lookup.
4. `workcode` extraction must be code-decoupled from auth:
   - different header names may be used
   - some headers may be plaintext
   - some headers may require decryption or signature verification
   - resolution must run as an ordered chain
5. If a resolver matches its header format but decoding/verification fails, the request must fail immediately.
6. If no resolver matches, the request falls back to existing `session` / `apikey` auth.
7. If `workcode` is resolved but not synchronized locally, reject with "user not found".
8. Enterprise users must not be able to manage local profile/password data.
9. The frontend must hide profile/password entry points for enterprise-managed users.

## Proposed Design

### 1. Identity Model

Keep `users` as the single internal identity table. Enterprise employees remain normal `role=user` rows with internal `u_xxx` ids.

Add a lightweight external mapping table:

- `provider`
- `external_id`
- `user_id`
- `status`
- `profile_json`
- `last_synced_at`
- `created_at`
- `updated_at`

For this feature the effective key is:

- `provider = "corp_gateway"`
- `external_id = <workcode>`

Recommended addition on `users`:

- `auth_source`
  - `local`
  - `corp_gateway`

This avoids inferring enterprise-managed status indirectly from mapping-table existence on every request and gives the frontend/backoffice a clear signal.

### 2. Auth Flow

Add a new auth method:

- `AuthMethod = "gateway"`

Authentication order:

1. Check whether the request should be treated as gateway-auth eligible.
2. Run the `WorkcodeResolverChain`.
3. If a resolver returns `(matched=true, err!=nil)`, reject the request.
4. If a resolver returns `(matched=true, workcode)`, perform local user lookup.
5. If user lookup succeeds, build `auth.Identity{AuthMethod:"gateway", UserID:<u_xxx>, Role:"user"}`.
6. If the chain fully misses, fall back to existing `session` / `apikey` resolution.

This keeps enterprise auth additive rather than invasive.

### 3. Workcode Resolver Chain

Do not hardcode header parsing into `auth.Resolver`.

Introduce a small internal module, e.g. `internal/enterpriseauth`, with:

```go
type WorkcodeResolver interface {
    Resolve(r *http.Request) (workcode string, matched bool, err error)
}
```

And a chain:

```go
type ResolverChain struct {
    resolvers []WorkcodeResolver
}
```

Execution semantics:

- `matched=false`: this resolver does not apply, continue
- `matched=true, err=nil`: success, stop and return workcode
- `matched=true, err!=nil`: hard fail, stop and reject

Examples of resolver implementations:

- `PlainHeaderResolver`
- `EncryptedHeaderResolver`
- `SignedPayloadHeaderResolver`

The chain is assembled in code at startup. No new config file system is introduced.

### 4. Local User Lookup

Add a `GatewayUserResolver`-style component whose only job is:

- take `workcode`
- read `external_identities(provider="corp_gateway", external_id=workcode)`
- load referenced `users` row
- verify user is active

Failure behavior:

- mapping missing: reject as user not found
- user disabled: reject
- malformed duplicate mappings: reject and log

No runtime auto-create is allowed.

### 5. Sync Job

Enterprise sync is separate from real-time auth.

Responsibilities:

- fetch the enterprise user directory
- upsert `external_identities`
- create `users(role=user, auth_source=corp_gateway)` when a mapped user does not yet exist
- refresh cached display fields on `users` when desired
- disable local users whose enterprise state is disabled

The sync job is the only supported creation path for enterprise-managed users.

Real-time requests must never create or repair users.

### 6. UI and Account Management

Enterprise-managed users must not manage local account profile/password state.

Backend:

- reject password changes for `auth_source=corp_gateway`
- reject self-service profile updates for `auth_source=corp_gateway`

Frontend:

- `GET /api/me` should expose enough state to drive UI hiding
- recommended fields:
  - `authMethod`
  - `authSource`
  - `managedByGateway`

UI behavior:

- hide `Profile`
- hide `Password`
- do not show local account-management affordances

The backend still enforces 403 even when the frontend hides these entries.

### 7. Interaction With Existing Auth Models

#### Session auth

Unchanged for local users.

Enterprise gateway auth does not replace cookie sessions globally. It is an additional entrypoint.

#### API key auth

Unchanged.

`apikey` continues to serve programmatic clients and continues to support `app_user` for downstream end-user partitioning.

#### app_user

Must not be reused for enterprise employees.

`app_user` remains the downstream end-user identity mechanism for API-key and IM-channel flows. Enterprise employees are first-class `user` rows.

## Module Boundaries

Keep the change set narrow:

- `internal/enterpriseauth`
  - workcode extraction chain
  - gateway user lookup
- `internal/auth`
  - invoke enterprise auth before fallback auth
  - build `auth.Identity`
- `internal/store` / `internal/users`
  - external identity persistence
  - user-source metadata
- `internal/setup` + frontend
  - expose `managedByGateway`-style flags
  - hide account-management UI

Business logic outside auth should continue to rely on `EffectiveUserID()` and remain unaware of `workcode`.

## Failure Semantics

### Resolver-level failures

- matched header but invalid payload/decryption/signature: reject immediately

### Lookup failures

- workcode resolved but no local mapping: reject with "user not found"
- user disabled: reject

### Non-gateway requests

- if no resolver matches, proceed to current `session` / `apikey` behavior

## Testing

### Unit tests

- `PlainHeaderResolver` success/miss
- encrypted/signed resolver success/miss/failure
- resolver-chain ordering
- hard-fail semantics after matched decode error
- gateway user lookup success/not-found/disabled

### Auth integration tests

- gateway auth success builds `AuthMethod=gateway`
- gateway miss falls back to session
- gateway miss falls back to apikey
- gateway decode failure does not fall back

### UI / handler tests

- `GET /api/me` exposes enterprise-managed flags
- profile/password endpoints reject gateway-managed users
- frontend hides profile/password menu for gateway-managed users

## Recommended Minimal Rollout Shape

1. Add external identity storage and query path.
2. Add resolver chain and gateway auth provider.
3. Add sync job integration.
4. Add `/api/me` managed-user flags.
5. Hide profile/password UI and enforce backend 403s.

This keeps the implementation lightweight, additive, and decoupled without introducing a general-purpose runtime config system.
