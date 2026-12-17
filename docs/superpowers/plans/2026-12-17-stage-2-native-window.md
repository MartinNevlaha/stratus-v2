# Stage 2 — Native Window (stratus-app) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship `stratus-app`, a Linux desktop window over all Stratus projects (project panel with live state, tray, notifications, app-started detached servers, update with server restart, working dictation), plus terminal tabs with a Vedenie launcher and a permission-mode switch in the dashboard.

**Architecture:** The `stratus` server gains per-session state fed by hooks, terminal kinds (a lead Claude session with Remote Control, or a plain shell) with list/create/close APIs, health identity and a restart endpoint. The dashboard gets terminal tabs, a mode switch that sends Shift+Tab only on click, WAV dictation and a small postMessage bridge to the app. `stratus-app` is a separate Go module (Wails v3.1.0, GTK4 + WebKitGTK 6.0): it serves its own Svelte shell from a loopback HTTP server with a per-run token, shows each project's dashboard in an iframe, starts servers detached, polls them, and owns the window, tray, notifications, folder picker and clipboard.

**Tech Stack:** Go 1.25 (root module), Go 1.26 + Wails v3.1.0 (`cmd/stratus-app` module), SQLite, Svelte 5 + TypeScript + Vite + Vitest (jsdom for components), xterm.js, GTK4 + WebKitGTK 6.0, freedesktop notifications over D-Bus.

**Spec:** `docs/superpowers/specs/2026-12-16-native-app-design.md` — §6.2, §6.3, §6.11 (stage 2), §6.12 (stage 2), §6.15, §6.16 points 4 and 11, §7, §8. Conventions as in `docs/superpowers/plans/2026-12-16-stage-1-cleanup-stability.md`. The approved UI mockup is private; its copy and colors are reproduced in this plan.

## Global Constraints

