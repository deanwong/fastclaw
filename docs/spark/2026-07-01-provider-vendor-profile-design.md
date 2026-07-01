# Provider Vendor/Profile Design

## Context

The current LLM provider model stores one provider row per `configs.name`.
`configs.name` is also the runtime provider key used by model refs such as
`TalentsView/ark-code-latest`. In the same scope, creating another provider
with the same name overwrites the previous row because `configs` is unique on
`(kind, user_id, agent_id, name)`.

That blocks the intended use case: one vendor, multiple API keys, and different
model lists per key. The main example is `TalentsView`, where each key must keep
TalentsView/MaaS transport behavior such as the `USERID` header.

This design assumes the current environment is test-only, can be stopped, and
can run a one-time migration before the new code starts.

## Goals

- Support multiple provider profiles under the same vendor.
- Generate internal profile IDs automatically; users should not type them.
- Allow Chinese and other free-form text in the user-facing profile name.
- Keep scope override semantics consistent with the current implementation.
- Make TalentsView-specific defaults and headers depend on `vendorId`, not on the
  provider key string.
- Add a system-level vendor allowlist for creating new provider profiles.
- Migrate existing provider data to the new format instead of carrying long-term
  legacy compatibility.

## Non-Goals

- Do not add new provider/vendor database tables in the first phase.
- Do not expose "legacy" concepts in the UI.
- Do not support long-term implicit inference from old provider rows after
  migration.
- Do not rewrite bare model IDs that intentionally use the shared provider.

## Current Behavior

Provider rows live in `configs`:

```text
kind = provider
name = TalentsView
data = {"apiKey":"...","models":[...]}
```

Agent default models also live in `configs`:

```text
kind = setting
name = agents.defaults
data = {"model":"TalentsView/ark-code-latest"}
```

Some rows have bare model IDs:

```json
{"model":"ark-code-latest"}
```

Those do not reference a provider key directly. They fall back to the shared
provider selected by the user/system default.

Provider override order is currently:

```text
user-agent > agent > user > system
```

In storage terms:

```text
(user_id=X, agent_id=Y)
> (user_id="", agent_id=Y)
> (user_id=X, agent_id="")
> (user_id="", agent_id="")
```

The new design preserves this order for the same `profileId`.

## Data Model

Continue using `configs` for provider rows.

```text
kind = provider
name = <profileId>
data = ProviderConfig JSON
```

Extend `ProviderConfig`:

```go
type ProviderConfig struct {
    VendorID    string       `json:"vendorId"`
    ProfileID   string       `json:"profileId"`
    DisplayName string       `json:"displayName"`
    APIKey      string      `json:"apiKey"`
    APIBase     string      `json:"apiBase"`
    APIType     string      `json:"apiType,omitempty"`
    AuthType    string      `json:"authType,omitempty"`
    Models      []ModelEntry `json:"models,omitempty"`
}
```

Rules:

- `configs.name` is the stable runtime provider key.
- `ProviderConfig.ProfileID` must equal `configs.name`.
- `ProviderConfig.VendorID` is the authoritative vendor ID, for example
  `TalentsView`, `OpenAI`, `Anthropic`, or `Custom`.
- Vendor display names come from the vendor registry. They are not stored on
  individual provider rows.
- API responses may include `vendorDisplayName` so the UI does not have to
  duplicate registry label logic.
- `ProviderConfig.ProfileID` is system-generated. Users do not type it.
- `ProviderConfig.DisplayName` is the profile display name. It is user-facing,
  editable, and can contain Chinese or other non-key-safe characters.
- New code treats missing `vendorId`, missing `profileId`, or mismatched
  `profileId != configs.name` as a data error after migration.

Example:

```text
configs.name = talentsview_p7k3x9
```

```json
{
  "vendorId": "TalentsView",
  "profileId": "talentsview_p7k3x9",
  "displayName": "编程专用",
  "apiKey": "...",
  "apiBase": "",
  "apiType": "openai-chat",
  "authType": "bearer-token",
  "models": [
    { "id": "ark-code-latest", "name": "ark-code-latest" }
  ]
}
```

## Profile ID Generation

