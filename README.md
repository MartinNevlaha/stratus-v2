<p align="center">
  <img src="docs/assets/stratus.png" alt="Stratus" width="400" />
</p>

<h1 align="center">stratus v2</h1>

<p align="center">
  <strong>A production-grade AI development framework for Claude Code.</strong><br/>
  Persistent memory · semantic retrieval · Superpowers flows · voice input · live dashboard.
</p>

<p align="center">
  Single binary (~15 MB) · zero runtime dependencies · SQLite-backed · WebSocket real-time
</p>

---

## What it is

Stratus gives your AI coding assistant a persistent brain, a flow that follows larger changes made with [Superpowers](https://github.com/obra/superpowers) skills, and role agents — all visible from a live dashboard. It runs as a local server and exposes MCP tools for memory, retrieval, flows and messaging between sessions.

### Why it matters

Out of the box, Claude Code has no memory across sessions, no record of how a larger change is going, and no shared context between sessions. Stratus fills these gaps:

| Without Stratus | With Stratus |
|-----------------|--------------|
| Context window fills up, knowledge is lost | Persistent event store with FTS5 full-text search + semantic retrieval |
| Each session starts from scratch | Agents build on previous decisions, bugs fixed, patterns learned |
| No visibility into what agents are doing | Live dashboard: the running flow and its steps, plan progress, agent activity |
| Governance docs ignored | Chunked, FTS-indexed, surfaced in context on every request |
| Type every prompt by hand | Voice input: describe features, dictate bug reports, think out loud — hands stay on code |

---

## Features

### Memory
- **FTS5 event store** with deduplication, TTL, importance scoring, scoped search (`repo`, `global`, `user`)
- **Timeline** — retrieve chronological context around any memory event
- **Session tracking** — every Claude Code session recorded with initial prompt
- **Tags + refs** — structured metadata on every event

### Retrieval
- **Dual-backend**: Vexor (code embeddings, semantic) + FTS5 (governance docs, keyword)
- **Auto-routed** — code-like queries go to Vexor; governance/ADR queries go to FTS5
- **Watcher hook** — re-indexes on every file write, always fresh
- **Governance docs** — your ADRs, rules, and `.claude/` files chunked and indexed automatically

### Flow
Stratus follows a larger change through the [Superpowers](https://github.com/obra/superpowers) skills (verified with Superpowers 7.0.2 and 7.1.0; install the Superpowers plugin alongside Stratus). Small changes need no flow.

- **Start** — for a larger change Claude calls `flow_start` with a title, the steps it will take and a reason
- **Steps** — `clarify` (`superpowers:brainstorming`), `diagnose` (`superpowers:systematic-debugging`), `plan` (`superpowers:writing-plans`), `implement` (`superpowers:subagent-driven-development` or `superpowers:executing-plans`), `finish` (`superpowers:finishing-a-development-branch`); `flow_steps` changes the steps, with a reason
- **Difficulty and approval** — each plan task carries a `**Náročnosť:**` line (`jednoduchá`, `bežná` or `náročná`, with a one-line reason); once the plan is written, Claude calls `flow_approve` and Claude Code asks you to approve it before implementation starts
- **Follows by itself** — progress is read from the skills that run and the files under `docs/superpowers/specs`, `docs/superpowers/plans` and `.superpowers/sdd/`; nobody has to report phases
- **Shown in Prehľad** — the running flow with its steps and plan progress; when it ends Stratus writes a Wiki page about it
- **History** — workflows from earlier versions stay readable in Prehľad; the `orchestration` package still holds their state machine
- **Role agents** — every session is told at start (also after resume, clear and compact) which role agent does which work, which model and effort the roles table gives it, and the `Stratus: …` line each launch carries in its prompt
- **Guard** — `agent_guard` checks that line, the model and the effort of every role agent launch against the roles table; `phase_guard` holds `navrh-a-plan` to Markdown under `docs/`, `kontrola` to writing nothing and `diagnostika` to its own worktree; `release_guard` asks you before a push, a merge or a deploy; if a hook cannot read its input it blocks the call

### Role Agents (4) and Explore
Pre-configured, automatically written to `.claude/agents/`:

| Agent | Role |
|-------|------|
| `navrh-a-plan` | Design, ADRs and a plan with a difficulty per task; writes Markdown under `docs/` only |
| `diagnostika` | Root cause analysis in its own worktree; hands the result and a test back as text |
| `implementacia` | One task of an approved plan, with tests and a commit |
| `kontrola` | Review of a change against the plan and design; writes nothing |
| `Explore` | Read-only codebase search, runs on Haiku |

### Roles, models and the launch line
Each launch of a role agent states a difficulty, and the roles table turns role plus difficulty into a model and an effort. The prompt carries one line for Stratus:

- `Stratus: task 6` (a batch: `Stratus: tasks 3, 4`) — a task of the approved plan; the difficulty comes from the plan
- `Stratus: final` — the final review of the whole branch and the fix of its findings; hard
- `Stratus: difficulty normal` — work outside the plan, for example diagnosing a cause
- `; raise: reason` at the end of the line — a stronger model for the 4th and 5th round of fixes or for BLOCKED; the difficulty goes up one level

`agent_guard` asks `POST /api/roles/check`; a launch whose line, model or effort does not match the table is blocked with the reason, and the agent launches again with the right values. Defaults:

| Role | simple | normal | hard |
|------|--------|--------|------|
| Návrh a plán | fable/low | fable/medium | fable/high |
| Diagnostika | opus/low | opus/medium | fable/high |
| Implementácia | sonnet/low | sonnet/medium | sonnet/high |
| Kontrola | opus/low | opus/medium | opus/high |

The table is layered cell by cell and changed in the Tím table of the window, with `PUT /api/roles`, or by editing the files: built-in defaults, then the global file `$XDG_CONFIG_HOME/stratus/roles.json` (`~/.config/stratus/roles.json` when `XDG_CONFIG_HOME` is not set), then the `roles` key of the project's `.stratus.json`. The lead (Vedenie) and the coordinator have a cell each.

### Rules of the roles
- **Rule 1 — a plan first.** `implementacia` runs only in a flow with an approved plan; `agent_guard` checks that at launch.
- **Rule 2 — who writes what.** `kontrola` writes nothing, `diagnostika` writes only in its own worktree and `navrh-a-plan` writes only Markdown under `docs/`; `phase_guard` enforces it.
- **Rule 3 — you decide on release.** A `git push`, a merge into the main branch, a `gh pr merge` and every command listed in `release.deploy_commands` of `.stratus.json` (for example `make release`) ask you first. In bypass mode the command waits for your decision in the Stratus window (Povoliť raz, Povoliť do konca flow, Zamietnuť). Until a decision is made it stays held for at most 600 s and is then blocked with the reason; when no window is connected, it is blocked with the reason after about 5 s (a window reload within that time keeps it held). „Povoliť do konca flow“ grants one kind of command (for example push) until the flow ends; in the other modes the permission request of a release command in a flow carries the same button in the window, and that request itself is still allowed in the terminal. Granted kinds show on the flow card. Only you decide: a Bash call to Stratus's own approval and decision endpoints is blocked. Set the deploy commands in Settings → Príkazy na nasadenie, with `PUT /api/config/release` or in `.stratus.json`.

### Dashboard
- **Overview** — the running flow with its steps and plan progress, earlier workflows as history, delegated agents
- **Čaká na teba** — what Claude waits for (open questions, permission requests and release commands held in bypass mode) is listed at the top of the overview; while the dashboard is open you answer an `AskUserQuestion` there instead of in the terminal, and Settings → Otázky od Clauda sets how many seconds a question waits for your answer (`questions.wait_seconds`, default 60, 0 = straight to the terminal)
- **Terminal** — full PTY terminal embedded 50/50 next to the overview via xterm.js + WebSocket
- **Voice input (STT)** — talk instead of type: describe a feature, dictate a bug report, or think out loud while your hands stay on code. One click to record, one click to transcribe. Runs locally via faster-whisper — no cloud, no API keys, no latency
- **Real-time** — all updates via WebSocket, no polling

### Analytics Dashboard

Real-time metrics visualization for the workflows recorded so far:

**Components:**
- **Summary Cards** — Total Workflows, Success Rate, Avg Duration, Tasks Completed
- **Workflow Trend Chart** — Line chart showing completed workflows over time
- **Agent Performance Chart** — Bar chart of tasks completed per agent
- **Success Rate Distribution** — Doughnut chart (High ≥80%, Medium 50-80%, Low <50%, Failed 0%)
- **Task by Domain** — Stacked bar chart showing success/failed tasks grouped by agent domain
- **Daily Metrics Table** — Historical metrics with newest first
- **Agent Performance Cards** — Per-agent stats (tasks, success rate, avg time)

**Architecture:**
```
┌─────────────────────────────────────────────────────┐
│                   FRONTEND                          │
│  Analytics.svelte                                   │
│  ├── onMount() → loadMetrics()                     │
│  ├── $effect() → WebSocket updates (debounced 2s)  │
│  └── generateChartData() → 4 Chart.js charts       │
└─────────────────────────────────────────────────────┘
                        │
                        │ HTTP GET /api/metrics/*
                        ▼
┌─────────────────────────────────────────────────────┐
│                   BACKEND                           │
│  api/routes_analytics.go                            │
│  ├── GET /api/metrics/summary?days=7              │
│  ├── GET /api/metrics/daily?limit=30              │
│  ├── GET /api/metrics/agents?days=30              │
│  └── GET /api/metrics/export?days=30 (CSV)        │
└─────────────────────────────────────────────────────┘
                        │
                        ▼
┌─────────────────────────────────────────────────────┐
│                   DATABASE                          │
│  db/metrics.go + db/aggregator.go                   │
│  Tables: daily_metrics, agent_metrics              │
│  AggregateYesterday() runs at server start         │
└─────────────────────────────────────────────────────┘
```

**Data Flow:**
1. Page load → 3 parallel API calls (summary, daily, agents)
2. WebSocket event → `analyticsUpdateCounter++` → debounced reload (2s)
3. LIVE badge shows for 30s after last WebSocket update
4. Charts auto-update with real data; "No Data" fallback when empty

**Time Range:** 7d / 30d / 90d selector with smart reload (skips if already selected)

### Hooks
| Hook | Behaviour |
|------|-----------|
| `phase_guard` | Holds `navrh-a-plan` to Markdown under `docs/`, `kontrola` to writing nothing and `diagnostika` to its own git worktree; blocks the call when its input cannot be read |
| `agent_guard` | Checks the `Stratus: …` launch line, the model and the effort of every role agent launch (`Agent`, `Task`) against the roles table; blocks the launch with the reason |
| `release_guard` | Asks before a push, a merge into the main branch, a pull request merge and the `release.deploy_commands`; in bypass mode holds them up to 600 s for your decision in the window, about 5 s when no window is connected; blocks Bash calls to Stratus's own approval endpoints; records released kinds in the flow |
| `watcher` | Queues written files for Vexor re-indexing |
| `session_start` | Registers the session and tells it how flows work, which flow it takes part in and which role agents to use with which model and effort |
| `agent_activity` | Reports session and subagent activity to the dashboard and lets the flow follow Superpowers skills and files |
| `ask_question` | Holds an `AskUserQuestion` for the dashboard window while it is open; otherwise the terminal asks as usual |
| `inbox` | Delivers messages from other agent sessions into this session |
| `session_end` | Marks the session as ended for messaging |

The rule hooks read a Bash command as text and cannot look inside strings handed to an interpreter. A command run through `python -c`, `perl -pi`, `bash -c`, `sh -c` or `eval` is not seen by `phase_guard` or `release_guard`, so a write or a push made that way passes. Treat the hooks as a guard against slips, not as a sandbox.

---

## Install

**Requirements:** Go 1.25 or newer

```bash
go install github.com/MartinNevlaha/stratus-v2/cmd/stratus@latest
```

> If `@latest` resolves an old version (Go module proxy cache):
> ```bash
> GOPROXY=direct go install github.com/MartinNevlaha/stratus-v2/cmd/stratus@latest
> ```

Build from source:

```bash
git clone https://github.com/MartinNevlaha/stratus-v2
cd stratus-v2
make install     # builds frontend + Go binary → GOPATH/bin
```

| Make target | Description |
|-------------|-------------|
| `make install` | Build frontend + Go binary, install to `GOPATH/bin` |
| `make build` | Build frontend + Go binary, output `./stratus` |
| `make dev` | Start full dev loop: Go (air) + Vite with hot reload. Open `http://localhost:5173` |
| `make dev-backend` | Go backend only with air hot reload (no Vite) |
| `make dev-frontend` | Vite dev server only (no backend) |
| `make app` | Build the desktop window into `./stratus-app` (Linux; development build) |
| `make install-app` | Install a production build of `stratus-app` to `GOPATH/bin` with a menu entry; `AUTOSTART=1` also starts it at login |
| `make uninstall-app` | Remove `stratus-app`, its menu entry and autostart (servers keep running) |
| `make test-app` | Run the desktop window's Go tests |
| `make clean` | Remove `./stratus` build artifact |

---

## Desktop app (stratus-app)

`stratus-app` is a separate Linux desktop window for working across several projects. It shows your projects with their live state, opens each project's dashboard, and runs terminal tabs next to it, including Vedenie (a Claude Code lead session you can also reach through Remote Control) with a switch for its permission mode. It has a tray icon and sends a desktop notification when a session waits for you.

**Requirements:** Linux with GTK 4 and WebKitGTK 6.0, Go 1.26 or newer, Node.js, Claude Code for Vedenie, and a claude.ai login for Remote Control.

```bash
sudo apt install build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev   # Ubuntu 24.04 or newer
```

**Install and start:**

```bash
make install && make install-app       # menu entry "Stratus"
make install-app AUTOSTART=1           # also start hidden in the tray at login
```

Start it from "Stratus" in the app menu, or run `stratus-app`.

- **Adding projects:** pick a known project from `~/.stratus/data`, or a folder that contains `.stratus.json` (run `stratus init` there first).
- **Servers:** opening a project starts its server if it is not running; server logs are in `~/.stratus/app/logs/`.
- **Closing and quitting:** closing the window hides it to the tray. Quitting from the tray leaves servers, terminals and Claude sessions running.
- **Updating:** `stratus update` updates only the `stratus` binary; `git pull && make install && make install-app` updates both it and the window. Then choose "Reštartovať servery" in the window (terminals and sessions survive the restart); a new window build runs after you quit the window from the tray and start it again.
- **Uninstall:** `make uninstall-app` removes the binary, the menu entry and autostart. Servers keep running.
- **Files and images:** drag files or images onto a terminal to hand Claude their paths; the copies live in `~/.cache/stratus/uploads` for 7 days.
- **Pasting images:** Ctrl+V with an image in the clipboard is Claude Code's own paste and needs `sudo apt install xclip` (X11) or `sudo apt install wl-clipboard` (Wayland).

**Troubleshooting:**

- The app sets `WEBKIT_DISABLE_DMABUF_RENDERER=1` unless you have already set that variable; export it with another value to override.
- Dictation needs a working microphone in PipeWire or PulseAudio.
- Remote Control warnings in the "+" menu name the environment variable or settings file that disables it.

---

## Quick Start

```bash
# 1. Initialize in your project
cd your-project
stratus init                       # Claude Code (default)
stratus init --target claude-code  # Claude Code only
stratus init --target codex        # Messages between Claude Code and Codex sessions

# 2. Start the server (dashboard + API on :41777)
stratus serve

# 3. Open the dashboard
open http://localhost:41777

# 4. Start coding — in Claude Code, describe the change; for a larger one
#    Claude starts a flow and follows it with the Superpowers skills
```

Flows need the [Superpowers](https://github.com/obra/superpowers) plugin (verified with 7.0.2 and 7.1.0). Hooks ship in the `stratus` plugin and register automatically — no manual `.claude/settings.json` edits needed.

The dashboard includes a terminal and has no login, so it answers only on the machine it runs on. To open it from another device, forward the port over SSH: `ssh -L 41777:localhost:41777 <host>`.

---

## Skills

### Claude Code Skills (`/skill-name`)

| Skill | Description |
|-------|-------------|
| `/code-review` | Deep code review with structured feedback |
| `/run-tests` | Test execution with coverage reporting |
| `/find-bugs` | Systematic bug hunting and analysis |
| `/security-review` | OWASP and security vulnerability analysis |
| `/create-architecture` | Architecture design and documentation |
| `/explain-architecture` | Architecture explanation and diagramming |
| `/frontend-design` | UI/UX design and Svelte/React components |
| `/react-native-best-practices` | Mobile-specific patterns and conventions |
| `/vexor-cli` | Code embedding and semantic search via Vexor |
| `/governance-db` | Governance document management |
| `/sync-stratus` | Health check: audits agents, skills, rules, hooks |

---

## MCP Tools

`stratus init` registers MCP in `.mcp.json` (Claude Code) or `.codex/config.toml` (Codex), depending on the target. A Codex session gets only the messaging tools (see [Codex messaging](#codex-messaging)). Core tools include:

| Tool | Description |
|------|-------------|
| `search` | FTS5 full-text search across memory events |
| `timeline` | Chronological context around a memory event |
| `get_observations` | Batch fetch full event details by IDs |
| `save_memory` | Persist a memory event (with deduplication) |
| `retrieve` | Semantic/keyword search across code + governance docs |
| `index_status` | Index freshness and Vexor/FTS backend availability |
| `flow_start` | Start a flow for a larger change (title, steps, reason) |
| `flow_steps` | Change the steps of a running flow, with a reason |
| `get_workflow` | Read a workflow from earlier versions (history) |
| `list_workflows` | List workflows from earlier versions (history) |
| `wiki_search` / `wiki_query` | Search and ask the project Wiki |
| `vault_sync` | Sync the Wiki with its Markdown vault |

---

## API Reference

### Memory
```
POST   /api/events                       Save memory event (with deduplication)
GET    /api/events/search                FTS5 full-text search (&compact=true: index only)
GET    /api/events/{id}/timeline         Chronological context around an event
POST   /api/events/batch                 Batch fetch events by IDs
```

### Flows
```
POST   /api/flows                        Start a flow (title, steps, reason, session_id)
GET    /api/flows                        List flows
GET    /api/flows/{id}                   Get a flow with its steps and plan progress
PUT    /api/flows/{id}/steps             Change the steps, with a reason
POST   /api/flows/{id}/close             End a flow
POST   /api/flows/observe                Hooks report Superpowers skills and files (best-effort)
```

### Roles and release rules
```
GET    /api/roles                        Effective roles table with its layers, sources and the model catalog
PUT    /api/roles?scope=global|project   Replace the global or the project layer of the table
POST   /api/roles/check                  Check a role agent launch (subagent_type, model, effort, prompt) — used by agent_guard
GET    /api/roles/blocks                 Blocks of the rule hooks in this project over the last 30 days, per hook (the Tím table)
GET    /api/config/release               Deploy commands that ask before they run (rule 3)
PUT    /api/config/release               Replace them (at most 20, each 1–200 characters)
POST   /api/release/check                Decide a push, merge or deploy command — used by release_guard
POST   /api/release/record               Record a released command in the flow
POST   /api/waits/{id}/decide            Decide a held release command: once, flow or deny (the release card in the window)
POST   /api/flows/{id}/release-grant     Grant one kind of command until the flow ends
```

### Workflows (history)
```
POST   /api/workflows                    Start workflow (spec | bug)
GET    /api/workflows                    List all workflows
GET    /api/workflows/{id}               Get workflow state
PUT    /api/workflows/{id}/phase         Transition phase
POST   /api/workflows/{id}/delegate      Record agent delegation
POST   /api/workflows/{id}/tasks         Set task list
POST   /api/workflows/{id}/tasks/{n}/start     Mark task in-progress
POST   /api/workflows/{id}/tasks/{n}/complete  Mark task done
DELETE /api/workflows/{id}               Abort workflow
GET    /api/workflows/{id}/dispatch      Dispatch info for MCP
```

### Retrieval
```
GET    /api/retrieve                     Semantic search (auto-routed code/governance)
GET    /api/retrieve/status              Index freshness and backend availability
POST   /api/retrieve/index               Trigger re-index of governance docs
POST   /api/retrieve/vexor-index         Start a Vexor index run now (202; 409 while one runs)
```

### Analytics
```
GET    /api/metrics/summary        Summary metrics (total workflows, success rate, avg duration)
GET    /api/metrics/daily          Daily metrics history (limit up to 365)
GET    /api/metrics/agents         Agent performance metrics
GET    /api/metrics/workflows/{id} Metrics for a specific workflow
GET    /api/metrics/export         Export metrics as CSV
GET    /api/metrics/report/{type}  Reports: daily / weekly / monthly
GET    /api/metrics/predictions    Trend predictions and bottleneck analysis
GET    /api/metrics/anomalies      Detected anomalies with alert status
GET    /api/metrics/trends         Trend analysis with top performers
POST   /api/metrics/aggregate      Trigger daily aggregation manually
```

### Briefs
```
GET    /api/workflows/{id}/brief            Compact, capped brief for a worker (also returned by /dispatch as `brief`)
```

The brief also includes, automatically and without agents saving anything, the latest review verdict (PASS/FAIL with must_fix/should_fix counts, the phase it happened in, and a note when later work or a running re-review has outdated it).

### System
```
GET    /api/dashboard/state    Aggregated dashboard state
POST   /api/stt/transcribe     Whisper proxy (multipart audio)
GET    /api/stt/status         STT container availability
GET    /api/health             Health check
WS     /api/ws                 Real-time dashboard updates
WS     /api/terminal/ws        PTY terminal I/O
```

---

## Configuration

`.stratus.json` in your project root (created by `stratus init`):

```json
{
  "port": 41777,
  "data_dir": "~/.stratus/data",
  "project_root": ".",
  "vexor": {
    "binary_path": "vexor",
    "model": "nomic-embed-text-v1.5",
    "timeout_sec": 15,
    "index_interval_min": 30
  },
  "stt": {
    "endpoint": "http://localhost:8011",
    "model": "matoog/whisper-large-v3-turbo-sk-ct2",
    "language": "sk"
  }
}
```

Environment overrides: `STRATUS_PORT`, `STRATUS_DATA_DIR`.

Two optional keys belong to the roles. `roles` overrides cells of the roles table for this project (same shape as the global file; cells you leave out keep their lower layer). `release.deploy_commands` lists the commands that rule 3 asks about:

```json
{
  "roles": {"agents": {"implement": {"hard": {"model": "sonnet", "effort": "max"}}}},
  "release": {"deploy_commands": ["make release"]}
}
```

**Vexor indexing.** Vexor reindexes the whole project, so Stratus does not run it after every edit. When files change, it reindexes at most once per `vexor.index_interval_min` minutes (default 30; the first run comes at least one interval after the server starts), and only when something changed. The run uses idle priority (`ionice -c 3` and `nice -n 19` when they are installed), and a run that exceeds `vexor.index_timeout_sec` is killed together with its child processes. A failed run is retried after the next interval and its error shows in the status. To reindex at once, call `POST /api/retrieve/vexor-index` (202 when the run starts, 409 while a run is going, 503 when Vexor is not installed). `GET /api/retrieve/status` reports the state under `vexor_index`. The dashboard shows the state and a "Reindex now" button in Settings → "Code index (Vexor)" and in Wiki → "Code & rules".

---

## Voice Input (STT) — Talk to Your Terminal

The fastest way to give instructions to an AI agent is to just say them out loud. Complex feature descriptions, multi-step bug reports, architecture discussions — things that take 2 minutes to type take 15 seconds to speak. Stratus puts a microphone button directly in the terminal header. One click to start, one click to stop — your speech becomes a prompt.

**Why this changes the workflow:**
- **Describe features naturally** — "Add a settings page with theme toggle, notification preferences, and account deletion with a confirmation modal" becomes a single breath instead of 30 seconds of typing
- **Dictate while reviewing code** — eyes on the diff, mouth describing the fix. No context switching between reading and typing
- **Think out loud** — rubber-duck debugging becomes real: narrate your reasoning and the agent acts on it
- **Hands stay on code** — voice for prompts, keyboard for code. The split that makes sense

**How it works:**

`stratus serve` automatically manages a [speaches](https://github.com/speaches-ai/speaches) Docker container running faster-whisper. Everything runs locally — no cloud APIs, no data leaves your machine, no subscription needed.

1. Click the microphone icon in the terminal header
2. Speak your prompt
3. Click again — audio is transcribed and injected at the terminal cursor
4. Press Enter

The container (`stratus-stt`) starts with the first `stratus serve` and is shared by every project on the machine, so exiting one `stratus serve` leaves it running (`docker stop stratus-stt` to stop it). If it is down when you transcribe, stratus starts it again and resends the recording. First launch pulls the model; subsequent starts are instant.

| Model | Size | Speed | Use case |
|-------|------|-------|----------|
| `Systran/faster-whisper-small` | ~244 MB | ~1s | Fast iteration, quick prompts |
| `Systran/faster-whisper-medium` | ~769 MB | ~2s | Longer dictation, technical terms |
| `matoog/whisper-large-v3-turbo-sk-ct2` | varies | ~4s | Default Slovak-tuned large-v3-turbo model |
| `Systran/faster-whisper-large-v3` | ~3 GB | ~4s | Maximum accuracy, heavy accents |

Set `stt.model` in `.stratus.json` to switch models. `stt.language` (default `"sk"`) is sent to Whisper so it does not guess the language; set it to `""` for auto-detection. When Docker has the NVIDIA runtime, Stratus starts the CUDA image with `--gpus all`, which makes `Systran/faster-whisper-large-v3` practical. An already running `stratus-stt` container is reused, so remove it once to switch images. **Docker is only required for STT** — all other Stratus features work without it.

---

## Architecture

```
cmd/stratus/        CLI entry point — go:embed for skills, agents, rules, commands
config/             Config loading (.stratus.json + env overrides)
db/                 SQLite wrapper — all queries in one package
orchestration/      Phase state machine of the earlier spec + bug workflows (history)
flow/               Flow tracker: steps, Superpowers progress, Wiki page at the end
api/                HTTP server, all REST routes, WebSocket hub, SPA handler
mcp/                MCP stdio server (JSON-RPC, 18 tools) — thin HTTP proxy
hooks/              Hook handlers: phase_guard, agent_guard, release_guard, watcher, session_start, agent_activity, ask_question, inbox, session_end
roles/              Roles table (model and effort per role and difficulty), the role instruction, the launch line parser
release/            Detects push, merge and deploy commands for rule 3
terminal/           PTY session management + WebSocket I/O (creack/pty + xterm.js)
vexor/              CLI wrapper for Vexor code embedding
frontend/           Svelte 5 + TypeScript + xterm.js dashboard (Vite)
```

**Key design principles:**
- **MCP is a thin proxy** — `mcp/` never touches the DB directly; it translates JSON-RPC calls into HTTP requests to the API server
- **Hooks are stateless** — read JSON from stdin; allow with `{"continue": true}` and exit 0, block with the reason on stderr and exit 2, or add context through `hookSpecificOutput`; `phase_guard`, `agent_guard` and `release_guard` block the call when they cannot read their input, every other hook allows it
- **Flows follow, they do not gate** — Stratus reads Superpowers skills and files; the earlier workflow state machine (`orchestration/state.go`, `validTransitions`) is kept for history
- **Single SQLite connection** — `db.DB` is the shared connection passed to all subsystems; no connection pools, no ORMs

### Database (1 SQLite, 20+ tables)

| Table | Purpose |
|-------|---------|
| `events` | Memory event store with FTS5 trigger sync |
| `events_fts` | Porter-stemmed full-text index on events |
| `sessions` | Claude Code session tracking |
| `docs` | Governance document chunks |
| `docs_fts` | FTS5 index on governance docs |
| `workflows` | Workflows of earlier versions (history) |
| `daily_metrics` | Aggregated daily statistics |
| `schema_versions` | Applied migration tracking |

---

## Release Process

The frontend is committed as pre-built static files so `go install` works without Node.js.

```bash
# 1. Make your changes

# 2. Build frontend + install locally to test
make install
stratus serve   # smoke-test at http://localhost:41777

# 3. Commit everything including built static files
git add cmd/stratus/static/ <other files>
git commit -m "feat: ..."

# 4. Tag and push (semver — go install @latest picks the highest tag)
git tag v0.X.Y
git push origin main --tags
```

---

## Development

### Dev loop (hot reload on backend + frontend)

One-time setup — install [air](https://github.com/air-verse/air) for Go hot reload:

```bash
go install github.com/air-verse/air@latest
```

Then start the full dev loop with a single command:

```bash
make dev
```

This starts both:
- **Go backend** on `:41777` via `air` — rebuilds + restarts on any `.go` change (~500ms)
- **Vite dev server** on `:5173` with HMR — hot reloads Svelte/TS/CSS instantly

**Open `http://localhost:5173`** — Vite proxies `/api/*` (including WebSockets) to the Go backend, so edits on either side reflect immediately. A single `Ctrl+C` stops both processes.

> Note: backend runs with `STRATUS_DEV=1`, which makes `http://localhost:41777` return 404 for non-API paths. This is intentional — it prevents accidentally viewing stale embedded UI. In dev mode, always open `:5173`.

For partial loops:

```bash
make dev-backend   # Go + air only
make dev-frontend  # Vite only
```

### Other commands

```bash
# Build frontend (must do before go build for a production binary)
cd frontend && npm run build

# Build Go binary
go build -o stratus ./cmd/stratus

# Run tests
go test ./...

# Type-check frontend
cd frontend && npm run check

# Cross-compile
GOOS=linux  GOARCH=amd64 go build -o stratus-linux-amd64  ./cmd/stratus
GOOS=darwin GOARCH=arm64 go build -o stratus-darwin-arm64 ./cmd/stratus
```

### Environment variables

| Variable | Purpose |
|----------|---------|
| `STRATUS_PORT` | Override HTTP port (default `41777`). When unset, `stratus serve` auto-increments on collision. |
| `STRATUS_DATA_DIR` | Override data directory (default `.stratus/`). |
| `STRATUS_DEV` | Set to `1` or `true` to enable dev mode: SPA handler returns 404 for non-API paths so Vite on `:5173` is the only frontend entry point. Set automatically by `make dev`. |

---

## stratus v1 → v2

|  | Python v1 | Go v2 |
|--|-----------|-------|
| Backend | 29k LOC, 164 files | ~5k LOC, ~30 files |
| Frontend | 3.9k LOC vanilla JS | ~2k LOC Svelte 5 |
| Databases | 4 SQLite, 18+ tables | 1 SQLite, 16 tables |
| Deployment | Python + pip + venv | Single binary (~15 MB) |
| State | JSON files on disk | DB-backed state machine |
| AI clients | Claude Code only | Claude Code (Codex sessions can exchange messages with it) |
| Voice | — | Local STT via faster-whisper |

## Codex messaging

`stratus init --target codex` installs the MCP entry (`.codex/config.toml`) and the hooks (`.codex/hooks.json`) that let a Codex session exchange messages with Claude Code sessions, and nothing else. Codex gets no flows, roles, teams or project instructions from Stratus. `stratus refresh --target codex` updates both files and removes the unmodified instruction files that older versions put in `.codex/stratus/`. Both commands keep your own settings and hooks.

Codex sessions appear as peers next to Claude Code sessions and use the tools `peers_list`, `peer_rename`, `message_send`, `message_inbox` and `message_wait`. Review the project MCP and hook definitions through Codex's normal trust flow, and run `stratus serve` in the project. To turn it off, disable the `mcp_servers.stratus` entry and remove the `stratus codex-hook ...` handlers from `.codex/hooks.json`.
