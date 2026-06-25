# internal/agent Refactor Review and Plan

Date: 2026-06-25

## Scope

This review covers `internal/agent` and its subpackages:

- `internal/agent`
- `internal/agent/tools`
- `internal/agent/goal`
- `internal/agent/sandboxtokens`
- embedded bundled skill assets under `internal/agent/bundled_skills`

The goal is not to rename files for neatness. The goal is to reduce the parts of the agent runtime where one change must be manually mirrored across streaming/non-streaming paths, prompt text, tool routing, store wiring, and hot reload.

## Current Shape

Line-count hotspots:

| File | Lines | Main responsibility today |
| --- | ---: | --- |
| `internal/agent/loop.go` | 3886 | Agent state, construction, web/session helpers, ReAct loops, streaming, prompt prep, hooks, metering, goal hooks, skill refresh, config reload, media dispatch |
| `internal/agent/tools/file.go` | 1206 | File tool schemas, path policy, workspace/system/skill/host/sandbox backends, binary guards, read/write/edit/list execution |
| `internal/agent/context.go` | 995 | Prompt assembly, prompt-mode policy, platform wording, runtime capability text, memory policy, todo protocol, timezone rendering, identity file loading |
| `internal/agent/skills.go` | 926 | Skill discovery, hydration, layer precedence, prompt catalog rendering, frontmatter parsing, gating, env injection |
| `internal/agent/tools/apply_patch.go` | 789 | Patch grammar/application and duplicated routing behavior for workspace/system/local files |
| `internal/agent/tools/registry.go` | 744 | Tool registry, built-in registration, per-turn state, identity file access policy, store wiring, skill-root wiring, sandbox flags, tool failure cache |
| `internal/agent/manager.go` | 443 | Agent construction plus provider, store, token, goal, timezone, cron, workspace and observability wiring |

Positive notes:

- The code has strong test coverage around many individual behaviors: goals, attachments, stream recovery, skill loading, file tools, sandbox token resolution, etc.
- Many comments document real production failure modes. That is useful institutional memory.
- `internal/agent/goal` and `internal/agent/sandboxtokens` are comparatively coherent and should be preserved as examples of narrower package boundaries.

## Findings

### 1. `Agent` is a god object

Evidence:

- `Agent` carries provider, registry, sessions, memory, context builder, MCP manager, hooks, model settings, prompt mode, filesystem paths, admins, skills config, message bus, FTS, privacy, memory config, workspace store, skills learner, SDK engine, cost tracker, meter, sandbox pool, enterprise identity resolver, token clients, goal store, tracer and observability config in one struct (`internal/agent/loop.go:43`).
- The same object also owns web chat history APIs, slash handling, streaming, tool execution, goal continuation, media dispatch, config update and skill refresh.

Why this hurts:

- Any feature added to the turn lifecycle usually adds one more field to `Agent`.
- Construction order is fragile: some tools are registered before `Agent` exists, some after it exists, some again after `Manager` wires a store.
- Tests need full-ish `Agent` objects even for behavior that should be unit-testable in isolation.

Target state:

- Keep `Agent` as a thin facade and move runtime state into smaller collaborators:
  - `TurnRunner`
  - `TurnPreparer`
  - `ToolExecutor`
  - `PromptAssembler`
  - `SkillCatalog`
  - `AgentWiring` or `AgentDeps`
  - `AgentRuntimeConfig`

### 2. Streaming and non-streaming ReAct loops are duplicated and already divergent

Evidence:

- Non-streaming turn setup and loop live in `HandleMessage` (`internal/agent/loop.go:1845` through the forced-final path around `internal/agent/loop.go:2515`).
- Streaming turn setup and loop live separately in `HandleMessageStream` (`internal/agent/loop.go:2770` through `internal/agent/loop.go:3181`).
- Both paths duplicate:
  - turn metadata and trace setup
  - chatter/session binding
  - skill refresh
  - TurnState construction
  - prompt assembly
  - compaction
  - loop detection
  - hook calls
  - tool execution
  - assistant/tool message persistence
  - forced-final-delivery handling
- They are not behaviorally identical. Examples:
  - Non-streaming uses `streamChatToResponse` on every model call and emits `content_delta`; streaming uses `provider.Chat` during tool iterations and `ChatStream` only for final output.
  - Non-streaming tracks `allFailedRounds` and disables tools after repeated all-failed rounds (`internal/agent/loop.go:2100`, `internal/agent/loop.go:2156`); streaming does not show the same behavior.
  - Non-streaming applies max parallel tool call capping/deferred tool results (`internal/agent/loop.go:2294`); streaming executes all tool calls directly (`internal/agent/loop.go:3157`).
  - Non-streaming emits live tool call/result events; streaming does less live event emission during tool iterations.

