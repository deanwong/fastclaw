# Post-Turn Echo Demo

Minimal reference plugin for the `hook` extension point plus the
`chat.send` outbound path. Use it as the copy-paste template for
plugins that need to append content after an agent turn (post-reply
audio, translation, summarization, ...).

## What it does

Registers one hook, `post_turn`. Every time the agent finishes a turn,
this plugin fires a `chat.send` notification back with the fixed text
`"[echo] hi from post-turn-echo-demo"`. Because `chat.send` skips the
agent loop and goes straight to `bus.Outbound`, the echo lands in the
same chat as a separate follow-up message.

## Protocol

- JSON-RPC 2.0 over stdin/stdout, newline-delimited.
- Handles `initialize`, `shutdown`, `hook.register`.
- Receives `hook.fire` as a JSON-RPC **notification** (no id, no
  reply). `post_turn` is an async hook point.
- Sends `chat.send` back to fastclaw as a notification too. The
  gateway forwards it into `bus.Outbound` after a small delay so the
  echo appears **after** the agent's main reply — see
  `docs/plugin/plugin-review.md` §A.3.4.

## Config

None.

## Enabling in fastclaw

Hooks are per-agent — enabling the plugin in the top-level config only
discovers it. Turn it on per agent in the agent's Context page
(admin UI) or in the agent's config file:

```jsonc
{
  "plugins": {
    "enabled": true,
    "paths": ["plugins"],
    "entries": {
      "post-turn-echo-demo": { "enabled": true }
    }
  }
}
```

## Debugging

Everything the plugin logs goes to fastclaw's stderr stream, tagged
`plugin=post-turn-echo-demo`. Enable the plugin, chat with the agent,
and grep the fastclaw log for `[post-turn-echo-demo]` to trace what
fired.
