# FastClaw Plugin Demo

Minimal reference plugin for the `tool` extension point. Use it as a
starting skeleton when building a Python plugin from scratch.

## What it does

Exposes a single tool, `echo`, that returns whatever text you send it.
The whole plugin is one file (`plugin.py`) and no external services
are needed.

## Protocol

- JSON-RPC 2.0 over stdin/stdout, newline-delimited.
- Methods handled: `initialize`, `shutdown`, `tool.list`, `tool.execute`.
- All logging goes to stderr — stdout is reserved for JSON-RPC frames.

## Config

None. `plugin.json` sets `config` to an empty object.

## Running standalone

```sh
python3 plugin.py < requests.jsonl
```

Where `requests.jsonl` contains one JSON-RPC request per line. Useful
for iterating on the plugin without spinning up the whole gateway.

## Enabling in fastclaw

```jsonc
{
  "plugins": {
    "enabled": true,
    "paths": ["plugins"],
    "entries": {
      "fastclaw-plugin-demo": { "enabled": true }
    }
  }
}
```

After enabling, the tool appears in the agent's tool registry as
`fastclaw-plugin-demo_echo` (the plugin id is prefixed to avoid
collisions with other plugins / built-ins).
