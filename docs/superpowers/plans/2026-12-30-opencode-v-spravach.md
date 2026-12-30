# OpenCode in Stratus Comms Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** OpenCode and Claude Code sessions of a project message each other through Stratus, and a message wakes an idle session, at most five times in a row without the user.

**Architecture:** The comms store and MCP tools learn a third runtime, `opencode`. A new wake mode of the inbox long poll holds one waiter per session and the project-wide limit in the server; an `asyncRewake` Stop hook waits on it for Claude Code and a small OpenCode plugin waits on it for OpenCode. An OpenCode tab starts `opencode --session <id>` with an id derived from the terminal id.

**Tech Stack:** Go, SQLite, Svelte 5, one dependency-free TypeScript file for OpenCode 2.

**Spec:** docs/superpowers/specs/2026-12-30-opencode-v-spravach-design.md

## Global Constraints

- Session key of an OpenCode session: `opencode:<session id>`. Runtime name and handle prefix: `opencode`.
- Automatic wake limit: 5 per server, reset by any prompt of the user or a dashboard message.
- Message limit stays 8 000 bytes; `FormatInbox` and its line quoting stay as they are.
- Never write the user's `opencode.json`. Never type a message into a terminal.
- Hooks fail open. `wait_message` waits only when `CLAUDE_CODE_ENTRYPOINT` is exactly `cli`.
- Do not bring back OpenCode agents, commands, guards or `--target opencode`.
- MCP instructions stay within 3 800 UTF-16 units; CLAUDE.md within 8 000 B.
- `.claude/skills/stratus/hooks/hooks.json` and `.opencode/plugins/stratus/index.ts` in the repo equal the shipped files, in the same commit.
- Texts the user sees in Slovak; code and commits in English; neutral names in tests.

## Review Focus

- `claude -p` in a project with Stratus: ends as fast as before, no waiter (Task 3, `TestWaitMessage_HeadlessReturnsAtOnce`).
- The Stratus server restarts while sessions are idle: both sides reconnect and the next message still wakes (Task 3 `TestWaitMessage_RetriesUntilServerIsBack`, Task 4 `reconnects after a failed poll`).
- Two waiters for one session (repeated Stop, plugin loaded twice): one message is delivered once and the older waiter ends (Task 2, `TestWakeWait_NewerWaitSupersedes`).
- A client gives up during the poll: the message stays in the inbox (Task 2, `TestWakeWait_DisconnectKeepsMessage`).
- OpenCode is not installed: no tab is created, the message says so, and `refresh` adds no `.opencode` folder (Task 4 and Task 5).

---

### Task 1: The store, API and MCP tools know OpenCode

**Náročnosť:** bežná — viac balíkov, ale podľa vzoru pre Codex

**Files:**
- Modify: `db/comms.go`, `db/schema.go`, `api/routes_comms.go`, `mcp/comms.go`, `mcp/runtime.go`, `cmd/stratus/mcp_runtime.go`
- Test: `db/comms_test.go`, `db/removed_tables_test.go`, `db/real_copies_test.go`, `api/routes_comms_test.go`, `mcp/runtime_test.go`, `mcp/comms_test.go`

**Interfaces:**
- Produces: `db.OpenCodeKeyPrefix = "opencode:"`; runtime `opencode` in `NormalizeRuntime`, `RuntimeForKey`, handles `opencode-xxxx`; `stratus mcp-serve --runtime opencode`; `opencodeSession(id string) (string, error)` in `mcp`.

- [ ] **Step 1: Write the failing tests.**
  - `TestUpsertPeer_InfersRuntimeFromKey`: add `opencode:ses_a` → `opencode`, handle prefix `opencode-`.
  - `TestMigrate_KeepsOpenCodePeers` replaces `TestMigrate_DeletesOpenCodePeers`: after a second `Open` both peers are there. Drop the `opencode:%` predicate in `real_copies_test.go`.
  - `TestRegisterPeer_OpenCode`: `POST /api/peers` with runtime `opencode` → 200; an unknown runtime → 400 `runtime must be claude-code, codex or opencode`.
  - `TestOpenCodeSession`: `ses_a` and `opencode:ses_a` → `opencode:ses_a`; empty and `${x}` → error.
  - `TestRegisterToolsForRuntime_OpenCode`: comms tools only, instructions equal `commsInstructions`.
