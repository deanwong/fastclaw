# Tool Scope and Terminal Error Plan

## Background

Two runtime issues surfaced around `web_search`:

- A missing or unregistered tool currently becomes `terminal_tool_error`, which disables all further tool use for the forced final response. This prevents the model from falling back to another available strategy such as `web_fetch`.
- `sandbox` is gateway-owned runtime state but was loaded through the generic scope merge path. Historical user/agent-scope rows can therefore shadow system-scope admin changes.
- `tools.providers` and `tools.categories` also use scoped merge today. Keep that behavior for now so user-provided keys and future user-level tool preferences remain compatible.

## Goals

- Preserve hard-stop behavior for real terminal cases such as quota exhaustion, policy denial, and guardrail blocks.
- Treat missing tool registration as a recoverable capability/configuration problem, not as a safety stop.
- Make sandbox runtime configuration deterministic by removing hidden user/agent-scope overrides.
- Improve diagnostics so `Unknown tool` can be traced to missing category config, unavailable provider config, or stale UserSpace registration.

## Non Goals

- Do not add user-facing UI for tool configuration in this change.
- Do not weaken policy or guardrail enforcement.
- Do not change LLM provider/model scope semantics.

## Proposed Behavior

### Terminal Tool Errors

Keep terminal behavior for:

- Workspace quota exceeded or quota status unavailable.
- Guardrail, policy denial, or dangerous command blocks.
- Explicit `TerminalToolError` returned by a tool for an unrecoverable condition.

Change behavior for:

- `Unknown tool: <name>` should be non-terminal. The tool result should tell the model that the capability is unavailable and that it should use another already-available tool only when appropriate.
- Forced-final delivery after a terminal error should not recover assistant-content tool calls, because tools are explicitly disabled in that phase.

### Tool and Sandbox Scope

These namespaces are controlled by startup env policy:

- `sandbox`
- `tools.providers`
- `tools.categories`

Supported policy values:

- `system_only`: read only system scope and ignore user/agent scope.
- `scoped_merge`: use the existing merge chain `system -> user -> agent -> user-agent`.

Default policy is `system_only`. Operators can opt back into scoped merge with:

```env
FASTCLAW_SANDBOX_SCOPE_POLICY=scoped_merge
FASTCLAW_TOOLS_CATEGORIES_SCOPE_POLICY=scoped_merge
FASTCLAW_TOOLS_PROVIDERS_SCOPE_POLICY=scoped_merge
```

Admin writes to `sandbox` are out of scope for live refresh in this change. Sandbox state is coupled to gateway-owned executor pools, so policy changes or sandbox config changes require restart to be deterministic. Pool replacement/reload needs a separate design.

### Migration / Compatibility

Short-term safe path:

- Ignore user/agent-scope `sandbox` at runtime unless its env policy is set to `scoped_merge`.
- Ignore user/agent-scope `tools.providers` and `tools.categories` unless their env policy is set to `scoped_merge`.
- Do not rebuild or replace the gateway sandbox pool as part of this change.

Follow-up cleanup:

- Add a migration or admin maintenance action to delete historical user-scope `sandbox` rows after confirming no deployment depends on them.

## Implementation Sketch

Implemented in this change:

1. Split text classification for `Unknown tool:` from generic `unsupported`.
2. Return `ToolErrorUnsupported` with `terminal=false` for unknown tool names.
3. Keep quota/policy/guardrail classification terminal.
4. Skip assistant-content tool-call recovery during forced-final terminal delivery.
5. Load `sandbox` according to `FASTCLAW_SANDBOX_SCOPE_POLICY`.
6. Load `tools.providers` and `tools.categories` according to `FASTCLAW_TOOLS_*_SCOPE_POLICY`.
7. Add tests:
   - Unknown tool does not produce `terminal_tool_error`.
   - Policy denial still produces `terminal_tool_error`.
   - User/agent-scope `sandbox` is ignored by default.
   - User/agent-scope `sandbox` merges over system scope when policy is `scoped_merge`.
   - User-scope `tools.*` is ignored by default.
   - User-scope `tools.*` merges over system scope when policy is `scoped_merge`.

## Deferred

- Live sandbox pool reload/replacement after admin edits sandbox settings.
- Migration to delete historical user-scope `sandbox` rows.
- Credential-only overlay semantics for tools if future user key management should inherit system endpoint/options without full scoped override.