New provider profiles use:

```text
profileId = slug(vendorId) + "_" + random
```

Examples:

```text
talentsview_p7k3x9
openai_m4n8qd
anthropic_kt2p6v
custom_z8qr1a
```

Slug rules:

- Lowercase.
- Keep only `a-z`, `0-9`.
- Convert spaces, hyphens, and underscores to one `_`.
- Trim leading and trailing `_`.
- Use `custom` if the slug is empty.

The random suffix should be 6-8 base36 or hex characters. Generation should
check global provider rows for the same `name` and retry on conflict. Global
uniqueness is stronger than the database constraint and makes logs and model
refs easier to reason about.

## Vendor Registry

Add a small vendor registry in code. It defines supported vendor capabilities
and defaults:

```go
type ProviderVendor struct {
    ID              string
    DisplayName     string
    DefaultAPIBase  string
    DefaultAPIType  string
    DefaultAuthType string
    BuiltInAPIBase  bool
    LockedTransport bool
    WorkcodeHeader  string
}
```

Initial built-in vendors:

```text
TalentsView
OpenAI
OpenRouter
Anthropic
DeepSeek
Ollama
Mistral
Custom
```

TalentsView settings:

```text
ID = TalentsView
DefaultAPIBase = FASTCLAW_MAAS_API_BASE
DefaultAPIType = openai-chat
DefaultAuthType = bearer-token
BuiltInAPIBase = true
LockedTransport = true
WorkcodeHeader = USERID
```

Provider defaults and workcode header resolution must use `pc.VendorID`, not
`configs.name`.

## Vendor Allowlist

Add environment configuration:

```text
FASTCLAW_PROVIDER_VENDORS=TalentsView,Custom
```

Semantics:

- Restricts which vendors can be used when creating a new provider profile.
- Drives the UI vendor dropdown.
- Is enforced by `POST /api/providers`.
- Does not affect existing provider rows.
- Does not block editing, deleting, listing, or using existing provider rows
  whose vendor is no longer in the allowlist.
- First phase should not allow changing a profile's vendor from the UI.

If the environment variable is empty, use a safe default. For this deployment,
the intended value is `TalentsView,Custom`.

## API Contract

Keep existing routes:

```text
GET    /api/providers
POST   /api/providers
PUT    /api/providers/{id}
DELETE /api/providers/{id}
POST   /api/providers/{id}/test
```

`GET /api/providers` returns:

```json
{
  "providers": [
    {
      "id": "cfg_xxx",
      "scope": "system",
      "scopeId": "",
      "name": "talentsview_p7k3x9",
      "profileId": "talentsview_p7k3x9",
      "vendorId": "TalentsView",
      "vendorDisplayName": "TalentsView",
      "displayName": "编程专用",
      "apiBase": "https://...",
      "apiKey": "sk-****",
      "apiType": "openai-chat",
      "authType": "bearer-token",
      "models": [],
      "updatedAt": "..."
    }
  ]
}
```

`name` remains for compatibility with existing frontend code and equals
`profileId`.

Normal create request:

```json
{
  "scope": "user",
  "scopeId": "u1",
  "vendorId": "TalentsView",
  "displayName": "编程专用",
  "apiKey": "...",
  "models": [
    { "id": "ark-code-latest", "name": "ark-code-latest" }
  ]
}
```

Response:

```json
{
  "ok": true,
  "profileId": "talentsview_p7k3x9"
}
```

`POST /api/providers` should reject `vendorId` values not in
`FASTCLAW_PROVIDER_VENDORS`.

`PUT /api/providers/{id}` updates:

```text
displayName
apiBase
apiKey
apiType
authType
models
```

`PUT` must not change `profileId`. First phase should not allow changing
`vendorId`.

## Runtime Model References

Model references remain:

```text
<profileId>/<modelId>
```

Examples:

```text
talentsview_p7k3x9/ark-code-latest
openai_m4n8qd/gpt-5.5
```

Bare models remain valid:

```text
ark-code-latest
```

Rules:

- If the model contains `/`, the part before the first slash is the profile ID.
- If the model does not contain `/`, use the shared/default provider fallback.
- Migration updates only prefixed model refs.
- Migration does not update bare model IDs.

