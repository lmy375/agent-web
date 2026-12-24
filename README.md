# agent-web

English | [简体中文](README.zh.md)

A remote, browser-based UI for the coding agents installed on one machine.
Today that is [Claude Code](https://docs.anthropic.com/en/docs/claude-code),
[Codex](https://developers.openai.com/codex/cli),
[OpenCode](https://opencode.ai),
[Pi](https://github.com/earendil-works/pi),
[DeepSeek Harness](https://www.npmjs.com/package/@deepseek-ai/dsh),
[豆包](https://www.npmjs.com/package/@bytedance/doubao-cli) and
[WorkBuddy](https://www.npmjs.com/package/@tencent-ai/codebuddy-code) —
different processes, different wire protocols, one chat.

Single user, no accounts. Run it on localhost or behind a private network / VPN.

```
┌──────────────────────┐  REST  /api/...                 ┌──────────────────────────────────┐
│ frontend             │ ──────────────────────────────► │ backend (Go)                     │
│ React / Vite         │  SSE   /api/threads/{id}/events │   Service ── kind-neutral policy │
│                      │ ◄────────────────────────────── │     │        + one thread list   │
│                      │  SSE   /api/events (directory)  │     ├── claudecode ── claude ────┼─► stream-json stdio
└──────────────────────┘                                 │     ├── codex ─────── codex ────┼─► JSON-RPC stdio
                                                         │     ├── opencode ──── opencode ─┼─► HTTP + SSE
                                                         │     ├── pi ────────── pi ───────┼─► JSON lines stdio
                                                         │     ├── dsh ───────── dsh ──────┼─► JSON-RPC stdio
                                                         │     └── acpclient ─── doubao /  ┼─► ACP stdio
                                                         │                       codebuddy│
                                                         └──────────────────────────────────┘
```

## Why one protocol

Every harness has its own idea of a conversation: Claude Code is one subprocess
per session speaking newline JSON, Codex is a single `app-server` multiplexing
every thread over JSON-RPC, OpenCode is an HTTP server you talk to like any
other API, Pi is again one subprocess per session, answering each command by
the id it was sent with. Behind all of them is the same shape — a turn, streamed text and
reasoning, tool calls with results, and the moments where the agent stops and
asks you something.

The backend models exactly that shape and adapts each harness to it. The result
is that switching agents changes what the descriptor offers, never how the app
works: the same transcript, the same permission card, the same composer.

## Features

- Streamed text, reasoning and tool cards, with a subagent's own work nested
  under the call that started it
- Permission prompts, questions and plan approvals, answered from the browser
- Per-thread model and whatever knobs the agent itself has — chosen when the
  thread is created, changed any time after, and named and valued the way that
  agent names and values them
- Interrupt a running turn; steer one mid-flight where the harness supports it
- A context ring in the composer, holding the window, the per-turn cost and
  what fills it, where the harness reports them
- One system prompt for the whole workspace, appended to or standing in for
  each harness's own instructions
- Paste, drop or pick images into a message
- Slash-command autocomplete and `@` file search, both from the server
- Pick a working directory per thread: type a path, or browse the machine from
  the folder button beside it
- A right-hand files, terminal and browser panel: the file tree is rooted at
  the active thread's directory with upload, download, folder creation, deletion
  and text editing, the PTY-backed shell runs over WebSocket with resizing and
  restart, and the iframe browser opens local HTML files, localhost servers and
  public pages and explains when a site refuses framing
- A fixed system monitor in the top-right corner shows live CPU and memory
  percentages; click it for OS, CPU, memory, disk and GPU information for the
  machine running the server
- Idle harness processes are stopped and transparently resumed on the next prompt
- Optional single-password login covering the REST API and the event streams

## Prerequisites

- Go 1.24 (`go.mod` will fetch the toolchain if your `go` is older)
- Node 22 and [pnpm](https://pnpm.io/)
- At least one agent CLI, signed in:

| Agent | Install | Sign in | Check | Built against |
| --- | --- | --- | --- | --- |
| Claude Code | `npm i -g @anthropic-ai/claude-code` | `claude login` | `claude auth status` | 2.1.270 |
| Codex | `npm i -g @openai/codex` | `codex login` | `codex doctor` | 0.153.2 |
| OpenCode | `npm i -g opencode-ai` | `opencode auth login` | `opencode models` | 1.18.31 |
| Pi | `npm i -g @earendil-works/pi-coding-agent` | `pi`, then `/login` | `pi --list-models` | 0.85.1 |
| DeepSeek Harness | `npm i -g @deepseek-ai/dsh` | sign in with a DeepSeek account in DSH, or set `DEEPSEEK_API_KEY` | `dsh --version` | 0.3.0-rc.3 |
| 豆包 | `npm i -g @bytedance/doubao-cli --foreground-scripts` | `doubao login` | `doubao auth status` | 2.41.1 |
| WorkBuddy | `npm i -g @tencent-ai/codebuddy-code` | `codebuddy` | `codebuddy --version` | 2.191.5 |

An agent that is missing or signed out still appears in the UI, greyed out with
the reason — the others keep working.

DeepSeek Harness needs Node.js `^24.22.3 || >=26.13.1`; the Node 22 above is
only for the frontend build.

**Built against** is the version each adapter was written and verified on. None
of them publishes a stable wire protocol: flags, JSON-RPC notification
names and event fields move between releases, and the adapters read them
directly. So a much newer CLI usually keeps working and loses one specific thing
quietly — reasoning stops appearing, a tool card stops being drawn — rather than
failing outright. When something goes missing after an upgrade, suspect the
adapter for that kind first; `AGENT_WEB_E2E=1 go test ./internal/server/ -v`
drives Claude Code against the real CLI.

## Quick start

Development, both sides reloading:

```bash
./dev.sh
```

Open http://localhost:5173. The script installs the frontend dependencies the
first time, builds the frontend into `backend/internal/webui/dist` when the
sources are newer than the last build, runs Vite with its own module
replacement, and rebuilds and restarts the backend whenever a Go file changes —
a build that fails leaves the running server up and prints the compiler's
output. Vite proxies `/api` to the backend on `AGENT_WEB_PORT` (default 8000);
a port already in use stops the script and names what holds it. Ctrl-C stops
both sides.

One process:

```bash
cd frontend && pnpm install && pnpm build
```

```bash
cd backend && go run ./cmd/agentweb
```

The backend then serves `backend/internal/webui/dist` alongside the API on
`AGENT_WEB_HOST:AGENT_WEB_PORT` (default `127.0.0.1:8000`).

From GitHub, no clone and no Node — the built frontend is embedded in the
binary (`backend/internal/webui/dist`):

```bash
go run github.com/lmy375/agent-web/backend/cmd/agentweb@latest
```

`pnpm build` in `frontend/` writes straight into `backend/internal/webui/dist`,
so there is no separate copy step: commit the rebuilt directory together with
the source change. CI rejects a push whose committed copy is stale, and the
tracked copy is always a working build, so the default branch stays runnable
even if a rebuild is forgotten.

## Starting a thread

The new-thread dialog asks three things: which agent, how it should run, and
where. The options row is drawn from the chosen agent's descriptor — its model
list and its own knobs — so an agent with no reasoning knob shows one control
fewer, and picking a different agent redraws the row instead of carrying over a
value that means nothing to it. The knobs are the harness's: Claude Code offers
`permission-mode` and `effort`, Codex offers `approvalPolicy` and `sandbox`
separately because that is how the app-server asks, OpenCode offers the
`agent` list its own config defines, Pi offers `thinking`, the level
`pi --thinking` takes, DeepSeek Harness offers `reasoning_effort`, the
levels its profile reports, 豆包 offers `permission-mode` and `effort`, and
WorkBuddy offers `permission-mode` and `thought_level`. Every option defaults to what that agent
reports and can be changed later from the composer.

The working directory is the one choice a thread cannot revisit, so the dialog
states it plainly: type a path, or open the folder button to browse the machine
the server runs on. Whichever directory you stop in is the one the thread gets.

## Conversation display

Consecutive tool calls and reasoning are grouped into a collapsed activity
summary, even when they arrive in separate agent messages. Open the summary to
browse individual calls, then open a call to see its input, output, images and
subtasks. Replies, user messages, errors and approval requests remain visible.
Activity summaries show running, failed and missing-result states, and carry the
newest line of reasoning they hold — while the turn runs that reads as a live
status line, and it is the only reasoning a collapsed group would otherwise
show. Reasoning previews use an excerpt of the original text. All controls
support Chinese and English and can be expanded with the keyboard.

## System prompt

Settings holds one system prompt for the whole workspace, and a mode saying
what it does to a harness's own instructions: **Append** adds to them,
**Replace where possible** stands in for them wherever the harness allows that
and appends where it does not. What each agent does with it is drawn from its
descriptor and shown beside it in the same dialog.

| Agent | Append | Replace | What it becomes |
| --- | --- | --- | --- |
| Claude Code | yes | yes | `--append-system-prompt` / `--system-prompt` |
| Codex | yes | yes | `developerInstructions` / `baseInstructions` on `thread/start` |
| OpenCode | yes | no | the message's `system`, carried alongside the server's own baseline |
| Pi | yes | yes | `--append-system-prompt` / `--system-prompt` |
| DeepSeek Harness | yes | no | a generated `--patch` overlay sets the system-prompt entry's `personaSuffix` alongside its default `personaPrefix` |
| 豆包 | no | no | not supported by its ACP server |
| WorkBuddy | no | no | not supported by its ACP server |

A thread is given the prompt as it stood when the thread was created, and keeps
it: **editing the setting reaches the threads started next, never the
conversations already under way.** Harnesses read the prompt when a process
starts or a conversation opens, so following a later edit would mean one set of
instructions for the turns before it and another for the turns after.

Replacing is the whole prompt: a harness's own instructions include how it is
told to use its tools, and standing those down changes how the agent works, not
only how it writes.

## Model configuration

Workspace settings can point every agent at one endpoint and one model. The
settings page asks the server to list `GET <base URL>/models` for the URL and
key typed in the form, offers the result in a picker, and saves the chosen
model id together with the base URL and API key. The base URL must be an
http(s) URL, the API key may be empty for local endpoints, and clearing the
base URL and model returns every agent to its own default model.

While a configuration is saved, each agent process is started with that
endpoint and model in place of its own:

| Agent | How the endpoint and model arrive |
| --- | --- |
| Claude Code | `ANTHROPIC_BASE_URL` (with any trailing `/v1` dropped), `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_MODEL` and the opus/sonnet/haiku/fable/small-fast/subagent model variables; `ANTHROPIC_API_KEY` and `CLAUDE_CODE_OAUTH_TOKEN` are cleared |
| Codex | `-c model_provider="agent_web"` plus a generated `model_providers.agent_web` (`base_url`, `OPENAI_API_KEY`, `wire_api="responses"`), `-c model=...`, and `OPENAI_API_KEY` / `OPENAI_BASE_URL` in the environment |
| OpenCode | `OPENCODE_CONFIG_CONTENT` declares an `agent-web` provider and its single model; prompts name `agent-web/<model>` |
| Pi | a generated `<AGENT_WEB_DATA_DIR>/pi-agent/models.json` provider, selected with `PI_CODING_AGENT_DIR` |
| DeepSeek Harness | a generated `<AGENT_WEB_DATA_DIR>/dsh` `--patch` overlay declares an `agent-web` provider (`openai-completions`, key in `AGENT_WEB_DSH_API_KEY`) and selects `agent-web/<model>` |
| 豆包 | no endpoint override; the CLI signs in with its own account and lists its own models |
| WorkBuddy | a generated `<AGENT_WEB_DATA_DIR>/workbuddy/models.json` and `CODEBUDDY_CONFIG_DIR`, with `CODEBUDDY_MODEL` and the API key passed through the environment; its `projects` directory links to the owner's own so transcripts stay shared, and no account login is needed while active |

The agent runtime descriptors are probed again under the new configuration, so
the model picker shows the configured model, and a running process started
under the old configuration is restarted with the new environment before its
next prompt. Threads that followed the override are moved to the new model when
it is switched, and return to their harness's default model when the override is
cleared. Claude Code needs an endpoint that speaks the Anthropic Messages API;
the agents that honour the override use the OpenAI-compatible routes.

## Interface language

The frontend supports Simplified Chinese and English. The selector lives in
settings, opened from the sidebar footer (and stands on its own on the sign-in
and connection-error screens, which have no sidebar). The choice is stored on
the server, so it follows you to any browser; a copy in `localStorage` is what
the first paint and the two screens with no session read, since neither can ask
the server. An install nobody has chosen a language for follows the browser's
supported language preferences, falling back to English. Switching languages
preserves the current conversation and unsent draft.

UI translations live in `frontend/src/i18n/en.ts` and `zh.ts`, with shared typed
keys. Conversation content, paths, model names and raw server diagnostics stay
in their original language.

## Configuration

Environment variables prefixed `AGENT_WEB_`, read from the environment or from a
`.env` file in the backend's working directory. See
[backend/.env.example](backend/.env.example).

| Variable | Default | Purpose |
| --- | --- | --- |
| `AGENT_WEB_ROOT_DIR` | `~/agent-web-workspace` | Default working directory for new threads; the picker can choose any other |
| `AGENT_WEB_DATA_DIR` | `~/.agent-web` | Thread registry, auth secret, and the generated Pi, DSH and WorkBuddy model config directories |
| `AGENT_WEB_AGENTS` | all | Comma-separated kinds to expose, in order: `claude_code,codex,opencode,pi,dsh,doubao,workbuddy` |
| `AGENT_WEB_CLAUDE_PATH` / `CODEX_PATH` / `OPENCODE_PATH` / `PI_PATH` / `DSH_PATH` / `DOUBAO_PATH` / `WORKBUDDY_PATH` | on `PATH` | Explicit harness binaries |
| `AGENT_WEB_CLAUDE_OAUTH_TOKEN` | unset | Token from `claude setup-token`, when there is no `claude login` |
| `AGENT_WEB_IDLE_TIMEOUT_S` | `900` | Seconds before an idle harness process is stopped |
| `AGENT_WEB_HOST` / `AGENT_WEB_PORT` | `127.0.0.1` / `8000` | Bind address |
| `AGENT_WEB_STATIC_DIR` | repo's `backend/internal/webui/dist` if present, else embedded | Built frontend to serve |
| `AGENT_WEB_PASSWORD` | unset | Password for the web UI; unset disables the login screen |
| `AGENT_WEB_AUTH_TTL_S` | `2592000` (30 days) | How long a login lasts |
| `AGENT_WEB_COOKIE_SECURE` | auto | Force `Secure` on the auth cookie; auto = on over https |
| `AGENT_WEB_ALLOWED_ORIGINS` | unset | Exact origins allowed to call the API; unset = same host, plus loopback when bound to loopback |
| `AGENT_WEB_ALLOW_NO_AUTH` | `false` | Permit binding a non-loopback host with no password |

### Login

Set `AGENT_WEB_PASSWORD` and restart. A successful sign-in stores an
HMAC-signed token in an httpOnly, SameSite=Lax cookie, which authenticates REST
calls and the SSE streams alike — an `EventSource` cannot attach headers, so a
cookie is the only credential that covers both. Failed logins are rate-limited
per IP and globally.

The signing key is derived from the password and a random per-install key in
`AGENT_WEB_DATA_DIR/auth_secret`, so **changing the password signs every browser
out** while a restart does not.

Leaving the password unset disables the gate, which is only allowed on a
loopback host: with no password on any other address the server refuses to
start, since every thread runs with your shell and filesystem access. Override
with `AGENT_WEB_ALLOW_NO_AUTH=true` only when the port is protected some other
way (VPN, SSH tunnel, authenticating reverse proxy).

## API

| Method | Path | Description |
| --- | --- | --- |
| GET | `/api/auth/status` | Public. Whether a password is required and whether this browser is signed in |
| POST | `/api/auth/login` / `logout` | Public. Sets or clears the auth cookie |
| GET | `/api/config` | Default working directory and home directory |
| GET / PUT | `/api/settings` | Interface language, the workspace system prompt and the model endpoint |
| POST | `/api/models/fetch` | List models from an OpenAI-compatible `base_url` and `api_key` without saving them |
| GET | `/api/agents` | One descriptor per agent: capabilities, models, commands, defaults, its install command, why it is unavailable |
| GET | `/api/system` | Live host overview: OS, CPU, memory, disks and GPUs |
| GET | `/api/fs/dirs` | Sub-directories of `?path=`, for the work-directory picker |
| GET | `/api/files/tree` | One directory of the file browser at `?path=` |
| GET / PUT | `/api/files/content` | Read or save a UTF-8 text file under the edit size cap |
| POST | `/api/files/folder` | Create one folder |
| DELETE | `/api/files?path=` | Delete a file or folder tree |
| POST | `/api/files/upload` | Multipart upload (`dir` field plus one `file` part) |
| GET | `/api/files/download?path=` | Download a file as an attachment |
| GET | `/api/files/preview/{path...}` | Serve a local file for the browser panel, sandboxed with a CSP so its scripts stay out of the app origin |
| GET | `/api/browser/probe?url=&origin=` | Check whether a URL allows iframe embedding: `X-Frame-Options`, CSP `frame-ancestors`, mixed content |
| WS | `/ws/terminal?cwd=&cols=&rows=` | PTY shell: JSON `input`/`resize` frames in, binary output and `exit` JSON frames out |
| GET | `/api/events` | SSE. `thread_updated` and `thread_deleted` for every thread |
| GET / POST | `/api/threads` | The directory (keyset `cursor`) / create a thread |
| GET / PATCH / DELETE | `/api/threads/{id}` | Detail (pending interactions, context usage, last turn) / rename / delete |
| GET | `/api/threads/{id}/messages` | Settled transcript, paged backwards with `before` |
| GET | `/api/threads/{id}/events` | SSE. Increments only |
| POST | `/api/threads/{id}/input` | `prompt`, `interrupt`, `steer`, `set_options`, `interaction_response`. Always 204 |
| GET | `/api/threads/{id}/files/search` | `@` panel, scoped to the thread's directory |

A thread id is `<agent_kind>:<id>`, so the server routes on a prefix and never
looks up ownership. Commands return 204 and nothing else: everything a command
produces arrives on the event stream.

**Connect in this order: open `/events`, then GET the detail, then GET the
messages.** Events that arrive before the fetches can only be duplicates, which
the client drops by id. The other order loses whatever lands in the gap — which
is exactly where a permission prompt would be.

## agent-one SDK, CLI and ACP bridge

All harness adapters, the thread service, the protocol types and the Hub live
in the standalone Go module [agent-one](agent-one). The web backend imports
only `github.com/lmy375/agent-web/agent-one`; adding an agent means adding a
backend under `agent-one/agents/` and one case in `agentone.New`, with no
change to the HTTP shell.

The module also builds the `agent-one` command:

```bash
cd agent-one && go build -o agent-one ./cmd/agent-one
```

| Command | Purpose |
| --- | --- |
| `agent-one agents [--json]` | List built-in agents and whether each can start a session |
| `agent-one sessions [--json] [--limit N]` | List sessions in the shared thread registry across all agents |
| `agent-one show <thread-id> [--json]` | Show one session's detail and transcript |
| `agent-one new --agent KIND [--cwd DIR] [--model MODEL] [--set k=v]... [--prompt TEXT] [--json]` | Create a session for any agent; with `--prompt` stream events until the turn ends (`--json` emits one SDK event per line) |
| `agent-one acp [--agent KIND]` | Serve the ACP bridge over stdio |

The CLI reads the same `AGENT_WEB_*` environment variables with the same
defaults, so it sees the same sessions and harness paths as the web server.

`agent-one acp` speaks the Agent Client Protocol (JSON-RPC 2.0, one JSON
message per line on stdio): `initialize`, `session/new`, `session/load`,
`session/resume`, `session/list`, `session/prompt`, `session/cancel` and
`session/set_config_option`, plus `session/update` notifications and
`session/request_permission` prompts. `--agent` chooses the default kind;
clients can select one per session with `_meta: {"agent-one": {"agent":
"codex"}}` on `session/new`. Model choices and agent settings are exposed as
`configOptions`. `mcpServers` on `session/new` must be empty because harness
MCP servers are configured by the harness itself.

The SDK event stream uses ACP's `session/update` vocabulary and payload fields
directly: `agent_message_chunk`, `agent_thought_chunk`, `user_message_chunk`,
`tool_call` and `tool_call_update`. Message ids, block positions, detailed
tool kinds and incremental argument/output deltas travel under
`_meta["agent-one"]`, which ACP allows on every update object. Events ACP has
no variant for (`turn_started`, `turn_usage`, `turn_finished`, `context_usage`,
`context_boundary`, `background_tasks`, `background_task_finished`, `notice`,
`error`, `interaction_request`, `interaction_resolved`, `thread_updated`, and
the settled `user_message` / `assistant_message` snapshots) are sent as
`_agent-one/event` notifications with `{sessionId, event}`. `initialize`
advertises this surface in `agentCapabilities._meta["agent-one"]`; ACP clients
that do not recognize the underscore-prefixed method ignore it. The web server
and CLI consume the same SDK events over SSE and JSON lines, so the ACP bridge
only changes the envelope and does not translate update fields.

## How it works

- [agent-one/protocol](agent-one/protocol) — the shared vocabulary.
  Closed enums with a comment on each member naming the native value it maps to;
  20 server events; 5 client commands; 3 interaction kinds.
- [agent-one/chat](agent-one/chat) — `Service` dispatches by kind
  and is the single place kind-neutral policy lives. `Registry` is the SQLite
  database of threads created here or materialized on first open from a
  harness's own history, plus the one row of workspace settings;
  `ThreadRecord` is both the row and the mapped model, and the schema is
  migrated on every start. The directory merges registry rows with every
  harness's local sessions, deduplicated by native id, so conversations
  started in a terminal show up and open in the browser; the first open,
  rename, option change or prompt stores the row. `Hub` fans events out to
  per-thread and directory subscribers.
- [agent-one/agents/claudecode](agent-one/agents/claudecode) —
  `claude --print --input-format stream-json` plus the control channel
  multiplexed onto the same pipes (`initialize`, `interrupt`, `set_model`,
  `get_context_usage`, and the CLI's `can_use_tool` prompts). One subprocess per
  live thread, reaped when idle, resumed with `--resume`. `--thinking-display
  summarized` is what makes reasoning arrive with text in it. The directory
  lists the transcripts under `~/.claude/projects`.
- [agent-one/agents/codex](agent-one/agents/codex) — one
  `codex app-server` for every thread, JSON-RPC over stdio, notifications routed
  by `threadId` and approvals answered as JSON-RPC responses. Started with
  `-c model_reasoning_summary=detailed`, without which the server streams no
  reasoning at all. The directory lists threads from every provider through
  `thread/list`.
- [agent-one/agents/opencode](agent-one/agents/opencode) — a
  hosted `opencode serve`, one SSE subscription for all threads, `?directory=`
  scoping each call to its thread's project. The directory reads `/session`
  across all projects.
- [agent-one/agents/pi](agent-one/agents/pi) — `pi --mode rpc`,
  one subprocess per live thread, one JSON object per line each way, every
  command answered by id. A new thread pins pi's session id to its own; a
  reaped thread reopens the session file pi named with `--session`, and
  history is read straight from that file. The directory scans both pi's own
  agent directory and the generated `<AGENT_WEB_DATA_DIR>/pi-agent` sessions.
- [agent-one/agents/acpclient](agent-one/agents/acpclient) — ACP over stdio
  shared by 豆包 (`doubao acp serve`) and WorkBuddy (`codebuddy --acp`), one
  subprocess per live thread, reaped when idle and resumed with `session/load`.
  New threads come from `session/new`, approvals and plan exits from
  `session/request_permission`, and WorkBuddy's history is read from its local
  JSONL transcript. The directory uses ACP `session/list` and, for WorkBuddy,
  also scans its local JSONL projects directory. WorkBuddy follows the
  workspace model override through a generated `models.json`; 豆包 keeps its
  account models.
- [agent-one/agents/dsh](agent-one/agents/dsh) — `dsh --profile sdk`,
  one subprocess per live thread speaking newline-delimited JSON-RPC 2.0 over
  stdio, with approvals and questions answered as JSON-RPC responses. A
  throwaway `--profile acp` session probes the model list and reasoning levels,
  because the SDK profile has no call that lists them. A reaped thread resumes
  with `session/resume`; history is read from its zstd-compressed JSONL log
  under `$DSH_HOME/sessions`, which is also where the directory discovers its
  sessions.
- [frontend/src/store/transcript.ts](frontend/src/store/transcript.ts) — folds
  live events and replayed history through one function, which is why a reload
  renders exactly what the stream did.

Three design decisions worth calling out:

1. **A directory stream.** `thread_updated` could have lived only on a thread's
   own stream, but then a browser sidebar would have to poll, so `/api/events`
   carries directory events for every thread at once.
2. **One registry over every harness's own history.** Harnesses keep listing
   their own sessions, and the directory merges those lists with one shared
   registry; opening a session recorded elsewhere stores a row the first time,
   so every later command works against the same record without a per-backend
   database.
3. **A single-password gate instead of per-user identity**, and `cwd` validated
   as "absolute, exists, is a directory" rather than against a fixed set of
   project roots.

## Notes and caveats

- Capabilities are not the same across agents, and the UI says so rather than
  pretending: Codex has no plan mode and Claude Code cannot steer a running
  turn, so neither control is drawn for them. OpenCode has no reasoning-effort
  knob, and reports a token count without a window size, so it gets a count
  instead of a ring. Knob names are not translated either — a control says
  `bypassPermissions` because that is the word the CLI takes, and a word that
  reads the same in the UI and in `claude --help` is worth more than a pretty
  one that reads the same on no harness at all. DeepSeek Harness cannot steer a
  running turn and reports no cost, so neither control is drawn, and prompts
  carry no images.
- DeepSeek Harness has no cancel call in its SDK profile: interrupting a turn
  closes the subprocess and its next prompt starts a fresh process that resumes
  the session. Its model picker lists both `deepseek-official/*` models (which
  need `DEEPSEEK_API_KEY` or a saved DSH model key) and `deepseek-account/*`
  models; the profile's current default is `deepseek-official/deepseek-v4-flash`,
  so pick an account model when only account sign-in is configured.
- Pi has no tool approval of its own: `read`, `bash`, `edit` and `write` run
  with the backend's permissions the moment the model calls them, in the
  browser exactly as in a terminal, so a Pi thread never shows a permission
  card. Dialogs raised by Pi extensions the owner has installed (`select`,
  `confirm`, `input`, `editor`) do reach the browser, as questions.
- One turn runs per thread at a time. A prompt sent while a turn is running is
  refused with `thread_busy`; press Stop first, or steer if the agent supports it.
- A prompt carries a random id. Re-sending the same one is a no-op, and the same id
  with different content is a conflict — so a retry after a dropped connection
  cannot double a turn. The ledger lives in memory: a restart forgets it, which
  costs one duplicated turn at worst, never a lost one.
- A thread's working directory is fixed when it is created. Claude Code stores
  its transcript under a hash of that path and Pi under a folder named after
  it, so moving a thread would orphan its history.
- The workspace prompt is read once per thread, when the thread is created. A
  thread whose harness cannot replace its own instructions carries the prompt as
  an append instead, which is what the agent list in settings says before you
  save.
- Live state is live. Pending interactions, context usage and the last turn's
  cost come from the running harness, so they are empty again after a server
  restart, while the transcript is not.
- Signing in grants the full access the user running the backend has, including
  `/api/fs/dirs`, which lists any directory that user can read.
- Serve over https (or a tunnel) if the port is reachable from anywhere but this
  machine: over plain http the password and cookie travel in the clear.