Why this hurts:

- Bug fixes naturally land in one path first. The code already contains comments that describe bugs caused by one path missing behavior that the other path had.
- The two public entrypoints should differ only in output transport, not in turn semantics.

Target state:

- Build one canonical `TurnRunner.Run(ctx, TurnRequest, TurnSink) TurnResult`.
- Make streaming vs non-streaming an output sink choice:
  - `BufferedSink` accumulates final text and events.
  - `StreamSink` forwards chunks to `provider.StreamReader`/chat events.
- Centralize final response persistence, post-turn hooks, metering and termination in one runner.

### 3. Turn preparation is embedded in the handlers instead of being a reusable phase

Evidence:

- `HandleMessage` manually does slash mode, plan mode, sandbox user binding, skill refresh, session lookup, TurnState setup, steering setup, orphan padding, hooks, memory binding, prompt build, user append and compaction (`internal/agent/loop.go:1919` to `internal/agent/loop.go:2086`).
- `HandleMessageStream` repeats the same phase (`internal/agent/loop.go:2836` to `internal/agent/loop.go:2922`).

Why this hurts:

- The pre-turn contract is implicit. Adding a new per-turn field means editing multiple places.
- There is no single test seam for "given inbound message, produce session, chatter memory, prompt, tool definitions, TurnState and cleanup hooks".

Target state:

Introduce:

```go
type TurnRequest struct {
    Inbound bus.InboundMessage
    Mode    TurnOutputMode
}

type PreparedTurn struct {
    Ctx          context.Context
    Session      *session.Session
    ChatterID    string
    ChatterMemory *Memory
    TurnState    *tools.TurnState
    Messages     []provider.Message
    ToolDefs     []provider.Tool
    Cleanup      func()
}
```

Move the duplicated prepare logic into `TurnPreparer.Prepare(ctx, req)`.

### 4. Tool routing is centralized only halfway

Evidence:

- `route.go` centralizes a high-level route target (`internal/agent/tools/route.go:66`), which is good.
- But `file.go` still combines route selection, backend execution, permission checks, workspace/system store calls, sandbox fallback, binary detection, and user-facing tool messages in each handler (`internal/agent/tools/file.go:527`, `internal/agent/tools/file.go:700`).
- `apply_patch.go` has its own file backend behavior, which increases the chance that `write_file`, `edit_file` and `apply_patch` disagree about the same path policy.

Why this hurts:

- Every new storage/backend rule must be audited in read/write/edit/list/apply-patch.
- Hosted vs local vs sandbox behavior is hard to test as a matrix because it is embedded in closures.
- Permission and confidentiality gates live alongside IO code, making it harder to prove they always run.

Target state:

- Keep `route.go`, but make it return a richer `FileRoute`:

```go
type FileRoute struct {
    Target RouteTarget
    Path   string
    StorePath string
    IdentityFile string
    RequiresAdmin bool
}
```

- Add a `FileBackend` interface:

```go
type FileBackend interface {
    Read(ctx context.Context, route FileRoute) ([]byte, error)
    Write(ctx context.Context, route FileRoute, data []byte) error
    List(ctx context.Context, route FileRoute) ([]FileEntry, error)
    Delete(ctx context.Context, route FileRoute) error
}
```

- Implement backends:
  - `WorkspaceBackend`
  - `SystemFileBackend`
  - `SkillDraftBackend`
  - `SandboxBackend`
  - `HostBackend`
- Make `write_file`, `edit_file`, `read_file`, `list_dir` and `apply_patch` consume the same router/backend layer.

### 5. Prompt assembly mixes policy, copy, runtime facts and file loading

Evidence:

- `ContextBuilder` stores runtime facts, memory handles, store metadata, prompt mode and timezone resolver (`internal/agent/context.go:167`).
- `BuildSystemPromptAs` assembles prompt policy and copy inline (`internal/agent/context.go:307`).
- The same file contains task delegation, todo protocol, chatbot memory policy, confidentiality policy, runtime branding, sandbox instructions, date/time logic and bootstrap-file loading.

Why this hurts:

