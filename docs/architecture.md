# Architecture

How Stratus is put together, written from the code. `CLAUDE.md` holds the short list of traps and decisions; this document is the map behind it. Texts the user sees are Slovak, so quoted labels and messages stay in Slovak.

## Architecture

Stratus is a single-binary Claude Code extension framework. `cmd/stratus/main.go` embeds six things with `go:embed`: the Svelte frontend (built to `cmd/stratus/static/`), skills (`cmd/stratus/skills/`), agents (`cmd/stratus/agents/`), governance rules (`cmd/stratus/rules/`), Claude Code plugins (`cmd/stratus/mods/`: the `stratus` plugin's manifest and hooks, and the `mdview` and `stratus-hud` mods) and the OpenCode plugin (`cmd/stratus/opencode-assets/`). For Claude Code, `init` and `refresh` write skills to `.claude/skills/`, agents to `.claude/agents/`, rules to `.claude/rules/`, and the plugins into `.claude/skills/<plugin>/` as skills-directory plugins (the `stratus` plugin carries only the hooks). The OpenCode plugin is described under [Comms](#comms).

- **Single binary, no runtime dependencies.** Static assets, skills, agents and rules are embedded at compile time. The frontend must be built (`cd frontend && npm run build`) before `go build`.
- **MCP server is a thin HTTP proxy.** `mcp/` does not talk to the database; it translates MCP JSON-RPC calls into HTTP requests to the running API server (`http://localhost:41777`). The server's `initialize` reply carries the instructions (see [MCP instructions](#mcp-instructions)).
- **Hooks are stateless processes.** `stratus hook <name>` reads JSON from stdin. It allows with `{"continue": true}` and exit 0, blocks with the reason on stderr and exit 2 (never `continue: false`, which would stop the agent), or adds context through `hookSpecificOutput`. The `stratus` plugin's `hooks/hooks.json` registers them. They never hold state and fail open on any error; `phase_guard` and `agent_guard` (`strictHooks` in `hooks/handler.go`) block the call when they cannot read their input.
- **Database is shared state.** `db/DB` is the single SQLite connection passed to every subsystem. `db/schema.go` has the DDL; a column added later also needs a row in `migrations` in `db/db.go`. FTS5 virtual tables (`events_fts`, `docs_fts`) are kept in sync by SQL triggers. `wiki_state` holds key/value state of the wiki (for example `wiki_last_head_sha`, read for staleness).
- **Flows follow Superpowers.** `flow/` tracks a flow from the Superpowers skills and the files the hooks observe; it does not gate anything. `orchestration/` keeps the phase state machine of the earlier spec/bug/e2e workflows, which stay readable as history, and the Wiki autodoc pipeline.
- **WebSocket hub.** `api/ws_hub.go` broadcasts real-time updates to the dashboard clients. The terminal WebSocket in `terminal/ws_terminal.go` is separate and carries PTY I/O. Each terminal holder (`stratus pty-host`) is started through `systemd-run --user --scope … -p OOMPolicy=continue` when a probe at startup shows that user scopes work, so an out-of-memory kill stays inside that terminal; otherwise it starts without a scope.
- **Config layering.** Defaults, then `STRATUS_PORT` and `STRATUS_DATA_DIR`, then `.stratus.json` in the working directory. `config.Load()` runs at startup; there is no hot reload.
- **The API answers only on the local machine** (`api/local_only.go`); the dashboard has no login.

### Frontend build contract

Vite builds to `frontend/dist/`, configured to write into `cmd/stratus/static/`, which the binary embeds with `//go:embed static`. After a change in frontend code, rebuild before `go build`, or the embedded UI is stale. A release commits the built files; ordinary commits do not.

## Package Map

| Package | Responsibility |
|---------|---------------|
| `cmd/stratus` | CLI entry point (`serve`, `init`, `refresh`, `hook`, `mcp-serve`, `statusline`, `pty-host`, `coordinator-run`, `update`, …); embeds assets and writes them on `init`/`refresh`; `coordinator-run` prepares a flow worktree and execs the Koordinátor's claude in it |
| `cmd/stratus-app` | Separate Go 1.26 module, the Wails desktop window: project registry, servers, watcher and notifications, shell server, tray |
| `config` | Loads `.stratus.json` and the env overrides into `Config`; validates the bounds of the `cost`, `verify`, `worktree` and other sections |
| `db` | SQLite wrapper: schema, memory events, governance docs, flows, sessions and usage, wiki, comms |
| `flow` | Flow tracker: steps, progress read from Superpowers skills and files, approval, reminders, verification, Wiki page when a flow ends |
| `orchestration` | Phase state machine of the earlier `spec`, `bug` and `e2e` workflows (history; `ValidateTransition`), and the Wiki autodoc pipeline |
| `api` | HTTP server, all REST routes, WebSocket hub, SPA handler |
| `mcp` | MCP stdio server (JSON-RPC); proxies tool calls to the HTTP API; builds the instructions per role |
| `hooks` | Hook handlers: `phase_guard`, `agent_guard`, `session_start`, `agent_activity`, `ask_question`, `session_end`, `wait_message` and the composites `post_tool`, `prompt`, `stop` |
| `roles` | Roles table (model and effort per role agent and difficulty, three layers), the role instruction, the `Stratus: …` launch line parser |
| `shellcmd` | Reads shell commands for the hooks: whether one calls a Stratus approval endpoint |
| `terminal` | PTY sessions and WebSocket I/O (`creack/pty`); kinds `lead`, `coordinator`, `shell` and `opencode`; the holder process and its systemd scope |
| `worktree` | The Koordinátor's flow worktree: `git worktree add`, `.worktreeinclude`, `.claude/` copies, dependency setup |
| `voice` | Voice mode on the server: store of spoken sentences (in memory), reader of the replies in the session transcript, `Speakable` text, the brief-answer instruction |
| `waits` | What Claude waits for the user for: open questions and permission requests |
| `planusage` | The latest subscription limits Claude Code reported to the status line |
| `events` | In-process event bus |
| `projectidentity` | Local project identity derived without display names |
| `integrations/codex` | Messaging between Codex and Claude Code sessions (comms only) |
| `internal/insight`, `internal/wikihost` | LLM clients and budgets, the Wiki engine, ingest and onboarding; the Wiki runtime |
| `vexor` | CLI wrapper around the external `vexor` binary for code embeddings |
| `frontend` | Svelte 5 + TypeScript + xterm.js dashboard, built with Vite |

## MCP instructions

Static guidance reaches a session in one place: the MCP `initialize` reply. `mcp.Instructions(role, table)` builds it from `STRATUS_ROLE` and the effective roles table, which the server reads from `GET /api/roles?catalog=0` with a one-second limit (any failure gives the default table):

- a one-line introduction,
- the flow guide (when to call `flow_start`, the steps and their Superpowers skills, the `**Náročnosť:**` line, `flow_approve`), for every role except `coordinator`, whose plan is approved already,
- the role instruction (`roles.Instruction`): which role agent replaces `general-purpose` in a Superpowers skill, the `Stratus: task N | tasks N, M | final | difficulty <d>[; raise: reason]` launch line and the model/effort table,
- the comms tools.

The text stays under 3 800 UTF-16 units (Claude Code truncates at 4 096); a test guards it. A Codex or OpenCode session gets only the comms text.

The `session_start` hook carries state, not guidance: the running flow the session takes part in (a Koordinátor gets the flow it carries out, `STRATUS_FLOW_ID`, with its plan and progress), the comms identity, other active sessions and waiting messages. Only when the project's settings disable the Stratus MCP server does it also carry the role instruction, once per fresh context (not on resume or fork), together with the notice that the tools are missing.

Claude Code loads `CLAUDE.md` and `.claude/rules/` itself. The rules `stratus` ships (`cmd/stratus/rules/`) are one short always-loaded file of principles (at most 2 000 B in total for the files without `paths:`) and language rules scoped by `paths:`. Governance retrieval indexes ADRs, architecture docs, templates and the README, not the rules.

## Flow

For a larger change, Vedenie calls the MCP tool `flow_start` (title, steps, reason). Steps and the Superpowers skills behind them:

- `clarify` — `superpowers:brainstorming`
- `diagnose` — `superpowers:systematic-debugging`
- `plan` — `superpowers:writing-plans`
- `implement` — `superpowers:subagent-driven-development` or `superpowers:executing-plans`
- `finish` — `superpowers:finishing-a-development-branch`

`flow_steps` changes the steps, with a reason. Each plan task has a `**Náročnosť:**` line (simple/normal/hard). `flow_approve` asks the user to approve the plan through a Claude Code permission prompt (`_meta` `anthropic/requiresUserInteraction`) before implementing; its `plan_path` makes the server read the plan at that moment, because a plan written through Bash sends no file event. After the approval Vedenie carries out the plan itself, unless the user asked for the Koordinátor and Vedenie passed `coordinator: true`. Stratus follows progress from the skills that run and the files under `docs/superpowers/specs`, `docs/superpowers/plans` and `.superpowers/sdd/`, shows the flow in Prehľad and writes a Wiki page when it ends. Small changes need no flow. Flows need the Superpowers plugin (verified with 7.0.2 and 7.1.0).

Workflows of earlier versions (`spec`: `plan → … → complete`, `bug`: `analyze → fix → review → complete`, `e2e`) stay readable in Prehľad as history. Their write routes are gone (`POST /api/workflows`, `PUT .../{phase,plan,design,summary}`, `POST .../{delegate,tasks,tasks/{n}/…}`, `PATCH .../session`, `GET .../{dispatch,brief}`); `GET /api/workflows…`, `POST /api/workflows/{id}/abort` and `DELETE /api/workflows/{id}` remain. The phase state machine (`orchestration.ValidateTransition()`) is kept for the history of those workflows; no route changes a phase any more, so only tests call `Coordinator.Transition`.

### Vedenie, its tab and the hand-over

A flow records the tab and the transcript of its Vedenie (`lead_terminal`, `lead_transcript`, besides `lead_session`). `api/routes_flow_lead.go` (`followLead`) reads the main thread's `session_start` and `stop` events of a session in a terminal:

- a `session_start` with source `startup`, `clear` or `fork` in a lead tab takes over the running flow whose Vedenie ran in that tab (`HandOverLead`); `resume` and `compact` keep the session id and need no hand-over;
- the lead session of a running flow gives it its tab and transcript (`NoteLead`).

So a new session in the same tab keeps the flow. Each lead terminal is named `<label> · <project folder> · 02.01. 15:04` (for example `Vedenie 2 · shop · 20.12. 14:05`, start time in local time) and the name is stored with the terminal.

Routes around it:

- `GET /api/flows/{id}/lead` — the Vedenie's session, its tab, whether it runs, the state of its transcript (`transcript`) and the context size the session last reported.
- `POST /api/flows/{id}/lead` — opens a new Vedenie tab given the plan to continue (201 `{terminal_id, label, warnings}`); 409 while one runs, the flow ended or has no plan.
- `POST /api/flows/{id}/resume` (`{"force": bool}`) — opens a lead terminal that resumes the flow's Vedenie with `claude --resume`; a forced resume forks the session (`--fork-session`). 409 while that Vedenie runs in a tab, with `code: no_transcript` when Claude Code has deleted the transcript (the card then offers „Nové Vedenie s plánom“), and with `code: outside` for a session that ran outside Stratus unless `force` is set.
- `POST /api/flows/{id}/fresh-context` — types `/clear` into the flow's idle Vedenie, waits until the new session takes the flow over, then types the continue-the-plan prompt. 409 while Vedenie works or waits for an answer, while a clear is in flight, when the plan is not approved or the tab is gone; `code: not_adopted` when the new session never reported.

### Reminders and verification

At a stop of the main thread, the `stop` hook asks `POST /api/flows/nudge` ({session_id}). The server decides who is reminded: Vedenie of a flow with an approved plan when no Koordinátor runs for it, and the Koordinátor in its own flow. While a plan task is not complete in the SDD ledger, the stop is blocked (exit 2) with `Realizácia ešte nie je hotová: chýbajú úlohy …`. At most 3 reminders go out since the last progress (a task newly done restarts the count). No reminder comes when:

- the flow has no ledger, or the ledger is gone, or all tasks are complete;
- an agent the session started still runs (it waits for its result; an agent with no activity for an hour no longer counts) or the session has an open wait;
- the session was already reminded and has not called a tool since — a second stop after a reminder means the user wants to stop;
- the user switched reminders off on the flow card (`PUT /api/flows/{id}/reminders` `{"off": bool}`).

When all tasks are done and `verify.command` is set (`PUT /api/config/verify`: one line of at most 300 characters, a limit of 10–1800 seconds, default 300), the answer carries a verify offer: only that a verify is due and the flow's id, never the command (no reply from the port is ever executed). The hook reads `verify.command` and `verify.timeout_seconds` from the project's own `.stratus.json` (`STRATUS_PROJECT_ROOT` when set, so a Koordinátor's worktree does not use a stale copy; otherwise the first file found walking up from the working directory) and does nothing when none is configured there. It runs the command with `sh -c` in the session's directory, posts the result to `POST /api/flows/{id}/verify` and blocks the stop with the end of the output when it failed. A failing run blocks the stop at most 3 times in a row (`flow.MaxVerifyFailures`); a command that cannot start is no failure. The reminders switch of the flow card covers the verify too (no offer while it is off), a verify block counts as a reminder (no second block until the session has called a tool), and the failure text says to stop if the user asked for it. The flow card shows the state.

`.stratus.json` holds commands that run automatically (`verify.command` at every stop once the plan is done, `worktree.setup_commands` when a worktree is prepared): review the file of a cloned repository the way you would review its Makefile.

### Lesson suggestion

When a flow ends, Stratus looks through the repeated findings of `kontrola` and the repeated blocked tool calls of the flow and may propose one lesson (`flow.suggestion`; the LLM words it when one is configured, otherwise a plain sentence from the repeats; the kind is `claude_md`, `rule` or `hook`). The flow card shows it; `POST /api/flows/{id}/suggestion` with `{"action": "add"|"dismiss"}` adds the text under `## Poučenia z flowov` in the project's `CLAUDE.md` or dismisses it.

## Comms

Sessions of one project message each other: Claude Code, Codex and OpenCode (runtime, and prefix of the handle, `opencode`; session key `opencode:<session id>`). The store is `db/comms.go`, the routes `api/routes_comms.go`, the tools `peers_list`, `peer_rename`, `message_send`, `message_inbox` and `message_wait`. A message body has at most 8 000 bytes and is delivered with each line quoted. Hooks deliver the inbox of a Claude Code or Codex session while it works.

**Waking wait.** `POST /api/peers/{key}/inbox/wait?wake=1` (`api/comms_wake.go`) is a long poll that a background process of a session holds; a message that arrives ends it, and the process puts the message into the session, which wakes an idle one. The server keeps one waiter per session (a newer one, or a claim by the session's prompt or tool hooks, stops it; the claim of SessionStart leaves it, because no Stop follows `/compact`), and a waking wait claims nothing while the session's own `message_wait` is held. The waiters are:

- Claude Code: the `wait_message` hook on Stop (`asyncRewake`, exit 2 wakes the session; verified with Claude Code 2.1.358). It waits only when `CLAUDE_CODE_ENTRYPOINT` is `cli`, because `claude -p` does not exit before such a hook does, and only on a server whose `GET /api/peers` answers `auto_paused`: an older one would neither end an earlier wait nor limit waking.
- OpenCode: the plugin. A Codex session has none and is not woken.

**Limit.** After 5 automatic deliveries without the user the server stops waking; the messages wait in the inboxes, the sender's tool answer says so and Tím shows a notice (`comms_paused` over the WebSocket). A prompt of the user in any session or a message from the dashboard starts the count again (the prompt of a headless `claude -p`, entrypoint `sdk-cli`, does not: an agent may have started it); a message from the dashboard is delivered even while paused. The count is per server, so per project, and not stored.

**OpenCode plugin.** `.opencode/plugins/stratus/index.ts`, one file without dependencies. `init` and `refresh` install it when OpenCode is on the machine (or it is there already) and leave a changed copy alone. It takes the port from `.stratus.json`, because OpenCode runs plugins in a shared background service that gets no terminal variables. It registers the session of a prompt of the user as a peer (a subagent session is none), adds the MCP server `stratus` (`mcp-serve --runtime opencode`), puts the comms intro into the system text and holds the waking wait, delivering through `ctx.session.synthetic`. Stratus adds nothing to the project's `opencode.json`; `refresh` only removes the entries earlier versions wrote there, among them `mcp.stratus` (also one added by hand), and deletes the file when nothing but `$schema` is left.

**OpenCode in worktrees.** OpenCode looks for plugins in the folder of a session and those above it, so a git worktree elsewhere (OpenCode makes its own under `~/.local/share/opencode/worktree`) lacks the plugin unless git tracks it. `init` and `refresh` therefore also install a loader in OpenCode's own configuration, `~/.config/opencode/plugins/stratus-worktree/index.ts`: in a folder without the plugin it runs the one of the main checkout, anywhere else it does nothing. All projects share it, so it has no asset hash; a file that differs is left alone. When a session moves (`session.moved`), the plugin of its new location takes over the peer and its wait, and the one of the old location lets go.

**A session that does not listen.** OpenCode unloads a project after 60 minutes without activity (`experimental.location_idle_timeout`), and the plugin with it. `POST /api/messages` therefore checks that each OpenCode recipient holds a waking wait; for one that does not it asks the background service of OpenCode to load the folder of the session (`opencode api get`, `api/opencode_load.go`), whose plugin then takes the waits up again. It asks for the status first and does not start a stopped service. A recipient that still does not listen after 6 seconds is named in `not_listening` and in the `note` the sender reads.

**OpenCode terminal.** Terminal kind `opencode` runs `opencode --session <id>` with an id derived from the terminal id, so the server registers the peer when the tab opens; OpenCode creates that session with the first prompt. Closing the tab ends the peer.

**Known limits.**

- A session started in the tab with `/new` does not end when the tab closes; it stays reachable for 6 hours from its last activity.
- A Claude Code session without a single turn (new or just resumed) and an OpenCode session without one cannot be woken; the message arrives with the first prompt.
- A Claude Code session whose turn was interrupted (Esc) or ended with an API error has no waiter until its next completed turn: the waiter starts on Stop, which does not run for such a turn.
- Only a Claude Code in a terminal (entrypoint `cli`) is woken, not one in an IDE extension.
- An open OpenCode tab idle for over 6 hours is no longer listed or woken until the next prompt.
- An OpenCode started outside Stratus stays listed and reachable for 6 hours from its last activity, also after it was closed.
- The Claude Code waiter ends after 2 minutes without a server; the next turn starts a new one. The OpenCode plugin keeps retrying.
- The Claude Code waiter also ends after 24 hours; a session idle for longer is not woken before its next turn.
- A session of an `opencode serve` you run yourself (not the background service) cannot be loaded again: after an hour without activity, or a restart, its messages wait until its next prompt. The sender is told.
- OpenCode runs one `stratus mcp-serve` per project. It runs `message_wait` beside the other calls (and ends it on `notifications/cancelled`), but every other call in turn: a slow one makes the project's other OpenCode sessions wait.

## Role agents and rules

The agents in `cmd/stratus/agents/` are four roles plus Explore (Haiku): `navrh-a-plan` (design, ADRs, plan; writes Markdown under `docs/` only), `diagnostika` (root cause in its own worktree), `implementacia` (one plan task, tests, commit) and `kontrola` (review; writes nothing). `koordinator` is the session agent of the Koordinátor (`claude --agent koordinator`); it sets no model, effort, tools or permission mode, so the command line decides them.

- `agent_guard` (PreToolUse `Agent|Task`, `onFailure: block`) sends the launch to `POST /api/roles/check`, which compares the launch line, model and effort with the effective roles table (defaults, `$XDG_CONFIG_HOME/stratus/roles.json` or `~/.config/stratus/roles.json`, and the `roles` key of `.stratus.json`; `GET/PUT /api/roles`).
- The table's `lead` and `coordinator` cells also carry `mode`, the permission mode the session starts in (`default|acceptEdits|plan|auto|bypassPermissions`; defaults `default` and `auto`), and `allow_bypass` (unset means allowed, only `false` forbids). A role cell with either is rejected. A lead terminal requested without a mode starts in the table's mode. `bypassPermissions` needs bypass allowed: with `allow_bypass: false` a request for it is refused and a stored one falls back to `default` with a warning.
- **`--allow-dangerously-skip-permissions` is on the command line of a Vedenie or Koordinátor unless its cell has `allow_bypass: false`.** A terminal started without it is marked `NoBypass`.
- Rule 1, enforced by `agent_guard`: `implementacia` runs only in a flow with an approved plan.
- Rule 2, enforced by `phase_guard`: `kontrola` and `diagnostika` do not write to the project (`diagnostika` writes in its own worktree), `navrh-a-plan` writes only docs.
- `phase_guard` also blocks, in every session, a Bash command that calls `/api/flows/<id>/approve`, `/api/waits/<id>/answer` or `/api/waits/<id>/release` with an HTTP client (`shellcmd.CallsDecisionEndpoint`): only the user approves a plan or answers.
- In a session with `STRATUS_ROLE=coordinator`, `agent_guard` allows only `navrh-a-plan`, `diagnostika`, `implementacia`, `kontrola` and `Explore`, and blocks any other type (`general-purpose` included) without asking the server. The restriction lives in the hook, not in a `tools` list of `koordinator.md`.
- `GET /api/roles/blocks` counts, per hook, the blocks of the last 30 days from the denial log the hooks append to.
- Known limit: the rule hooks read the command as text and do not see inside interpreter strings (`python -c`, `perl -pi`, `bash -c`/`sh -c`, `eval`).

## Koordinátor

Approving a plan with `coordinator: true` (`POST /api/flows/{id}/approve`, from `flow_approve` when the user asks for the Koordinátor) starts the Koordinátor (`api/routes_coordinator.go`); without it nothing starts and Vedenie carries out the plan. `POST /api/flows/{id}/coordinator` starts it again (201 `{terminal_id, label}`, 409 with the reason while one runs or when it cannot start); the flow card offers „Spustiť Koordinátora“ only for a flow that had one. One runs per flow.

- The terminal has kind `coordinator` and label `Koordinátor` (`Koordinátor 2`, …). It runs `stratus coordinator-run --flow <id> -- claude --agent koordinator --model … [--effort …] --permission-mode … [--allow-dangerously-skip-permissions] --remote-control "Koordinátor · <title>" --name … "<prompt with the plan path and flow id>"`, with model, effort and mode from the roles table's `coordinator` cell. **The bypass flag is on the line unless that cell has `allow_bypass: false`;** a bypass mode in such a cell becomes `default` with a warning in the answer.
- `coordinator-run` prepares the worktree in the terminal's foreground, posts `POST /api/flows/{id}/coordinator/ready` (`{worktree, branch}` or `{error}`), then `chdir`s and execs claude:
  - worktree `<root>/.stratus/worktrees/<flow id>` on branch `flow/<flow id>` from the root's `HEAD`, reused when it or the branch exists; `<root>/.stratus/.gitignore` (`*`) is written when missing;
  - `.worktreeinclude` (gitignore syntax): a file is copied only if it matches and git ignores it; untracked files under `.claude/` are copied too (symlinks stay symlinks); existing files are kept;
  - setup: `worktree.setup_commands` (`GET/PUT /api/config/worktree`, at most 10, each 1–300 characters, one line) in the worktree root, else the lock-file detection in the root and first-level directories (`go.mod` → `go mod download`, `package-lock.json` → `npm ci`, `pnpm-lock.yaml`, `yarn.lock`, `uv.lock`, `poetry.lock`); a failed command prints `Príprava: „<cmd>“ zlyhala (<exit>), pokračujem.`; a fully successful setup writes `stratus-setup-done` in the worktree's git dir and is skipped after that.
- Environment: `STRATUS_ROLE=coordinator`, `STRATUS_FLOW_ID`, `STRATUS_PORT`, `STRATUS_PROJECT_ROOT`, `CLAUDE_CODE_DISABLE_WORKFLOWS=1`, `CLAUDE_CODE_DISABLE_FAST_MODE=1`. Lead terminals get `STRATUS_ROLE=lead`, `STRATUS_PORT` and `STRATUS_PROJECT_ROOT`.
- A start that fails (claude not found, no plan, terminal error) leaves the approval in place; `flow_approve` tells Vedenie to run the plan with `superpowers:subagent-driven-development` itself, and the flow card offers „Spustiť Koordinátora“. When the coordinator's terminal exits, the flow forgets its tab.
- `agent_activity` adds `role` and `flow_id` (from `STRATUS_ROLE`, `STRATUS_FLOW_ID`) to the SessionStart event; the server then attaches the session to the flow and records it as `coordinator.session_id`.
- Its reminders at a stop follow the rules in [Reminders and verification](#reminders-and-verification).
- `GET /api/flows/{id}` carries `coordinator{terminal_id,label,session_id,started_at,error}`, `reminders`, `verify`, `suggestion`, `worktree` and `branch`. (Flows from before the reminder rules may still carry `coordinator.nudges`, the old cap's count.)

## Hooks

`cmd/stratus/mods/stratus/hooks/hooks.json` (copied to `.claude/skills/stratus/hooks/hooks.json`) registers one process per event, so an event costs one `stratus hook <name>` start; Stop has a second entry, `wait_message`, that stays in the background:

| Event | Hook | What it does |
|-------|------|--------------|
| PreToolUse `Write\|Edit\|Bash\|NotebookEdit` | `phase_guard` | role write limits; blocks approval endpoints called from Bash |
| PreToolUse `Agent\|Task` | `agent_guard` | launch line, model, effort, Koordinátor restriction |
| PreToolUse `AskUserQuestion` | `agent_activity`, `ask_question` | holds the question for the dashboard while it is open (timeout 660 s) |
| PostToolUse | `post_tool` | the watcher (after Write/Edit/NotebookEdit), the session report and the inbox, run concurrently |
| UserPromptSubmit | `prompt` | inbox, session report and the voice check, run concurrently; adds the brief-answer instruction for a spoken prompt |
| SessionStart | `session_start` | registers the session; state context (flow, comms) |
| SessionEnd | `session_end` | reports the end (the server reads the session's usage) and marks the session's peer ended, concurrently |
| Stop | `stop` | reports the stop first, then runs the reminder/verify check (`StopCheck`) |
| Stop (`asyncRewake`) | `wait_message` | waits for a message to the idle session and wakes it with exit 2 (see [Comms](#comms)) |
| PermissionRequest, Notification, PostToolUseFailure, SubagentStart, SubagentStop, StopFailure, PostModelSwitch | `agent_activity` | reports session and agent state to the dashboard and feeds the flow tracker |

A composite combines its handlers' decisions: the first block wins, otherwise the contexts are joined. A handler that panics yields an allow. The older single hooks `watcher`, `inbox`, `coordinator_stop` and `voice_prompt` stay handled for a project whose `hooks.json` `refresh` has not rewritten yet. The hooks that run a command or talk to the API have short limits (`stop` has the longest: the verify run).

## Models, usage and cost

- `agent_activity` (also registered for PostModelSwitch) reports each session's model (SessionStart `model`, PostModelSwitch `to_model`), role, transcript path and the overriding variables that are set (`CLAUDE_CODE_SUBAGENT_MODEL`, `CLAUDE_CODE_SUBAGENT_MODEL_FORCE`, `CLAUDE_CODE_EFFORT_LEVEL`, `CLAUDE_CODE_SUBAGENT_EFFORT`, `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU,FABLE}_MODEL`). On stop (at most once a minute) and at session end the server reads the transcript's usage into `claude_sessions` and `session_usage`, which outlives the session row. The format it reads is pinned by `api/transcript_contract_test.go` (a fixture) and `make check-transcript` (the newest local transcript); a transcript line with no usage shows a visible warning.
- The main thread's PostToolUse on `Agent`/`Task` posts a `result` event with `resolvedModel` and `usage`; it sets the agent's model and tokens and re-links a role launch by `tool_use_id`. A background agent's usage still comes from its transcript at SubagentStop. Effort is the `effort.level` of the hook events: the main thread's Stop and tool events store it on the session (`claude_sessions.effort`), an agent's own tool events and SubagentStop on its row (`workflow_agents.reported_effort`), beside the requested `effort`.
- **What an agent does now.** `GET /api/flows/{id}/agents` reads the last 1 MB of each running agent's transcript (`api/agent_live.go`): Claude Code writes a `tool_use` line when a call starts and its `tool_result` when it ends, so a call without a result is the running step. Hooks report a call only once it ended. The flow card polls the route every 2 s while an agent runs.
- **Meter.** The status line (`stratus statusline`) posts the session's context size and cost to `POST /api/claude-sessions/meter` (300 ms limit, bounds checked). `GET /api/claude-sessions` returns the sessions with `context_tokens` and `cost_usd`; a context of 200 000 tokens or more counts as large (`frontend/src/lib/meter.ts`): for a Vedenie that no longer runs the flow card then shows its last context size and offers „Nové Vedenie s plánom“ beside „Pokračovať vo flowe“; for a running one the card offers „Čistý kontext a pokračuj v pláne“ (`fresh-context`).
- **Cost alerts.** `GET/PUT /api/config/cost` holds three thresholds (0 = off): `session_usd` and `flow_usd` (0–10 000) and `five_hour_percent` (0–100). `GET /api/claude-sessions` also returns `alerts` (`session_cost`, `flow_cost`, `five_hour`, with scope `project` or `account`); the desktop window's watcher sends a notification for each new one, an `account` alert once across projects. `GET /api/plan-usage` serves the subscription limits from the status line.
- `GET /api/sessions/check` compares the sessions of the last 24 h with the table's `lead`/`coordinator` cell (mismatch lines for another model and each override; a session without a terminal or role is `outside_app`) and reports `fast_mode_user` from `~/.claude/settings.json`. `GET /api/usage?days=30` (1–365, else 400) sums agent tokens by flow, role, difficulty and model, and session tokens by role, model and flow; `GET /api/usage/tools` counts calls of the Stratus MCP tools and memory events.
- `GET /api/memory/auto` measures the project's Claude Code auto memory (`MEMORY.md`, 200 lines / 25 000 bytes load limits, topic files); `POST /api/memory/auto/open` opens it.
- UI: the Agenti tab opens on `Živé` (sessions, then MissionControl with role rows); Tím shows `Relácie` (SessionsCheck) and `Spotreba za 30 dní` (UsageTable) under the roles table.

## Retrieval and the Wiki

The `retrieve` endpoint fans out in auto mode (`corpus=""`): queries hit Vexor (code), FTS5 `docs_fts` (governance) and the FTS5 wiki one after another, and the results are merged. The wiki is capped at `top_k/3` in auto mode and stale pages (staleness > 0.7) have their score halved. Pass `corpus=code|governance|wiki` for one source. Governance indexes `docs/decisions/*.md` (ADRs), `.claude/templates/*.md`, `docs/architecture.md`, `docs/architecture/*.md` and `README.md`; rows of files that no longer match are removed at the next index.

## Frontend, window and voice

- The dashboard is Svelte 5; routes under `frontend/src/routes`, components under `components`. The terminal is xterm.js over the PTY WebSocket. In the app window, a file dragged from a GTK app arrives as `text/uri-list` (or its URI in `text/html`) without a `File`; the terminal types the shell-quoted paths of local `file:` URIs and skips anything else (`frontend/src/lib/fileDrop.ts`). A file dropped from a browser is uploaded (`POST /api/terminal/upload`).
- `cmd/stratus-app` (own module) keeps the project registry, starts and stops the project servers, watches them (`internal/watch`: notifications for sessions that wait for you or failed, and for cost alerts) and hosts the dashboard in a Wails window with a tray.
- Voice mode (`voice/`, `api/routes_voice.go`): the window records a spoken sentence (`POST /api/voice/sentences`), types it, and the server reads Claude's reply from the session transcript and sends `voice_reply` over the WebSocket. The `prompt` hook adds the brief-answer instruction to a recorded sentence.

## API at a glance

Routes live in `api/routes_*.go` by domain; `grep -n HandleFunc api/` lists them. The README has the reference table. Domains: memory events and search, flows (`/api/flows…`), claude sessions and usage, roles and rules, config (`/api/config/{cost,verify,worktree,voice,language,questions}`), retrieval, wiki, agents/skills/rules management, terminals, waits (`/api/waits…`), comms (`/api/peers`, `/api/messages`), voice and STT, system (`/api/system/{version,update,restart}`, `/api/health`, WebSocket `/api/ws`, `/api/terminal/ws`).