Provider map construction remains:

```go
map[string]config.ProviderConfig
```

The key is `configs.name`, which equals `ProviderConfig.ProfileID`.

## Scope Overlay Semantics

The current overlay order remains:

```text
user-agent > agent > user > system
```

Only identical profile IDs override.

Example preserving old override semantics after migration:

```text
system name=talentsview_legacy_talentsview
user   name=talentsview_legacy_talentsview
agent  name=talentsview_legacy_talentsview
```

Effective provider:

```text
agent > user > system
```

New profiles normally do not override because they get new random IDs:

```text
system name=talentsview_legacy_talentsview
user   name=talentsview_p7k3x9
agent  name=talentsview_x8m2qa
```

Effective provider map includes all three profiles.

## Migration Strategy

Use a stop-the-world migration before starting the new code.

Steps:

```text
1. Stop service.
2. Back up database.
3. Run provider profile migration with dry-run first.
4. Apply migration.
5. Start new code.
6. Validate provider list, agent model refs, and a TalentsView chat call.
```

Add a command:

```text
fastclaw provider migrate-profiles --dry-run
fastclaw provider migrate-profiles --execute
```

The migration has two jobs:

1. Convert provider rows to the new `vendorId/profileId/displayName` format.
2. Rewrite explicit model refs in `agents.defaults.data.model`.

### Provider Row Migration

For each `configs.kind='provider'` row without new-format fields, infer vendor
from the old `configs.name`:

```text
TalentsView or FASTCLAW_MAAS_PROVIDER_KEY -> TalentsView
openai -> OpenAI
anthropic -> Anthropic
openrouter -> OpenRouter
deepseek -> DeepSeek
ollama -> Ollama
mistral -> Mistral
otherwise -> Custom
```

Build one deterministic mapping per `(oldName, inferredVendorID)`:

```text
targetProfileId = slug(vendorId) + "_legacy_" + slug(oldName)
```

Examples:

```text
("TalentsView", "TalentsView") -> talentsview_legacy_talentsview
("openai", "OpenAI") -> openai_legacy_openai
```

If the target profile ID conflicts with an existing provider row that is not
part of the same legacy mapping, append a short hash to the mapping:

```text
talentsview_legacy_talentsview_a13f
```

The mapping must be planned globally before any writes. Every scope row with
the same `(oldName, inferredVendorID)` must get the same `targetProfileId`, so
the old override chain remains intact.

After migration, a provider row should look like:

```text
kind = provider
name = talentsview_legacy_talentsview
```

```json
{
  "vendorId": "TalentsView",
  "profileId": "talentsview_legacy_talentsview",
  "displayName": "TalentsView",
  "apiKey": "...",
  "apiBase": "",
  "apiType": "openai-chat",
  "authType": "bearer-token",
  "models": []
}
```

### Model Ref Migration

Scan:

```text
configs.kind = setting
configs.name = agents.defaults
data.model
```

If `data.model` contains `/`:

```text
oldProvider/modelId
```

and `oldProvider` appears in the provider mapping, rewrite to:

```text
targetProfileId/modelId
```

Do not rewrite bare model IDs:

```text
ark-code-latest
```

The dry-run output must include:

- Provider rows to migrate.
- `(oldName, vendorId) -> targetProfileId` mappings.
- Model refs to rewrite.
- Bare models skipped.
- Conflicts requiring hash suffixes.
- Rows already in new format.

## Post-Migration Strictness

After migration, runtime and API code should not silently infer old fields.

Invalid provider row conditions:

- Missing `vendorId`.
- Missing `profileId`.
- `profileId != configs.name`.
- Missing `displayName`.
- Unknown `vendorId` not present in the registry.

Handlers and runtime loaders should return a clear error:

```text
provider config is missing vendorId/profileId; run provider profile migration
```

This is intentional. It exposes missed migration data instead of hiding it
behind compatibility behavior.

## UI Behavior

Users see vendor and profile display names, not internal migration details.
Vendor display text comes from the vendor registry. Profile display text comes
from `ProviderConfig.DisplayName`.