- [ ] **Step 2: Run** `go test ./db ./api ./mcp ./cmd/stratus -run 'OpenCode|InfersRuntime|Migrate|RegisterPeer|RegisterTools'`. Expected: FAIL.
- [ ] **Step 3: Implement.** Remove the `DELETE FROM peers WHERE session_key LIKE 'opencode:%'` statement and its comment from `db/schema.go` (it runs at every start). Name OpenCode in `commsInstructions`, the `message_send` description, the recipient hint and `--runtime` parsing.
- [ ] **Step 4: Run** the same command, then `go test ./db ./mcp`. Expected: PASS, including the 3 800-unit budget test.
- [ ] **Step 5: Commit** `feat(comms): accept OpenCode sessions as peers`.

### Task 2: Waking wait with the limit of five

**Náročnosť:** náročná — súbežné čakania, presný limit a nestratené správy

**Files:**
- Create: `api/comms_wake.go`, `api/comms_wake_test.go`
- Modify: `api/routes_comms.go`, `api/server.go`, `api/routes_sessions.go` (the handler of `POST /api/claude-sessions/events`), `hooks/agent_activity.go`
- Test: also `hooks/agent_activity_test.go`

**Interfaces:**
- Produces:
  - `POST /api/peers/{key}/inbox/wait?wake=1&timeout_s=N` → `{"messages":[…],"timed_out":bool,"stopped":bool,"text":string}`. `text` is `hooks.FormatInbox` of the messages, `""` without any. `stopped` means: do not poll again (superseded, cancelled, or the peer has ended). Without `wake=1` the route answers as today.
  - `POST /api/peers` accepts `"user_prompt": true` and answers with an added `"intro"` (`hooks.CommsIntro` with the id without its runtime prefix).
  - `GET /api/peers` adds `"auto_paused": bool`; WebSocket event `comms_paused` with `{"paused":bool}` on each change.
  - `POST /api/messages` adds `"note": "automatic delivery is paused after 5 messages without the user; the message waits until the user writes in a session"` while paused.
  - claude-sessions event `prompt` carries `"automatic": true` when the prompt, trimmed, starts with `<task-notification>`.
  - `func (s *Server) noteUserPrompt()` resets the limit.

- [ ] **Step 1: Write the failing tests** in `api/comms_wake_test.go`:
  - `TestWakeWait_DeliversWithText`: a message sent during the wait is returned, `text` contains the sender's handle and `  | `.
  - `TestWakeWait_NewerWaitSupersedes`: the first wait returns `stopped: true` without messages; the second gets the one message.
  - `TestWakeWait_HookClaimCancels`: `inbox/claim?register=1` for the key ends its wait with `stopped: true`.
  - `TestWakeWait_EndedPeerStops`: an ended peer → `stopped: true`, its message stays undelivered.
  - `TestWakeWait_DisconnectKeepsMessage`: cancel the request, then send; a later claim returns the message.
  - `TestWakeWait_PausesAfterFive`: five deliveries alternate between two sessions; the sixth wait times out, `auto_paused` is true, the send has the note, the message is still in the inbox.
  - `TestWakeWait_ConcurrentWaitsKeepLimit`: eight sessions wait, eight messages at once → exactly five delivered.
  - `TestWakeWait_UserPromptResets`: after the pause, a `prompt` event without `automatic` delivers the waiting message to the running wait; one with `automatic: true` does not. `user_prompt: true` resets too.
  - `TestWakeWait_DashboardMessageAlwaysWakes`: while paused, a message from `user` is delivered and resets the limit.
  - In `hooks`: `TestSessionEvent_AutomaticPrompt` for `<task-notification>\n…` (true) and `fix it` (absent).
