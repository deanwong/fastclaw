# FastClaw Plugins

This directory holds the plugins bundled with fastclaw. A plugin is an
independent subprocess that talks JSON-RPC 2.0 over stdin/stdout with
the fastclaw gateway. Anything you can express as one of the four
extension points (tool, channel, provider, hook) can be shipped here.

Deep-dive on how plugins wire into the gateway lives in
`docs/plugin/plugin-review.md` — read that if you are writing a new
plugin from scratch.

## Layout

Each plugin lives in its own subdirectory:

```
plugins/
  <plugin-id>/
    plugin.json      # required manifest
    <entrypoint>     # whatever your command runs
    README.md        # per-plugin usage + config
```

Rules:

- The subdirectory name **must equal** `manifest.id` in `plugin.json`.
  This is enforced at load time — a mismatch will make the plugin
  refuse to start rather than silently disappear.
- `plugin.json` must set at least `id`, `name`, `version`, `type` (or
  `capabilities`), and `command`. See any bundled plugin for a working
  example.
- Every plugin should ship a `README.md` that covers what it does, its
  config keys, and any external services it depends on.

## `plugin.json` config schema

Fields under `config` support two shapes:

```json
"config": {
  "topK":  { "type": "number",  "default": 5, "required": false },
  "apiKey": { "type": "string", "default": "", "sensitive": true }
}
```

or the shorthand where the value **is** the default:

```json
"config": {
  "url":   "http://127.0.0.1:8100",
  "topK":  5
}
```

Both forms parse. Types (`string`, `number`, `boolean`, `object`,
`array`) are inferred from the JSON value in the shorthand form.

## Bundled plugins

| ID                        | Type       | Description                                                |
|---------------------------|------------|------------------------------------------------------------|
| `cognee`                  | hook+tool  | Long-term memory via a local Cognee service                |
| `mem0`                    | hook       | Long-term memory via Mem0                                  |
| `fastclaw-plugin-demo`    | tool       | Minimal reference for the tool extension point             |
| `openclaw-plugin-demo`    | tool       | Bridge to OpenClaw plugins via a Node proxy                |
| `post-turn-echo-demo`     | hook       | Minimal reference for the `post_turn` hook + `chat.send`   |

## Local development

1. Drop your plugin directory under `plugins/`.
2. Enable it in your user config:

   ```jsonc
   {
     "plugins": {
       "enabled": true,
       "paths": ["plugins"],
       "entries": {
         "your-plugin-id": { "enabled": true, "config": {} }
       }
     }
   }
   ```

3. Restart fastclaw (or use the admin UI's plugin panel — config edits
   there hot-restart the affected plugin).

Plugin stderr is forwarded into the fastclaw log stream tagged with
`plugin=<id>`, so use stderr for diagnostics; stdout is reserved for
JSON-RPC framing.
