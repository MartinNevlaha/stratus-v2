# CLAUDE.md

Stratus is a single-binary Claude Code extension framework: a Go server with a Svelte dashboard, an MCP server, hooks and a desktop window. This file holds only what the code does not show. The architecture, package map, flow, roles, Koordinátor and API are in [docs/architecture.md](docs/architecture.md); read it before a change that spans packages.

## Build & Run

```bash
go build -o stratus ./cmd/stratus      # binary (embeds cmd/stratus/static, skills, agents, rules, mods)
./stratus serve                        # dashboard + API on :41777
go test ./...                          # all tests; one package: go test ./api/...

cd frontend && npm install && npm run dev       # hot reload on :5173
cd frontend && npm run build                    # into ../cmd/stratus/static/ — before go build
cd frontend && npx vitest run && npm run check  # frontend tests and type check

make app / make install-app / make test-app     # desktop window (Linux, libgtk-4-dev libwebkitgtk-6.0-dev; own Go module)
make check-transcript                           # does the newest local Claude Code transcript still give Stratus tokens and a model?
make eval-plugin ARGS="--runs 1 --ablation none --max-cost-usd 5"   # calls the model on your account
```

## Traps

- **Stale UI.** The frontend is embedded at compile time: after a change in `frontend/src`, rebuild it, then `go build`. Only a release commits `cmd/stratus/static/`.
- **Hooks block with exit 2** and the reason on stderr. Never answer `continue: false`: it stops the agent. Hooks hold no state and fail open on any error, except `phase_guard` and `agent_guard` (`strictHooks` in `hooks/handler.go`), which block when they cannot read their input.
- **MCP is a proxy.** `mcp/` turns tool calls into HTTP requests to the running server and never touches the database.
- **The repo tracks its own copies of what `stratus refresh` writes.** A change in `cmd/stratus/rules`, `skills`, `agents` or `mods/stratus/hooks/hooks.json` goes in the same commit into `.claude/rules`, `.claude/skills`, `.claude/agents` and `.claude/skills/stratus/hooks/hooks.json`; the OpenCode plugin of `cmd/stratus/opencode-assets` into `.opencode/plugins/stratus/index.ts`.
- **Text budgets are tests.** MCP instructions at most 3 800 UTF-16 units (Claude Code cuts at 4 096), always-loaded shipped rules at most 2 000 B, this file at most 8 000 B. Move text to a path-scoped rule or a doc instead of raising a limit.
- **A new database column** needs its DDL in `db/schema.go` and a row in `migrations` in `db/db.go`.
- **Configuration is read once at startup** (defaults, `STRATUS_PORT`/`STRATUS_DATA_DIR`, `.stratus.json`); a change needs a server restart.
- **The rule hooks read a Bash command as text.** They do not see inside `python -c`, `perl -pi`, `bash -c`, `sh -c` or `eval`; they guard against slips, not malice.
- **Transcripts are no stable API.** Token and model reads depend on Claude Code's transcript format: `api/transcript_contract_test.go` pins it with a fixture, `make check-transcript` checks the live one.

## Decisions

- **Flows follow Superpowers and gate nothing.** `flow_start` names the steps (`clarify`, `diagnose`, `plan`, `implement`, `finish`); Stratus reads the skills that run and the files under `docs/superpowers/` and `.superpowers/sdd/`. Small changes need no flow.
- **OpenCode takes part in messages between sessions only:** no flows, roles, agents, commands or guards.
- **A hook that waits must not run in `claude -p`,** which does not exit before it: `wait_message` waits only when `CLAUDE_CODE_ENTRYPOINT` is `cli`.
- **Vedenie carries out an approved plan itself.** The Koordinátor (its own tab and worktree) runs only when the user asks for it at the approval (`flow_approve` with `coordinator: true`).
- **Only the user approves a plan or answers a question.** `phase_guard` blocks a Bash call to `/api/flows/<id>/approve`, `/api/waits/<id>/answer` and `/api/waits/<id>/release`.
- **A flow belongs to the tab of its Vedenie,** not to one session id: a new session in that tab (`/clear`, fork, a new Vedenie given the plan) takes the flow over.
- **Static guidance goes through the MCP instructions only (except as a fallback when the Stratus MCP server is disabled, when `session_start` carries it),** built from `STRATUS_ROLE` and the roles table. `session_start` carries state (flow, comms), not guidance.
- **`--allow-dangerously-skip-permissions` is on by default for Vedenie and Koordinátor;** only `"allow_bypass": false` in the roles table cell leaves it off (the user needs the switch).
- **Removed on purpose, do not bring back:** Guardian, the decision queue, managed teams, the swarm, the shared task board, the write routes of the earlier spec/bug workflows (their history stays readable), rule 3 and `release_guard`.

## Conventions

- Go: wrap errors with context (`fmt.Errorf("create user: %w", err)`); handlers live in `api/routes_*.go` by domain; all queries in `db/`.
- A handler that updates configuration checks bounds and answers 400 with a specific message, and passes a validated parameter on (`.claude/rules/`).
- Tests first: write the failing test, see it fail, then the code. Go test names are `Test<Function>_<Scenario>`. Use neutral names in tests (`shop`, `/p`, `/home/u`), never a real project's.
- Code and commit messages in English; texts the user sees in Slovak.
- `retrieve` fans out over code (Vexor), governance docs (ADRs, architecture docs, templates, README) and the wiki; pass `corpus=code|governance|wiki` to ask one.
- Mention unrelated dead code instead of deleting it; change only what the task needs.

## Release

Use `/release x.y.z` (the skill in `.claude/skills/release`), never a hand-made tag. It checks the work is on `origin/main`, runs `go test ./...`, the frontend tests, `make test-app` when the window changed and `make check-transcript`, then `make release VERSION=x.y.z` (version bump, frontend build, static assets, tag, push, GitHub Release). `make release` stages only `cmd/stratus/static/` and `version.go`: commit `frontend/src` first. Push, release and deploy need the user's approval.