- Prompt behavior is hard to test structurally. Tests must inspect huge strings.
- Runtime capability changes need synchronized edits in tool code and prompt text.
- Branding/product text is embedded in core runtime code.

Target state:

- Split prompt assembly into:
  - `prompt/templates`: text templates grouped by mode.
  - `prompt/policy`: mode and tool capability selection.
  - `prompt/context`: typed facts passed into templates.
  - `PromptAssembler`: composes date, identity files, memory snippets, skills summary, runtime capabilities.
- Keep all visible wording in templates, but keep route/capability decisions in Go types.

### 6. Skills loading is doing discovery, hydration, prompt rendering and env resolution

Evidence:

- `SkillsLoader.LoadSkillsContext` hydrates global, agent and user skills, mirrors user skills upward, discovers layers and applies precedence (`internal/agent/skills.go:193`).
- `BuildSkillsSummary` renders prompt catalog text (`internal/agent/skills.go:318`).
- `SkillEnvVars` performs env lookup and scans frontmatter to map apiKey to primary env (`internal/agent/skills.go:487`).
- Frontmatter parsing and metadata conversion also live in the same file (`internal/agent/skills.go:674` onward).

Why this hurts:

- Loading a skill catalog has side effects: it can hydrate from object store and mirror local state upward.
- Prompt output and runtime env injection share one type, making it hard to cache or test each independently.

Target state:

- Split into:
  - `skillcatalog.Loader`: read-only local discovery.
  - `skillcatalog.Syncer`: object-store hydrate/mirror.
  - `skillcatalog.Renderer`: catalog and always-loaded prompt sections.
  - `skillcatalog.EnvResolver`: per-skill env/API key mapping.
  - `skillcatalog.FrontmatterParser`: metadata parsing.
- Make side effects explicit by naming methods `SyncAndLoad` vs `LoadLocal`.

### 7. Manager wiring is too operational

Evidence:

- `Manager.buildAgent` constructs the agent and then wires owner ID, token clients, per-user skills root, session store, memory store, system file store, workspace store, skill reload, enterprise identity resolver, skill install resolver, web search resolver, cron tools, timezone tool, goal tools, data store and timezone resolver (`internal/agent/manager.go:189`).

Why this hurts:

- Construction invariants are spread between `NewAgentWithSkillsCfg`, `Manager.buildAgent`, `ReloadWorkspaceFiles` and `UpdateConfig`.
- Some dependencies are optional, some required, and the difference is encoded by comments and nil checks.

Target state:

- Introduce `AgentDeps` and `AgentRuntimeConfig`.
- Make a single constructor responsible for all required invariants:

```go
type AgentDeps struct {
    Provider provider.Provider
    MessageBus *bus.MessageBus
    SessionStore session.SessionStore
    MemoryStore MemoryStore
    WorkspaceStore workspace.Store
    DataStore store.Store
    Meter usage.Meter
    Tracer observability.RuntimeTracer
    TokenClients SandboxTokenClients
}
```

- Let `Manager` own collection lifecycle only: add/remove/update agents.

### 8. Hot reload rebuilds parts of the runtime by hand

Evidence:

- `ReloadWorkspaceFiles` rebuilds memory, loader, load_skill registration and `ContextBuilder`, then re-applies workspace, prompt mode, display name, memory store wiring and timezone resolver (`internal/agent/loop.go:3808`).
- Comments explicitly mention regressions from lost prompt mode, lost store-backed identity reads and lost timezone resolver.

Why this hurts:

- Rebuild code is a manual checklist. Any new `ContextBuilder` dependency can be silently dropped.

Target state:

- Make prompt assembly stateless: build a prompt from `PromptContext` each turn instead of rebuilding and mutating a long-lived builder.
- Make skill catalog refresh return a typed `SkillCatalogSnapshot`.
- Hot reload should update config/deps, not reconstruct scattered mutable components.

### 9. Comments are often compensating for missing boundaries

Evidence:

- Many comments explain prior regressions and exact ordering constraints: re-registering tools after `Agent` exists, preserving store wiring after reload, session context rebuilding, streaming path post-turn behavior.

Why this hurts:

- These comments are valuable, but many document invariants that should be represented by types and tests.
- New contributors must read large comment blocks to avoid breaking hidden contracts.

Target state:

- Keep production-history comments, but move invariants into:
  - constructor types
  - explicit phases
  - unit tests around phase outputs
  - typed route decisions
  - table-driven mode/capability tests

## Refactor Plan

