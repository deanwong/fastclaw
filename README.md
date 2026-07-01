<div align="center">

# TalentsClaw

A lightweight AI Agent runtime written in Go.

[![Go](https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat&logo=go)](https://go.dev)

**Single binary - Any LLM - Multi-agent - Sandbox - Cloud-ready**

[Quick Start](#quick-start) - [Architecture](#architecture) - [Features](#features) - [License](#license)

</div>

---

<p align="center">
  <img src="previews/admin.png" alt="TalentsView admin dashboard" width="900">
  <br>
  <em>Platform admin: agents, models, skills, users, API keys</em>
</p>

<p align="center">
  <img src="previews/agent.png" alt="TalentsView agent management" width="900">
  <br>
  <em>Per-agent management: chat, customize, scoped models / skills / channels / scheduler</em>
</p>

## What is TalentsView?

TalentsView is an **Agent Factory** — it creates, manages, and runs AI agents. Each agent has its own personality (SOUL.md), memory, skills, and tools. TalentsView handles the LLM communication, tool execution, sandbox isolation, and session management.

```bash
# Install (drops the binary into ~/.local/bin and adds it to PATH)
curl -fsSL https://raw.githubusercontent.com/fastclaw-ai/fastclaw/main/install.sh | bash
```

## Quick Start

### 1. First Run

```bash
fastclaw
# Opens setup wizard → configure LLM provider → creates default agent.
# Foreground mode; ^C to stop. Use `fastclaw daemon start` to run in
# the background, or `fastclaw daemon install` to register a
# launchd / systemd service.
```

### 2. Dashboard

Open `http://localhost:18953` and login with your admin token.

- **Agents** — Create and manage agents, each with its own personality and model
- **Skills** — Install shared skills from ClawHub or GitHub
- **Models** — Configure LLM providers (OpenAI, Anthropic, Ollama, OpenRouter, etc.)
- **API Keys** — Issue programmatic credentials (admin / user / agent tiers)
- **Settings** — General (theme), Account (profile + password), Runtime (sandbox config; admin only)

> Non-admin users get scoped access to **Models**, **API Keys**, and
> **Settings (General + Account)** out of the box. They see admin-shared
> resources as `Inherited` and can layer their own private overlays on
> top — same inheritance pattern the agent runtime uses.

### 3. Agent Management

Click an agent to enter its management panel:

- **Chat** — Talk to the agent (debug/test)
- **Files** — Edit SOUL.md, IDENTITY.md, MEMORY.md, etc.
- **Skills** — Agent-private skills
- **Models** — Agent-specific provider + model overrides (shadow system entries by name; agent-scope `agents.defaults.model` overrides the system default)
- **Channels** — Connect IM bots (Telegram, Discord, Slack) so end-users can chat with the agent on their platform of choice
- **Scheduler** — Inspect and manage cron jobs the agent created via `create_cron_job` ("每天 9 点提醒我", "5 分钟后叫我"); pause / delete from the UI
- **Sessions** — Conversation history

**Sharing.** Each agent has a `Public access` toggle in the Edit dialog
(default off). When on, anyone with the chat URL — `/agents/{id}/chat/`
— can chat with the agent under their own account; sessions / memory /
USER.md partition per chatter, while SOUL / IDENTITY / skills are
shared from the owner's row. When off, only the owner (or super_admin)
can access it.

## Architecture

```
~/.fastclaw/
  fastclaw.db                # SQLite default — users, agents, sessions,
                             # apikeys, configs, agent_files all live here
  skills/                    # Shared skills (bundled + installed)
  agents/
    <agentId>/agent/skills/        # Agent-private skills (filesystem only)
```

The database is the source of truth for everything except skill folders
on disk. SQLite is the default; point `FASTCLAW_STORAGE_DSN` at Postgres
for multi-pod deployments.

**There is no `talentsview.json`.** Bootstrap settings (port, bind, storage
DSN, sandbox backend) come from `FASTCLAW_*` env vars; everything user-
facing (providers, channels, settings, defaults) lives in the `configs`
table and is edited through the dashboard or `fastclaw agents config`.

### What TalentsView Stores

| Data | Belongs to | Backing store |
|------|-----------|---------------|
| Agent records, SOUL.md / IDENTITY.md / MEMORY.md / agent.json | Agent | DB (`agent_files` table) |
| Sessions (chat history) | Agent × user | DB (`sessions` table) |
| API keys, users, scoped configs (providers/channels/settings) | Platform | DB |
| Skills | Agent / Global | Filesystem (`skills/`, `agents/<id>/agent/skills/`) |
| User accounts, billing | Application | Your app (ChatClaw, etc.) |
| Output files | Application | Your app / S3 |

## Features

### LLM Providers
- OpenAI, Anthropic, Ollama, OpenRouter, DeepSeek, and any OpenAI-compatible API
- Built-in TalentsView MaaS provider: set `FASTCLAW_MAAS_PROVIDER_KEY`, `FASTCLAW_MAAS_PROVIDER_LABEL`, and `FASTCLAW_MAAS_API_BASE`; users only enter key + model
- Per-agent provider + model override (agent-scope shadows system by name)
- Prompt cache support (RawAssistant preservation)

### Channels
- Per-agent **Telegram**, **Discord**, **Slack**, **Feishu/Lark**, **WeCom** (企业微信), **WeChat** (微信), and **LINE** bot bindings — end-users chat with the agent on their platform
- Tokens validated before save (Telegram `getMe`, Discord `/users/@me`, Slack `auth.test`, Feishu bot-info, etc.)
- Sessions are isolated per channel + chatID, so a user's Telegram thread and Discord thread stay separate

### Tools & Sandbox
- Built-in: exec, read_file, write_file, list_dir, web_fetch, web_search, memory_search
- **Docker**, **E2B**, or **Boxlite** sandbox — automatic skill + workspace hydrate, post-exec sync (sandbox-side files mirrored back to the durable store after every tool call)
- MCP server support
- Plugin system (JSON-RPC subprocess)

### Skills
- Bundled skills: code-runner, image-gen, data-analysis, translation, web-search, skill-creator
- Install from [ClawHub](https://clawhub.ai) or [skills.sh](https://skills.sh)
- Agent-private or globally shared

### Memory
- MEMORY.md — long-term facts, auto-updated by heartbeat
- Session-based context with full history preservation
- Thinking/reasoning content preserved for memory extraction

### Observability
- OpenTelemetry-based runtime tracing, disabled by default
- **Langfuse** backend: set `FASTCLAW_LANGFUSE_BASE_URL`, `FASTCLAW_LANGFUSE_PUBLIC_KEY`, `FASTCLAW_LANGFUSE_SECRET_KEY` (or the `LANGFUSE_*` aliases)
- Generic **OTLP/HTTP** backend: set `FASTCLAW_OBSERVABILITY_OTLP_ENDPOINT` for Grafana Tempo, Jaeger, etc.
- Configurable capture scope (user inputs, tool args, tool results, thinking) and redaction modes (`strict` / `balanced` / `off`)

### API
- OpenAI-compatible `/v1/chat/completions` (streaming)
- Web chat `/api/chat/stream` (SSE)
- Live agent push via `/api/chat/subscribe` (SSE) — surfaces cron-fired and other async replies into the open chat panel without a refresh
- Session management `/api/chat/sessions`
- Agent CRUD `/api/agents` (`?all=true` returns the cross-tenant view, admin-only)
- Per-agent scheduler `/api/agents/{id}/cron` (list / toggle / delete)
- Provider management `/api/config`
- Skill install `/api/skills/install` (ClawHub + GitHub)
- API key management `/api/apikeys` (per-user; tiers: admin / user / agent)
- User management `/api/users` (admin) — top-level CRUD + nested
  `/api/users/{id}/apikeys` and `/api/users/{id}/agents` for
  admin-driven provisioning. The `agents` endpoint accepts
  `forkFrom` to clone an existing agent's identity (SOUL / IDENTITY /
  skills / model defaults) into the new user's namespace — primary
  building block for "user buys a bot" flows. Per-user `agent_quota`
  caps how many agents a non-admin can self-create
  (`-1` = unlimited, `0` = admin-provisioned only).
- App-user provisioning `POST /v1/users` — third-party apps mint a stable talentsview user_id per end-user, idempotent on `(api_key, external_id)`. Or pass `user` on `/v1/chat/completions` (or `X-Fastclaw-End-User` header) for lazy mint on first call

## Configuration

Bootstrap is **env-only**. You can export vars in the shell as usual, or
place them in a `.env` file and let TalentsView import them on startup.
By default it reads `./.env`; set `FASTCLAW_ENV_FILE=/path/to/file.env`
to use a different file. Existing process environment variables win over
values from the dotenv file.

Everything that needs to change at runtime (providers, models,
channels, defaults, sandbox toggle) lives in the database and is edited
through the dashboard or `fastclaw agents config`.

| Env var | Default | What it does |
|---|---|---|
| `FASTCLAW_HOME` | `~/.fastclaw` | Where the default SQLite DB lives; also the fallback root when split roots are unset. |
| `FASTCLAW_RUNTIME_ROOT` | `FASTCLAW_HOME` | Node-local root for plugins, PID, logs, and sandbox workspace runtime files. SQLite stays under `FASTCLAW_HOME` unless `FASTCLAW_STORAGE_DSN` is set. |
| `FASTCLAW_WORKSPACE_ROOT` | `FASTCLAW_HOME` | Shared root for skills, users, agents, DirectFS workspace store defaults, and materialized workspace views. |
| `FASTCLAW_PORT` | `18953` | Gateway HTTP port. |
| `FASTCLAW_BIND` | `loopback` | `loopback` (127.0.0.1) or `all` (0.0.0.0). |
| `FASTCLAW_BASE_PATH` | `/` | URL prefix for sub-path deployments, e.g. `/crew`. Must be the same at build time and runtime. |
| `FASTCLAW_DEPLOY` | unset | `self-hosted` or `hosted`; controls feature flags for hosting mode. |
| `FASTCLAW_ALLOW_HOST_EXEC` | `0` | Set to `1` to allow agents to exec on the host without a sandbox. |
| `FASTCLAW_STORAGE_TYPE` | `sqlite` | `sqlite` or `postgres`. |
| `FASTCLAW_STORAGE_DSN` | empty | Postgres DSN, e.g. `postgres://u:p@host:5432/db?sslmode=disable`. Empty = sqlite at `$FASTCLAW_HOME/fastclaw.db`. |
| `FASTCLAW_STORAGE_AUTO_MIGRATE` | `true` | Apply schema migrations on boot. In production set to `false` and run `fastclaw migrate-db` during deployment. |
| `FASTCLAW_WORKSPACE_STORE_TYPE` | `directfs` | `directfs` (filesystem-native workspace store) or deprecated `catalog` (SQL metadata + object store bytes). |
| `FASTCLAW_WORKSPACE_STORE_ROOT` | `$FASTCLAW_WORKSPACE_ROOT/workspace-store` for `directfs` | Root path for the `directfs` workspace backend. Use a dedicated subdirectory, not the workspace root itself. |
| `FASTCLAW_WORKSPACE_RUNTIME_ROOT` | `$FASTCLAW_RUNTIME_ROOT/workspace-runtime` when set, otherwise `$FASTCLAW_HOME/workspace-runtime` | Host directory mounted as Docker `/workspace`. Keep this on node-local storage in NAS-backed deployments. |
| `FASTCLAW_NODE_ID` | hostname | Node identity for shared maintenance jobs (workspace GC, etc.). |
| `FASTCLAW_MASTER_NODE_ID` | unset | Designate exactly one node as master for NAS-backed multi-node deployments. |
| `FASTCLAW_RUNTIME_GC_ENABLED` | `false` | Enable Docker workspace-runtime garbage collection. |
| `FASTCLAW_SANDBOX_ENABLED` | dashboard | Override the Settings → Runtime toggle. |
| `FASTCLAW_SANDBOX_BACKEND` | dashboard | `docker`, `e2b`, or `boxlite`. |
| `FASTCLAW_SANDBOX_IMAGE` | dashboard | Docker image (Docker/Boxlite backend) or E2B template id. |
| `FASTCLAW_SANDBOX_BOXLITE_URL` | unset | Boxlite REST API base URL, e.g. `https://api.boxlite.ai/v1`. |
| `FASTCLAW_SANDBOX_BOXLITE_CLIENT_ID` | `default` | Boxlite client identifier. |
| `BOXLITE_API_KEY` | unset | Bearer token for the Boxlite API. |
| `FASTCLAW_OBJECT_STORE_*` | unset | S3-compatible blob store for distributed deploys (multi-pod skill / file hydration). |
| `FASTCLAW_SKILL_REGISTRY` | `skillhub` | `skillhub` uses the company SkillHub; `internet` uses skills.sh + ClawHub. |
| `FASTCLAW_SKILLHUB_BASE_URL` | built-in default | Company SkillHub base URL when `FASTCLAW_SKILL_REGISTRY=skillhub`. |
| `FASTCLAW_SKILLHUB_PERMISSION_REQUEST_URL` | unset | SkillHub permission request page base URL for viewer skills; FastClaw appends `skillId` and `name` query params. |
| `FASTCLAW_ENTERPRISE_GATEWAY_SECRET_KEY` | unset | 32-byte AES-GCM key for the enterprise gateway `X-EIPGW-USERID` header. Overrides the DB setting. |
| `FASTCLAW_ENTERPRISE_HR_SYNC_STRATEGY` | `hr_sync_v1` | `hr_sync_v1` (legacy) or `hr_sync_v2` for the HR directory sync source. |
| `FASTCLAW_OBSERVABILITY_ENABLED` | `false` | Enable OpenTelemetry tracing. |
| `FASTCLAW_OBSERVABILITY_EXPORTER` | unset | `langfuse_otlp_http` or `otlp_http`. |
| `FASTCLAW_OBSERVABILITY_OTLP_ENDPOINT` | unset | Generic OTLP/HTTP trace endpoint (Grafana Tempo, Jaeger, …). |
| `FASTCLAW_OBSERVABILITY_SAMPLE_RATIO` | `1.0` | Trace sampling ratio (0.0–1.0). |
| `FASTCLAW_LANGFUSE_BASE_URL` | unset | Langfuse instance URL, e.g. `https://cloud.langfuse.com`. |
| `FASTCLAW_LANGFUSE_PUBLIC_KEY` | unset | Langfuse public key (also accepted as `LANGFUSE_PUBLIC_KEY`). |
| `FASTCLAW_LANGFUSE_SECRET_KEY` | unset | Langfuse secret key (also accepted as `LANGFUSE_SECRET_KEY`). |
| `FASTCLAW_SEARXNG_ENDPOINT` | unset | SearXNG base URL for the `web_search` tool. |
| `FASTCLAW_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error`. |

Anything not on this list — providers, models, default model, skill
catalog, channels, plugin config, scheduler — is configured at runtime
through the web UI (`http://localhost:18953`) or the CLI (`fastclaw
agents config`, `fastclaw provider`, `fastclaw skill`).

Example `.env`:

```bash
FASTCLAW_PORT=18953
FASTCLAW_BIND=all
FASTCLAW_STORAGE_TYPE=postgres
FASTCLAW_STORAGE_DSN=postgres://fastclaw:fastclaw@127.0.0.1:5432/fastclaw?sslmode=disable
FASTCLAW_LOG_LEVEL=debug
```

## Deployment

### Local

```bash
fastclaw                    # foreground (^C to stop)
fastclaw daemon start       # background (logs at ~/.fastclaw/logs/gateway.log)
fastclaw daemon status
fastclaw daemon stop
fastclaw daemon install     # register as a launchd / systemd service
```

`FASTCLAW_PID_FILE` overrides the daemon PID file path. `FASTCLAW_LOG_FILE`
overrides the daemon log path. In daemon mode, the wrapper also rotates logs
locally with defaults of `50MB` per file and `5` backups; override with
`FASTCLAW_LOG_MAX_SIZE_MB` and `FASTCLAW_LOG_MAX_BACKUPS`.

LLM debug dumps (`FASTCLAW_DUMP_LLM*`) also default under
`$FASTCLAW_RUNTIME_ROOT/logs/` and can be overridden per file.

### Manage agents from the CLI (`fastclaw agents …`)

The `fastclaw agents` subcommand is a thin convenience wrapper around the
same store the dashboard uses. Agents you create here show up in the web
UI and vice-versa — there's only ever one TalentsView deployment per
`FASTCLAW_HOME`.

```bash
# Zero to a chattable agent in one command. On a fresh install this
# creates an `admin` user (random password printed once) and starts
# the gateway daemon if it isn't already running.
fastclaw agents init alpha \
  --provider openai \
  --model openai/gpt-4o-mini \
  --api-key-env OPENAI_API_KEY

# Set per-agent overrides (model, temperature, sandbox, …).
fastclaw agents config alpha set temperature 0.7
fastclaw agents config alpha set sandbox.enabled true

# Upload the agent's identity files.
fastclaw agents files put alpha SOUL.md ./SOUL.md
fastclaw agents files put alpha IDENTITY.md ./IDENTITY.md

# Inspect.
fastclaw agents ls
fastclaw agents config alpha get
fastclaw agents files ls alpha

# Tear down.
fastclaw agents rm alpha
```

The CLI opens the operator's store directly (sqlite at
`~/.fastclaw/fastclaw.db`, or whatever `FASTCLAW_STORAGE_DSN` points at)
and writes through the same code paths the gateway uses. It does not
require the gateway to be running — but `agents init` will spin one up
in the background so a fresh agent is immediately reachable at
`http://localhost:18953`. Subsequent CLI writes (`config set`,
`files put`, `rm`, `init` re-runs) send `SIGHUP` to the running gateway
so it hot-reloads without restart. Windows lacks `SIGHUP` delivery, so
the CLI falls back to a hint asking you to run `fastclaw daemon restart`.

The default owner is the `admin` user. On an empty database
`agents init` creates that account with a generated password (printed
once); on a populated database it expects `admin` to exist or
`--username` to point at an existing user.

#### Resolving agents

CLI commands accept either a display name or an `agt_…` id:

- `fastclaw agents config alpha get` — by display name (must be unique)
- `fastclaw agents config agt_d3c4a5… get` — by id

If the same text matches one agent's id and a different agent's display
name, the CLI reports an ambiguity instead of guessing.

When you create an agent via `agents init <name>`, the name is the
display name and the id is auto-generated. To update an agent that was
created via the dashboard, pass its id explicitly:

```bash
fastclaw agents init "Cool Agent" --id agt_d3c4a5...
```

#### Configuration keys

Per-agent (saved at `scope=agent` under the agent's id):

- `model`, `temperature`, `maxTokens`, `thinking`, `policy`
- `sandbox`, `sandbox.enabled`, `sandbox.backend`, `sandbox.image`, `sandbox.network`

System-wide (saved at `scope=system`):

- `plugins`, `plugins.<name>`
- `skills.install`, `skills.entries`, `skillsLearner`
- `tools.providers`, `tools.categories`
- `objectstore`, `taskqueue`, `heartbeat`, `memory`, `privacy`, `hooks`, `teams`

System-wide keys can be written before any agent exists:

```bash
fastclaw config set skills.entries.camoufox-cli.enabled false
fastclaw config get skills.entries
```

Provider configs live in `scope=system` and are addressed as
`provider.<name>.<field>`:

```bash
fastclaw agents config alpha set provider.openai.apiKeyEnv OPENAI_API_KEY
fastclaw agents config alpha set provider.openrouter.apiBase https://openrouter.ai/api/v1
fastclaw agents config alpha set provider.openai.model gpt-4o      # adds; idempotent
fastclaw agents config alpha set provider.openai.models '[]'        # explicit clear
# Built-in MaaS uses FASTCLAW_MAAS_PROVIDER_KEY (default: TalentsView) and FASTCLAW_MAAS_API_BASE.
fastclaw agents config alpha set provider.maas.apiKey sk-...
```

Provider presets ship for `maas` (TalentsView), `openai`, `openrouter`,
`anthropic`, `deepseek`, `ollama` — `--api-key-env` populates `apiKey` from
the named environment variable, the rest comes from the preset.

#### Agent system files

The CLI reads and writes the same `agent_files` table the dashboard's
file editor uses. Allowlisted filenames: `SOUL.md`, `IDENTITY.md`,
`USER.md`, `BOOTSTRAP.md`, `MEMORY.md`, `HEARTBEAT.md`, `AGENTS.md`,
`TOOLS.md`, `agent.json`.

| Subcommand | Purpose |
|---|---|
| `agents init <name>` | Create or update an agent (provider/model/sandbox/files) |
| `agents ls` | List all agents in the store |
| `agents config <name> get\|set [key] [value]` | Read or update a config value |
| `agents files ls\|put\|get <name>` | Read / write the agent's system files |
| `agents rm <name>` | Delete the agent record and its system files |

### Manage API keys from the CLI (`fastclaw apikey …`)

Issue and manage programmatic credentials for external integrations.

#### Key types

| type | Scope | Use case |
|------|-------|----------|
| `admin` | Full platform access, all agents | Admin automation, CI/CD |
| `user` | Owner's agents; supports `X-Fastclaw-End-User` for app_user provisioning | SaaS proxy layer, multi-tenant apps |
| `agent` | Explicit agent list only; cannot create agents | Bots, single-purpose integrations |

#### Commands

```bash
# Create a key (token shown once — save immediately)
fastclaw apikey create --name "my-key" --type user [--owner <user-id>]

# List keys for a user (defaults to first super_admin)
fastclaw apikey list [--owner <user-id>]

# Delete a key
fastclaw apikey delete --id <apikey-id>

# Rotate a key (old token invalidated, new token shown once)
fastclaw apikey rotate --id <apikey-id>
```

**Flags:**
- `--name` (required): human-readable key name
- `--type` (default `user`): `admin`, `user`, or `agent`
- `--owner` (optional): owner user ID; defaults to first super_admin

#### Multi-tenant app_user flow

A `type=user` key combined with the `X-Fastclaw-End-User` header enables
per-end-user data isolation without pre-registering users in TalentsView:

```
Authorization: Bearer <user-key-token>
X-Fastclaw-End-User: <your-app-user-id>
```

TalentsView lazily mints a stable internal user for each unique
`(api_key_id, external_id)` pair. Sessions, memory, and files are fully
isolated per end-user.

### Docker
```bash
cd deploy/docker && ./start.sh
```

For a sub-path deployment, pass the same base path at image build time
and container run time:

```bash
docker build --build-arg FASTCLAW_BASE_PATH=/crew -t fastclaw-gru .
docker run -e FASTCLAW_BASE_PATH=/crew -p 18953:18953 fastclaw-gru
```

### Kubernetes

```yaml
env:
  - name: FASTCLAW_BIND
    value: "all"
  - name: FASTCLAW_STORAGE_TYPE
    value: "postgres"
  - name: FASTCLAW_STORAGE_DSN
    valueFrom:
      secretKeyRef:
        name: fastclaw-db
        key: dsn
  - name: FASTCLAW_OBJECT_STORE_ENDPOINT
    value: "s3.amazonaws.com"
  - name: FASTCLAW_OBJECT_STORE_BUCKET
    value: "fastclaw-skills"
```

No config file is mounted — bootstrap is env-only. See `deploy/k8s/`
for full manifests.

### Sub-path reverse proxy

By default TalentsView is served at `/`. To publish it under a shared domain
path such as `https://askdean.com/crew`, build and run with the same
`FASTCLAW_BASE_PATH`:

```bash
make build BASE_PATH=/crew
FASTCLAW_BASE_PATH=/crew ./bin/fastclaw gateway --port 18953
```

The build-time value is required because the Next.js static export bakes
asset URLs such as `/crew/_next/...` into the generated files. The runtime
value is required so the Go gateway only serves routes under `/crew/...`
and strips that prefix before dispatching to internal handlers.

Use a proxy that preserves the `/crew` prefix:

```nginx
location = /crew {
  return 301 /crew/;
}

location /crew/ {
  proxy_pass http://192.168.31.252:18953;
  proxy_set_header Host $host;
  proxy_set_header X-Forwarded-Proto $scheme;
  proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

Do not combine `FASTCLAW_BASE_PATH=/crew` with an nginx rule that strips
`/crew` before proxying. If nginx strips the prefix, run TalentsView with the
default base path instead.

## Building

```bash
make build                  # builds the web bundle and the Go binary → bin/fastclaw
make install                # installs to $HOME/.local/bin (override with PREFIX=)
make release-local          # cross-compile darwin / linux / windows into dist/
```

The Makefile bakes the version, commit, and build date into the binary
via `-ldflags`. CI uses these targets too — see `.github/workflows/`.

## License

TalentsView is **source-available** under the [TalentsView Community License](LICENSE),
based on Apache License 2.0 with additional conditions.

**TL;DR:**
- ✅ Use it commercially as a backend for your own product
- ✅ Internal deployment within your organization
- ❌ Hosting TalentsView as a multi-tenant SaaS for unrelated organizations
  (without a commercial license)
- ❌ Removing or modifying the TalentsView branding in the dashboard UI

The full Apache 2.0 text is reproduced inside the [LICENSE](LICENSE) file
under the addendum. For commercial licensing inquiries: support@thinkany.ai.
