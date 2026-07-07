# Mem0 Long-term Memory Plugin

Hook plugin that connects agent turns to a locally running
[Mem0](https://github.com/mem0ai/mem0) instance. Sits alongside the
`cognee` plugin — same idea, different backend.

## What it does

- `before_model_call`: searches Mem0 for memories relevant to the most
  recent user message and injects the top-K matches into `messages`
  as a system prompt.
- `after_model_call`: stores the user/assistant turn back into Mem0
  asynchronously so recall gets richer over time.

Runs entirely against Mem0's HTTP API — the plugin doesn't hold any
state of its own between turns.

## Config

| Key      | Type   | Default                   | Notes                                    |
|----------|--------|---------------------------|------------------------------------------|
| `url`    | string | `http://127.0.0.1:8100`   | Base URL of the Mem0 HTTP service.       |
| `apiKey` | string | `""`                      | Bearer token; omit for local Mem0.       |
| `topK`   | number | `5`                       | Max memories injected before each turn.  |

## Requirements

- A reachable Mem0 service (default: local, port 8100).
- The `requests` Python package installed in the interpreter fastclaw
  uses to run `python3` — the plugin imports it at startup.

## Enabling in fastclaw

Discovery: enable at the plugin level so fastclaw starts the process.

```jsonc
{
  "plugins": {
    "enabled": true,
    "paths": ["plugins"],
    "entries": {
      "mem0": {
        "enabled": true,
        "config": {
          "url": "http://127.0.0.1:8100",
          "topK": 5
        }
      }
    }
  }
}
```

Because hooks are opt-in per agent, then toggle mem0 on for whichever
agents should actually use it (admin UI's Context page, or the
agent-level `hookPlugins` list).

## Troubleshooting

- Nothing recalled after enabling: check the fastclaw log for
  `plugin=mem0` stderr lines — connection errors from the HTTP layer
  land there.
- Recall happens but memories look empty: the plugin only stores turns
  it has seen, so a brand-new install won't have anything to recall
  until you've held a few conversations.