Create flow:

```text
1. Choose vendor from FASTCLAW_PROVIDER_VENDORS.
2. Enter API key.
3. Enter or select models.
4. Optionally enter profile display name.
5. Save.
```

Users do not enter `profileId`.

If display name is empty:

```text
DisplayName = vendor display name
```

If there are existing profiles for that vendor in the same scope, UI may suggest:

```text
TalentsView #2
TalentsView #3
```

This is only a display name.

Provider list example:

```text
Vendor        Profile       Internal ID
TalentsView   编程专用       talentsview_p7k3x9
TalentsView   TalentsView   talentsview_legacy_talentsview
Custom        测试网关       custom_z8qr1a
```

The UI should not use or display the word `legacy`.

Model picker display:

```text
TalentsView / 编程专用 / ark-code-latest
```

Saved value:

```text
talentsview_p7k3x9/ark-code-latest
```

Bare model display should make fallback clear:

```text
ark-code-latest (uses default provider)
```

## Error Handling

Creation:

- Vendor not allowed by `FASTCLAW_PROVIDER_VENDORS`: reject with a clear 400 or
  403.
- Generated profile ID collision: retry a bounded number of times, then fail.
- Missing API key for vendors that require credentials: reject.

Update:

- Masked API key sentinel preserves the existing secret.
- `profileId` changes are rejected.
- `vendorId` changes are rejected in the first phase.
- `models` remains a full replacement, including empty arrays.

Migration:

- Dry-run must be available and side-effect free.
- Apply must stop on conflicts or malformed JSON unless explicitly designed to
  skip a row. First phase should prefer stop-on-error.
- The command should print enough row IDs and mappings to debug failures.

## Testing Plan

Unit tests:

- Vendor registry returns TalentsView defaults and `USERID` header.
- `ApplyProviderDefaults` uses `VendorID`, not provider key.
- `NewProviderForConfig` applies TalentsView workcode header for
  `vendorId=TalentsView` with random profile IDs.
- Profile ID generation produces slugged vendor prefix and retries collisions.
- Provider row validation rejects missing or mismatched `profileId`.

Scope tests:

- Same migrated profile ID preserves `agent > user > system`.
- Different new profile IDs coexist.
- User-agent scope overrides same profile ID above agent/user/system.

Runtime tests:

- `talentsview_p7k3x9/ark-code-latest` selects that profile.
- `talentsview_legacy_talentsview/ark-code-latest` selects migrated
  TalentsView.
- `ark-code-latest` continues using shared provider fallback.
- TalentsView profile sends `USERID` header.

API tests:

- `GET /api/providers` returns `name`, `profileId`, `vendorId`,
  `vendorDisplayName`, and `displayName`.
- `POST /api/providers` generates profile ID when `name` is omitted.
- `POST /api/providers` rejects a vendor outside `FASTCLAW_PROVIDER_VENDORS`.
- `PUT /api/providers/{id}` rejects `profileId` changes.
- API keys remain masked on read.

Migration tests:

- Legacy `TalentsView` rows across system/user/agent migrate to one target
  profile ID.
- Existing override order is preserved after migration.
- Prefixed `agents.defaults.data.model` is rewritten.
- Bare model values are skipped.
- Dry-run reports mappings without writing.
- Conflicting target IDs receive a deterministic hash suffix.

UI validation:

- Vendor dropdown only includes allowlisted vendors.
- Existing providers whose vendor is not allowlisted still appear and can be
  edited.
- User can enter Chinese display names.
- Creating two TalentsView profiles creates two different internal IDs.
- Model picker displays vendor/profile/model but saves profileId/model.

## Rollout Checklist

1. Add `FASTCLAW_PROVIDER_VENDORS=TalentsView,Custom` to environment.
2. Build new binary.
3. Stop test service.
4. Back up database.
5. Run `fastclaw provider migrate-profiles --dry-run`.
6. Review mapping and model rewrite report.
7. Run `fastclaw provider migrate-profiles --execute`.
8. Start new service.
9. Verify provider list.
10. Verify agent model settings.
11. Run a TalentsView chat and confirm provider request succeeds.
