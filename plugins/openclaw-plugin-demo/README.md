# OpenClaw Plugin Demo

Reference plugin showing how to reuse an existing OpenClaw plugin
inside fastclaw through the OpenClaw-to-JSON-RPC bridge.

## What it does

`plugin.js` is a plain OpenClaw plugin that registers two tools:
`get_weather` and `calculate`. Neither talks to the network — they
just return static demo responses. The plugin itself doesn't know
anything about fastclaw's JSON-RPC protocol; the bridge translates for
it.

## How the bridge works

`plugin.json` runs:

```
node ../../tools/openclaw-plugin-bridge/proxy.js ./plugin.js
```

The proxy exports an `api` object that mimics the OpenClaw plugin
runtime (`registerTool`, `registerHook`, ...). It captures every
registration, then answers fastclaw's `tool.list` / `tool.execute` /
`hook.*` methods from the captured state.

The relative path `../../tools/openclaw-plugin-bridge/proxy.js` is
resolved from the plugin directory. If you install fastclaw somewhere
with spaces in the path this will need shell-aware quoting — see
`docs/plugin/plugin-review.md` §3.6.

## Config

None. Use this plugin as a template — copy the directory, swap
`plugin.js` for your real OpenClaw plugin, keep the same `command`.

## Enabling in fastclaw

```jsonc
{
  "plugins": {
    "enabled": true,
    "paths": ["plugins"],
    "entries": {
      "openclaw-plugin-demo": { "enabled": true }
    }
  }
}
```

Requires `node` on `PATH`. The bridge script does not install
dependencies for the wrapped plugin — install anything the wrapped
plugin needs from its own directory.