### Phase 0: Lock Baseline Behavior

Goal: create a safety net before moving code.

Tasks:

1. Add focused tests for parity between `HandleMessage` and `HandleMessageStream`:
   - same prompt-mode tool filter
   - same loop detection behavior
   - same parallel-tool cap behavior
   - same all-failed-rounds behavior
   - same post-turn hook invocation
   - same orphan tool result padding
2. Add table tests for file routing:
   - hosted with sandbox
   - hosted without sandbox
   - local with sandbox
   - local without sandbox
   - workspace path
   - system identity file
   - per-user `USER.md` / `MEMORY.md`
   - `skills/<name>/...`
   - explicit host path
3. Add golden/structured prompt tests per prompt mode:
   - agent
   - chatbot
   - customize
   - sandbox on/off
   - display name present/absent
   - timezone resolver present/absent
4. Document current intentional divergences between streaming and non-streaming before unifying them.

Acceptance:

- `go test ./internal/agent/...` passes.
- New tests fail if one path gets a behavior the other path lacks, unless the divergence is explicitly documented.

### Phase 1: Extract Turn Preparation

Goal: remove duplicated setup from both handlers without changing loop behavior yet.

Tasks:

1. Create `internal/agent/turn_prepare.go`.
2. Introduce `TurnRequest`, `PreparedTurn`, and `TurnPreparer`.
3. Move shared setup out of `HandleMessage` and `HandleMessageStream`:
   - chatter resolution
   - request log metadata
   - skill refresh
   - session binding
   - `TurnState`
   - prompt build
   - compaction
   - tool definition selection
4. Keep slash and plan-mode short-circuits in the facade initially, then move them into a `Preflight` result once stable.

Acceptance:

- `HandleMessage` and `HandleMessageStream` call the same preparer.
- No behavior changes in persisted session messages for existing tests.

### Phase 2: Extract a Shared ReAct Runner

Goal: one tool loop, two output transports.

Tasks:

1. Create `internal/agent/turn_runner.go`.
2. Define:

```go
type TurnSink interface {
    Content(ctx context.Context, content string, metadata map[string]any)
    Delta(ctx context.Context, delta string)
    ToolCall(ctx context.Context, tc provider.ToolCall)
    ToolResult(ctx context.Context, tc provider.ToolCall, result string, meta map[string]any)
    Done(ctx context.Context)
    Terminated(ctx context.Context, reason TurnTerminationReason, message string, extra map[string]any)
}
```

3. Move loop detection, failed-round detection, tool execution, result persistence, media handling, steering drain and forced final delivery into the shared runner.
4. Keep provider streaming as a strategy:
   - model-call strategy for iteration calls
   - final-response strategy for stream/non-stream output
5. Move `streamFinalDeliveryAfterCap` behavior into the runner.

Acceptance:

- All ReAct semantics live in one loop.
- Streaming/non-streaming only differ by sink and final transport.
- Existing stream recovery tests still pass.

### Phase 3: Extract File Routing and Backends

Goal: make file policy testable independently from tool closures.

Tasks:

1. Add `internal/agent/tools/file_route.go` for `FileRoute` and route decisions.
2. Add `internal/agent/tools/file_backend.go` for backend interfaces.
3. Move workspace/system/skill/sandbox/host IO into separate backend structs.
4. Convert `read_file`, `write_file`, `edit_file`, `list_dir` to thin schema + validation + backend calls.
5. Convert `apply_patch` to use the same backend layer.

Acceptance:

- A table test can assert route + backend without invoking a registered tool.
- `write_file`, `edit_file` and `apply_patch` agree on identity/system/workspace/skill paths.
- Confidentiality gates are applied before backend execution in one place.

### Phase 4: Split Prompt Assembly

Goal: remove runtime policy copy from `context.go`.

Tasks:

1. Create `internal/agent/prompt/`.
2. Move large prompt sections into template files or constants grouped by prompt mode.
3. Replace `ContextBuilder` mutation with `PromptContext`:

```go
type PromptContext struct {
    Mode string
    DisplayName string
    Now time.Time
    Timezone string
    Runtime RuntimeFacts
    Sandbox SandboxFacts
    IdentityFiles map[string]string
    UserProfile string
    UserMemory string
    SkillsSummary string
}
```

4. Keep file loading and memory loading outside the renderer.
5. Add structured tests for which sections appear in each mode.

Acceptance:

- `context.go` shrinks to compatibility glue or disappears.
- Prompt text changes do not require touching turn loop code.
- Tool capability facts are passed as data, not duplicated manually in text where avoidable.

### Phase 5: Split Skill Catalog

Goal: make skill side effects explicit and cacheable.

Tasks:

1. Create `internal/agent/skillcatalog/`.
2. Move frontmatter parsing into `frontmatter.go`.
3. Move filesystem discovery into `loader.go`.
4. Move workspace-store hydrate/mirror into `syncer.go`.
5. Move prompt catalog rendering into `renderer.go`.
6. Move env/API key mapping into `env.go`.
7. Return immutable `SkillCatalogSnapshot` per turn:

```go
type SkillCatalogSnapshot struct {
    Skills []Skill
    Summary string
    Dirs []string
    Disabled map[string]bool
    Fingerprint string
}
```

Acceptance:

- Turn preparation receives one `SkillCatalogSnapshot`.
- Loading local skills is side-effect free.
- Syncing object-store skills is explicitly named and separately testable.

### Phase 6: Normalize Agent Construction and Reload

Goal: remove scattered post-constructor mutation.

Tasks:

1. Introduce `AgentDeps` and `AgentRuntimeConfig`.
2. Move tool registration into a `ToolRegistryBuilder`.
3. Make `Manager.buildAgent` assemble deps/config and call one constructor.
4. Replace `ReloadWorkspaceFiles` with narrower operations:
   - `RefreshSkillCatalog`
   - `UpdateRuntimeConfig`
   - `UpdatePromptPolicy`
5. Ensure hot reload preserves all deps by construction rather than manual re-application.

Acceptance:

- `Manager` no longer mutates low-level registry/context-builder internals after construction.
- Adding a new dependency requires a compiler-visible field in `AgentDeps`, not a comment-driven reload checklist.

## Suggested Target Layout

```text
internal/agent/
  agent.go                  # thin public facade
  manager.go                # collection lifecycle
  deps.go                   # AgentDeps, AgentRuntimeConfig
  turn_prepare.go           # TurnPreparer
  turn_runner.go            # shared ReAct runner
  turn_sink.go              # stream/buffer sinks
  turn_post.go              # post-turn hooks, auto persist, skill learner
  web_history.go            # dashboard/session projection
  slash*.go                 # slash command handling remains grouped
  memory.go                 # memory persistence; later may move to memory/
  prompt/
    assembler.go
    context.go
    templates.go
  skillcatalog/
    loader.go
    syncer.go
    renderer.go
    frontmatter.go
    env.go
  tools/
    registry.go
    turn_state.go
    file_route.go
    file_backend.go
    file_tool.go
    apply_patch.go
    exec*.go
    ...
  goal/
  sandboxtokens/
```

## Priority Order

1. Highest priority: unify streaming and non-streaming turn semantics. This has the largest regression payoff.
2. Next: file routing/backends. This reduces security and persistence drift.
3. Next: prompt assembly. This reduces accidental behavior changes when product copy or tool policy changes.
4. Next: skills catalog split. This improves testability and performance/caching options.
5. Last: constructor/wiring cleanup. This becomes much easier after the above dependencies are explicit.

## Risks and Mitigations

| Risk | Mitigation |
| --- | --- |
| Streaming behavior changes during runner unification | Introduce `TurnSink` first; run old loop and new sink in tests before removing old path |
| Prompt output changes accidentally | Add golden tests with normalized dynamic fields; compare section presence and key instructions |
| File permission regression | Route table tests plus backend tests for identity files, per-user files and hosted/local modes |
| Hot reload loses a dependency | Move deps into immutable `AgentDeps`; compile-time constructor requirement |
| Too much moved at once | Execute phases independently; each phase should be reviewable without unrelated cleanup |

## Immediate Next PR Recommendation

Start with Phase 1 only:

1. Add `TurnPreparer` and `PreparedTurn`.
2. Move duplicated setup from both handlers.
3. Do not change the model loop yet.
4. Add tests proving `HandleMessage` and `HandleMessageStream` prepare equivalent prompts/tool definitions/turn state for the same inbound message.

This first cut is low-risk because it mostly moves code and gives later phases a stable seam.

## Verification Notes

During this review, `go test ./internal/agent/...` was started as a baseline check. It did not complete within the first several minutes in this environment, so this document does not claim a clean baseline. Before beginning Phase 1, rerun the package tests and identify whether the delay is expected long-running coverage or a hanging test.