- [ ] **Step 2: Run** `go test ./api ./hooks -run 'WakeWait|AutomaticPrompt'`. Expected: FAIL.
- [ ] **Step 3: Implement** `wakeControl` in `api/comms_wake.go` with `const autoWakeLimit = 5`, a waiter per key and the counter. Check the limit, claim and count under one mutex, so concurrent waits cannot exceed it. While paused, claim with `InboxFilter{From: db.UserKey}` only. A delivery counts once, whatever number of messages it carries; one that contains a message of the user resets instead. A cancelled request context must not count.
- [ ] **Step 4: Run** `go test -race ./api -run 'WakeWait|Peer|Message|Inbox'` and `go test ./hooks`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(comms): waking inbox wait with a limit of five`.

### Task 3: An idle Claude Code session waits for messages

**Náročnosť:** náročná — hook beží dlho na pozadí a nesmie zdržať `claude -p` ani ostať visieť

**Files:**
- Create: `hooks/wait_message.go`, `hooks/wait_message_test.go`
- Modify: `cmd/stratus/main.go` (`hookHandlers`), `cmd/stratus/mods/stratus/hooks/hooks.json`, `.claude/skills/stratus/hooks/hooks.json`
- Test: `cmd/stratus/assets_test.go` (hook name list), `cmd/stratus/writehooks_test.go`

**Interfaces:**
- Consumes: the `wake=1` wait of Task 2.
- Produces: `hooks.WaitMessage(event HookEvent) Decision`; a second entry of the `Stop` group: `{"type":"command","command":"stratus hook wait_message","asyncRewake":true,"timeout":86400}`.

- [ ] **Step 1: Write the failing tests** against an `httptest` server, with the entrypoint, retry pause and parent check injected into an internal `waitMessage`:
  - `TestWaitMessage_HeadlessReturnsAtOnce`: entrypoint `sdk-cli` and `""` → allow, no request.
  - `TestWaitMessage_SubagentReturnsAtOnce`: `AgentID` set → allow, no request.
  - `TestWaitMessage_MessageWakes`: → `Continue: false`, `Reason` equals `FormatInbox` of the message.
  - `TestWaitMessage_PollsAgainAfterTimeout` and `TestWaitMessage_StoppedEnds` (allow).
  - `TestWaitMessage_RetriesUntilServerIsBack`: two refused connections, then a message → wakes.
  - `TestWaitMessage_UnknownPeerEnds`: 404 → allow. `TestWaitMessage_ParentGoneEnds`: the parent id changed → allow.
  - `TestPluginHooks_WaitMessageIsAsyncRewake`: the entry has `asyncRewake` true and timeout 86400, and `stop` stays synchronous.
- [ ] **Step 2: Run** `go test ./hooks ./cmd/stratus -run 'WaitMessage|PluginHooks'`. Expected: FAIL.
- [ ] **Step 3: Implement.** Poll with `timeout_s=600` and an HTTP limit of 620 s; pause 5 s after a failed request and check `os.Getppid()` before each one.
- [ ] **Step 4: Run** `go test ./hooks ./cmd/stratus`. Expected: PASS.
- [ ] **Step 5: Measure** with the built binary first on `PATH`, in a scratch project with the plugin and a running server: `claude -p --model haiku "Reply OK"` returns within 2 s of the same run without the new entry. Record both times in the report.
- [ ] **Step 6: Commit** `feat(hooks): wake an idle Claude Code session on a message`.

### Task 4: The OpenCode plugin and its installation

**Náročnosť:** náročná — nové rozhranie OpenCode 2 a životný cyklus čakaní

**Files:**
- Create: `cmd/stratus/opencode-assets/stratus/index.ts`, `.opencode/plugins/stratus/index.ts` (the same file), `tests/opencode/plugin.test.mjs`, `cmd/stratus/opencode_plugin.go`, `cmd/stratus/opencode_plugin_test.go`, `api/opencode.go`
- Modify: `cmd/stratus/main.go` (embed, init, refresh), `cmd/stratus/prune.go`, `cmd/stratus/opencode_cleanup.go`
- Test: also `cmd/stratus/opencode_cleanup_test.go`, `cmd/stratus/prune_test.go`

**Interfaces:**
- Consumes: Task 1 (`mcp-serve --runtime opencode`), Task 2 (wait, `user_prompt`, `intro`).
- Produces: `api.FindOpenCode() (string, error)` (PATH, then `~/.opencode/bin/opencode`, then `~/.local/bin/opencode`); `installOpenCodePlugin(root string, stored, hashes map[string]string) (skipped []string, err error)`; asset root `opencode-assets` → `.opencode/plugins`.

Plugin behaviour (default export `{ id: "stratus", setup }`, only `node:` imports, erasable types):
- Find the nearest folder from `ctx.location.directory` up with a `.stratus.json`; none → do nothing. Base URL `http://127.0.0.1:<port>`, default port 41777.
- `ctx.mcp.transform` sets server `stratus`: type `local`, command `stratus mcp-serve --runtime opencode`, environment `STRATUS_PORT`.
- Hook `prompt`: skip a session with a parent; register the peer with `user_prompt: true` (limit 700 ms, failures ignored), keep `intro`, start the session's waiter if none runs.
- Hook `context`: push `intro` to `event.system` for a registered session.
- Waiter: poll with `timeout_s=50`; `text` → `ctx.session.synthetic({ sessionID, text })`, three tries; `stopped` → end; a failed request → 5 s pause and again.
- `setup` restarts waiters for active `opencode` peers of the project whose session exists and has this `location.directory`. Cleanup aborts every request.

