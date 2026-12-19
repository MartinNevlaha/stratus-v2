# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Build & Run

```bash
# Build the binary
go build -o stratus ./cmd/stratus

# Cross-compile
GOOS=linux  GOARCH=amd64 go build -o stratus-linux-amd64  ./cmd/stratus
GOOS=darwin GOARCH=arm64 go build -o stratus-darwin-arm64 ./cmd/stratus

# Run the server (dashboard + API on :41777)
./stratus serve

# Run tests
go test ./...

# Run tests for a single package
go test ./api/...
go test ./orchestration/...

# Desktop window (Linux, needs libgtk-4-dev libwebkitgtk-6.0-dev; separate Go module)
make app           # build ./stratus-app
make install-app   # install to GOPATH/bin with a menu entry (AUTOSTART=1 starts it at login)
make test-app      # run the window's Go tests

# Frontend dev server (hot-reload on :5173)
cd frontend && npm install && npm run dev

# Build frontend into ../static/ (must do before go build to embed latest UI)
cd frontend && npm run build

# Type-check frontend
cd frontend && npm run check

# Eval the stratus plugin's skills (calls the model on your account; see evals/stratus/README.md)
make eval-plugin ARGS="--runs 1 --ablation none --max-cost-usd 5"
```

## Architecture

Stratus is a single-binary Claude Code extension framework. The binary embeds five things via `go:embed` in `cmd/stratus/main.go`: the Svelte frontend (built to `cmd/stratus/static/`), skills (`cmd/stratus/skills/`), agents (`cmd/stratus/agents/`), governance rules (`cmd/stratus/rules/`), and Claude Code plugins (`cmd/stratus/mods/`: the `stratus` plugin's manifest and hooks, and the `mdview` and `stratus-hud` mods). For Claude Code, `init`/`refresh` write skills to `.claude/skills/`, agents to `.claude/agents/`, and the plugins into `.claude/skills/<plugin>/` as skills-directory plugins (the `stratus` plugin carries only the hooks).

**Key architectural points:**

- **Single binary, no runtime deps**: all static assets, skills, agents, and rules are embedded at compile time. The frontend must be built (`cd frontend && npm run build`) before `go build` to include the latest UI.
- **MCP server is a thin HTTP proxy**: `mcp/` does not talk to the database directly — it translates MCP JSON-RPC calls into HTTP requests to the running API server (`http://localhost:41777`).
- **Hooks are stateless processes**: `hooks/` reads JSON from stdin; it allows with `{"continue": true}` and exit 0, blocks with the reason on stderr and exit 2 (never `continue: false`, which would stop the agent), or adds context through `hookSpecificOutput`. The `stratus` plugin's `hooks/hooks.json` registers them. They never hold persistent state.
- **Database is shared state**: `db/DB` is the single SQLite connection passed to all subsystems. `db/schema.go` contains the full DDL. FTS5 virtual tables (`events_fts`, `docs_fts`) are kept in sync via SQL triggers defined in the schema.
- **Flows follow Superpowers**: `flow/` tracks a flow (steps `clarify`, `diagnose`, `plan`, `implement`, `finish`) from the Superpowers skills and files the hooks observe; it does not gate anything. `orchestration/` keeps the phase state machine of the earlier spec/bug workflows, which stay readable as history.
- **WebSocket hub**: `api/ws_hub.go` broadcasts real-time updates to all connected dashboard clients. The terminal WebSocket in `terminal/ws_terminal.go` is separate and manages PTY I/O. Each terminal holder (`stratus pty-host`) is started through `systemd-run --user --scope … -p OOMPolicy=continue` when a probe at startup shows user scopes work, so an OOM kill stays inside that terminal; otherwise it starts as before.
- **Config layering**: defaults → `STRATUS_PORT`/`STRATUS_DATA_DIR` env vars → `.stratus.json` in the working directory. `config.Load()` is called at startup; there is no hot-reload.

## Package Map

| Package | Responsibility |
|---------|---------------|
| `cmd/stratus` | CLI entry point; embeds static assets and writes them to disk on `init`/`refresh`; `coordinator-run` prepares a flow worktree and execs the Koordinátor's claude in it |
| `cmd/stratus-app` | Separate Go 1.26 module, the Wails desktop window: project registry, servers, watcher, shell server, tray and notifications |
| `config` | Loads `.stratus.json` + env overrides into `Config` struct |
| `db` | SQLite wrapper: schema, memory events, governance docs, workflows |
| `flow` | Flow tracker: steps, progress read from Superpowers skills and files, Wiki page when a flow ends |
| `orchestration` | Phase state machine of the earlier `spec`, `bug` and `e2e` workflows (history), and the Wiki autodoc pipeline |
| `api` | HTTP server, all REST routes, WebSocket hub, SPA handler |
| `mcp` | MCP stdio server (JSON-RPC); proxies all tool calls to the HTTP API |
| `hooks` | `phase_guard`, `agent_guard`, `watcher`, `session_start`, `agent_activity`, `coordinator_stop`, `ask_question`, `inbox`, `session_end`, `voice_prompt` hook handlers |
| `roles` | Roles table (model and effort per role agent and difficulty, three layers), the role instruction every session gets, the `Stratus: …` launch line parser |
| `shellcmd` | Reads shell commands for the hooks: whether one calls a Stratus approval endpoint |
| `terminal` | PTY session management + WebSocket I/O via `creack/pty`; kinds `lead`, `coordinator` and `shell` |
| `worktree` | The Koordinátor's flow worktree: `git worktree add`, `.worktreeinclude` and `.claude/` copies, dependency setup |
| `voice` | Voice mode on the server: store of spoken sentences (in memory), reader of the replies in the session transcript, `Speakable` markdown-to-speech text and the brief-answer instruction used by the `voice_prompt` hook |
| `vexor` | CLI wrapper around the external `vexor` binary for code embeddings |
| `frontend` | Svelte 5 + TypeScript + xterm.js dashboard, built with Vite |

## Flow

For a larger change, Vedenie calls the MCP tool `flow_start` (title, steps, reason). Steps and the Superpowers skills behind them:

- `clarify` — `superpowers:brainstorming`
- `diagnose` — `superpowers:systematic-debugging`
- `plan` — `superpowers:writing-plans`
- `implement` — `superpowers:subagent-driven-development` or `superpowers:executing-plans`
- `finish` — `superpowers:finishing-a-development-branch`

`flow_steps` changes the steps, with a reason. Each plan task has a `**Náročnosť:**` line (simple/normal/hard); `flow_approve` asks the user to approve the plan through a Claude Code permission prompt (`_meta` `anthropic/requiresUserInteraction`) before implementing; after the approval Vedenie carries out the plan itself, unless the user asked for the Koordinátor and Vedenie passed `coordinator: true`, and the API exposes `POST /api/flows/{id}/approve` and `PUT /api/flows/{id}/tasks/{index}/difficulty`. Stratus follows progress from the skills that run and the files under `docs/superpowers/specs`, `docs/superpowers/plans` and `.superpowers/sdd/`, shows the flow in Prehľad and writes a Wiki page when it ends. Small changes need no flow. Flows need the Superpowers plugin (verified with 7.0.2 and 7.1.0). `POST /api/flows/{id}/resume` (`{"force": bool}`) opens a lead terminal that resumes the flow's Vedenie session with `claude --resume`; it answers 409 while that Vedenie runs in a tab, and `code: outside` for a session that ran outside Stratus unless `force` is set.

Workflows of earlier versions (`spec`: `plan → … → complete`, `bug`: `analyze → fix → review → complete`, `e2e`) stay readable in Prehľad as history. Their phase transitions are still validated by `orchestration.ValidateTransition()`.

## Role agents and rules

The agents in `cmd/stratus/agents/` are four roles plus Explore (Haiku): `navrh-a-plan` (design, ADRs, plan; writes Markdown under `docs/` only), `diagnostika` (root cause in its own worktree), `implementacia` (one plan task, tests, commit) and `kontrola` (review; writes nothing). `koordinator` is the session agent of the Koordinátor (`claude --agent koordinator`); it sets no model, effort, tools or permission mode, so the command line decides them. The `delivery-*` agents are gone. Every session gets the role instruction (`roles.Instruction`) from the `session_start` hook and the MCP server instructions: which agent replaces `general-purpose` in a Superpowers skill, the `Stratus: task N | tasks N, M | final | difficulty <d>[; raise: reason]` launch line, and the model/effort table. `session_start` also tells every session other than the Koordinátor that it carries out an approved plan itself and that the Koordinátor runs only when the user asks for it (`roles.LeadNote`); a Koordinátor session (`STRATUS_ROLE=coordinator`) gets, instead of the flow instruction, a line naming the flow it carries out (`STRATUS_FLOW_ID`) with its plan and progress.

- `agent_guard` (PreToolUse `Agent|Task`, `onFailure: block`) sends the launch to `POST /api/roles/check`, which compares the launch line, model and effort with the effective roles table (defaults, `$XDG_CONFIG_HOME/stratus/roles.json` or `~/.config/stratus/roles.json`, and the `roles` key of `.stratus.json`; `GET/PUT /api/roles`).
- The table's `lead` and `coordinator` cells also carry `mode`, the permission mode the session starts in (`default|acceptEdits|plan|auto|bypassPermissions`; defaults `default` and `auto`). A role cell with a mode is rejected. A lead terminal requested without a mode starts in the table's.
- In a session with `STRATUS_ROLE=coordinator`, `agent_guard` allows only `navrh-a-plan`, `diagnostika`, `implementacia`, `kontrola` and `Explore`; it blocks any other type (`general-purpose` included) without asking the server, with a reason that names the role agents. This restriction lives in the hook, not in a `tools` list of `koordinator.md`.
- Rule 1, enforced by `agent_guard`: `implementacia` runs only in a flow with an approved plan.
- Rule 2, enforced by `phase_guard`: `kontrola` and `diagnostika` do not write to the project (`diagnostika` writes in its own worktree), `navrh-a-plan` writes only docs.
- `phase_guard` also blocks, in every session, a Bash command that calls `/api/flows/<id>/approve`, `/api/waits/<id>/answer` or `/api/waits/<id>/release` with an HTTP client (`shellcmd.CallsDecisionEndpoint`): only the user approves a plan or answers.
- Known limit: the rule hooks read the command as text and do not see inside interpreter strings (`python -c`, `perl -pi`, `bash -c`/`sh -c`, `eval`).

## Koordinátor

Approving a plan with `coordinator: true` (`POST /api/flows/{id}/approve`, from `flow_approve` when the user asks for the Koordinátor) starts the Koordinátor (`api/routes_coordinator.go`); without it nothing starts and Vedenie carries out the plan, and a Koordinátor that already runs is named in the answer. `POST /api/flows/{id}/coordinator` starts it again (201 `{terminal_id, label}`, 409 with the reason while one runs or when it cannot start); the flow card offers „Spustiť Koordinátora“ only for a flow that had one. One runs per flow.

- The terminal has kind `coordinator` and label `Koordinátor` (`Koordinátor 2`, …). It runs `stratus coordinator-run --flow <id> -- claude --agent koordinator --model … [--effort …] --permission-mode … --allow-dangerously-skip-permissions --remote-control "Koordinátor · <title>" --name … "<prompt with the plan path and flow id>"`, with model, effort and mode from the roles table's `coordinator` cell.
- `coordinator-run` prepares the worktree in the terminal's foreground, posts `POST /api/flows/{id}/coordinator/ready` (`{worktree, branch}` or `{error}`), then `chdir`s and execs claude:
  - worktree `<root>/.stratus/worktrees/<flow id>` on branch `flow/<flow id>` from the root's `HEAD`, reused when it or the branch exists; `<root>/.stratus/.gitignore` (`*`) is written when missing;
  - `.worktreeinclude` (gitignore syntax): a file is copied only if it matches and git ignores it; untracked files under `.claude/` are copied too (symlinks stay symlinks); existing files are kept;
  - setup: `worktree.setup_commands` (`GET/PUT /api/config/worktree`, at most 10, each 1–300 characters, one line) in the worktree root, else the lock-file detection in the root and first-level directories (`go.mod` → `go mod download`, `package-lock.json` → `npm ci`, `pnpm-lock.yaml`, `yarn.lock`, `uv.lock`, `poetry.lock`); a failed command prints `Príprava: „<cmd>“ zlyhala (<exit>), pokračujem.`; a fully successful setup writes `stratus-setup-done` in the worktree's git dir and is skipped after that.
- Environment: `STRATUS_ROLE=coordinator`, `STRATUS_FLOW_ID`, `STRATUS_PORT`, `STRATUS_PROJECT_ROOT`, `CLAUDE_CODE_DISABLE_WORKFLOWS=1`, `CLAUDE_CODE_DISABLE_FAST_MODE=1`. Lead terminals get `STRATUS_ROLE=lead`, `STRATUS_PORT` and `STRATUS_PROJECT_ROOT`.
- A start that fails (claude not found, no plan, terminal error) leaves the approval in place; `flow_approve` tells Vedenie to run the plan with `superpowers:subagent-driven-development` itself, and the flow card offers „Spustiť Koordinátora“. When the coordinator's terminal exits, the flow forgets its tab.
- `agent_activity` adds `role` and `flow_id` (from `STRATUS_ROLE`, `STRATUS_FLOW_ID`) to the SessionStart event; the server then attaches the session to the flow and records it as `coordinator.session_id`.
- Nudges: `coordinator_stop` (Stop, fail-open) asks `POST /api/flows/{id}/nudge {session_id}`. While a plan task is not complete in the SDD ledger, it blocks the stop (exit 2) with `Realizácia ešte nie je hotová: chýbajú úlohy …`, at most 3 times per flow; no ledger, all tasks complete, an agent the session started that still runs (it waits for its result; an agent with no activity for an hour no longer counts), another session or any error lets the stop through.
- `GET /api/flows/{id}` carries `coordinator{terminal_id,label,session_id,started_at,error,nudges}`, `worktree` and `branch`.

## Models and usage

- `agent_activity` (also registered for PostModelSwitch) reports each session's model (SessionStart `model`, PostModelSwitch `to_model`), role, transcript path and the overriding variables that are set (`CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL_FORCE`, `CLAUDE_CODE_EFFORT_LEVEL`, `CLAUDE_CODE_SUBAGENT_EFFORT`, `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU,FABLE}_MODEL`). On stop (at most once a minute) and at session end the server reads the transcript's usage into `claude_sessions` and `session_usage`, which outlives the session row.
- The main thread's PostToolUse on `Agent`/`Task` posts a `result` event with `resolvedModel` and `usage`; it sets the agent's model and tokens and re-links a role launch by `tool_use_id`. A background agent's usage still comes from its transcript at SubagentStop. Effort is the `effort.level` of the hook events: the main thread's Stop and tool events store it on the session (`claude_sessions.effort`), an agent's own tool events and SubagentStop on its row (`workflow_agents.reported_effort`, beside the requested `effort`). Until one is reported, sessions show the launched effort or the `CLAUDE_CODE_EFFORT_LEVEL` override, agents the requested one.
- `GET /api/sessions/check` compares the sessions of the last 24 h with the table's `lead`/`coordinator` cell (mismatch lines for another model and each override; a session without a terminal or role is `outside_app`) and reports `fast_mode_user` from `~/.claude/settings.json`. `GET /api/usage?days=30` (1–365, else 400) sums agent tokens by flow, role, difficulty and model, and session tokens by role, model and flow.
- UI: the Agenti tab opens on `Živé` (sessions, then MissionControl with role rows); Tím shows `Relácie` (SessionsCheck) and `Spotreba za 30 dní` (UsageTable) under the roles table.

## Frontend Build Contract

The Vite build output goes to `frontend/dist/`, which Vite is configured to output to `cmd/stratus/static/`. The Go binary embeds `cmd/stratus/static` via `//go:embed static`. **If you change frontend code, rebuild the frontend before `go build` or the embedded UI will be stale.**

## Key Conventions

- All HTTP handlers live in `api/routes_*.go` files, grouped by domain.
- The `db.DB` struct wraps the raw SQLite connection; all queries are in the `db/` package.
- Hook errors are silently ignored (fail-open) — hooks call `Allow()` on any parse error to avoid blocking Claude. The exception is `phase_guard` and `agent_guard` (`strictHooks` in `hooks/handler.go`): they block the call when they cannot read their input.
- The `retrieve` endpoint fans out in auto mode (`corpus=""`): queries hit Vexor (code), FTS5 `docs_fts` (governance), and FTS5 wiki in parallel, and results are merged. Wiki is capped at `top_k/3` in auto mode and stale pages (staleness > 0.7) have their score halved. Pass `corpus=code|governance|wiki` to target a single source.