- `stratus` stays one pure-Go binary without cgo. The window is the separate binary `stratus-app` in `cmd/stratus-app`, its own Go module `github.com/MartinNevlaha/stratus-v2/cmd/stratus-app` with `go 1.26.0` and `github.com/wailsapp/wails/v3 v3.1.0`, Linux only (GTK4 + WebKitGTK 6.0, Wails' default `!gtk3` build). It never imports the root module: it talks to servers over HTTP and runs the `stratus` CLI. Root `go test ./...` stays green and never builds it.
- Loopback only (v0.25.1): servers listen on 127.0.0.1; the app's shell server listens on `127.0.0.1:0` and its API requires the per-run token. Dashboards load as `http://127.0.0.1:<port>/`.
- Holder protocol v1 (`terminal/protocol.go`) is frozen: no new frames or payload changes; a new server attaches to holders started by v0.26.0. The dashboard↔server WebSocket messages may grow.
- Servers the app starts run detached (`Setsid`): closing or quitting the app never stops a server, a terminal or a Claude session.
- Stratus never writes into a terminal on its own: the mode switch sends only the Shift+Tab presses (`\x1b[Z`) for the mode the user just clicked, and only while the session has no open question or permission prompt.
- Vedenie launch (§6.3, §6.7): `claude --model fable --effort high --permission-mode <mode> --allow-dangerously-skip-permissions --remote-control "<label> · <project>" --name "<label> · <project>"`.
- Remote Control (§6.3, §6.16 point 11): a lead terminal never gets `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `CLAUDE_CODE_DISABLE_FEATURE_FLAGS`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, `CLAUDECODE`, or `ANTHROPIC_BASE_URL` unless its host is `api.anthropic.com`. The pre-start check warns about each, including `env` keys in `~/.claude/settings.json`, `<project>/.claude/settings.json` and `<project>/.claude/settings.local.json`.
- Permission modes offered (§6.15): `default`, `acceptEdits`, `plan`, `auto`, `bypassPermissions`, labeled `predvolený`, `prijímať úpravy`, `plán`, `auto`, `bez povolení`; bypass is red. Shift+Tab cycle (verified below): `default → acceptEdits → plan → bypassPermissions → auto → default`; the TUI calls `default` "manual", so `manual` means `default`.
- Notifications (§6.2, §6.16 point 4): a session entering waiting (Notification `permission_prompt`, `idle_prompt`, `elicitation_dialog`, `elicitation_url_dialog`, `agent_needs_input`, or AskUserQuestion) and a StopFailure notify once per transition; clicking opens the window on that project and terminal.
- Look: today's dashboard — `#0d1117` page, `#161b22` panels, `#21262d` selected, `#30363d` borders, `#c9d1d9` text, `#e6edf3` strong text, `#8b949e` muted, `#58a6ff` accent, `#9e6a03` waiting badge, `#3fb950` running, `#d29922` waiting dot, `#f85149` error, `#b62324` bypass badge. UI copy is Slovak exactly as written in this plan; code, comments, commits and API errors are English unless the plan gives Slovak text.
- TDD per `.claude/rules/tdd-requirements.md`: failing test first; Go names `Test<Function>_<Scenario>`, TS `describe(...)` / `it('should …')`. Errors wrapped with context (`.claude/rules/error-handling.md`). Hooks fail open.
- Tests never run `stratus refresh`, `stratus init` or `stratus serve` against this repository or a real project, never use the real `~/.stratus`, and never open the user's microphone: inject fakes, use `t.TempDir()` and a temp `HOME`.
- Never commit `cmd/stratus/static/` (only `make release` does); `npm run build` and `make install` rewrite it, so run `git checkout -- cmd/stratus/static` before committing. `cmd/stratus-app/internal/shell/dist/` is git-ignored except its `.gitignore`.
- Commits end with the session's attribution trailers. No pushes.

## Review Focus

1. **Paste and copy in the app window's terminal.** WebKitGTK denies `navigator.clipboard.readText()` (Wails grants only media requests). A person expects Ctrl+Shift+V, Shift+Insert and the Copy buttons to work in the window as in a browser. Pinned in Task 8 (`readClipboard` falls back to the app) and Task 13 (`/api/clipboard`).
2. **One terminal open in two places** (a browser tab and the app window). Attach keeps a single subscriber, so the older view froze silently. Expected: it says "Tento terminál je otvorený v inom okne." and offers "Zobraziť tu". Pinned in Task 3 (`AttachNotify`, WS `taken`) and Task 6 (overlay).
3. **App launched from the desktop menu**, whose PATH lacks `~/go/bin` and `~/.local/bin`. Expected: servers start, Vedenie finds `claude`, hooks find `stratus`. Pinned in Task 4 (`findClaude` falls back to `~/.local/bin/claude`) and Task 11 (`ServerEnv` puts the tool directories on PATH; `FindStratus` falls back to `~/go/bin/stratus`).
4. **Ports that move or collide.** A server whose port is taken picks port+1…+10 and rewrites `.stratus.json`; another project's server may answer on the configured port. Expected: the window shows the project's own dashboard and never starts a second server for it. Pinned in Task 11 (identity via `project_root`, port cache keyed by `.stratus.json` mtime, legacy servers accepted, one start per root at a time).
5. **Sessions that end without SessionEnd** (terminal closed, `claude` killed, holder exiting while the server is down). Expected: no stuck "čaká" badge, tab dot or repeated notification. Pinned in Task 1 (`DeleteSessionsNotInTerminals`, 24 h expiry for unbound rows) and Task 4 (exit callback ends a terminal's sessions; startup prune).

## Facts verified before planning (2026-12-17)

- WebKitGTK 2.52 here: `MediaRecorder.isTypeSupported` is true only for `video/mp4`, and `new MediaRecorder(audioStream)` throws `NotSupportedError`. `getUserMedia` exists in a top-level loopback page and in a cross-port loopback iframe (both are secure contexts). Today's `SttButton` therefore fails in the window, so Task 9 records WAV through Web Audio.
- Claude Code 2.1.351 started with `--permission-mode default --allow-dangerously-skip-permissions` showed, pressing Shift+Tab from start: `⏸ manual mode on` → `⏵⏵ accept edits on` → `⏸ plan mode on` → `⏵⏵ bypass permissions on` → `⏵⏵ auto mode on` → `⏸ manual mode on`.
- Wails v3.1.0: `app.Clipboard.Text()` / `SetText()` run on the GTK main thread (safe from HTTP handlers); `NotificationResponse` has `ID`; `LinuxOptions.DisableQuitOnLastWindowClosed`; `WebviewWindowOptions{Name, Title, Width, Height, MinWidth, MinHeight, URL, Hidden}`.
- Hook payloads: `permission_mode` arrives on UserPromptSubmit, PreToolUse, PostToolUse and PermissionRequest (not on every event); StopFailure carries `error`; no payload carries the session name.
- The repo's `.claude/skills/stratus/hooks/hooks.json` is an older generated copy; only `cmd/stratus/mods/stratus/hooks/hooks.json` is edited.
- A WebSocket `create` with a different id on one connection closes the previous session server-side (`terminal/ws_terminal.go`), so the dashboard uses one WebSocket per terminal.

## Rulings (decided here; reviewers check against them)

- R1 Embedding (§7): the app serves its own shell page from `127.0.0.1:<random>` and shows each dashboard in an iframe; Wails provides only the window, tray, notifications, single instance, folder dialog and clipboard. Testable with `httptest`, no bindings generator; the iframes are secure contexts (verified).
- R2 "Minutý limit" (§6.16 point 4) = StopFailure `rate_limit`. The undocumented `quota_auto_resume_*` Notification types are not used.
- R3 Stage 2 notifies waiting sessions and StopFailure. Plan approval, push/merge permission cards and Realizácia end come with stages 3–4 (their data does not exist yet); a push permission prompt is still a `permission_prompt` and notifies.
- R4 `idle_prompt` counts as waiting (§6.2 lists it): a finished session shows "čaká" once Claude Code sends its idle notification, and the mode switch stays unlocked for it.
- R5 §6.7 "projekty, servery a aktualizácia" live in the app's project panel and update banner, not in each dashboard's Nastavenia tab.
- R6 Packaging (§7) is `make install-app` with a menu entry and optional autostart; deb/AppImage are deferred.
- R7 Hard rules in every mode (§6.15, last bullet) are stage 4, so the bypass description does not claim them.
- R8 Servers from v0.26.0 (no `project_root`/`version` in health, no restart endpoint) count as the project's own and show as outdated; the app tells the user to restart them with the dashboard's Update button.
- R9 The tab shows Stratus's label ("Vedenie", "Vedenie 2", "Terminál"); `--name` and the Remote Control name are `<label> · <project>`. Claude's own session title is not available to hooks.

## File map

| Area | Files |
|---|---|
| Session state | `db/schema.go`, `db/claude_sessions.go`, `api/routes_sessions.go`, `hooks/agent_activity.go`, `hooks/handler.go`, `cmd/stratus/mods/stratus/hooks/hooks.json` |
| Terminals | `terminal/host.go`, `terminal/pty.go`, `terminal/meta.go`, `terminal/remote.go`, `terminal/ws_terminal.go`, `cmd/stratus/main.go`, `api/routes_terminals.go`, `api/server.go` |
| Server lifecycle | `api/routes_dashboard.go` (health), `api/routes_system.go` (restart) |
| Dashboard | `frontend/src/lib/{terminals.ts,terminalFocus.svelte.ts,embed.ts,wav.ts,api.ts}`, `frontend/src/components/{TerminalTabs,ModeMenu,Terminal,SttButton}.svelte`, `frontend/src/App.svelte` |
| App (Go) | `cmd/stratus-app/{go.mod,main.go}`, `cmd/stratus-app/internal/{projects,servers,watch,shell,icon,tray,desktop}/` |
| App (UI) | `frontend/app.html`, `frontend/vite.app.config.ts`, `frontend/src/app/*`, `frontend/package.json` |
| Build, docs | `Makefile`, `.gitignore`, `README.md` |

Order: tasks run 1→16. Tasks 10–13 depend only on the HTTP shapes of Tasks 1, 4 and 5.

---

### Task 1: Per-session state store and `/api/claude-sessions`

**Files:**
- Modify: `db/schema.go` (append to the `schema` const)
- Create: `db/claude_sessions.go`, `db/claude_sessions_test.go`
- Create: `api/routes_sessions.go`, `api/routes_sessions_test.go`
- Modify: `api/server.go` (routes next to `POST /api/workflow-agents/events`)

**Interfaces:**
- Produces (package `db`):
```go
const (
	SessionEventStart       = "session_start"
	SessionEventPrompt      = "prompt"
	SessionEventTool        = "tool"
	SessionEventSubagent    = "subagent_start"
	SessionEventWaiting     = "waiting"
	SessionEventStop        = "stop"
	SessionEventStopFailure = "stop_failure"
	SessionEventEnd         = "session_end"
)
type ClaudeSession struct {
	SessionID      string `json:"session_id"`
	TerminalID     string `json:"terminal_id"`
	State          string `json:"state"` // working | waiting | idle | failed; "ended" only in returned/broadcast copies
	WaitingType    string `json:"waiting_type"`
	Message        string `json:"message"`
	Error          string `json:"error"`
	PermissionMode string `json:"permission_mode"`
	StartedAt      string `json:"started_at"`
	UpdatedAt      string `json:"updated_at"`
	TerminalLabel  string `json:"terminal_label,omitempty"` // filled by the API (Task 4), never stored
}
type SessionEvent struct{ Event, SessionID, TerminalID, PermissionMode, WaitingType, Message, Error string }
func ValidSessionEvent(event string) bool
func (d *DB) ApplySessionEvent(ev SessionEvent, now time.Time) (ClaudeSession, bool, error) // bool: something stored changed
func (d *DB) ListClaudeSessions(since time.Time) ([]ClaudeSession, error) // terminal_id != '' OR updated_at >= since, by started_at
func (d *DB) EndTerminalSessions(terminalID string) ([]ClaudeSession, error) // deletes; returns them with State "ended"
func (d *DB) DeleteSessionsNotInTerminals(live []string) (int, error)       // deletes rows bound to a terminal not in live
```
- Produces (HTTP): `POST /api/claude-sessions/events` body `{"event","session_id","terminal_id","permission_mode","waiting_type","message","error"}` → 200 `{"changed":bool}`; when changed, WS broadcast `session_state` with the returned `ClaudeSession`. `GET /api/claude-sessions` → `{"sessions":[ClaudeSession]}` with `since = now − 24h`.

Transitions:

| event | row | state | waiting_type, message | error |
|---|---|---|---|---|
| `session_start` | insert if missing (idle); an existing row keeps its state | — | — | — |
| `prompt`, `tool`, `subagent_start` | upsert | working | cleared | cleared |
| `waiting` | upsert | waiting | from the event | cleared |
| `stop` | upsert | idle | cleared | cleared |
| `stop_failure` | upsert | failed | cleared | from the event |
| `session_end` | delete (returns State "ended") | — | — | — |

Every event overwrites `terminal_id` and `permission_mode` only when they are non-empty in the event. `started_at` is set on insert; `updated_at` changes only when another column changed. `message` is cut to 500 runes. No explicit transaction: in WAL mode a read-then-write transaction that has to upgrade its lock fails with `SQLITE_BUSY_SNAPSHOT` (517) under concurrent hooks, as the comms tables learned. Read the row, compute, then run one `INSERT … ON CONFLICT(session_id) DO UPDATE` or one `DELETE`; two racing events can at worst cause one extra broadcast.

- [ ] **Step 1: Write the failing DB tests** (`db/claude_sessions_test.go`, using `openTestDB(t)`)

```go
func TestApplySessionEvent_PromptMarksWorking(t *testing.T)            // {prompt,s1} → State "working", changed true
func TestApplySessionEvent_WaitingKeepsTypeAndMessage(t *testing.T)    // WaitingType "permission_prompt", Message "Claude needs your permission to use Bash" stored as given
func TestApplySessionEvent_RepeatedWaitingReportsNoChange(t *testing.T) // same waiting twice → second changed false, UpdatedAt unchanged
func TestApplySessionEvent_StopFailureStoresError(t *testing.T)        // Error "rate_limit" → State "failed", Error "rate_limit"
func TestApplySessionEvent_ToolClearsWaiting(t *testing.T)             // waiting then tool → "working", WaitingType "", Message ""
func TestApplySessionEvent_ModeAndTerminalOnlyWhenPresent(t *testing.T) // start {PermissionMode "plan", TerminalID "lead-1"}; prompt with both empty → "plan","lead-1"; prompt {PermissionMode "auto"} → "auto"
func TestApplySessionEvent_SessionStartKeepsExistingState(t *testing.T) // waiting, then session_start → still "waiting", changed false
func TestApplySessionEvent_SessionEndDeletes(t *testing.T)             // changed true, returned State "ended", ListClaudeSessions empty
func TestListClaudeSessions_ExpiresOnlyUnboundRows(t *testing.T)       // s1 on "t1" and unbound s2 updated 30h ago, unbound s3 now → since now-24h gives s1, s3
func TestEndTerminalSessions_OnlyThatTerminal(t *testing.T)
func TestDeleteSessionsNotInTerminals_KeepsLiveAndUnbound(t *testing.T) // rows on t1, t2, unbound; live ["t1"] → 1 deleted
```

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./db/ -run 'SessionEvent|ClaudeSessions|TerminalSessions|NotInTerminals' -v`
Expected: FAIL (undefined: `SessionEvent`, `ApplySessionEvent`, …)

- [ ] **Step 3: Add the table and the functions**

DDL appended to `schema`:
```sql
CREATE TABLE IF NOT EXISTS claude_sessions (
    session_id      TEXT PRIMARY KEY,
    terminal_id     TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL DEFAULT 'idle',
    waiting_type    TEXT NOT NULL DEFAULT '',
    message         TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    permission_mode TEXT NOT NULL DEFAULT '',
    started_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_claude_sessions_terminal ON claude_sessions(terminal_id);
```
Timestamps are `now.UTC().Format(time.RFC3339Nano)`.

- [ ] **Step 4: Run the DB tests** — `go test ./db/ -v -run 'SessionEvent|ClaudeSessions|TerminalSessions|NotInTerminals'` → PASS

- [ ] **Step 5: Write the failing API tests** (`api/routes_sessions_test.go`; server `&Server{db: setupTestDB(t), hub: NewHub()}`, broadcasts via `listenHub(s.hub)`)

```go
func TestHandleSessionEvent_RejectsUnknownEvent(t *testing.T)    // {"event":"bogus","session_id":"s1"} → 400
func TestHandleSessionEvent_RequiresSessionID(t *testing.T)      // {"event":"prompt"} → 400
func TestHandleSessionEvent_BroadcastsOnlyOnChange(t *testing.T) // two identical waiting posts → exactly one "session_state" message, its data session_id "s1", state "waiting"; second response {"changed":false}
func TestHandleListClaudeSessions_ReturnsStoredSessions(t *testing.T)  // after a prompt event → 1 session, state "working"
```

- [ ] **Step 6: Run them to see them fail** — `go test ./api/ -run 'SessionEvent|ListSessions' -v` → FAIL

- [ ] **Step 7: Implement `handleSessionEvent` and `handleListClaudeSessions`** in `api/routes_sessions.go`; register `POST /api/claude-sessions/events` and `GET /api/claude-sessions`. Body capped with `http.MaxBytesReader` at 64 KiB; `session_id` longer than 200 bytes → 400.

- [ ] **Step 8: Run** — `go test ./db/ ./api/` → PASS

- [ ] **Step 9: Commit** — `git add db/ api/ && git commit -m "feat(sessions): keep per-session state from hook events"`

---

### Task 2: Hooks feed the session state

**Files:**
- Modify: `hooks/handler.go` (HookEvent: `PermissionMode string \`json:"permission_mode,omitempty"\``, `Error string \`json:"error,omitempty"\``)
- Modify: `hooks/agent_activity.go`, `hooks/agent_activity_test.go`
- Modify: `cmd/stratus/mods/stratus/hooks/hooks.json`, `cmd/stratus/writehooks_test.go`

**Interfaces:**
- Consumes: `POST /api/claude-sessions/events` and the event names from Task 1.
- Produces: `func sessionEvent(event HookEvent, terminalID string) (map[string]any, bool)`.

Mapping (hook event → `event`): SessionStart → `session_start`; UserPromptSubmit → `prompt`; PreToolUse with tool `AskUserQuestion` → `waiting`, `waiting_type` `ask_user_question`, `message` = first question text (the extraction `waitingEvent` already does); PostToolUse and PostToolUseFailure → `tool` (a tool call that ran after an approved permission prompt ends the wait even when it fails, e.g. a Bash command exiting non-zero; PostToolUseFailure's free-text `error` is not forwarded); Notification with `notificationMeansWaiting(type)` → `waiting`, `waiting_type` = the notification type or `notification` when empty, `message` = `message`; other Notification types → none; Stop → `stop`; StopFailure → `stop_failure` with `error`; SessionEnd → `session_end`; SubagentStart → `subagent_start`; SubagentStop and the rest → none. Every payload carries `session_id` (missing → none), `terminal_id` from env `STRATUS_TERMINAL_ID`, and `permission_mode` when present.

`AgentActivity` posts the workflow-agent event when `buildAgentEvent` yields one, as today, and then the session event to `/api/claude-sessions/events` when `sessionEvent` yields one, with the same 1 s client; it always allows.

hooks.json: add `{"matcher": "", "hooks": [{"type": "command", "command": "stratus hook agent_activity"}]}` to `UserPromptSubmit`, `Stop`, `SessionStart`, `SessionEnd` and new `StopFailure` and `PostToolUseFailure` keys, keeping every existing entry.

- [ ] **Step 1: Write the failing tests**

```go
func TestSessionEvent_MapsHookEvents(t *testing.T) // table over the mapping above, incl. Notification "auth_success" → ok false and SubagentStop → ok false
func TestSessionEvent_CarriesModeTerminalAndError(t *testing.T) // StopFailure {permission_mode "auto", error "rate_limit"}, terminalID "lead-1" → payload "error" "rate_limit", "permission_mode" "auto", "terminal_id" "lead-1"
func TestAgentActivity_PostsSessionEventWithTerminalID(t *testing.T) // httptest server; t.Setenv("STRATUS_PORT", port); t.Setenv("STRATUS_TERMINAL_ID", "lead-1"); UserPromptSubmit → one POST to /api/claude-sessions/events with "event":"prompt","terminal_id":"lead-1"; Decision.Continue true
// cmd/stratus/writehooks_test.go
func TestPluginHooks_FeedSessionState(t *testing.T) // UserPromptSubmit, Stop, StopFailure, SessionStart, SessionEnd, Notification, PostToolUse, PostToolUseFailure each have an entry running "stratus hook agent_activity"
```

- [ ] **Step 2: Run** — `go test ./hooks/ ./cmd/stratus/ -run 'SessionEvent|PostsSessionEvent|FeedSessionState' -v` → FAIL

- [ ] **Step 3: Implement** the fields, `sessionEvent`, the second post and the hooks.json entries.

- [ ] **Step 4: Run** — `go test ./hooks/ ./cmd/stratus/` → PASS (including `TestPluginHooks_MatchHandlers` and `TestPluginHooks_OmitAgentTeamsEvents`)

- [ ] **Step 5: Commit** — `git commit -am "feat(hooks): report session state, mode and StopFailure to the server"`

---

### Task 3: Terminal kinds, listing, closing and takeover (`terminal` package)

**Files:**
- Modify: `terminal/host.go` (`HostOptions.Command []string`)
- Modify: `terminal/pty.go`; Create: `terminal/meta.go`
- Modify: `terminal/remote.go` (`AttachNotify`)
- Modify: `terminal/ws_terminal.go` (`attach_only`, `taken`, `gone`)
- Modify: `terminal/pty_test.go` (TestMain and `newTestManager`); Create: `terminal/kinds_test.go`; Modify: `terminal/ws_terminal_test.go`
- Modify: `cmd/stratus/main.go` (`ptyHostOptions`); Create: `cmd/stratus/ptyhost_test.go`

**Interfaces:**
- Produces:
```go
const (
	KindLead  = "lead"
	KindShell = "shell"
	MsgTaken  = "taken" // WS: another client attached this terminal; data {"id"}
	MsgGone   = "gone"  // WS: attach_only create for an id that does not exist; data {"id"}
)
var ErrNotFound = errors.New("terminal not found")
type CreateOptions struct {
	Kind           string   // KindLead or KindShell; "" is KindShell
	Label          string   // "" is "Terminál"
	PermissionMode string   // launch mode of a lead
	Command        []string // nil runs the user's shell
	Unset          []string // variables the holder and its child do not get
}
type Info struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"`
	Label          string    `json:"label"`
	PermissionMode string    `json:"permission_mode"`
	CreatedAt      time.Time `json:"created_at"`
}
func (m *Manager) CreateWith(id string, opts CreateOptions) (*Session, error) // Create(id) == CreateWith(id, CreateOptions{})
func (m *Manager) List() []Info                // by CreatedAt, then ID
func (m *Manager) Close(id string) error       // ErrNotFound for an unknown id
func (m *Manager) OnExit(fn func(id string))   // fn runs once per holder that exits; never on Disconnect
func (s *Session) AttachNotify(sub func([]byte), replaced func()) (replay []byte, detach func()) // Attach(sub) == AttachNotify(sub, nil)
func holderEnv(base []string, id string, unset []string) []string // drops unset keys and any STRATUS_TERMINAL_ID, appends STRATUS_TERMINAL_ID=<id>
```
- `Manager.hostCmd` becomes `func(socket, id string, command []string) *exec.Cmd`; the default runs `<exe> pty-host --socket S --id I`, plus `--` and the command when one is given. `start` sets `cmd.Env = holderEnv(base, id, opts.Unset)` where `base` is `cmd.Env` if the hostCmd set one, else `os.Environ()`.
- Sidecar `holderFile(sock, ".json")`, mode 0600: `{"kind","label","permission_mode","created_at"}`, written before a new holder starts, removed when the holder exits (in the `add` end callback, only when `s.Exited()`, which is also where `OnExit` fires). `NewManager` reads it for reattached holders and deletes `.json` files whose socket is gone. A holder without a sidecar (started by v0.26.0) lists as `Kind "shell"`, `Label "Terminál"`, `CreatedAt` = socket file mtime.
- `RunHost`: a non-empty `Command` runs `exec.Command(Command[0], Command[1:]...)` instead of the shell, same env and PTY handling.
- `AttachNotify`: when it replaces a current subscriber, that subscriber's `replaced` runs once, in a new goroutine, after the locks are released.
- WS `create` data gains `attach_only` (bool). With it, an unknown id gets `{"type":"gone","data":{"id":…}}` and nothing is created; without it the old behavior stays. Each connection attaches with `AttachNotify` and its `replaced` sends `{"type":"taken","data":{"id":…}}` to that connection.
- `cmd/stratus`: `func ptyHostOptions(args []string) (terminal.HostOptions, error)` — flags `--socket`, `--id`; everything after `--` is `Command`. `cmdPtyHost` uses it.

- [ ] **Step 1: Update the test harness.** `TestMain` passes `Command: flags.Args()`; `newTestManager`'s hostCmd appends `"--"` and the command when non-empty. Existing tests still pass: `go test ./terminal/` → PASS.

- [ ] **Step 2: Write the failing tests** (`terminal/kinds_test.go`, `terminal/ws_terminal_test.go`, `cmd/stratus/ptyhost_test.go`)

```go
func TestCreateWith_RunsCommandInsteadOfShell(t *testing.T) // Command {"/bin/sh","-c","echo lead-ok; sleep 30"} → attached output contains "lead-ok"
func TestCreateWith_HolderEnvSetsTerminalIDAndDropsUnset(t *testing.T) // t.Setenv("ANTHROPIC_API_KEY","x"); sh -c 'echo "id=$STRATUS_TERMINAL_ID key=${ANTHROPIC_API_KEY:-none}"; sleep 30', Unset {"ANTHROPIC_API_KEY"} → output contains "id=<id> key=none"
func TestList_ReportsKindLabelModeInCreationOrder(t *testing.T) // lead {Label "Vedenie", PermissionMode "plan"} then Create(shell) → [0] Kind "lead", Label "Vedenie", PermissionMode "plan"; [1] Label "Terminál"
func TestNewManager_ReadsMetaOfReattachedHolders(t *testing.T)  // create lead, Disconnect, new manager on the same dir → List()[0].Kind "lead"
func TestNewManager_HolderWithoutMetaListsAsShell(t *testing.T) // delete the .json first → Kind "shell", Label "Terminál"
func TestClose_EndsHolderRemovesMetaAndCallsOnExit(t *testing.T) // OnExit gets the id once within 5 s; .json gone; Close("nope") → errors.Is(err, ErrNotFound)
func TestOnExit_NotCalledOnDisconnect(t *testing.T)
func TestAttachNotify_TellsReplacedSubscriber(t *testing.T) // AttachNotify(sub1, r1); AttachNotify(sub2, nil) → r1 called once; later output reaches sub2 only
func TestHolderEnv_ReplacesTerminalID(t *testing.T) // {"A=1","STRATUS_TERMINAL_ID=old","K=2"}, id "new", unset {"K"} → {"A=1","STRATUS_TERMINAL_ID=new"}
func TestServeWS_AttachOnlyUnknownIDSendsGone(t *testing.T) // create {"id":"nope","attach_only":true} → type "gone"; List() empty
func TestServeWS_SecondClientTakesOverFirstGetsTaken(t *testing.T) // two connections create the same id → the first receives type "taken"
func TestPtyHostOptions_CommandAfterDoubleDash(t *testing.T) // {"--socket","/s","--id","x","--","claude","--model","fable"} → Socket "/s", ID "x", Command {"claude","--model","fable"}
```

- [ ] **Step 3: Run** — `go test ./terminal/ ./cmd/stratus/ -run 'CreateWith|List_|NewManager_|Close_|OnExit|AttachNotify|HolderEnv|AttachOnly|TakesOver|PtyHostOptions' -v` → FAIL

- [ ] **Step 4: Implement** as specified above.

- [ ] **Step 5: Run** — `go test -race ./terminal/ ./cmd/stratus/` → PASS

- [ ] **Step 6: Commit** — `git commit -am "feat(terminal): lead and shell kinds, list, close, takeover notice"` (add `terminal/meta.go`, `terminal/kinds_test.go`, `cmd/stratus/ptyhost_test.go`)

---

### Task 4: Terminals API and the session ↔ terminal join

**Files:**
- Create: `api/routes_terminals.go`, `api/routes_terminals_test.go`
- Modify: `api/server.go` (field, routes, wiring in `NewServer`)
- Modify: `api/routes_sessions.go` (`terminal_label`)

**Interfaces:**
- Consumes: Task 1 DB functions and `ClaudeSession`; Task 3 `CreateOptions`, `Info`, `CreateWith`, `List`, `Close`, `OnExit`, `ErrNotFound`, `KindLead`, `KindShell`.
- Produces (Go, package `api`):
```go
type terminalControl interface {
	CreateWith(id string, opts terminal.CreateOptions) (*terminal.Session, error)
	List() []terminal.Info
	Close(id string) error
}
var leadModes = []string{"default", "acceptEdits", "plan", "auto", "bypassPermissions"}
func leadCommand(claudeBin, rcName, mode string) []string
func leadUnset(env []string) []string
func remoteControlWarnings(env []string, home, root string) []string
func nextLabel(base string, live []terminal.Info) string   // "Vedenie", then "Vedenie 2", "Vedenie 3"…; counts only live labels
func findClaude(lookPath func(string) (string, error), home string) (string, error) // PATH, then <home>/.local/bin/claude if executable
func newTerminalID(kind string) string                      // "<kind>-<unix ms>-<4 hex>"
func (s *Server) onTerminalExit(id string)                  // ends its sessions (broadcast each as session_state), broadcasts terminals_changed
```
  `Server` gains `terminals terminalControl` and `lookClaude func() (string, error)` (default: `findClaude(exec.LookPath, home)`).
- Produces (HTTP):
  - `GET /api/terminals` → `{"terminals":[{"id","kind","label","permission_mode","created_at","session":ClaudeSession|null}]}`; `session` is the most recently updated row with that `terminal_id`.
  - `POST /api/terminals` `{"kind":"lead"|"shell","permission_mode":"…"}` → 201 `{"id","label","warnings":[…]}`. 400 `kind must be lead or shell`; 400 for a lead with another mode: `permission_mode must be one of default, acceptEdits, plan, auto, bypassPermissions`; 500 `claude not found: install Claude Code or put it on PATH`.
  - `DELETE /api/terminals/{id}` → 204; 404 on `ErrNotFound`.
  - `GET /api/terminals/preflight` → `{"warnings":[…],"next_lead_name":"<label> · <project>"}`.
  - `GET /api/claude-sessions` items gain `terminal_label` from `List()`.
  - WS broadcast `terminals_changed` `{"id":…}` after create, delete and holder exit.

Lead: `label = nextLabel("Vedenie", live leads)`, `rcName = label + " · " + filepath.Base(projectRoot)`, `CreateOptions{Kind: KindLead, Label: label, PermissionMode: mode, Command: leadCommand(claude, rcName, mode), Unset: leadUnset(os.Environ())}`. Shell: `nextLabel("Terminál", live shells)`, no command, no unset. Warnings are Slovak:
- each variable `leadUnset` drops: `Z prostredia relácie sa vynechá <VAR>, lebo Remote Control s ním nefunguje.`
- each blocking `env` key in a settings file: `Remote Control nebude fungovať: <path> nastavuje <VAR>.`

`NewServer`, when `termMgr != nil`: `s.terminals = termMgr`; `termMgr.OnExit(s.onTerminalExit)`; then `s.db.DeleteSessionsNotInTerminals(ids of termMgr.List())`, logging an error instead of failing.

- [ ] **Step 1: Write the failing tests**

```go
func TestLeadCommand_VedenieModelEffortModeAndRemoteControl(t *testing.T)
// leadCommand("/u/.local/bin/claude", "Vedenie · shop", "plan") == []string{"/u/.local/bin/claude","--model","fable","--effort","high","--permission-mode","plan","--allow-dangerously-skip-permissions","--remote-control","Vedenie · shop","--name","Vedenie · shop"}
func TestLeadUnset_DropsRemoteControlBlockers(t *testing.T) // ANTHROPIC_API_KEY, CLAUDECODE, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, ANTHROPIC_BASE_URL=http://localhost:4000 in; PATH out
func TestLeadUnset_KeepsAnthropicBaseURL(t *testing.T)      // ANTHROPIC_BASE_URL=https://api.anthropic.com → not dropped
func TestRemoteControlWarnings_NamesSettingsFileAndVar(t *testing.T) // <home>/.claude/settings.json {"env":{"ANTHROPIC_BASE_URL":"http://localhost:8080"}} → contains "Remote Control nebude fungovať: <home>/.claude/settings.json nastavuje ANTHROPIC_BASE_URL."
func TestNextLabel_SkipsLiveLabels(t *testing.T)            // live "Vedenie","Vedenie 2" → "Vedenie 3"; none → "Vedenie"; only "Vedenie 2" → "Vedenie"
func TestFindClaude_FallsBackToLocalBin(t *testing.T)
func TestHandleCreateTerminal_RejectsUnknownKind(t *testing.T)
func TestHandleCreateTerminal_RejectsInvalidLeadMode(t *testing.T) // "dontAsk" → 400
func TestHandleCreateTerminal_LeadPassesCommandUnsetAndMeta(t *testing.T)
// fake terminalControl records opts; t.Setenv("ANTHROPIC_API_KEY","x"); projectRoot ".../shop"; mode "plan" → Kind "lead", Label "Vedenie", PermissionMode "plan",
// Command[0] == fake claude, Command contains "Vedenie · shop", Unset contains "ANTHROPIC_API_KEY"; 201 warnings contain
// "Z prostredia relácie sa vynechá ANTHROPIC_API_KEY, lebo Remote Control s ním nefunguje."
func TestHandleCreateTerminal_ShellHasNoCommand(t *testing.T)
func TestHandleListTerminals_JoinsLatestSession(t *testing.T)
func TestHandleDeleteTerminal_Unknown404(t *testing.T)
func TestHandleListClaudeSessions_AddsTerminalLabel(t *testing.T)
func TestOnTerminalExit_EndsItsSessions(t *testing.T) // session on "t1" → onTerminalExit("t1") → ListClaudeSessions empty; hub got "session_state" (state "ended") and "terminals_changed"
```

- [ ] **Step 2: Run** — `go test ./api/ -run 'Lead|RemoteControl|NextLabel|FindClaude|Terminal|AddsTerminalLabel' -v` → FAIL

- [ ] **Step 3: Implement** handlers, helpers, routes and `NewServer` wiring.

- [ ] **Step 4: Run** — `go test ./api/ ./terminal/` → PASS

- [ ] **Step 5: Commit** — `git commit -am "feat(api): terminals list, create (Vedenie or shell), close and Remote Control preflight"` (add the new files)

---

### Task 5: Health identity and the restart endpoint

**Files:**
- Modify: `api/routes_dashboard.go` (`handleHealth`)
- Modify: `api/routes_system.go` (restart, shared tail of `runUpdate`), `api/server.go` (route, fields)
- Create: `api/routes_restart_test.go`

**Interfaces:**
- Produces (HTTP): `GET /api/health` → `{"status":"ok","ts":…,"version":"<s.version>","project_root":"<abs, symlinks resolved>","pid":<os.Getpid()>}`. `POST /api/system/restart` → 202 `{"accepted":true}`; 409 `update or restart already in progress` while `updateMu` is held. It runs `<os.Executable()> refresh` in `projectRoot`, broadcasts `update_complete`, waits 500 ms and re-execs the same binary with the same args and env; on failure broadcasts `update_failed` `{"error":…}` and keeps serving.
- Produces (Go): `Server.runRefresh func(bin, dir string) ([]byte, error)` and `Server.reexec func(bin string) error` (real implementations when nil), and `func (s *Server) refreshAndReexec(bin string, fail func(string))`, which `runUpdate` also uses after its `go install` step.

- [ ] **Step 1: Write the failing tests**

```go
func TestHandleHealth_ReportsVersionRootAndPID(t *testing.T) // Server{version:"0.26.0", projectRoot: a symlink to a temp dir} → version "0.26.0", project_root == EvalSymlinks(target), pid == os.Getpid()
func TestHandleRestart_RefreshesThenReexecsSameBinary(t *testing.T) // fakes record order refresh→reexec; bin == os.Executable(); dir == projectRoot; 202
func TestHandleRestart_ConflictWhileUpdating(t *testing.T) // updateMu held → 409
func TestHandleRestart_RefreshFailureSkipsReexec(t *testing.T) // runRefresh errors → "update_failed" broadcast, reexec never called, a second POST gets 202
```

- [ ] **Step 2: Run** — `go test ./api/ -run 'HandleHealth|HandleRestart' -v` → FAIL

- [ ] **Step 3: Implement**; register `POST /api/system/restart` next to `/api/system/update`.

- [ ] **Step 4: Run** — `go test ./api/` → PASS

- [ ] **Step 5: Commit** — `git commit -am "feat(api): health reports version, root and pid; restart endpoint"`

---

### Task 6: Dashboard terminal tabs

**Files:**
- Create: `frontend/src/lib/terminals.ts`, `frontend/src/lib/terminals.test.ts`, `frontend/src/lib/terminalFocus.svelte.ts`
- Create: `frontend/src/components/TerminalTabs.svelte`, `frontend/src/components/TerminalTabs.test.ts`, `frontend/src/components/__mocks__/Terminal.svelte`
- Modify: `frontend/src/components/Terminal.svelte`, `frontend/src/App.svelte` (`<Terminal />` → `<TerminalTabs />`)

**Interfaces:**
- Consumes: Task 4 endpoints; WS `session_state`, `terminals_changed` (via `wsClient.on`, which returns an unsubscribe function); WS `taken`, `gone` (Task 3).
- Produces (`lib/terminals.ts`):
```ts
export type PermissionMode = 'default' | 'acceptEdits' | 'plan' | 'auto' | 'bypassPermissions'
export const MODE_CYCLE: PermissionMode[] = ['default', 'acceptEdits', 'plan', 'bypassPermissions', 'auto']
export const MODE_LABELS: Record<string, string> = { default: 'predvolený', acceptEdits: 'prijímať úpravy', plan: 'plán', auto: 'auto', bypassPermissions: 'bez povolení', dontAsk: 'nepýtať sa' }
export interface SessionInfo { session_id: string; terminal_id: string; terminal_label?: string; state: 'working' | 'waiting' | 'idle' | 'failed' | 'ended'; waiting_type: string; message: string; error: string; permission_mode: string; started_at: string; updated_at: string }
export interface TerminalInfo { id: string; kind: 'lead' | 'shell'; label: string; permission_mode: string; created_at: string; session: SessionInfo | null }
export function normalizeMode(mode: string): string          // 'manual' → 'default'
export function currentMode(t: TerminalInfo): string         // normalizeMode(t.session?.permission_mode || t.permission_mode)
export function modeLabel(mode: string): string              // MODE_LABELS[mode] ?? mode
export function applySessionState(list: TerminalInfo[], s: SessionInfo): TerminalInfo[] // sets the session on s.terminal_id; 'ended' clears it
export function listTerminals(): Promise<TerminalInfo[]>
export function createTerminal(kind: 'lead' | 'shell', mode?: PermissionMode): Promise<{ id: string; label: string; warnings: string[] }>
export function closeTerminal(id: string): Promise<void>
export function terminalPreflight(): Promise<{ warnings: string[]; next_lead_name: string }>
```
- `lib/terminalFocus.svelte.ts`: `export const terminalFocus = $state<{ id: string | null }>({ id: null })`. TerminalTabs selects that id once it is listed, calls `setActiveTab('overview')` (the terminal pane lives in the Overview split view), and clears it. `App.svelte` keeps the pane inside `{#if !dashboardOnly}`.
- `Terminal.svelte` props `{ id: string; active: boolean; onGone: () => void }` and `export function sendKeys(data: string): void` (sent raw, not sanitized; used by Task 7). No sessionStorage and no adopt: it sends `create` `{ id, attach_only: true }`. On `taken`: overlay "Tento terminál je otvorený v inom okne." with button "Zobraziť tu" (sends `create` again). On `gone`: `onGone()`. `appState.pendingTerminalInput` goes only to the active terminal. When `active` turns true: fit and focus. One WebSocket per Terminal.

TerminalTabs (copy and look from the mockup):
- Tab: the label (leads `#58a6ff` 600, shells `#c9d1d9`); for leads a mode badge `modeLabel(currentMode(t))` (bypass: background `#b62324`, white, 600; others: `1px solid #30363d`) and a phone icon with `aria-label="Remote Control"`; a 7 px state dot — waiting `#d29922` title "Čaká na teba", failed `#f85149` title "Relácia skončila chybou", working `#3fb950` title "Pracuje"; a close button `aria-label="Zavrieť terminál"` that asks `confirm('Zavrieť terminál? Proces v ňom skončí.')`, then `closeTerminal`.
- `+` button `aria-label="Nová záložka"` opens a menu: heading "Nová záložka"; block "Vedenie" with lines "claude · fable · high" and "Remote Control „{next_lead_name}“", label "Režim", five chips in the mockup's order `default, acceptEdits, plan, auto, bypassPermissions` (not the cycle order; default pressed; bypass chip border `#da3633`, text `#ff7b72`), preflight warnings in `#d29922`, button "Spustiť Vedenie"; then "Terminál" with the line "obyčajný shell v priečinku projektu".
- No terminals: "Žiadny terminál." with buttons "Nové Vedenie" (mode default) and "Nový terminál".
- Create failure: "Terminál sa nepodarilo spustiť: {message}".
- Each terminal keeps one mounted `<Terminal>` (hidden when not selected). The selected id persists in sessionStorage `stratus-terminal-selected`. `terminals_changed` refetches; `session_state` goes through `applySessionState`.

- [ ] **Step 1: Write the failing tests**

```ts
// terminals.test.ts
describe('normalizeMode', () => { it('should treat manual as default') })
describe('currentMode', () => { it('should prefer the mode the hook reported over the launch mode') })
describe('applySessionState', () => {
  it('should attach a session to its terminal')
  it('should clear the session when it ended')
})
// TerminalTabs.test.ts — // @vitest-environment jsdom; svelte's mount/unmount as in ReviewPanel.test.ts (no testing-library);
// vi.mock('./Terminal.svelte') (the __mocks__ stub renders <div data-terminal={id}></div>); fetch via vi.stubGlobal
it('should show the empty state with both launch buttons when there are no terminals')
it('should render a red bez povolení badge for a lead in bypassPermissions')
it('should post kind lead with the chosen mode when Spustiť Vedenie is clicked') // chip "plán" → body {"kind":"lead","permission_mode":"plan"}
it('should ask before closing a terminal') // confirm false → no DELETE
```

- [ ] **Step 2: Run** — `cd frontend && npx vitest run src/lib/terminals.test.ts src/components/TerminalTabs.test.ts` → FAIL

- [ ] **Step 3: Implement** `terminals.ts`, `terminalFocus.svelte.ts`, `TerminalTabs.svelte`, the Terminal changes and the App swap.

- [ ] **Step 4: Run** — `cd frontend && npm test && npm run check` → PASS, 0 errors

- [ ] **Step 5: Commit** — `git add frontend/src && git commit -m "feat(dashboard): terminal tabs with Vedenie and shell launchers"`

---

### Task 7: Permission-mode switch on the tab

**Files:**
- Create: `frontend/src/components/ModeMenu.svelte`, `frontend/src/components/ModeMenu.test.ts`
- Modify: `frontend/src/lib/terminals.ts`, `frontend/src/lib/terminals.test.ts`
- Modify: `frontend/src/components/TerminalTabs.svelte` (lead badge → `ModeMenu`), `TerminalTabs.test.ts`, `__mocks__/Terminal.svelte` (export a `sendKeys` spy that records into `globalThis.__sentKeys`, and `visibleLines()` returning `globalThis.__visibleLines ?? []`)
- Modify: `frontend/src/components/Terminal.svelte` (export `visibleLines()`)

**Interfaces:**
- Consumes: Task 6 types, `Terminal.sendKeys`.
- Produces:
```ts
export const SHIFT_TAB = '\x1b[Z'
export function terminalShowsDialog(lines: string[]): boolean // true when any line matches /❯\s*\d+\.\s/ (Claude Code's selected numbered option, e.g. "❯ 1. Yes")
// Terminal.svelte
export function visibleLines(): string[] // the rows of xterm's active buffer viewport, translateToString(true) each
export function shiftTabPresses(from: string, to: PermissionMode): number | null // steps forward in MODE_CYCLE; null when normalizeMode(from) is not in it
export function modeSwitchLocked(s: SessionInfo | null): boolean // s.state === 'waiting' && s.waiting_type !== 'idle_prompt'
export interface PendingMode { expected: PermissionMode; from: string }
export function resolvePending(p: PendingMode, reported: string): 'confirmed' | 'mismatch' | 'pending' // normalized reported === expected → confirmed; === from → pending; else mismatch
```
  ModeMenu props `{ terminal: TerminalInfo; pending: PendingMode | null; mismatch: { expected: string; actual: string } | null; onSwitch: (target: PermissionMode) => void }`.
- TerminalTabs on switch: first, if `terminalShowsDialog(terminalRef.visibleLines())` → show "V termináli je otvorená otázka alebo žiadosť o povolenie. Odpovedz na ňu a potom prepni režim." and send nothing. The hook state alone can miss an open dialog (another subagent's tool event can mark the session working while one subagent's permission prompt is open), and Shift+Tab inside Claude Code's edit permission prompt picks "Yes, allow all edits during this session". Then `n = shiftTabPresses(currentMode(t), target)`; `n === null` → show "Tento režim sa nedá prepnúť klávesou." and send nothing; `n === 0` → close; else `sendKeys(SHIFT_TAB.repeat(n))` and `pending[id] = { expected: target, from: currentMode(t) }`. On `session_state` for that terminal with a non-empty `permission_mode`: `confirmed` clears pending; `mismatch` moves it to `mismatch[id]`; `pending` keeps it. Opening the menu again clears a mismatch.

ModeMenu copy (from the Režim mockup):
- Badge button (`aria-haspopup="true"`): current mode; pending → `→ {label}…`, title "Čaká sa na potvrdenie z hooku. Príde s ďalšou udalosťou relácie."; mismatch → border `#d29922`, title "Režim nesedí: čakal sa {expected}, relácia hlási {actual}."; locked → lock icon, disabled, title "Keď je otvorená otázka alebo žiadosť o povolenie, štítok je zamknutý a menu sa neotvorí."
- Menu: fieldset, legend "Režim relácie" with the terminal label under it; radio rows (name, then description):
  - predvolený — "Pred prvým použitím nástroja sa opýta."
  - prijímať úpravy — "Súbory upravuje bez pýtania, na príkazy sa pýta."
  - plán — "Len číta a navrhuje, nič nemení."
  - auto — "O povoleniach rozhoduje automatická kontrola."
  - bez povolení (`#ff7b72`, 600) — "Nepýta sa vôbec (--dangerously-skip-permissions)."
  - footer: "Prepne sa len tvojím kliknutím a len vtedy, keď v relácii nie je otvorená otázka ani žiadosť o povolenie. Stratus pošle do terminálu Shift+Tab a nový režim potvrdí ďalšia udalosť hooku."

- [ ] **Step 1: Write the failing tests**

```ts
describe('shiftTabPresses', () => {
  it('should need 2 presses from default to plan')       // 2
  it('should need 3 presses from plan to default')       // 3
  it('should need 0 presses for the current mode')
  it('should treat manual as default')                   // ('manual','acceptEdits') → 1
  it('should return null when the session is in dontAsk')
})
describe('modeSwitchLocked', () => {
  it('should lock while a permission prompt is open')    // waiting + permission_prompt → true
  it('should not lock for idle_prompt')
  it('should not lock while working')
})
describe('resolvePending', () => {
  it('should confirm when the hook reports the expected mode')
  it('should stay pending while the hook still reports the old mode')
  it('should report a mismatch for any other mode')
})
describe('terminalShowsDialog', () => {
  it('should detect a permission prompt') // ['Do you want to make this edit to a.go?', '❯ 1. Yes', '  2. Yes, allow all edits during this session (shift+tab)'] → true
  it('should detect a question with the second option selected') // ['  1. Ano', '❯ 2. Nie'] → true
  it('should ignore the mode footer and an empty prompt') // ['⏵⏵ accept edits on (shift+tab to cycle)', '❯ '] → false
})
// ModeMenu.test.ts
it('should call onSwitch with plan when plán is chosen')
it('should not open while the session waits on a permission prompt')
// TerminalTabs.test.ts
it('should send two Shift+Tab presses when switching from default to plan') // __sentKeys == ['\x1b[Z\x1b[Z']
it('should send nothing while the terminal shows a permission prompt') // __visibleLines = ['❯ 1. Yes'] → __sentKeys empty, the "V termináli je otvorená otázka…" text shown
```

- [ ] **Step 2: Run** — `cd frontend && npx vitest run src/lib/terminals.test.ts src/components/ModeMenu.test.ts src/components/TerminalTabs.test.ts` → FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** — `cd frontend && npm test && npm run check` → PASS

- [ ] **Step 5: Commit** — `git commit -am "feat(dashboard): switch a session's permission mode from its tab"` (add new files)

---

### Task 8: Dashboard ↔ app bridge (show terminal, clipboard fallback)

**Files:**
- Create: `frontend/src/lib/embed.ts`, `frontend/src/lib/embed.test.ts`
- Modify: `frontend/src/components/Terminal.svelte` (paste and copy go through the bridge helpers)
- Modify: `frontend/src/App.svelte` (show-terminal listener)

**Interfaces:**
- Consumes: `terminalFocus` (Task 6).
- Produces (Task 14 uses the message names):
```ts
export const APP_MSG = { showTerminal: 'stratus-app:show-terminal', clipboardRead: 'stratus-app:clipboard-read', clipboardText: 'stratus-app:clipboard-text', clipboardWrite: 'stratus-app:clipboard-write' } as const
export type ChannelWindow = {
  parent: { postMessage(message: unknown, targetOrigin: string): void }
  addEventListener(type: 'message', fn: (e: MessageEvent) => void): void
  removeEventListener(type: 'message', fn: (e: MessageEvent) => void): void
}
export interface AppChannel { requestClipboard(): Promise<string>; writeClipboard(text: string): void; onShowTerminal(cb: (id: string) => void): () => void }
export function isLoopbackOrigin(origin: string): boolean // exactly http://127.0.0.1:<port> or http://localhost:<port>
export function createAppChannel(win: ChannelWindow, parentOrigin: string | null): AppChannel | null // null unless parentOrigin is loopback
export function appChannel(): AppChannel | null // memoized createAppChannel(window, window !== window.parent ? location.ancestorOrigins?.[0] ?? null : null)
export async function readClipboard(clip?: Pick<Clipboard, 'readText'>, channel?: AppChannel | null): Promise<string>   // readText; on rejection asks the app; without an app rethrows
export async function writeClipboard(text: string, clip?: Pick<Clipboard, 'writeText'>, channel?: AppChannel | null): Promise<void>
```
  Messages: dashboard → app `{type: clipboardRead, reqId}` and `{type: clipboardWrite, text}`; app → dashboard `{type: clipboardText, reqId, text}` and `{type: showTerminal, id}`. The channel posts with `targetOrigin = parentOrigin` and accepts only events with `origin === parentOrigin` and `source === win.parent`. `requestClipboard` rejects after 3000 ms with `Error('clipboard request timed out')`.
- App.svelte (dashboard) on mount: `appChannel()?.onShowTerminal((id) => { terminalFocus.id = id })`.

- [ ] **Step 1: Write the failing tests** (`embed.test.ts`, fake `ChannelWindow`)

```ts
it('should accept 127.0.0.1 and localhost http origins and reject others') // 'http://127.0.0.1:41777' ✓, 'http://localhost:5173' ✓, 'https://127.0.0.1:1' ✗, 'http://evil.example' ✗, 'wails://localhost' ✗
it('should not create a channel for a non-loopback parent')
it('should resolve a clipboard request when the app answers with the same reqId')
it('should ignore messages from other origins')
it('should fall back to the app when readText rejects')
it('should deliver show-terminal ids from the app')
```

- [ ] **Step 2: Run** — `cd frontend && npx vitest run src/lib/embed.test.ts` → FAIL

- [ ] **Step 3: Implement**; Terminal.svelte's paste uses `readClipboard()`, its copy actions use `writeClipboard()`.

- [ ] **Step 4: Run** — `cd frontend && npm test && npm run check` → PASS

- [ ] **Step 5: Commit** — `git commit -am "feat(dashboard): app bridge for terminal focus and clipboard"` (add new files)

---

### Task 9: WAV dictation

**Files:**
- Create: `frontend/src/lib/wav.ts`, `frontend/src/lib/wav.test.ts`
- Modify: `frontend/src/components/SttButton.svelte`, `frontend/src/lib/api.ts`

**Interfaces:**
```ts
export function encodeWav(chunks: Float32Array[], sampleRate: number): ArrayBuffer // mono 16-bit PCM, 44-byte RIFF header
export interface WavRecorder { level(): number; stop(): Promise<Blob> } // Blob type 'audio/wav'
export function startWavRecording(stream: MediaStream): WavRecorder
// api.ts
export async function transcribeAudio(blob: Blob, filename = 'recording.wav'): Promise<{ text: string }>
```
`startWavRecording`: `new AudioContext({ sampleRate: 16000 })`, falling back to `new AudioContext()` when that throws; the header uses `ctx.sampleRate`. `createMediaStreamSource(stream)` → `createScriptProcessor(4096, 1, 1)` → `ctx.destination`; each `onaudioprocess` copies `inputBuffer.getChannelData(0)`. `level()` is the RMS of the last chunk (0–1). `stop()` disconnects, stops the tracks, closes the context and resolves the WAV Blob. Samples: clamp to [-1, 1], `s < 0 ? s * 0x8000 : s * 0x7fff`, written with `DataView.setInt16(offset, value, true)`. SttButton keeps its states and volume meter (from `recorder.level()`) and drops MediaRecorder.

- [ ] **Step 1: Write the failing tests**

```ts
it('should write a 44-byte RIFF header for 16 kHz mono 16-bit PCM')
// N samples: byteLength 44+2N; "RIFF", uint32 at 4 == 36+2N; "WAVE"; "fmt "; uint32 16; uint16 1 (PCM); uint16 1 (mono);
// uint32 16000; uint32 32000; uint16 2; uint16 16; "data"; uint32 at 40 == 2N
it('should clamp and scale samples')  // [1.5, -1.5, 0.5, 0] → [32767, -32768, 16383, 0]
it('should keep chunk order')         // [Float32Array.of(0.5)], [Float32Array.of(-0.5)] → [16383, -16384]
```

- [ ] **Step 2: Run** — `cd frontend && npx vitest run src/lib/wav.test.ts` → FAIL

- [ ] **Step 3: Implement** `wav.ts`; switch SttButton and `transcribeAudio`.

- [ ] **Step 4: Run** — `cd frontend && npm test && npm run check` → PASS

- [ ] **Step 5: Commit** — `git commit -am "fix(stt): record WAV through Web Audio so dictation works in WebKitGTK"` (add new files)

---

### Task 10: App module and project registry

**Files:**
- Create: `cmd/stratus-app/go.mod` (`module github.com/MartinNevlaha/stratus-v2/cmd/stratus-app`, `go 1.26.0`, no requires yet)
- Create: `cmd/stratus-app/internal/projects/projects.go`, `projects_test.go`
- Modify: `.gitignore` (add `/stratus-app`)

**Interfaces:**
```go
type Project struct {
	Root string `json:"root"`
	Name string `json:"name"` // filepath.Base(Root)
}
var ErrNotStratusProject = errors.New("no .stratus.json in the folder")
type Registry struct{ /* path, mutex, roots, lastOpen */ }
func Load(path string) (*Registry, error)            // missing file → empty registry
func (r *Registry) List() []Project                  // in the order added
func (r *Registry) Add(dir string) (Project, error)  // Abs + EvalSymlinks; requires <dir>/.stratus.json; a known root returns it without error; saves
func (r *Registry) Remove(root string) error         // saves; clears last_open when it was root
func (r *Registry) Has(root string) bool
func (r *Registry) LastOpen() string
func (r *Registry) SetLastOpen(root string) error
func Known(dataDir string, exclude []string) ([]Project, error) // <dataDir>/*/project_info.json {"project_root"}: existing roots with .stratus.json, minus exclude, deduped, sorted by Name
func DefaultDataDir(home string, getenv func(string) string) string // STRATUS_DATA_DIR, else <home>/.stratus/data
```
File `{"projects":[{"root":"/abs"}],"last_open":"/abs"}`, written to a temp file and renamed, mode 0600, directory 0700.

- [ ] **Step 1: Write the failing tests**

```go
func TestLoad_MissingFileIsEmpty(t *testing.T)
func TestAdd_RequiresStratusJSON(t *testing.T)               // errors.Is(err, ErrNotStratusProject)
func TestAdd_ResolvesSymlinksAndDeduplicates(t *testing.T)
func TestAdd_PersistsAcrossLoad(t *testing.T)
func TestRemove_ClearsLastOpen(t *testing.T)
func TestKnown_SkipsMissingExcludedAndNonStratusRoots(t *testing.T)
func TestDefaultDataDir_HonorsEnv(t *testing.T)
```

- [ ] **Step 2: Run** — `cd cmd/stratus-app && go test ./internal/projects/ -v` → FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** — `cd cmd/stratus-app && go test ./... && cd ../.. && go test ./...` → PASS (the root run does not include the app module)

- [ ] **Step 5: Commit** — `git add cmd/stratus-app .gitignore && git commit -m "feat(app): stratus-app module with the project registry"`

---

### Task 11: Servers — find, probe, start detached, restart

**Files:**
- Create: `cmd/stratus-app/internal/servers/servers.go`, `servers_test.go`

**Interfaces:**
- Consumes: Task 5 health fields and `POST /api/system/restart`.
- Produces:
```go
type Health struct {
	Status      string `json:"status"`
	Version     string `json:"version"`
	ProjectRoot string `json:"project_root"`
	PID         int    `json:"pid"`
}
var ErrRestartUnsupported = errors.New("server too old to restart from the app")
type Manager struct {
	Stratus        string        // the stratus binary
	Home           string
	LogDir         string        // <home>/.stratus/app/logs
	Env            []string      // base environment, normally os.Environ()
	Client         *http.Client  // 2 s timeout
	StartTimeout   time.Duration // 20 s
	RestartTimeout time.Duration // 30 s
	Run   func(ctx context.Context, dir string, args ...string) (string, error) // runs Stratus with ServerEnv
	Spawn func(cmd *exec.Cmd) error                                          // cmd.Start
	// unexported: port cache keyed by root and .stratus.json mtime; one start mutex per root
}
func FindStratus(appExe string, lookPath func(string) (string, error), home string) (string, error) // dir(appExe)/stratus, then PATH, then <home>/go/bin/stratus
func ServerEnv(base []string, stratusBin, home string) []string // drops CLAUDE* and STRATUS_PORT; PATH gains dir(stratusBin), <home>/.local/bin, <home>/go/bin in front when missing
func LogPath(logDir, root string) string                        // <logDir>/<base(root)>-<first 8 hex of sha256(root)>.log
func NewerVersion(installed, running string) bool               // numeric x.y.z; running "" → true; unparsable installed → false
func (m *Manager) Port(ctx context.Context, root string) (int, error) // `stratus port` in root, cached until .stratus.json's mtime changes
func (m *Manager) Probe(ctx context.Context, root string) (Health, bool) // GET http://127.0.0.1:<port>/api/health; ok when project_root == root (symlinks resolved) or project_root is empty (v0.26.0)
func (m *Manager) Ensure(ctx context.Context, root string) (int, error)
func (m *Manager) InstalledVersion(ctx context.Context) (string, error) // "stratus v0.27.0" → "0.27.0"
func (m *Manager) Restart(ctx context.Context, root, want string) error  // POST /api/system/restart, then Probe until Version == want; 404/405 → ErrRestartUnsupported
```
`Ensure`: one start per root at a time. If `Probe` fails: `exec.Command(m.Stratus, "serve")` with `Dir = root`, `Env = ServerEnv(m.Env, m.Stratus, m.Home)`, `SysProcAttr = &syscall.SysProcAttr{Setsid: true}`, no stdin, stdout and stderr appended to `LogPath` (file 0600, LogDir 0700); `Spawn`, then `go cmd.Wait()`; every 250 ms re-read the port and `Probe` until ok, or after `StartTimeout` return `fmt.Errorf("server did not start within %s; see %s", …)` naming the log.

- [ ] **Step 1: Write the failing tests**

```go
func TestFindStratus_PrefersBinaryNextToApp(t *testing.T)
func TestFindStratus_FallsBackToGoBin(t *testing.T)
func TestServerEnv_DropsClaudeVarsAndAddsToolDirs(t *testing.T)
// base {CLAUDECODE=1, CLAUDE_CODE_ENTRYPOINT=cli, STRATUS_PORT=1, PATH=/usr/bin, HOME=/h}, stratusBin /opt/s/stratus, home /h
// → no CLAUDE*, no STRATUS_PORT, PATH == "/opt/s:/h/.local/bin:/h/go/bin:/usr/bin"
func TestPort_CachesUntilStratusJSONChanges(t *testing.T) // Run called with dir == root, args {"port"}; twice → 1 call; newer mtime → 2 calls
func TestProbe_RejectsAnotherProjectsServer(t *testing.T) // health project_root "/other" → false
func TestProbe_AcceptsLegacyServerWithoutRoot(t *testing.T)
func TestEnsure_StartsDetachedServerAndWaitsForHealth(t *testing.T) // fake Spawn starts an httptest health server and switches the faked port; Args {stratus,"serve"}, Dir root, Setsid true, no CLAUDECODE in Env
func TestEnsure_ConcurrentCallsStartOneServer(t *testing.T)
func TestEnsure_TimesOutNamingTheLog(t *testing.T) // StartTimeout 300ms, Spawn does nothing → error contains LogPath(…)
func TestInstalledVersion_ParsesVersionOutput(t *testing.T)
func TestRestart_WaitsForNewVersion(t *testing.T)
func TestRestart_OldServerIsUnsupported(t *testing.T) // 404 → errors.Is(err, ErrRestartUnsupported)
func TestNewerVersion(t *testing.T) // (0.27.0,0.26.0) true; (0.26.0,0.26.0) false; (0.26.0,0.27.0) false; (0.26.10,0.26.9) true; (0.27.0,"") true; ("x","0.1.0") false
```

- [ ] **Step 2: Run** — `cd cmd/stratus-app && go test ./internal/servers/ -v` → FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** — `cd cmd/stratus-app && go test -race ./...` → PASS

- [ ] **Step 5: Commit** — `git add cmd/stratus-app && git commit -m "feat(app): find, probe, start and restart project servers"`

---

### Task 12: Watcher and notification texts

**Files:**
- Create: `cmd/stratus-app/internal/watch/watch.go`, `watch_test.go`

**Interfaces:**
- Consumes: `projects.Project`, `servers.Manager` (Port/Probe), `GET /api/claude-sessions` (with `terminal_label`).
- Produces:
```go
type Session struct {
	SessionID      string `json:"session_id"`
	TerminalID     string `json:"terminal_id"`
	TerminalLabel  string `json:"terminal_label"`
	State          string `json:"state"`
	WaitingType    string `json:"waiting_type"`
	Message        string `json:"message"`
	Error          string `json:"error"`
	PermissionMode string `json:"permission_mode"`
}
type ProjectState struct {
	Root     string    `json:"root"`
	Name     string    `json:"name"`
	Running  bool      `json:"running"`
	Starting bool      `json:"starting"`
	Error    string    `json:"error"`
	Port     int       `json:"port"`
	Version  string    `json:"version"`
	Working  int       `json:"working"`
	Waiting  int       `json:"waiting"`
	Failed   int       `json:"failed"`
	Sessions []Session `json:"sessions"`
}
type Notification struct{ ID, Root, TerminalID, Title, Body string }
type Fetch func(ctx context.Context, p projects.Project) ProjectState
func FetchFrom(m *servers.Manager, client *http.Client) Fetch // Probe, then GET /api/claude-sessions; counts by state
func Diff(prev, next ProjectState, first bool) []Notification
func WaitingText(s Session) string
func FailureText(code string) string
type Watcher struct {
	Fetch    Fetch
	Projects func() []projects.Project
	Interval time.Duration // 2 s
	OnChange func([]ProjectState)
	OnNotify func(Notification)
}
func (w *Watcher) Run(ctx context.Context)           // polls every Interval, projects in parallel with a 1.5 s timeout each
func (w *Watcher) Snapshot() []ProjectState
func (w *Watcher) SetStarting(root string, on bool)  // merged into the snapshot and published at once
func (w *Watcher) SetError(root, msg string)          // cleared once the project runs
```
Texts: title `Stratus · <name>`; body `<label>: <text>`, label = `TerminalLabel` or `Relácia`. `WaitingText` by `waiting_type`: `permission_prompt` → `žiadosť o povolenie`; `idle_prompt` → `čaká na tvoju odpoveď`; `elicitation_dialog`, `elicitation_url_dialog` → `otázka z nástroja MCP`; `agent_needs_input` → `agent potrebuje odpoveď`; `ask_user_question` → `otázka`; other → `čaká na teba`; then ` — <message>` when the message is non-empty, except for `idle_prompt`. `FailureText`: `rate_limit` → `Minul sa limit používania alebo rýchlosti (rate_limit).`; `billing_error` → `Problém s platbou alebo kreditom (billing_error).`; `authentication_failed` → `Prihlásenie do Claude zlyhalo (authentication_failed).`; `server_error` → `Chyba na strane Anthropic (server_error).`; other → `Relácia skončila chybou (<code>).`; empty → `Relácia skončila chybou.`. Notification ID: `<root>|<session_id>|<state>`. `Diff` with `first` returns none; otherwise one notification for each session whose state became `waiting` or `failed` since `prev` (absent counts as different).

- [ ] **Step 1: Write the failing tests**

```go
func TestDiff_FirstPollNeverNotifies(t *testing.T)
func TestDiff_NotifiesOnceWhenSessionStartsWaiting(t *testing.T) // idle→waiting: 1; waiting→waiting with a new message: 0
func TestDiff_StopFailureRateLimit(t *testing.T) // label "Vedenie" → Body "Vedenie: Minul sa limit používania alebo rýchlosti (rate_limit)."
func TestWaitingText_PermissionPromptAddsMessage(t *testing.T) // "žiadosť o povolenie — Claude needs your permission to use Bash"
func TestWaitingText_IdlePromptOmitsMessage(t *testing.T)
func TestFailureText_UnknownAndEmpty(t *testing.T)
func TestWatcher_PublishesChangesAndNotifications(t *testing.T) // fake Fetch: idle, then waiting; Interval 10ms → OnChange with Waiting 1; OnNotify once
func TestFetchFrom_CountsStates(t *testing.T) // httptest: health ok + sessions working, waiting, waiting, failed → Working 1, Waiting 2, Failed 1
```

- [ ] **Step 2: Run** — `cd cmd/stratus-app && go test ./internal/watch/ -v` → FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** — `cd cmd/stratus-app && go test -race ./...` → PASS

- [ ] **Step 5: Commit** — `git add cmd/stratus-app && git commit -m "feat(app): poll project state and decide notifications"`

---

### Task 13: Shell HTTP server

**Files:**
- Create: `cmd/stratus-app/internal/shell/shell.go`, `shell_test.go`, `embed.go` (`//go:embed all:dist`)
- Create: `cmd/stratus-app/internal/shell/dist/.gitignore` with the two lines `*` and `!.gitignore`

**Interfaces:**
- Consumes: `projects` (Task 10), `servers.NewerVersion`, `servers.ErrRestartUnsupported` (Task 11), `watch.ProjectState` (Task 12).
- Produces:
```go
type ServerControl interface {
	Ensure(ctx context.Context, root string) (int, error)
	Restart(ctx context.Context, root, want string) error
}
type StateSource interface {
	Snapshot() []watch.ProjectState
	SetStarting(root string, on bool)
	SetError(root, msg string)
}
type Options struct {
	Token          string
	Assets         fs.FS // app.html, assets/, logo.png
	Projects       *projects.Registry
	Servers        ServerControl
	State          StateSource
	DataDir        string
	Installed      func() string // installed stratus version, "" unknown
	StratusMissing bool
	PickFolder     func() (string, error) // "" when cancelled
	ReadClipboard  func() (string, bool)
	WriteClipboard func(string) bool
}
func New(o Options) *Server
func (s *Server) Handler() http.Handler
func (s *Server) Publish(states []watch.ProjectState) // SSE "state" to every client
func (s *Server) Focus(root, terminalID string)       // SSE "focus" {"root","terminal_id"}
func Listen() (net.Listener, error)                   // 127.0.0.1:0
func NewToken() (string, error)                       // 32 random bytes, hex
func Assets() fs.FS                                    // the embedded dist directory
```
State JSON (`GET /api/state`, SSE `state`): `{"installed_version","last_open","stratus_missing","projects":[ProjectState + "outdated":bool]}` in registry order; a registered project without a snapshot yet appears with `running:false`; `outdated = running && NewerVersion(installed, version)`.

Routes:
- `GET /` → `app.html` from Assets as `text/html`; missing → 503 `text/plain` `Rozhranie appky nie je zostavené: spusti make install-app.`; `/assets/…` and `/logo.png` from Assets.
- `/api/*`: Host must be `127.0.0.1:<port>` or `localhost:<port>` and the token must match (`X-Stratus-App-Token`, or `?t=` for SSE) with `subtle.ConstantTimeCompare`; otherwise 403.
  - `GET /api/state`; `GET /api/events?t=` (SSE: `state` on connect and on Publish, `focus` on Focus, a `:` comment every 25 s).
  - `GET /api/known` → `{"projects":[Project]}` via `projects.Known(DataDir, registered)`.
  - `POST /api/projects` `{"root"}` → 201 Project; `ErrNotStratusProject` → 400 `{"error":"V priečinku nie je Stratus (chýba .stratus.json). Spusti v ňom stratus init."}`; empty root → 400.
  - `DELETE /api/projects?root=` → 204 (the server keeps running).
  - `POST /api/projects/open` `{"root"}` → 404 when not registered; `SetLastOpen`; `SetStarting(true)`, `Ensure`, `SetStarting(false)`; error → `SetError(root, err.Error())`, 502 `{"error":…}`; success → 200 `{"port":n,"url":"http://127.0.0.1:<n>/"}`.
  - `POST /api/pick-folder` → 200 `{"root":…}` or 204 when cancelled.
  - `POST /api/servers/restart` `{"root"}` → `Restart(ctx, root, Installed())` → 204; `ErrRestartUnsupported` → 409 `{"error":"Server beží na príliš starej verzii na reštart z appky. Reštartuj ho tlačidlom Aktualizovať v Nastaveniach jeho dashboardu."}`; other errors → 502.
  - `GET /api/clipboard` → `{"text":…}`; `POST /api/clipboard` `{"text"}` → 204.

- [ ] **Step 1: Write the failing tests** (httptest, `fstest.MapFS` assets, fakes for the interfaces)

```go
func TestAPI_RejectsMissingToken(t *testing.T)            // 403
func TestAPI_RejectsForeignHost(t *testing.T)             // Host "evil.example:1234" with the token → 403
func TestIndex_ServesShellWithoutToken(t *testing.T)
func TestIndex_Missing503(t *testing.T)                   // body "Rozhranie appky nie je zostavené: spusti make install-app."
func TestAddProject_NoStratusJSONExplains(t *testing.T)   // 400 with the Slovak error
func TestOpenProject_StartsServerAndRemembersLastOpen(t *testing.T) // url "http://127.0.0.1:41999/"; LastOpen == root; SetStarting true then false
func TestOpenProject_UnknownRoot404(t *testing.T)
func TestOpenProject_StartFailureSetsError(t *testing.T)  // 502; SetError called with the message
func TestEvents_SendsStateThenFocus(t *testing.T)         // reads "event: state" then, after Focus, "event: focus" with {"root","terminal_id"}
func TestPickFolder_CancelledReturns204(t *testing.T)
func TestClipboard_ReadAndWrite(t *testing.T)
func TestState_MarksOutdatedServers(t *testing.T)         // installed "0.27.0", running "0.26.0" → outdated true
func TestRestart_OldServerGets409(t *testing.T)
```

- [ ] **Step 2: Run** — `cd cmd/stratus-app && go test ./internal/shell/ -v` → FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** — `cd cmd/stratus-app && go test -race ./...` → PASS

- [ ] **Step 5: Commit** — `git add cmd/stratus-app && git commit -m "feat(app): token-guarded shell server for the window UI"`

---

### Task 14: Shell UI (project panel, dashboards, add dialog, update banner)

**Files:**
- Create: `frontend/app.html` (like `index.html`, title `Stratus`, `lang="sk"`, script `/src/app/main.ts`), `frontend/vite.app.config.ts`
- Modify: `frontend/package.json` (script `build:app`)
- Create: `frontend/src/app/{main.ts,App.svelte,ProjectRow.svelte,ProjectRow.test.ts,AddProjectDialog.svelte,appApi.ts,format.ts,format.test.ts,bridge.ts,bridge.test.ts}`

**Interfaces:**
- Consumes: Task 13 HTTP API; `APP_MSG` from `$lib/embed` (Task 8).
- Produces:
```ts
// format.ts
export function pluralSk(n: number, one: string, few: string, many: string): string // 1 → one; 2–4 → few; else many
export function projectSubtitle(p: ProjectView): string
// appApi.ts — token from ?t= sent as X-Stratus-App-Token
export interface ProjectView { root: string; name: string; running: boolean; starting: boolean; error: string; port: number; version: string; outdated: boolean; working: number; waiting: number; failed: number; sessions: unknown[] }
export interface AppState { installed_version: string; last_open: string; stratus_missing: boolean; projects: ProjectView[] }
export function getState(): Promise<AppState>
export function subscribe(onState: (s: AppState) => void, onFocus: (root: string, terminalId: string) => void): () => void // EventSource /api/events?t=
export function openProject(root: string): Promise<{ port: number; url: string }>
export function addProject(root: string): Promise<void>
export function removeProject(root: string): Promise<void>
export function listKnown(): Promise<{ root: string; name: string }[]>
export function pickFolder(): Promise<string | null>
export function restartServer(root: string): Promise<void>
export function readAppClipboard(): Promise<string>
export function writeAppClipboard(text: string): Promise<void>
// bridge.ts
export interface ClipboardApi { read(): Promise<string>; write(text: string): Promise<void> }
export function handleFrameMessage(e: Pick<MessageEvent, 'data' | 'origin' | 'source'>, frames: Map<MessageEventSource, string>, clip: ClipboardApi): Promise<void>
// answers clipboard-read with clipboard-text to e.source at the frame's origin; performs clipboard-write; ignores unknown sources or mismatched origins
```
`projectSubtitle`: starting → `spúšťa sa…`; error → `server sa nespustil`; not running → `server nebeží`; working > 0 → `${n} ${pluralSk(n, 'agent pracuje', 'agenti pracujú', 'agentov pracuje')}`; failed > 0 → `relácia skončila chybou`; else `server beží`.

Build: `vite.app.config.ts` is `mergeConfig(base, defineConfig({ build: { outDir: '../cmd/stratus-app/internal/shell/dist', emptyOutDir: false, rollupOptions: { input: 'app.html' } } }))` with `base` imported from `./vite.config`. Script: `"build:app": "rm -rf ../cmd/stratus-app/internal/shell/dist/assets ../cmd/stratus-app/internal/shell/dist/app.html && vite build --config vite.app.config.ts"` (keeps the committed `.gitignore`).

Layout and copy (mockup "Terminály"):
- Sidebar 220 px, `#161b22`, right border `#30363d`: `/logo.png` (28 px high) and "Stratus" (18 px, 700, `#e6edf3`); label "Projekty" (12 px muted); rows (`ProjectRow`): 9 px dot (running `#3fb950`; stopped hollow `2px solid #8b949e`; error `#f85149`), name (600), subtitle (12 px muted), waiting badge when `waiting > 0` (`#9e6a03`, white, 12 px, 700), a remove button `×` with `aria-label="Odobrať projekt"` that confirms `Odobrať projekt {name} zo zoznamu? Server a relácie bežia ďalej.`; selected row `#21262d`; at the bottom a dashed button "Pridať projekt".
- Main area: nothing selected → "Vyber projekt vľavo alebo ho pridaj."; while opening → "Spúšťam server projektu {name}…"; open failure → "Server projektu {name} sa nepodarilo spustiť: {error}" with button "Skúsiť znova"; each opened project keeps one `<iframe src={url} title="Stratus — {name}" allow="microphone; clipboard-read; clipboard-write">` filling the area, hidden unless selected; removing a project drops its iframe.
- Banners above the main area: `stratus_missing` → "Nenašiel som program stratus. Nainštaluj ho (make install) a appku spusti znova."; outdated projects → "Je nainštalovaná nová verzia Stratus {installed_version}. Na staršej verzii beží: {name} (v{version} alebo neznáma verzia), …. Relácie v termináloch pri reštarte bežia ďalej." with button "Reštartovať servery" (restarts them one by one, shows "Reštartujem {name}…", lists per-project errors).
- AddProjectDialog: heading "Pridať projekt"; "Známe projekty" as a scrollable list (max-height 320 px) of name + path + button "Pridať", or "Žiadne ďalšie známe projekty."; button "Vybrať priečinok…"; the API error text; button "Zavrieť".
- Startup: `getState`, select `last_open` when registered (opening it), `subscribe`. A `focus` event selects that project (opening it if needed) and, once its iframe has loaded, posts `{ type: APP_MSG.showTerminal, id }` to it with `targetOrigin = new URL(url).origin`. `window` `message` events go to `handleFrameMessage` with `frames` = iframe contentWindow → origin and the clipboard API calls.

- [ ] **Step 1: Write the failing tests**

```ts
describe('pluralSk', () => { it('should pick one, few and many forms') })   // 1 → one; 2,3,4 → few; 0,5,11 → many
describe('projectSubtitle', () => {
  it('should say server nebeží when stopped')
  it('should count working agents')                 // 1 → '1 agent pracuje'; 2 → '2 agenti pracujú'; 5 → '5 agentov pracuje'
  it('should say spúšťa sa… while starting')
})
describe('handleFrameMessage', () => {
  it('should answer a clipboard read to the asking frame at its origin')
  it('should ignore frames it did not create')
  it('should write clipboard text')
})
// ProjectRow.test.ts (jsdom)
it('should show the waiting badge and subtitle')    // waiting 3, working 2 → badge "3", text "2 agenti pracujú"
```

- [ ] **Step 2: Run** — `cd frontend && npx vitest run src/app` → FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run** — `cd frontend && npm test && npm run check && npm run build:app && test -f ../cmd/stratus-app/internal/shell/dist/app.html` → PASS; then `git status --short` at the repo root lists nothing under `cmd/stratus-app/internal/shell/dist/`

- [ ] **Step 5: Commit** — `git add frontend && git commit -m "feat(app): window UI with project panel, dashboards and update banner"`

---

### Task 15: Window, tray, notifications, icons, desktop entry, Makefile

**Files:**
- Create: `cmd/stratus-app/main.go`
- Create: `cmd/stratus-app/internal/icon/{icon.go,icon_test.go,logo.png}` (`logo.png` copied from `frontend/public/logo.png`, 256×171)
- Create: `cmd/stratus-app/internal/tray/{tray.go,tray_test.go}`
- Create: `cmd/stratus-app/internal/desktop/{desktop.go,desktop_test.go}`
- Modify: `cmd/stratus-app/go.mod`, add `go.sum` (`cd cmd/stratus-app && go get github.com/wailsapp/wails/v3@v3.1.0 && go mod tidy`; the module proxy is reachable)
- Modify: `Makefile`

**Interfaces:**
- Consumes: everything from Tasks 10–14.
- Produces:
```go
// icon
func AppIcon() []byte                // the logo centered on a transparent 256×256 PNG
func TrayIcon(attention bool) []byte // AppIcon; with attention a #f0883e disc of radius 36 centered at (218, 38) inside a 6 px #0d1117 ring
// tray
type Entry struct{ Label, Root, TerminalID string }
func Entries(states []watch.ProjectState) []Entry // projects with Waiting > 0 in order: "<name> — čaká <n>", TerminalID of the first waiting session
func Tooltip(states []watch.ProjectState) string  // "Stratus", or "Stratus · čaká <total>" when anything waits
// desktop
type Paths struct{ DataHome, ConfigHome string }
func DefaultPaths(home string, getenv func(string) string) Paths // XDG_DATA_HOME or <home>/.local/share; XDG_CONFIG_HOME or <home>/.config
func Entry(exe string, hidden bool) string
func Install(p Paths, exe string, icon []byte, autostart bool) error // menu entry + icon; autostart true writes, false removes <ConfigHome>/autostart/stratus-app.desktop
func Uninstall(p Paths) error
func DefaultWebKitEnv(getenv func(string) string, setenv func(string, string) error) error // WEBKIT_DISABLE_DMABUF_RENDERER=1 unless already set
```
Desktop entry (exact; hidden adds ` --hidden` after the quoted path):
```
[Desktop Entry]
Type=Application
Name=Stratus
Comment=Projekty, terminály a agenti Claude Code
Exec="<exe>"
Icon=stratus-app
Terminal=false
Categories=Development;
StartupWMClass=stratus-app
StartupNotify=true
```
Paths: `<DataHome>/applications/stratus-app.desktop`, `<DataHome>/icons/hicolor/256x256/apps/stratus-app.png`, `<ConfigHome>/autostart/stratus-app.desktop`.

`main.go` (Wails glue, no logic that the internal packages can hold):
- `stratus-app install [--autostart]` (exe = `os.Executable()` with symlinks resolved; prints the files written) and `stratus-app uninstall`; flag `--hidden` starts with the window hidden.
- `desktop.DefaultWebKitEnv(os.Getenv, os.Setenv)` before `application.New`. `~/.stratus/app` (0700) holds `projects.json` and `logs/`. `servers.FindStratus(exe, exec.LookPath, home)`; when missing, `StratusMissing` and the watcher reports projects as not running.
- `application.New(application.Options{Name: "Stratus", Description: "Projekty, terminály a agenti Claude Code", Icon: icon.AppIcon(), Assets: application.AssetOptions{Handler: http.NotFoundHandler()}, Services: []application.Service{application.NewService(ns)}, SingleInstance: &application.SingleInstanceOptions{UniqueID: "com.nevlaha.stratus-app", OnSecondInstanceLaunch: func(application.SecondInstanceData) { show() }}, Linux: application.LinuxOptions{DisableQuitOnLastWindowClosed: true, ProgramName: "stratus-app"}})`, with `ns := notifications.New()`.
- Window: `app.Window.NewWithOptions(application.WebviewWindowOptions{Name: "main", Title: "Stratus", Width: 1400, Height: 900, MinWidth: 900, MinHeight: 600, URL: "http://127.0.0.1:<shell port>/?t=<token>", Hidden: hidden})`; the `events.Common.WindowClosing` hook hides the window and cancels the close.
- Tray: `TrayIcon(any waiting)`, `Tooltip`, click toggles the window; the menu is rebuilt when `Entries` change: each entry shows the window and calls `shellSrv.Focus(root, terminalID)` (`shellSrv` is the `*shell.Server`); separator; "Otvoriť Stratus"; "Ukončiť appku (servery bežia ďalej)" → `app.Quit()`.
- Notifications: `OnNotify` → `ns.SendNotification(notifications.NotificationOptions{ID: n.ID, Title: n.Title, Body: n.Body})`, remembering `n` by ID; `ns.OnNotificationResponse` → when `result.Error == nil` and `result.Response.ActionIdentifier == notifications.DefaultActionIdentifier`, look up `result.Response.ID`, show the window and `Focus(root, terminalID)`.
- `InstalledVersion` at start and every 60 s, cached for `Installed()`; a change republishes the state.
- `PickFolder`: `app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).SetTitle("Vyber priečinok projektu").PromptForSingleSelection()`. Clipboard: `app.Clipboard.Text` and `app.Clipboard.SetText`.
- Quitting cancels the watcher's context; servers are never stopped.

Makefile (add the targets to `.PHONY`; `clean` also removes `$(APP_BINARY)`):
```make
APP_BINARY := stratus-app

## app: build the desktop window into ./stratus-app (Linux; Go 1.26, libgtk-4-dev, libwebkitgtk-6.0-dev)
app:
	cd frontend && npm run build:app
	cd cmd/stratus-app && go build -o ../../$(APP_BINARY) .

## install-app: install stratus-app to GOPATH/bin with a menu entry; AUTOSTART=1 also starts it at login
install-app:
	cd frontend && npm run build:app
	cd cmd/stratus-app && go build -o $(INSTALL_DIR)/$(APP_BINARY) .
	$(INSTALL_DIR)/$(APP_BINARY) install $(if $(AUTOSTART),--autostart,)

## uninstall-app: remove stratus-app, its menu entry and autostart (servers keep running)
uninstall-app:
	-$(INSTALL_DIR)/$(APP_BINARY) uninstall
	rm -f $(INSTALL_DIR)/$(APP_BINARY)

## test-app: run the desktop window's Go tests
test-app:
	cd cmd/stratus-app && go test ./...
```

- [ ] **Step 1: Write the failing tests**

```go
func TestAppIcon_Is256Square(t *testing.T)            // 256×256; pixel (0,0) alpha 0
func TestTrayIcon_AttentionAddsDot(t *testing.T)      // pixel (218,38) == #f0883e only with attention
func TestEntries_ListsWaitingProjectsWithFirstWaitingTerminal(t *testing.T) // "e-shop — čaká 3", TerminalID of the first waiting session
func TestTooltip_CountsWaiting(t *testing.T)          // "Stratus · čaká 4"; nothing waiting → "Stratus"
func TestEntry_QuotesExecAndAddsHidden(t *testing.T)  // exact text above; hidden → Exec="/x/stratus-app" --hidden
func TestInstall_WritesMenuEntryIconAndAutostart(t *testing.T)
func TestInstall_WithoutAutostartRemovesIt(t *testing.T)
func TestUninstall_RemovesAll(t *testing.T)
func TestDefaultPaths_HonorsXDG(t *testing.T)
func TestDefaultWebKitEnv_KeepsUserValue(t *testing.T)
```

- [ ] **Step 2: Run** — `cd cmd/stratus-app && go test ./internal/... -v` → FAIL

- [ ] **Step 3: Implement** the packages, `main.go` and the Makefile targets.

- [ ] **Step 4: Run** — `make test-app && make app && test -x ./stratus-app && (cd cmd/stratus-app && go vet ./...)` → tests PASS, `./stratus-app` built, vet clean. Do not launch the binary here (it opens the window); Task 16 runs it headless.

- [ ] **Step 5: Commit** — `git add cmd/stratus-app Makefile && git commit -m "feat(app): window, tray, notifications and desktop install"`

---

### Task 16: README, headless smoke test, acceptance checklist

**Files:**
- Modify: `README.md`
- Modify: `CLAUDE.md` (Build & Run: `make app`, `make install-app`, `make test-app`; Package Map row: `cmd/stratus-app` — separate Go 1.26 module, the Wails desktop window: project registry, servers, watcher, shell server, tray and notifications)

README:
- Make-targets table: add `make app`, `make install-app` (with `AUTOSTART=1`), `make uninstall-app`, `make test-app`.
- Add `## Desktop app (stratus-app)` directly before `## Quick Start`; if a `### Desktop app (in development)` section exists, delete it. Cover, in English: what the window does (projects with live state, each project's dashboard, terminal tabs with Vedenie and the permission-mode switch, tray, notifications); requirements (Linux with GTK 4 and WebKitGTK 6.0 — `sudo apt install libgtk-4-dev libwebkitgtk-6.0-dev` on Ubuntu 24.04 or newer — Go 1.26+, Node.js, Claude Code for Vedenie, a claude.ai login for Remote Control); install (`make install && make install-app`, or `make install-app AUTOSTART=1` to start hidden in the tray at login) and start ("Stratus" in the app menu, or `stratus-app`); adding projects (known projects from `~/.stratus/data`, or a folder with `.stratus.json` — run `stratus init` there first); opening a project starts its server (logs in `~/.stratus/app/logs/`); closing the window hides it to the tray, and quitting from the tray leaves servers, terminals and Claude sessions running; updating (`stratus update`, or `git pull && make install && make install-app`, then "Reštartovať servery" in the window — terminals and sessions survive); uninstall (`make uninstall-app`); troubleshooting (the app sets `WEBKIT_DISABLE_DMABUF_RENDERER=1`; dictation needs a working microphone in PipeWire or PulseAudio; Remote Control warnings in the "+" menu name the variable or settings file that disables it).

- [ ] **Step 1: Write the README section** and check it renders (`grep -n "Desktop app (stratus-app)" README.md`).

- [ ] **Step 2: Full test run** — `go test ./... && make test-app && (cd frontend && npm test && npm run check)` → all PASS

- [ ] **Step 3: Headless smoke test** (controller; nothing from it is committed). In a scratch directory `$T`:
  1. `cd frontend && npm run build && cd .. && go build -o $T/bin/stratus ./cmd/stratus && git checkout -- cmd/stratus/static`; `make app && cp stratus-app $T/bin/`.
  2. `mkdir -p $T/home/.stratus/app $T/proj && echo '{"port": 49871}' > $T/proj/.stratus.json`; write `$T/home/.stratus/app/projects.json` = `{"projects":[{"root":"$T/proj"}],"last_open":"$T/proj"}` (with `$T` expanded and symlinks resolved).
  3. Start `HOME=$T/home PATH=$T/bin:/usr/bin:/bin dbus-run-session -- xvfb-run -a $T/bin/stratus-app` in the background. If WebKit aborts with "Failed to fully launch dbus-proxy" (bubblewrap blocked in a sandboxed agent shell), add `WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS=1` for this local smoke only — never in code or docs.
  4. Within 30 s `curl -s http://127.0.0.1:49871/api/health` reports `project_root` = `$T/proj` (the window's UI opened the last project and the app started its server), and `$T/home/.stratus/app/logs/proj-*.log` exists.
  5. `curl -s -X POST http://127.0.0.1:49871/api/terminals -d '{"kind":"shell"}'` → 201, then `GET /api/terminals` lists it.
  6. Stop the app by its process id; `curl` health still answers (the server is detached). Then stop the scratch server by the `pid` from health and confirm `pgrep -f "$T"` finds nothing.
  7. `git status --short` shows only intended changes (no `cmd/stratus/static`, no `dist/` files).

- [ ] **Step 4: Commit** — `git commit -am "docs: install and use the stratus-app desktop window"` (README.md and CLAUDE.md)

- [ ] **Step 5: Hand the manual acceptance checklist to the user** (§6.12 stage 2; needs their desktop, microphone and login):
  1. `make install && make install-app`; open "Stratus" from the app menu.
  2. Add two projects: the panel shows live state; opening a stopped project starts its server.
  3. `+` → Vedenie with mode "plán": the tab shows "plán", and claude.ai lists "Vedenie · <project>" under Remote Control.
  4. Switch the tab to "prijímať úpravy" and send a prompt: the badge confirms it. While a permission prompt is open, the badge is locked.
  5. Dictation: the 🎤 button, speak, stop → the transcript reaches the terminal (STT endpoint configured).
  6. Copy and paste in the window's terminal (Copy button, Ctrl+Insert, Ctrl+Shift+V, Shift+Insert).
  7. Hide the window and let a session wait on a permission prompt: a notification appears; clicking it opens the window on that terminal.
  8. Wiki search works in the window.
  9. Quit from the tray: servers and sessions keep running; starting `stratus-app` again shows them.
  10. Install a newer build (`make install`): the banner offers "Reštartovať servery"; after the restart terminals and Claude sessions continue.

### Task 17: Files and images into the terminal

Added on 2026-12-17 at the user's request: documents and images must go into a terminal in the window. Today the dashboard terminal uploads a dropped or pasted image and types its path, refuses every other file ("Only image files are supported"), keeps uploads world-readable in `/tmp/stratus-images`, and no page stops a file dropped outside a terminal from replacing the page (the engine opens the file in its place). The window passes drops to the page because it keeps Wails' `EnableFileDrop` false (GTK4 `disableDND` installs nothing, `linux_cgo.c:599`); `EnableFileDrop` stays false. Claude Code reads images, PDFs, notebooks and text files by path. Ctrl+V reaches Claude Code as `^V` (xterm.js), and Claude Code reads a clipboard image itself with `xclip` (X11) or `wl-clipboard` (Wayland), so that key stays as it is.

**Files:**
- Modify: `api/routes_terminal.go`, `api/server.go` (route); Create: `api/routes_terminal_test.go`
- Create: `frontend/src/lib/fileDrop.ts`, `frontend/src/lib/fileDrop.test.ts`
- Modify: `frontend/src/lib/api.ts`, `frontend/src/components/Terminal.svelte`, `frontend/src/components/Terminal.test.ts`
- Modify: `frontend/src/main.ts`, `frontend/src/app/main.ts`
- Modify: `README.md` (the "Desktop app (stratus-app)" section from Task 16)

**Interfaces:**
- Produces:
```ts
// lib/api.ts (replaces uploadTerminalImage)
export function uploadTerminalFile(file: Blob, filename: string): Promise<{ path: string; filename: string }> // POST /api/terminal/upload, multipart field "file"
// lib/fileDrop.ts
export function shellQuote(path: string): string
export function blockStrayFileDrops(win: Window): () => void // returns the remover
```

Server:
- `POST /api/terminal/upload` (multipart field `file`) and the existing `POST /api/terminal/upload-image` (field `image`, kept for dashboards loaded before an update) share one handler.
- Any file type up to 100 MiB; larger → 413. The part is streamed to disk (`r.MultipartReader`), never buffered whole; a failed upload leaves no file or directory behind.
- Stored as `<uploads>/<randomID()>/<name>`: `<uploads>` = `<os.UserCacheDir()>/stratus/uploads`, directories 0700, files 0600. `<name>` = the base name of the uploaded filename with control characters removed; `""`, `.` and `..` become `file`.
- Answer 200 `{"path": "<absolute path>", "filename": "<name>"}` (the shape the old dashboard reads).
- Each upload first removes the direct children of `<uploads>` whose modification time is more than 7 days old; a failure is logged and never fails the upload.

Dashboard:
- `shellQuote`: the path unchanged when it has only `A–Z a–z 0–9 _ - . / + , : @ %`; otherwise in single quotes, with each `'` written as `'\''`.
- A drop of one or more files of any type on a terminal uploads them one after another and then types their quoted paths into that terminal, joined by single spaces, with one trailing space. A pasted image (the `paste` event) takes the same path, named `paste.<subtype>`. While uploading, the header shows `Nahrávam…`; afterwards the toast says `Súbor: <name>` for one file and `Súbory: <n>` for several; if any upload fails, the toast says `Nahranie zlyhalo: <error>` and nothing is typed. A drop while an upload runs is ignored, as today.
- `blockStrayFileDrops(window)` runs in both pages (`main.ts`, `app/main.ts`). For a `dragover` or `drop` that carries files and that no handler has prevented yet, it calls `preventDefault()`, and on `dragover` sets `dataTransfer.dropEffect = 'none'`: a file dropped outside a terminal leaves the page as it is, and a drop on a terminal still reaches its handler (the window listener runs in the bubbling phase and never stops propagation).
- Ctrl+V, Ctrl+Shift+V and Shift+Insert are unchanged.

README ("Desktop app (stratus-app)", two short points): drag files or images onto a terminal to hand Claude their paths (copies live in `~/.cache/stratus/uploads` for 7 days); Ctrl+V with an image in the clipboard is Claude Code's own paste and needs `sudo apt install xclip` (X11) or `sudo apt install wl-clipboard` (Wayland).

- [ ] **Step 1: Write the failing tests**

```go
// t.Setenv("XDG_CACHE_HOME", t.TempDir()) in each
func TestTerminalUpload_StoresAnyFilePrivately(t *testing.T) // a PDF "spec.pdf" → 200; path is <cache>/stratus/uploads/<32 hex>/spec.pdf, content equal, file 0600, both dirs 0700
func TestTerminalUpload_StripsPathFromName(t *testing.T)     // "../../etc/passwd" → …/<hex>/passwd; ".." → …/<hex>/file
func TestTerminalUpload_TooLarge413(t *testing.T)            // 100 MiB + 1 byte → 413 and no directory left under uploads
func TestTerminalUpload_ImageAliasStillWorks(t *testing.T)   // /api/terminal/upload-image with field "image" → 200, filename in the answer
func TestTerminalUpload_PrunesOldUploads(t *testing.T)       // a dir 8 days old is removed, one 6 days old stays
```
```ts
describe('shellQuote', () => {
  it('should keep a plain path unchanged')            // '/a/b-1_c.png' → '/a/b-1_c.png'
  it('should quote a path with a space')              // '/c/d e.pdf' → "'/c/d e.pdf'"
  it('should escape a single quote')                  // "/x/it's" → "'/x/it'\\''s'"
})
describe('blockStrayFileDrops', () => {
  it('should prevent a file drop nothing else handled')
  it('should leave a drop a handler already prevented to that handler')
  it('should ignore drags without files')
})
// Terminal.test.ts (vi.mock('$lib/api') for uploadTerminalFile)
it('should upload dropped files and type their quoted paths')  // two files → one input "/u/a/b.png '/u/c/d e.pdf' "
it('should type nothing when an upload fails')                 // toast "Nahranie zlyhalo: …", no input frame
it('should accept a dropped PDF')                              // no "Only image files" refusal
```

- [ ] **Step 2: Run** — `go test ./api/ -run TestTerminalUpload -v` and `cd frontend && npx vitest run src/lib/fileDrop.test.ts src/components/Terminal.test.ts` → FAIL (missing handler/functions, refusal of the PDF)

- [ ] **Step 3: Implement** the handler (one `handleTerminalUpload` for both routes; `allowedImageTypes`, `extFromMIME` and `extFromFilename` go if nothing else uses them), `uploadTerminalFile`, `lib/fileDrop.ts`, the Terminal.svelte drop/paste path and the two `blockStrayFileDrops(window)` calls, then the README points.

- [ ] **Step 4: Run** — `go test ./... && cd frontend && npm test && npm run check` → PASS (0 errors, no warnings beyond the baseline of 27)

- [ ] **Step 5: Commit** — `git add api frontend/src README.md && git commit -m "feat(terminal): drop any file into a terminal and keep uploads private"`

Acceptance additions (with Task 16 Step 5): drop a PDF and an image onto the Vedenie terminal → both paths appear and Claude reads them; with `xclip` installed, Ctrl+V with a screenshot in the clipboard → Claude Code shows `[Image #1]`; a file dropped on the project list or a terminal header leaves the window as it is; `ls -ld ~/.cache/stratus/uploads/*` shows `drwx------`.