- [ ] **Step 1: Write the failing plugin tests** (`node --test`, fake `ctx`, a local HTTP server as Stratus): `registers once and adds the intro`, `skips subagent sessions`, `delivers a message with synthetic`, `stops when told`, `reconnects after a failed poll`, `resumes waiters of this location only`, `does nothing without .stratus.json`, `cleanup aborts the poll`. The retry pause comes from `ctx.options.retryMs`, default 5000.
- [ ] **Step 2: Write the failing Go tests:** `TestOpenCodePlugin_NodeTests` runs `node --test tests/opencode/plugin.test.mjs` (skips when `node` is missing or older than 23.6); `TestInstallOpenCodePlugin_NotInstalledWritesNothing`; `TestInstallOpenCodePlugin_KeepsCustomized`; `TestRefresh_UpdatesInstalledPlugin`; `TestOpenCodePlugin_RepoCopyMatches`; `TestFindOpenCode_FallsBackToHome`; `TestCheckTarget_RejectsOpenCode` now expects `OpenCode needs no target; stratus init and stratus refresh install its plugin when OpenCode is on this machine`.
- [ ] **Step 3: Run** `go test ./cmd/stratus ./api -run 'OpenCode|CheckTarget|Refresh_Updates'`. Expected: FAIL.
- [ ] **Step 4: Implement.** Install when `FindOpenCode` succeeds or the plugin file is already there. Pruning of the old `.opencode/plugin/` files and old `opencode.json` entries stays.
- [ ] **Step 5: Run** `go test ./cmd/stratus ./api`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(opencode): ship a comms plugin for OpenCode 2`.

### Task 5: OpenCode terminal in the API

**Náročnosť:** bežná — nový druh terminálu podľa existujúcich

**Files:**
- Modify: `terminal/meta.go`, `api/routes_terminals.go`, `api/server.go`
- Test: `api/routes_terminals_test.go`

**Interfaces:**
- Consumes: `api.FindOpenCode`, `db.OpenCodeKeyPrefix`.
- Produces: `terminal.KindOpenCode = "opencode"`; `POST /api/terminals` with `{"kind":"opencode"}` → 201; `openCodeSessionID(terminalID string) string`: `opencode-1798625521004-a1b2` → `ses_stratus1798625521004a1b2`.

- [ ] **Step 1: Write the failing tests:**
  - `TestCreateTerminal_OpenCode`: label `OpenCode` (second one `OpenCode 2`), command `[<bin> --session <id>]`, and the peer `opencode:<id>` is active with this project root.
  - `TestCreateTerminal_OpenCodeNotFound`: 500 `opencode not found: install OpenCode or put it on PATH`, nothing created, no peer.
  - `TestCreateTerminal_OpenCodeWithoutPlugin`: 201 with the warning `Správy medzi reláciami nebudú fungovať: v projekte chýba plugin pre OpenCode. Spusti stratus refresh.`
  - `TestOnTerminalExit_EndsOpenCodePeer`: `onTerminalExit` ends that peer only; a shell's exit ends none.
  - An unknown kind → 400 `kind must be lead, shell or opencode`.
- [ ] **Step 2: Run** `go test ./api -run 'CreateTerminal|TerminalExit'`. Expected: FAIL.
- [ ] **Step 3: Implement.** Register the peer only after `CreateWith` succeeded; a failed registration is logged and becomes a warning, the tab stays.
- [ ] **Step 4: Run** `go test ./api ./terminal`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(terminal): start OpenCode in a tab`.

