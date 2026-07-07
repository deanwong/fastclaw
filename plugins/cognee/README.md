# Cognee Memory Plugin for FastClaw

This is a native FastClaw JSON-RPC plugin that connects agent turns to a local
Cognee service.

## What It Does

- `before_model_call`: searches Cognee and injects relevant memory as a system
  message before the latest user message.
- `after_model_call` without tool calls: stores the final user/assistant turn
  in Cognee via `/api/v1/remember/entry`.
- `after_model_call` with tool calls: stores the assistant's tool-call plan,
  including model `thinking`/`reasoning_content` when available, as a Cognee
  session TraceEntry. This is session/trace memory, not permanent graph memory.
- Tools:
  - `cognee_health`
  - `cognee_search`
  - `cognee_remember`
  - `cognee_session_entries`

The plugin assumes Cognee is already running locally, defaulting to
`http://localhost:8000`.

## Example Config

```json
{
  "plugins": {
    "enabled": true,
    "paths": ["plugins"],
    "entries": {
      "cognee": {
        "enabled": true,
        "config": {
          "baseUrl": "http://localhost:8000",
          "topK": 3,
          "minScore": 0.3
        }
      }
    }
  }
}
```

If your local Cognee requires login, set `username` and `password`; if you
already have a bearer/API token, set `apiKey`.

## Recall Warmup

The plugin starts one background warmup recall after `initialize` when
`autoRecall` and `recallWarmup` are enabled. This primes Cognee's recall path
without blocking FastClaw plugin startup or the first JSON-RPC response.

```json
{
  "recallWarmup": true,
  "warmupDatasetNames": "gru_user_agent",
  "warmupTimeoutSec": 20
}
```

`warmupDatasetNames` is optional and accepts a comma-separated list. If it is
empty, the plugin only warms health/auth and skips recall warmup.

Warmup failures are logged to plugin stderr and do not disable normal recall.

## Dataset Selection

Automatic hook memory uses a dataset derived from the current user and agent:
`gru_<userId>_<agentName>`. Non-alphanumeric characters are normalized to
underscores. Override the prefix with `COGNEE_DATASET_PREFIX`; the default is
`gru_`.

Manual `cognee_search` and `cognee_remember` tool calls can still pass an
explicit `datasetName`.

## Verifying Session Entry Writes

`/api/v1/remember/entry` stores QA and trace entries in Cognee's session cache,
not directly in the graph/vector search surface. Use `cognee_session_entries`
to inspect whether the plugin wrote entries for the current session:

```json
{
  "tail": 5
}
```

You can still pass `sessionId` explicitly to inspect a different session.

The result includes `msg_count`, `tool_calls`, recent `qas`, and recent
`traces`. Use `cognee_search`/`recall` to test retrieval behavior, and Cognee UI
Search for graph/vector memories created by `/api/v1/remember` or promoted
long-term memory.

Tool-call planning traces use `origin_function="assistant_tool_plan"`. These
entries capture why the model selected tools, while normal `after_tool_call`
traces capture what each tool returned.

## Notes

FastClaw's current plugin hook payload does not expose workspace file indexing
as a first-class memory plugin contract. This plugin focuses on conversational
memory. The OpenClaw plugin's file sync and multi-scope indexing can be added
later by extending FastClaw's hook payload or adding dedicated plugin methods.
