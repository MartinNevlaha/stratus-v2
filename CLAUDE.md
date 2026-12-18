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
- **WebSocket hub**: `api/ws_hub.go` broadcasts real-time updates to all connected dashboard clients. The terminal WebSocket in `terminal/ws_terminal.go` is separate and manages PTY I/O.
- **Config layering**: defaults → `STRATUS_PORT`/`STRATUS_DATA_DIR` env vars → `.stratus.json` in the working directory. `config.Load()` is called at startup; there is no hot-reload.

## Package Map

| Package | Responsibility |
|---------|---------------|
| `cmd/stratus` | CLI entry point; embeds static assets and writes them to disk on `init`/`refresh` |
| `cmd/stratus-app` | Separate Go 1.26 module, the Wails desktop window: project registry, servers, watcher, shell server, tray and notifications |
| `config` | Loads `.stratus.json` + env overrides into `Config` struct |
| `db` | SQLite wrapper: schema, memory events, governance docs, workflows |
| `flow` | Flow tracker: steps, progress read from Superpowers skills and files, Wiki page when a flow ends |
| `orchestration` | Phase state machine of the earlier `spec`, `bug` and `e2e` workflows (history), and the Wiki autodoc pipeline |
| `api` | HTTP server, all REST routes, WebSocket hub, SPA handler |
| `mcp` | MCP stdio server (JSON-RPC); proxies all tool calls to the HTTP API |
| `hooks` | `phase_guard`, `agent_guard`, `release_guard`, `watcher`, `session_start`, `agent_activity`, `ask_question`, `inbox`, `session_end` hook handlers |
| `roles` | Roles table (model and effort per role agent and difficulty, three layers), the role instruction every session gets, the `Stratus: …` launch line parser |
| `release` | Detects push, merge into the main branch, PR merge and `release.deploy_commands` in a Bash command (rule 3) |
| `terminal` | PTY session management + WebSocket I/O via `creack/pty` |
| `vexor` | CLI wrapper around the external `vexor` binary for code embeddings |
| `frontend` | Svelte 5 + TypeScript + xterm.js dashboard, built with Vite |

## Flow

For a larger change, Vedenie calls the MCP tool `flow_start` (title, steps, reason). Steps and the Superpowers skills behind them:

- `clarify` — `superpowers:brainstorming`
- `diagnose` — `superpowers:systematic-debugging`
- `plan` — `superpowers:writing-plans`
- `implement` — `superpowers:subagent-driven-development` or `superpowers:executing-plans`
- `finish` — `superpowers:finishing-a-development-branch`

`flow_steps` changes the steps, with a reason. Each plan task has a `**Náročnosť:**` line (simple/normal/hard); `flow_approve` asks the user to approve the plan through a Claude Code permission prompt (`_meta` `anthropic/requiresUserInteraction`) before implementing, and the API exposes `POST /api/flows/{id}/approve` and `PUT /api/flows/{id}/tasks/{index}/difficulty`. Stratus follows progress from the skills that run and the files under `docs/superpowers/specs`, `docs/superpowers/plans` and `.superpowers/sdd/`, shows the flow in Prehľad and writes a Wiki page when it ends. Small changes need no flow. Flows need the Superpowers plugin (verified with 7.0.2 and 7.1.0).

Workflows of earlier versions (`spec`: `plan → … → complete`, `bug`: `analyze → fix → review → complete`, `e2e`) stay readable in Prehľad as history. Their phase transitions are still validated by `orchestration.ValidateTransition()`.

## Role agents and rules

The agents in `cmd/stratus/agents/` are four roles plus Explore (Haiku): `navrh-a-plan` (design, ADRs, plan; writes Markdown under `docs/` only), `diagnostika` (root cause in its own worktree), `implementacia` (one plan task, tests, commit) and `kontrola` (review; writes nothing). The `delivery-*` agents are gone. Every session gets the role instruction (`roles.Instruction`) from the `session_start` hook and the MCP server instructions: which agent replaces `general-purpose` in a Superpowers skill, the `Stratus: task N | tasks N, M | final | difficulty <d>[; raise: reason]` launch line, and the model/effort table.

- `agent_guard` (PreToolUse `Agent|Task`, `onFailure: block`) sends the launch to `POST /api/roles/check`, which compares the launch line, model and effort with the effective roles table (defaults, `$XDG_CONFIG_HOME/stratus/roles.json` or `~/.config/stratus/roles.json`, and the `roles` key of `.stratus.json`; `GET/PUT /api/roles`).
- Rule 1, enforced by `agent_guard`: `implementacia` runs only in a flow with an approved plan.
- Rule 2, enforced by `phase_guard`: `kontrola` and `diagnostika` do not write to the project (`diagnostika` writes in its own worktree), `navrh-a-plan` writes only docs.
- Rule 3, enforced by `release_guard` (Bash, `timeout: 660`, `onFailure: block`): `git push`, a merge into the main branch, `gh pr merge` and the commands in `release.deploy_commands` (`GET/PUT /api/config/release`) ask the user. In bypass mode they wait for a decision in the window; until it is made a command stays held for at most 600 s and is then blocked with the reason, and with no window connected it is blocked after about 5 s; „Povoliť do konca flow“ grants one kind until the flow ends. Bash calls to Stratus's own approval endpoints are blocked.
- Known limit: the rule hooks read the command as text and do not see inside interpreter strings (`python -c`, `perl -pi`, `bash -c`/`sh -c`, `eval`).

## Frontend Build Contract

The Vite build output goes to `frontend/dist/`, which Vite is configured to output to `cmd/stratus/static/`. The Go binary embeds `cmd/stratus/static` via `//go:embed static`. **If you change frontend code, rebuild the frontend before `go build` or the embedded UI will be stale.**

## Key Conventions

- All HTTP handlers live in `api/routes_*.go` files, grouped by domain.
- The `db.DB` struct wraps the raw SQLite connection; all queries are in the `db/` package.
- Hook errors are silently ignored (fail-open) — hooks call `Allow()` on any parse error to avoid blocking Claude. The exception is `phase_guard`, `agent_guard` and `release_guard` (`strictHooks` in `hooks/handler.go`): they block the call when they cannot read their input.
- The `retrieve` endpoint fans out in auto mode (`corpus=""`): queries hit Vexor (code), FTS5 `docs_fts` (governance), and FTS5 wiki in parallel, and results are merged. Wiki is capped at `top_k/3` in auto mode and stale pages (staleness > 0.7) have their score halved. Pass `corpus=code|governance|wiki` to target a single source.