### Task 6: The tab and the pause in the dashboard

**Náročnosť:** jednoduchá — tlačidlo, typy a jedno upozornenie podľa existujúcich vzorov

**Files:**
- Modify: `frontend/src/lib/terminals.ts`, `frontend/src/lib/types.ts`, `frontend/src/lib/comms.ts`, `frontend/src/lib/api.ts`, `frontend/src/components/TerminalTabs.svelte`, `frontend/src/components/CommsPeers.svelte`, `frontend/src/components/CommsFeed.svelte`, `frontend/src/routes/Team.svelte`
- Test: `TerminalTabs.test.ts`, `Team.test.ts`, `comms.test.ts`

**Interfaces:**
- Consumes: `kind: "opencode"` (Task 5); `auto_paused` and `comms_paused` (Task 2).

- [ ] **Step 1: Write the failing tests:** the „+“ menu has a block `OpenCode` with the line `tvoje modely a nastavenia z OpenCode` that calls `createTerminal('opencode')`; `toOptions([])` equals `['claude-code', 'codex', 'opencode', '*']`; Tím shows `Automatické správy sú pozastavené: agenti si vymenili 5 správ bez teba. Napíš do ktorejkoľvek relácie a budú pokračovať.` with `auto_paused` true, and `comms_paused` toggles it.
- [ ] **Step 2: Run** `cd frontend && npx vitest run src/components/TerminalTabs.test.ts src/routes/Team.test.ts src/lib/comms.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement**, with an `rt-opencode` color beside the two others.
- [ ] **Step 4: Run** `cd frontend && npx vitest run` and `npm run check`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(ui): OpenCode tab and the paused-messages notice`.

### Task 7: End-to-end check with the real OpenCode, and the docs

**Náročnosť:** bežná — izolovaný beh s falošným modelom, text dokumentácie

**Files:**
- Create: `cmd/stratus/opencode_e2e_test.go`
- Modify: `docs/architecture.md`, `README.md`, `CLAUDE.md`

- [ ] **Step 1: Write `TestOpenCodeE2E_MessageWakesIdleSession`**, skipped unless `STRATUS_OPENCODE_E2E=1` and OpenCode is found. It builds the binary, starts `stratus serve` in a temporary project, a fake OpenAI-compatible model (`httptest`, streamed `OK`, records requests) and `opencode serve` with `HOME` and all `XDG_*` folders temporary and only the fake provider configured. It must never read the user's configuration or call a real model. Then:
  - `opencode run --session <id> hello` → the peer is active, the model's system text has the intro;
  - a message from a registered Claude peer, with no further prompt → the model gets it within 10 s, quoted with `  | `;
  - the MCP server `stratus` is connected;
  - after `POST …/end` another message does not reach the model for 3 s.
- [ ] **Step 2: Run** `STRATUS_OPENCODE_E2E=1 go test ./cmd/stratus -run OpenCodeE2E -v -timeout 90s`. Expected: PASS. A failure is a defect of an earlier task: fix it there with its own test.
- [ ] **Step 3: Update the docs.** Architecture: the runtime, the waking wait, the limit, the plugin, the hook table row of `wait_message`, the terminal kind. CLAUDE.md, Decisions: OpenCode takes part in messages only; a waiting hook must not run in `claude -p`; name `.opencode/plugins/stratus/index.ts` among the tracked copies.
- [ ] **Step 4: Run**, side by side, `go test ./...`, `go vet ./...` and `cd frontend && npx vitest run`. Expected: PASS.
- [ ] **Step 5: Commit** `test(opencode): end-to-end wake check; docs`.
