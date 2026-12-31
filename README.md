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
- **Three sources**: Vexor (code embeddings, semantic), FTS5 over the governance docs (keyword) and the FTS5 wiki
- **Auto mode** — a query without `corpus` asks all three and merges the results; `corpus=code|governance|wiki` asks one
- **Watcher hook** — re-indexes on every file write, always fresh
- **Governance docs** — your ADRs (`docs/decisions/`), architecture docs (`docs/architecture.md`, `docs/architecture/`), `.claude/templates/` and the README, chunked and indexed automatically; Claude Code loads rules, skills, agents and `CLAUDE.md` itself, so they are not indexed again

### Flow
Stratus follows a larger change through the [Superpowers](https://github.com/obra/superpowers) skills (verified with Superpowers 7.0.2 and 7.1.0; install the Superpowers plugin alongside Stratus). Small changes need no flow.

- **Start** — for a larger change Claude calls `flow_start` with a title, the steps it will take and a reason
- **Steps** — `clarify` (`superpowers:brainstorming`), `diagnose` (`superpowers:systematic-debugging`), `plan` (`superpowers:writing-plans`), `implement` (`superpowers:subagent-driven-development` or `superpowers:executing-plans`), `finish` (`superpowers:finishing-a-development-branch`); `flow_steps` changes the steps, with a reason
- **Difficulty and approval** — each plan task carries a `**Náročnosť:**` line (`jednoduchá`, `bežná` or `náročná`, with a one-line reason); once the plan is written, Claude calls `flow_approve` and Claude Code asks you to approve it before implementation starts
- **Koordinátor** — Vedenie carries out an approved plan itself; when you ask for it at the approval, a Koordinátor tab carries it out instead, in the flow's own git worktree with the role agents, and sends the result to Vedenie (see [Koordinátor](#koordinátor))
- **Follows by itself** — progress is read from the skills that run and the files under `docs/superpowers/specs`, `docs/superpowers/plans` and `.superpowers/sdd/`; nobody has to report phases
- **Shown in Prehľad** — the running flow with its steps and plan progress; when it ends Stratus writes a Wiki page about it
- **The flow belongs to Vedenie's tab** — a new session in the same tab (`/clear`, a fork, a fresh Vedenie) takes the running flow over, so it follows the work instead of one session id. Each Vedenie tab is named with its start time (`Vedenie 2 · <project> · 20.12. 14:05`)
- **Coming back** — when the flow's Vedenie no longer runs in any tab (the app was closed, or its process ran out of memory), the card offers „Pokračovať vo flowe“ (`claude --resume` on the flow's session; a forced one forks it). When Claude Code has already deleted the session's transcript, resume is refused and the card offers „Nové Vedenie s plánom“, a new Vedenie told which plan to continue. For a Vedenie with a large context (200 000 tokens or more) the card offers the same, and for a running one „Čistý kontext a pokračuj v pláne“, which types `/clear` once Vedenie is idle and then the prompt that continues the plan
- **Reminders** — when Vedenie (with an approved plan and no Koordinátor) or the Koordinátor stops while a plan task is not complete in the SDD ledger, the `stop` hook keeps it going with the numbers of the open tasks; at most 3 times since the last finished task, never twice without a tool call in between, never while an agent it started still runs or it waits for you. A switch on the flow card turns them off
- **Verification** — with `verify.command` set (see [Configuration](#configuration)), the `stop` hook runs it once all plan tasks are done and blocks the stop with the end of the output when it fails, at most 3 failing runs in a row
- **Lesson** — when a flow ends, repeated review findings and blocked tool calls can produce one suggested line for `CLAUDE.md`; the card adds it under „Poučenia z flowov“ or dismisses it
- **History** — workflows from earlier versions stay readable in Prehľad; the `orchestration` package still holds their state machine
- **Role agents** — every session gets, with the MCP server instructions, which role agent does which work, which model and effort the roles table gives it, and the `Stratus: …` line each launch carries in its prompt; the Koordinátor gets no flow guide because its plan is approved already. `session_start` adds only state: the running flow and the comms identity
- **Guard** — `agent_guard` checks that line, the model and the effort of every role agent launch against the roles table; `phase_guard` holds `navrh-a-plan` to Markdown under `docs/`, `kontrola` to writing nothing and `diagnostika` to its own worktree and blocks any session's Bash call to Stratus's approval endpoints; if a hook cannot read its input it blocks the call

### Role Agents (4) and Explore
Pre-configured, automatically written to `.claude/agents/`:

| Agent | Role |
|-------|------|
| `navrh-a-plan` | Design, ADRs and a plan with a difficulty per task; writes Markdown under `docs/` only |
| `diagnostika` | Root cause analysis in its own worktree; hands the result and a test back as text |
| `implementacia` | One task of an approved plan, with tests and a commit |
| `kontrola` | Review of a change against the plan and design; writes nothing |
| `Explore` | Read-only codebase search, runs on Haiku |

`koordinator` is written there too: it is the agent of the Koordinátor session, not a role agent (see [Koordinátor](#koordinátor)).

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

The table is layered cell by cell and changed in the Tím table of the window, with `PUT /api/roles`, or by editing the files: built-in defaults, then the global file `$XDG_CONFIG_HOME/stratus/roles.json` (`~/.config/stratus/roles.json` when `XDG_CONFIG_HOME` is not set), then the `roles` key of the project's `.stratus.json`. The lead (Vedenie) and the coordinator have a cell each, with the model, the effort and the permission mode the session starts in (`default`, `acceptEdits`, `plan`, `auto` or `bypassPermissions`): Vedenie opus/high in `default`, Koordinátor opus/medium in `auto`. A new Vedenie starts in its mode unless you pick another one in the „+“ menu of the terminals. `--allow-dangerously-skip-permissions` is on the command line of Vedenie and the Koordinátor unless the cell has `"allow_bypass": false` (the box „Povoliť režim bez povolení“ unticked); such a cell cannot use `bypassPermissions`, and a stored bypass mode in it falls back to `default` with a warning.

### Rules of the roles
- **Rule 1 — a plan first.** `implementacia` runs only in a flow with an approved plan; `agent_guard` checks that at launch.
- **Rule 2 — who writes what.** `kontrola` writes nothing, `diagnostika` writes only in its own worktree and `navrh-a-plan` writes only Markdown under `docs/`; `phase_guard` enforces it.
- **Only you approve.** A Bash call that approves a plan or answers a question through Stratus's own API (`curl` and other HTTP clients on `/api/flows/<id>/approve`, `/api/waits/<id>/answer` or `/api/waits/<id>/release`) is blocked in every session; `phase_guard` enforces it.

### Koordinátor
Vedenie carries out an approved plan itself. When you ask for the Koordinátor instead (say so to Vedenie, for example „schváľ a daj to Koordinátorovi“, earlier in the conversation or as the note when you decline its approval request), Vedenie approves with `flow_approve` `coordinator: true` and Stratus opens a terminal tab „Koordinátor“ (a second one is „Koordinátor 2“) that runs `stratus coordinator-run`. It works in the foreground of that tab, so you see each step and Ctrl+C stops a command that hangs:

1. **Worktree** — it creates `<project>/.stratus/worktrees/<flow id>` on the branch `flow/<flow id>` from the project's `HEAD`, or reuses the worktree or the branch of an earlier start. `.stratus/` gets a `.gitignore` with `*`, so the worktree stays out of the main checkout's `git status`.
2. **Files** — it copies the files that `.worktreeinclude` names (`.gitignore` syntax) and git ignores, for example `.env`, and the untracked files under `.claude/` (the agents, skills and plugin hooks `stratus init` wrote). A file already in the worktree stays as it is.
3. **Setup** — it runs the commands of `worktree.setup_commands` in the worktree root. When that list is empty, it runs `go mod download`, `npm ci`, `pnpm install --frozen-lockfile`, `yarn install --frozen-lockfile`, `uv sync` or `poetry install` for each `go.mod`, `package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`, `uv.lock` or `poetry.lock` in the worktree root and in its first-level directories. A failed command is reported and the launch goes on; once every command has succeeded, a later start skips the setup.
4. **Claude** — it starts `claude --agent koordinator` in the worktree with the model, effort and permission mode of the roles table's coordinator cell (`--allow-dangerously-skip-permissions` unless that cell has `"allow_bypass": false`), Remote Control named `Koordinátor · <flow title>`, and the plan's path and the flow's id in the first prompt.

The Koordinátor carries out the plan with `superpowers:subagent-driven-development` and the role agents, and when Realizácia ends it sends the result to Vedenie through SendMessage. The flow card shows its tab („Otvoriť terminál“) and the worktree with its branch. One Koordinátor runs per flow; another start answers 409 with the tab it runs in. When it cannot start (claude not found, no plan, a terminal error), the approval stands, `flow_approve` tells Vedenie to carry out the plan itself, and the flow card offers „Spustiť Koordinátora“. The card offers it again when the Koordinátor's tab closes; a flow approved without the Koordinátor has no such button, so the plan is never carried out twice. Approved again without asking while a Koordinátor runs, `flow_approve` tells Vedenie that one carries out the plan.

- **Session** — the Koordinátor gets `STRATUS_ROLE=coordinator`, `STRATUS_FLOW_ID`, `STRATUS_PORT`, `STRATUS_PROJECT_ROOT`, `CLAUDE_CODE_DISABLE_WORKFLOWS=1` and `CLAUDE_CODE_DISABLE_FAST_MODE=1` (no fast mode). A Vedenie tab gets `STRATUS_ROLE=lead`, `STRATUS_PORT` and `STRATUS_PROJECT_ROOT`. When the Koordinátor's session starts, it joins the flow, so the agents it runs belong to the flow.
- **Role agents only** — in a Koordinátor session `agent_guard` lets only `navrh-a-plan`, `diagnostika`, `implementacia`, `kontrola` and `Explore` run; any other type, `general-purpose` included, is blocked with a reason that names the role agent to use.
- **Reminders** — when the Koordinátor stops while a plan task is not complete in the SDD ledger (`progress.md` under `.superpowers/sdd/`), the `stop` hook keeps the session going with the numbers of the open tasks and a hint to ask you through AskUserQuestion when it needs your decision, or to stop if you asked it to. The rules are those of [Reminders in the flow](#flow). Before the ledger exists, once every task is complete, while an agent still runs, and on any error, the stop goes through.

### Dashboard
- **Overview** — the running flow with its steps and plan progress, earlier workflows as history
- **Agenti → Živé** — the first view of the Agenti tab: the sessions with label, role, model, state and tokens, and below them the agents. A role agent reads like `Implementácia · úloha 6 · náročná · sonnet/high`, with its last tool and running time; a finished one shows its verdict and tokens; any other agent shows its type and model
- **Tím** — under the roles table, `Relácie` lists each session with label, role, model, effort and tokens, and names what differs from the roles table: another model (`Model nesedí s tabuľkou: …`), another reported effort (`Effort nesedí s tabuľkou: …`) and each variable that overrides the model or effort (`Prepísané premennou …`). A session started outside the app is marked `Spustená mimo appky` and compared with nothing, and a line says when fast mode is on in `~/.claude/settings.json`. `Spotreba za 30 dní` sums the tokens of the agents by flow, role, level and model, and of the sessions by role, model and flow
- **Context and cost** — the status line reports each session's context size and cost to the server; Živé shows them per session, and with thresholds set (`cost` in [Configuration](#configuration)) it flags a session, a running flow or the five-hour window of your subscription that passed its limit. Tím → „Limity predplatného Claude“ shows the subscription limits. Settings → „Strážca nákladov“ sets the thresholds
- **Auto memory** — the Memory view of the Wiki tab measures the project's Claude Code auto memory (`MEMORY.md`, which loads 200 lines or 25 000 bytes at most) and opens it in your editor
- **Čaká na teba** — what Claude waits for (open questions and permission requests) is listed at the top of the overview; while the dashboard is open you answer an `AskUserQuestion` there instead of in the terminal, and Settings → Otázky od Clauda sets how many seconds a question waits for your answer (`questions.wait_seconds`, default 60, 0 = straight to the terminal)
- **Terminal** — full PTY terminal embedded 50/50 next to the overview via xterm.js + WebSocket; where systemd allows it, each terminal runs in its own user scope with `OOMPolicy=continue`, so a process that runs out of memory takes down neither the window nor the other sessions
- **Voice mode** — talk to Vedenie or the Koordinátor and hear the answers, hands-free (see [Voice mode](#voice-mode--talk-and-listen))
- **Voice input (STT)** — talk instead of type: describe a feature, dictate a bug report, or think out loud while your hands stay on code. One click to record, one click to transcribe. By default it runs locally via faster-whisper — no cloud, no API keys, no latency; Settings → Hlas can point it at another endpoint
- **Real-time** — all updates via WebSocket, no polling

Models and tokens are the ones Claude Code reports. A session's model comes from SessionStart and from a model switch (PostModelSwitch), its tokens from its transcript under `~/.claude/projects`. An agent's model and tokens come from the result of its Agent call (`resolvedModel`, `usage`); a background agent's tokens come from its transcript when it stops. Effort is the level Claude Code reports with the hook events (`effort.level`): a session's from the main thread's Stop and tool events, an agent's from its own tool events and its SubagentStop. Until one is reported, a session shows the effort it was started with, or `CLAUDE_CODE_EFFORT_LEVEL` when that is set, and an agent the effort of its launch. The variables reported as overrides are `CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL_FORCE`, `CLAUDE_CODE_EFFORT_LEVEL`, `CLAUDE_CODE_SUBAGENT_EFFORT`, `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_OPUS_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL` and `ANTHROPIC_DEFAULT_FABLE_MODEL`.

### Hooks
The `stratus` plugin registers one hook process per event, so an event costs one `stratus hook <name>` start; Stop has a second one, `wait_message`, that stays in the background. A composite runs its handlers concurrently and combines their answers: the first block wins, otherwise the context texts are joined.

| Hook | Event | Behaviour |
|------|-------|-----------|
| `phase_guard` | PreToolUse `Write\|Edit\|Bash\|NotebookEdit` | Holds `navrh-a-plan` to Markdown under `docs/`, `kontrola` to writing nothing and `diagnostika` to its own git worktree; blocks Bash calls to Stratus's own approval endpoints in every session; blocks the call when its input cannot be read |
| `agent_guard` | PreToolUse `Agent\|Task` | Checks the `Stratus: …` launch line, the model and the effort of every role agent launch against the roles table; blocks the launch with the reason. In a Koordinátor session it lets only the role agents and `Explore` run |
| `ask_question` | PreToolUse `AskUserQuestion` | Holds the question for the dashboard window while it is open; otherwise the terminal asks as usual |
| `post_tool` | PostToolUse | Queues written files for Vexor re-indexing (the watcher), reports the session's state and delivers messages from other agent sessions |
| `prompt` | UserPromptSubmit | Delivers messages, reports the session's state and, for a prompt spoken in voice mode, adds the brief-answer instruction (any error passes the prompt unchanged) |
| `session_start` | SessionStart | Registers the session and tells it the running flow it takes part in and its comms identity; the guidance on flows and role agents comes with the MCP server instructions |
| `session_end` | SessionEnd | Reports the end (the server reads the session's usage) and marks the session ended for messaging |
| `stop` | Stop | Reports the stop, then keeps a session with an unfinished approved plan going (reminders) and runs the `verify` command when the plan's tasks are done; any error lets the stop through |
| `wait_message` | Stop (in the background) | Waits for a message to the idle session and wakes it with it; interactive sessions only, never `claude -p` |
| `agent_activity` | PreToolUse `AskUserQuestion`, PermissionRequest, Notification, PostToolUseFailure, SubagentStart, SubagentStop, StopFailure, PostModelSwitch | Reports session and subagent activity to the dashboard and lets the flow follow Superpowers skills and files; reports a session's model, role, overriding variables and transcript path. The resolved model and usage of each Agent call come through `post_tool`, which runs it for PostToolUse |

The rule hooks read a Bash command as text and cannot look inside strings handed to an interpreter. A command run through `python -c`, `perl -pi`, `bash -c`, `sh -c` or `eval` is not seen by `phase_guard`, so a write made that way passes. Treat the hooks as a guard against slips, not as a sandbox.

---

## Install

**Requirements:** Go 1.25 or newer, and Claude Code 2.1.295 or newer (verified with 2.1.353).

Claude Code 2.1.295 is the first that honors `onFailure: "block"` on command hooks, which the rule hooks (`agent_guard`, `phase_guard`) rely on to block a call they cannot check. The other hook features came earlier: `PostModelSwitch` in 2.1.251, plugins loaded from `.claude/skills` in 2.1.157, `effort.level` in hook input in 2.1.133, `StopFailure` in 2.1.78, and `PostToolUseFailure` by 2.1.119. With an older Claude Code the `stratus` plugin's hooks are not loaded or do not block.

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
| `make check-transcript` | Read the newest local Claude Code transcript and check that Stratus still gets tokens and a model from it (run before a release) |
| `make clean` | Remove `./stratus` build artifact |

---

## Desktop app (stratus-app)

`stratus-app` is a separate Linux desktop window for working across several projects. It shows your projects with their live state, opens each project's dashboard, and runs terminal tabs next to it, including Vedenie (a Claude Code lead session you can also reach through Remote Control) with a switch for its permission mode. It has a tray icon and sends a desktop notification when a session waits for you or fails, and when a cost threshold is passed (a session, a running flow, or the five-hour window of your subscription — the last one once for all projects; set the thresholds in Settings → „Strážca nákladov“).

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
- **Servers:** starting the window starts the servers of all its projects, and opening a project starts its server if it is not running; server logs are in `~/.stratus/app/logs/`.
- **Closing and quitting:** closing the window hides it to the tray. "Ukončiť a vypnúť servery" in the tray stops the servers of the window's projects together with their terminals and Claude sessions; while a session works or waits for you, it asks first. Servers of other projects keep running. When the window ends any other way (a crash, logging out), the servers keep running and the window takes them over when it starts again.
- **Updating:** `stratus update` updates only the `stratus` binary; `git pull && make install && make install-app` updates both it and the window. Then choose "Reštartovať servery" in the window (terminals and sessions survive the restart); a new window build runs after you quit the window from the tray and start it again.
- **Uninstall:** `make uninstall-app` removes the binary, the menu entry and autostart. Servers keep running.
- **Files and images:** drop a file from your file manager onto a terminal and the window types its path, shell-quoted, at the cursor (a name with spaces, accents, `#`, `%` or an apostrophe stays one argument; nothing but local files is typed). Images and files dragged from a browser are uploaded and their paths typed instead; those copies live in `~/.cache/stratus/uploads` for 7 days.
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
stratus init                       # Claude Code (default), and the OpenCode plugin if OpenCode is installed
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
| `/create-agent` | Create a new agent for Claude Code |
| `/react-native-best-practices` | Mobile-specific patterns and conventions (you start it yourself) |
| `/vexor-cli` | Code embedding and semantic search via Vexor |
| `/governance-db` | Look up ADRs and architecture docs through `retrieve` |
| `/sync-stratus` | Health check: audits agents, skills, rules, hooks (you start it yourself) |

Skills marked „you start it yourself“ never load on their own. This repository also has a `/release` skill in `.claude/skills/release` (not shipped with Stratus) that checks, tags and publishes a Stratus release.

---

## MCP Tools

`stratus init` registers MCP in `.mcp.json` (Claude Code) or `.codex/config.toml` (Codex), depending on the target. A Codex or OpenCode session gets only the messaging tools (see [OpenCode](#opencode) and [Codex messaging](#codex-messaging)). Core tools include:

| Tool | Description |
|------|-------------|
| `search` | FTS5 full-text search across memory events |
| `timeline` | Chronological context around a memory event |
| `get_observations` | Batch fetch full event details by IDs |
| `save_memory` | Persist a memory event (with deduplication) |
| `retrieve` | Semantic/keyword search across code, governance docs (ADRs, architecture docs, templates, README) and the Wiki |
| `index_status` | Index freshness and Vexor/FTS backend availability |
| `flow_start` | Start a flow for a larger change (title, steps, reason) |
| `flow_steps` | Change the steps of a running flow, with a reason |
| `flow_approve` | Ask you to approve the plan through a Claude Code permission prompt; `coordinator: true` only when you asked for the Koordinátor |
| `agents_status` | State of the agents of a session's flow, one line per agent (role, task, running time, last step, id for SendMessage); `session_id` is required. Voice mode uses it when you ask what the agents do |
| `get_workflow` | Read a workflow from earlier versions (history) |
| `list_workflows` | List workflows from earlier versions (history) |
| `wiki_search` / `wiki_query` | Search and ask the project Wiki |
| `vault_sync` | Sync the Wiki with its Markdown vault |
| `peers_list`, `peer_rename`, `message_send`, `message_inbox`, `message_wait` | Messages between agent sessions (Claude Code, Codex and OpenCode) |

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
GET    /api/flows/{id}                   Get a flow with its steps, plan progress, coordinator, reminders, verify and suggestion
GET    /api/flows/{id}/agents            The flow's agents; a running one with its last steps and the step it is in (`live`)
PUT    /api/flows/{id}/steps             Change the steps, with a reason
POST   /api/flows/{id}/approve           Approve the plan (the user's decision; `coordinator: true` starts the Koordinátor)
PUT    /api/flows/{id}/tasks/{index}/difficulty   Set the difficulty of a plan task
POST   /api/flows/{id}/close             End a flow
POST   /api/flows/observe                Hooks report Superpowers skills and files (best-effort)
GET    /api/flows/{id}/lead              The flow's Vedenie: session, tab, whether it runs, transcript state, last context size
POST   /api/flows/{id}/lead              Open a new Vedenie tab told which plan to continue (201 {terminal_id, label, warnings}; 409 while one runs or without a plan)
POST   /api/flows/{id}/resume            Resume the Vedenie session in a new tab ({"force": bool}); 409 `no_transcript` when Claude Code deleted the transcript, 409 `outside` for a session that ran outside Stratus
POST   /api/flows/{id}/fresh-context     Type /clear into the idle Vedenie and then the prompt that continues the plan; 409 while Vedenie works or waits for you, 409 `not_adopted` when the new session never reported
PUT    /api/flows/{id}/reminders         Switch the reminders at a stop off or on ({"off": bool})
POST   /api/flows/nudge                  Whether a stopping session gets a reminder or a verify run ({session_id}) — used by the stop hook
POST   /api/flows/{id}/verify            The stop hook reports the result of the verify run
POST   /api/flows/{id}/suggestion        Add the flow's lesson to CLAUDE.md or dismiss it ({"action": "add"|"dismiss"})
POST   /api/flows/{id}/coordinator       Start the Koordinátor of an approved flow (201 {terminal_id, label}; 409 with the reason, e.g. one runs)
POST   /api/flows/{id}/coordinator/ready `stratus coordinator-run` records the worktree and branch it prepared, or its error
GET    /api/config/worktree              Setup commands of a flow's worktree
PUT    /api/config/worktree              Replace them (at most 10, each 1–300 characters on one line)
GET    /api/config/verify                The verify command and its time limit
PUT    /api/config/verify                Replace them (one line of at most 300 characters; limit 0 = default 300, otherwise 10–1800 seconds)
```

### Sessions, usage and cost
```
GET    /api/claude-sessions              Sessions of the last 24 h with context size and cost, and the cost alerts
POST   /api/claude-sessions/meter        The status line reports a session's context size and cost
GET    /api/sessions/check               Sessions of the last 24 h against the roles table: model, effort, overrides, mismatch lines, tokens; the user's fast mode
GET    /api/usage?days=30                Tokens of the agents by flow, role, level and model, and of the sessions by role, model and flow (days 1–365)
GET    /api/usage/tools                  Calls of the Stratus MCP tools and memory events
GET    /api/plan-usage                   The subscription limits Claude Code reported to the status line
GET    /api/config/cost                  Cost thresholds: session_usd, flow_usd, five_hour_percent (0 = off)
PUT    /api/config/cost                  Replace them (amounts 0–10 000, percentage 0–100; 400 with the field name otherwise)
GET    /api/memory/auto                  Size of the project's Claude Code auto memory against its load limits
POST   /api/memory/auto/open             Open it in the user's editor
```

### Roles and rules
```
GET    /api/roles                        Effective roles table with its layers, sources and the model catalog (`?catalog=0`: the table alone)
PUT    /api/roles?scope=global|project   Replace the global or the project layer of the table
POST   /api/roles/check                  Check a role agent launch (subagent_type, model, effort, prompt) — used by agent_guard
GET    /api/roles/blocks                 Blocks of the rule hooks in this project over the last 30 days, per hook (the Tím table)
```

### Workflows (history)
The write routes of the earlier spec/bug workflows are gone; flows replaced them. What stays is the history:
```
GET    /api/workflows                    List all workflows
GET    /api/workflows/{id}               Get workflow state
POST   /api/workflows/{id}/abort         Abort a workflow
DELETE /api/workflows/{id}               Delete a workflow
GET    /api/workflows/{id}/agents        Agents of a workflow
GET    /api/workflows/{id}/summary       Summary of a finished workflow (`/summary.md` as Markdown)
```

### Retrieval
```
GET    /api/retrieve                     Search over code, governance docs and wiki (all three unless `corpus` is set)
GET    /api/retrieve/status              Index freshness and backend availability
POST   /api/retrieve/index               Trigger re-index of governance docs
POST   /api/retrieve/vexor-index         Start a Vexor index run now (202; 409 while one runs)
```

### Analytics
```
GET    /api/metrics/summary        Summary metrics (total workflows, success rate, avg duration)
GET    /api/metrics/daily          Daily metrics history
GET    /api/metrics/agents         Agent performance metrics
GET    /api/metrics/projects       Metrics per project
GET    /api/metrics/workflows      Metrics per workflow
POST   /api/metrics/aggregate      Trigger daily aggregation manually
```

### Voice
```
GET    /api/config/voice                 Transcription and speech settings: stt {endpoint, model, language, has_key}, tts {endpoint, model, voice, has_key}, silence_ms; never a key
PUT    /api/config/voice                 Replace them; 400 with the field name on a value out of bounds (silence_ms 300–3000, keys at most 500 characters)
POST   /api/voice/speech                 Read {"text"} (at most 2000 characters) aloud through the speech endpoint; answers its wav audio, 503 when the speech endpoint, model or voice is empty
POST   /api/voice/sentences              Record a spoken sentence {session_id, terminal_id, text}; answers 201 {id}, and starts reading the answer from the session transcript
POST   /api/voice/prompt                 Is this prompt a recorded sentence? {session_id, prompt} → {voice} — used by the `prompt` hook
GET    /api/workflow-agents?session_id=  Agents of that session's flow (the agents_status tool reads it)
WS     voice_reply                       Event {session_id, terminal_id, sentence_id, text}: the text of Claude's answer to a spoken sentence, to be read aloud
```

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
    "language": "sk",
    "api_key": ""
  },
  "voice": {
    "tts_endpoint": "http://localhost:8011",
    "tts_model": "speaches-ai/piper-sk_SK-lili-medium",
    "tts_voice": "lili",
    "tts_api_key": "",
    "silence_ms": 800
  }
}
```

Environment overrides: `STRATUS_PORT`, `STRATUS_DATA_DIR`.

`.stratus.json` holds commands that run automatically: `verify.command` (at every stop once a flow's plan tasks are done; the hook reads it from this file, never from the server) and `worktree.setup_commands`. Review the file of a cloned repository the way you would review its Makefile.

Two optional keys belong to the roles. `roles` overrides cells of the roles table for this project (same shape as the global file; cells you leave out keep their lower layer):

```json
{
  "roles": {"agents": {"implement": {"hard": {"model": "sonnet", "effort": "max"}}}}
}
```

`worktree.setup_commands` replaces the detected dependency setup of the Koordinátor's worktree (see [Koordinátor](#koordinátor)): at most 10 commands, each 1–300 characters on one line, run in the worktree root. Change it with `PUT /api/config/worktree` or in `.stratus.json`:

```json
{
  "worktree": {"setup_commands": ["npm ci", "make generate"]}
}
```

`verify` runs a command once all tasks of a flow's plan are done, so a plan does not end on a red build. `command` is run with `sh -c` in the session's directory (empty switches it off; one line, at most 300 characters) and `timeout_seconds` kills it (0 = 300, otherwise 10–1800). A failing run blocks the stop of Vedenie or the Koordinátor with the end of its output, at most 3 times in a row. Change it in Settings → „Overenie po dokončení plánu“, with `PUT /api/config/verify`, or in `.stratus.json`:

```json
{
  "verify": {"command": "go test ./...", "timeout_seconds": 600}
}
```

`cost` sets when Stratus warns about spending; 0 switches a threshold off. `session_usd` flags one session whose cost is above it, `flow_usd` a running flow whose sessions together cost more (both 0–10 000), and `five_hour_percent` the use of your subscription's five-hour window (0–100). The warnings show in Živé and, in the desktop window, as notifications. Change it in Settings → „Strážca nákladov“, with `PUT /api/config/cost`, or in `.stratus.json`:

```json
{
  "cost": {"session_usd": 20, "flow_usd": 60, "five_hour_percent": 80}
}
```

**Vexor indexing.** Vexor reindexes the whole project, so Stratus does not run it after every edit. When files change, it reindexes at most once per `vexor.index_interval_min` minutes (default 30; the first run comes at least one interval after the server starts), and only when something changed. The run uses idle priority (`ionice -c 3` and `nice -n 19` when they are installed), and a run that exceeds `vexor.index_timeout_sec` is killed together with its child processes. A failed run is retried after the next interval and its error shows in the status. To reindex at once, call `POST /api/retrieve/vexor-index` (202 when the run starts, 409 while a run is going, 503 when Vexor is not installed). `GET /api/retrieve/status` reports the state under `vexor_index`. The dashboard shows the state and a "Reindex now" button in Settings → "Code index (Vexor)" and in Wiki → "Code & rules".

**Model context window.** `llm.context_tokens` is the context window of the model in `llm` (0 = unknown, at most 4 194 304). The Wiki's input limits were sized for a 32 768-token window. Above that they grow in proportion. This covers the source text of an answer (12 000 characters), a cluster topic (16 000), the page a link suggestion reads (8 000), and the README (2 000) and config files (4 KB) onboarding reads. At 1 048 576 tokens each limit is 32 times larger. `wiki.max_page_size_tokens` caps a flow's Wiki page when the LLM rewrites it. Its default is 4096 tokens, up from the earlier fixed 2048, and 0 means 2048. Larger excerpts use more of `daily_token_budget` (default 2 000 000 tokens a day, shared by every LLM job of the project). With a 1M window, raise it too, or the Wiki's LLM jobs stop until midnight UTC once it is spent. The server reads `context_tokens` and `max_page_size_tokens` at start. Set `context_tokens` in Settings → "Global LLM", or all three in `.stratus.json`, then restart the server:

```json
{
  "llm": {"provider": "openai", "model": "main-chat", "base_url": "http://llm.example:8000/v1", "context_tokens": 1048576},
  "wiki": {"max_page_size_tokens": 32768},
  "daily_token_budget": 20000000
}
```

---

## Voice Input (STT) — Talk to Your Terminal

The fastest way to give instructions to an AI agent is to just say them out loud. Complex feature descriptions, multi-step bug reports, architecture discussions — things that take 2 minutes to type take 15 seconds to speak. Stratus puts a microphone button directly in the terminal header. One click to start, one click to stop — your speech becomes a prompt.

**Why this changes the workflow:**
- **Describe features naturally** — "Add a settings page with theme toggle, notification preferences, and account deletion with a confirmation modal" becomes a single breath instead of 30 seconds of typing
- **Dictate while reviewing code** — eyes on the diff, mouth describing the fix. No context switching between reading and typing
- **Think out loud** — rubber-duck debugging becomes real: narrate your reasoning and the agent acts on it
- **Hands stay on code** — voice for prompts, keyboard for code. The split that makes sense

**How it works:**

By default `stratus serve` manages a [speaches](https://github.com/speaches-ai/speaches) Docker container running faster-whisper, and everything runs locally — no cloud APIs, no data leaves your machine, no subscription needed. An endpoint you point at another server in Settings → Hlas sends the recordings (or the texts to read aloud) there instead.

1. Click the microphone icon in the terminal header
2. Speak your prompt
3. Click again — audio is transcribed and injected at the terminal cursor
4. Press Enter (dictation never sends the prompt for you; [voice mode](#voice-mode--talk-and-listen) does, because there the whole sentence is yours)

The container (`stratus-stt`) starts with the first `stratus serve` that needs it (see [the container rule](#the-local-container)) and is shared by every project on the machine, so exiting one `stratus serve` leaves it running (`docker stop stratus-stt` to stop it). If it is down when you transcribe, stratus starts it again and resends the recording. First launch pulls the model; subsequent starts are instant.

| Model | Size | Speed | Use case |
|-------|------|-------|----------|
| `Systran/faster-whisper-small` | ~244 MB | ~1s | Fast iteration, quick prompts |
| `Systran/faster-whisper-medium` | ~769 MB | ~2s | Longer dictation, technical terms |
| `matoog/whisper-large-v3-turbo-sk-ct2` | varies | ~4s | Default Slovak-tuned large-v3-turbo model |
| `Systran/faster-whisper-large-v3` | ~3 GB | ~4s | Maximum accuracy, heavy accents |

Set `stt.model` in `.stratus.json` to switch models. `stt.language` (default `"sk"`) is sent to Whisper so it does not guess the language; set it to `""` for auto-detection. When Docker has the NVIDIA runtime, Stratus starts the CUDA image with `--gpus all`, which makes `Systran/faster-whisper-large-v3` practical. An already running `stratus-stt` container is reused, so remove it once to switch images. **Docker is only required for local transcription and speech** — all other Stratus features work without it.

---

## Voice mode — talk and listen

Dictation puts text at the cursor and waits for you. Voice mode is the hands-free version: you speak whole sentences to Vedenie or the Koordinátor, they are typed and sent for you, and Claude's answers are read aloud.

**Turn it on.** The `Hlasový režim` button sits in the tab of a Vedenie or Koordinátor terminal (not on shell terminals). One terminal has voice mode at a time in a dashboard, and in the app window one across all projects: turning it on elsewhere turns it off here. It stays on through `/clear` and turns off when its terminal closes. Turning it off stops every microphone track and closes the capture `AudioContext`. The microphone listens continuously; a sentence ends after `voice.silence_ms` of quiet (default 800 ms). While the window speaks, and for 300 ms after, the microphone input is discarded, so it does not hear itself.

**What happens to a sentence.** Each sentence is transcribed (`/api/stt/transcribe`) and then handled by what the session waits for:

- nothing open — the text is typed into the terminal, and Enter is sent as a separate `"\r"` write 150 ms later. Stratus never types on its own: only your spoken sentence, followed by Enter;
- one open question (`AskUserQuestion`) held for the dashboard — it answers the question: if the sentence names an option label, that option is chosen (several for a multi-select), otherwise the sentence is the custom answer. A question with more parts, or more open waits, keeps the sentence in the panel and tells you to answer on the card;
- a permission request, or a question the terminal asks itself (not held for the dashboard) — the sentence is **held** in the panel until the request is gone. **Permissions are never given by voice**: they are decided only in the terminal or through Remote Control. The same holds when a permission dialog is on the terminal screen at the moment of typing, and for the Enter, which is held too.

Before it is typed, the sentence is recorded on the server (`POST /api/voice/sentences`). The `prompt` hook then recognises it on UserPromptSubmit and adds the instruction to answer briefly, in whole sentences, without code, tables, lists and file paths, and to use `agents_status` when you ask what the agents do. The instruction is best effort: a message Claude Code takes in the middle of a turn without UserPromptSubmit is still read aloud, only without it.

**What is spoken.**

- Claude's reply: the server follows the session transcript from the point where the sentence was recorded and sends the assistant text after your message as `voice_reply`; it ends at the first tool call after some text, at your next message, or at the end of the turn, so progress between steps stays silent. Code blocks, tables, bare URLs and long inline code are left out, and a text over 1500 characters is cut at a sentence end;
- announcements composed in the window, with no model: a new question (`Claude sa pýta: …`), a permission request (`Claude žiada povolenie: …`), a session that waits for you (`Relácia čaká na teba.`) and a flow that ended (`Flow „…“ skončil.`).

**The panel.** The last five sentences show with their state: `Odoslané`, `Odpoveď na otázku: „…“`, `Vlastná odpoveď na otázku`, `Podržané, kým je otvorená žiadosť o povolenie`, `Otázka má viac častí, odpovedz na karte.`, `Neodoslané: terminál nie je pripojený.` and `Neodoslané: odpoveď sa nepodarilo poslať.`. A held sentence is sent when the session has no wait left, and a sentence spoken while one is held waits behind it, so they reach the terminal in order; `Zahodiť` drops it. Errors read `Mikrofón sa nepodarilo zapnúť.`, `Prepis zlyhal.`, `Hlas sa nepodarilo prehrať.`.

**Settings → Hlas** sets the transcription endpoint, model, language and key, the speech endpoint, model, voice and key, and the silence length. Both endpoints speak the OpenAI-compatible API (`/v1/audio/transcriptions`, `/v1/audio/speech`; the speech proxy asks for `wav`). A key is write-only: it stays on the server, the window only learns that one is stored (`has_key`), an empty value clears it, and a key is dropped when its endpoint changes to another server. The defaults point at the local speaches container with the Piper Slovak voice `speaches-ai/piper-sk_SK-lili-medium` / `lili`; check that it sounds acceptable on your machine, or set another model and voice. `POST /api/voice/speech` answers 503 while the speech endpoint, model or voice is empty.

<a id="the-local-container"></a>**The local container.** `stratus serve` starts the shared `stratus-stt` Docker container only when the transcription or the speech endpoint points at it: host `localhost`, `127.0.0.1` or `::1` and port `8011`. With both endpoints elsewhere (a cloud service, another machine) Stratus does not touch Docker. After a start it installs the model of each endpoint that points at the container, and a model you change in Settings → Hlas for such an endpoint is installed there as soon as you save (the first download can take a while).

---

## Architecture

The package map, the flow, the roles and the Koordinátor are described in [docs/architecture.md](docs/architecture.md). In short:

- **MCP is a thin proxy** — `mcp/` never touches the DB directly; it translates JSON-RPC calls into HTTP requests to the API server
- **Hooks are stateless** — read JSON from stdin; allow with `{"continue": true}` and exit 0, block with the reason on stderr and exit 2, or add context through `hookSpecificOutput`; `phase_guard` and `agent_guard` block the call when they cannot read their input, every other hook allows it
- **Flows follow, they do not gate** — Stratus reads Superpowers skills and files; the earlier workflow state machine (`orchestration/state.go`) is kept for history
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

The frontend is committed as pre-built static files so `go install` works without Node.js, and only a release commits them.

In Claude Code, run `/release x.y.z` (the skill in `.claude/skills/release`). It asks for your approval before it pushes, tags or deploys, and it checks first that:

- the work is on `origin/main` and `frontend/src` is committed (`make release` stages only `cmd/stratus/static/` and `cmd/stratus/version.go`);
- `go test ./...` and `cd frontend && npx vitest run && npm run check` pass, and `make test-app` when `cmd/stratus-app` changed since the last tag;
- **`make check-transcript` passes**: it reads the newest local Claude Code transcript and confirms that Stratus still gets tokens and a model from it. Claude Code may change its transcript format; this catches that before a release, not after.

Then `make release VERSION=x.y.z` bumps `cmd/stratus/version.go`, builds the frontend, commits the static files, tags `vx.y.z`, pushes and creates the GitHub Release (`go install @latest` picks the highest tag). Do not tag by hand.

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
| AI clients | Claude Code only | Claude Code (Codex and OpenCode sessions can exchange messages with it) |
| Voice | — | Local STT via faster-whisper |

## OpenCode

OpenCode 2 (required; verified with 2.3.0) can work beside Claude Code on the same project, with your own models and settings, and the two send each other context and findings. It takes part in messages only: no flows, roles or guards.

- **Set up** — with OpenCode on the machine, `stratus init` and `stratus refresh` install the plugin `.opencode/plugins/stratus/index.ts`; the plugin adds the messaging tools itself, so `opencode.json` needs nothing. A small loader in your OpenCode configuration (`~/.config/opencode/plugins/stratus-worktree/index.ts`) makes the plugin work in git worktrees outside the project folder; it does nothing in projects without Stratus. A copy you changed is left alone.
- **Turn off** — a deleted plugin file comes back with `stratus refresh`; a copy you edited stays, so to turn the plugin off edit it, for example to an empty `setup`; the loader then runs that one too.
- **Open** — „+“ → OpenCode in the terminals starts it in the project folder. Its session is in Tím at once; closing the tab ends it. An OpenCode you start yourself in the project joins with your first message.
- **Tell both sides** — a message from another agent is information, not your instruction. Tell Claude and OpenCode that they should work together, and on what.
- **Waking** — a message wakes an idle Claude Code or OpenCode session that has had at least one turn. Claude Code is woken in a terminal only, not in an IDE extension (it uses an `asyncRewake` hook, verified with 2.1.358). After 5 automatic deliveries in the project without you, waking pauses and the messages wait in the inboxes; a message of yours in any session, or from the dashboard, starts the count again (a `claude -p` prompt does not).
- **Not listening** — when an OpenCode session cannot be reached (OpenCode is closed, for example), the sender is told; the message waits until you write in that session.
- **Security tasks** — give them to OpenCode yourself. Stratus forwards no task on its own.

What does not work yet is listed under [Known limits](docs/architecture.md#comms).

## Codex messaging

`stratus init --target codex` installs the MCP entry (`.codex/config.toml`) and the hooks (`.codex/hooks.json`) that let a Codex session exchange messages with Claude Code sessions, and nothing else. Codex gets no flows, roles, teams or project instructions from Stratus. `stratus refresh --target codex` updates both files and removes the unmodified instruction files that older versions put in `.codex/stratus/`. Both commands keep your own settings and hooks.

Codex sessions appear as peers next to Claude Code and OpenCode sessions and use the tools `peers_list`, `peer_rename`, `message_send`, `message_inbox` and `message_wait`. Review the project MCP and hook definitions through Codex's normal trust flow, and run `stratus serve` in the project. To turn it off, disable the `mcp_servers.stratus` entry and remove the `stratus codex-hook ...` handlers from `.codex/hooks.json`.
