# Stage 4b — Koordinátor, real models and usage — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When the user approves a plan, Stratus prepares the flow's worktree and starts a Koordinátor session that carries out the plan with the role agents. The window shows the real model, effort and token usage of every session and agent.

**Architecture:**
- The approval handler starts a terminal of the new kind `coordinator`. The terminal runs `stratus coordinator-run`, which does the following, then replaces itself (exec) with `claude --agent koordinator …`:
  - creates or reuses the flow's git worktree;
  - copies the `.worktreeinclude` files into it;
  - runs the dependency setup.
- Coordinator sessions carry `STRATUS_*` variables. Hooks use them to find the server and the flow, to hold the session to role agents, and to nudge it while plan tasks are unfinished.
- The hooks report:
  - SessionStart `model`, PostModelSwitch and the overriding env vars for each session;
  - for each Agent call, the `resolvedModel` and `usage` from `tool_response`.
- The API aggregates usage by flow, role, difficulty and model. The Agenti tab gets a live list; Tím gets the session check and the usage table.

**Tech Stack:** Go 1.x (module `github.com/MartinNevlaha/stratus-v2`), SQLite, Svelte 5 + TypeScript + vitest, Claude Code hooks (plugin `cmd/stratus/mods/stratus`).

**Spec:** `docs/superpowers/specs/2026-12-16-native-app-design.md`. The sections that apply are §6.4 Realizácia, §6.5, §6.6, §6.7 Agenti and Tím, §6.11 etapa 4, §6.12 etapa 4, §6.15, §6.16 points 3, 4, 5, 8, 9, 10 and 17, §7 and §8. The stage split is in `docs/superpowers/plans/2026-12-17-stage-4a-roles-and-rules.md` ("Scope" and Decision 1).

## Global Constraints

**Coordinator terminal and launch**
- Terminal kind `coordinator`. Label `Koordinátor`, numbered like leads (`Koordinátor 2`). The Remote Control and session name is `Koordinátor · <flow title>`, cut to 60 runes.
- Coordinator env:
  - `STRATUS_ROLE=coordinator`
  - `STRATUS_FLOW_ID=<flow id>`
  - `STRATUS_PORT=<server port>`
  - `STRATUS_PROJECT_ROOT=<project root>`
  - `CLAUDE_CODE_DISABLE_WORKFLOWS=1`
  - `CLAUDE_CODE_DISABLE_FAST_MODE=1`
- Lead terminals get `STRATUS_ROLE=lead`, `STRATUS_PORT` and `STRATUS_PROJECT_ROOT`.
- Coordinator command after setup: `claude --agent koordinator --model <coordinator model> [--effort <coordinator effort>] --permission-mode <coordinator mode> --allow-dangerously-skip-permissions --remote-control <name> --name <name> "<prompt>"`.
- Coordinator prompt (verbatim): `Zrealizuj schválený plán <absolute plan path> skillom superpowers:subagent-driven-development. Flow: <flow id>. Keď Realizácia skončí, pošli výsledok relácii „<lead session name>“ správou cez SendMessage.`
  - When the lead's name is unknown, the last sentence is `Keď Realizácia skončí, pošli výsledok relácii Vedenia tohto projektu; nájdeš ju cez ListAgents.`

**Worktree**
- Path: `<project root>/.stratus/worktrees/<flow id>`. Branch: `flow/<flow id>`, created from the project root's `HEAD`.
- An existing `Flow.Worktree` that differs from the project root and exists on disk is reused with its branch.
- `.worktreeinclude` uses `.gitignore` syntax. A file is copied only if it matches a pattern **and** git ignores it.
- Setup:
  - `.stratus.json` `worktree.setup_commands` is a list of at most 10 entries, each 1–300 characters, with no newline. When it is non-empty, these commands run in the worktree root.
  - When it is empty, Stratus detects setup in the worktree root and in each first-level directory:
    - `go.mod` → `go mod download`
    - `package-lock.json` → `npm ci`
    - `pnpm-lock.yaml` → `pnpm install --frozen-lockfile`
    - `yarn.lock` → `yarn install --frozen-lockfile`
    - `uv.lock` → `uv sync`
    - `poetry.lock` → `poetry install`
  - A failed setup command prints `Príprava: „<cmd>“ zlyhala (<exit>), pokračujem.` and the launch goes on.

**Roles**
- The roles table's lead and coordinator `Setting` gain `mode`, which takes one of `default|acceptEdits|plan|auto|bypassPermissions`. Defaults: lead `default`, coordinator `auto`.
- In coordinator sessions only `navrh-a-plan`, `diagnostika`, `implementacia`, `kontrola` and `Explore` may be launched.

**Nudges**
- At most 3 per flow, sent only while a plan task is not `complete` in the ledger.

**Overriding env vars that the hooks report**
- `CLAUDE_CODE_SUBAGENT_MODEL`
- `CLAUDE_CODE_SUBAGENT_MODEL_FORCE`
- `CLAUDE_CODE_EFFORT_LEVEL`
- `CLAUDE_CODE_SUBAGENT_EFFORT`
- `ANTHROPIC_MODEL`
- `ANTHROPIC_DEFAULT_OPUS_MODEL`
- `ANTHROPIC_DEFAULT_SONNET_MODEL`
- `ANTHROPIC_DEFAULT_HAIKU_MODEL`
- `ANTHROPIC_DEFAULT_FABLE_MODEL`

**Copy and process rules**
- All copy put into sessions is calm, with no MUSÍŠ, NIKDY, MUST or NEVER. UI copy is Slovak; code, comments and commits are English.
- Config endpoints validate bounds and return 400 with a specific message. Errors are wrapped with context.
- Never run `npm run build`. For a bundle check use `npx vite build --outDir /tmp/claude-1000/s/351779857904/scratchpad/vite-4b --emptyOutDir`.

## Decisions (builder, recorded for the user)

1. **Coordinator agent restriction lives in `agent_guard`, not in `tools: Agent(...)`.**
   - Why: a main-thread `tools` list replaces every tool. Listing the tools the coordinator needs (Skill, AskUserQuestion, SendMessage, ListAgents, the task tools, the Stratus MCP tools) by exact name is brittle across Claude Code versions.
   - The hook denies any other agent type, in sessions with `STRATUS_ROLE=coordinator`, with a reason that names the role agents.
   - Cost if wrong: the restriction is a hook (onFailure block), not Claude Code's own refusal.
2. **`koordinator.md` has no `model`, `effort` or `permissionMode`.**
   - Why: the docs do not say that `--model` and `--effort` override an agent's own values under `--agent`. Leaving them out of the definition makes the command line authoritative.
3. **Fast mode is off through `CLAUDE_CODE_DISABLE_FAST_MODE=1`.** There is no documented flag that turns it off for one launch.
4. **Nudges come from Stratus's own Stop hook, not `/goal`.**
   - Why: `/goal` cannot be set from an interactive initial prompt (not documented). A deterministic check against the ledger is cheaper than a model judge.
   - The check nudges only while plan tasks are unfinished, so a finishing menu that waits for the user is never pushed.
5. **Worktree under `.stratus/worktrees/`, created with `git worktree add`, not `claude --worktree`.**
   - Why: `--worktree` cannot name the branch and does no dependency install.
   - Stratus therefore applies `.worktreeinclude` itself, with git's own matching.
6. **The default permission mode is per session role.** The lead and coordinator settings carry one. Agent roles follow their session, because Claude Code ignores a subagent's mode under bypass, acceptEdits and auto.
   - The coordinator defaults to `auto`: unattended work, and rule 3 still asks.
7. **Effort is not reported by Claude Code** for sessions or agents.
   - A session's effort is shown as launched, or as the `CLAUDE_CODE_EFFORT_LEVEL` override.
   - An agent's effort is shown as requested in its launch line.
8. **Agent model and usage come from the parent's PostToolUse on Agent** (`resolvedModel`, `usage`). For background agents, usage comes from the transcript at SubagentStop, as today.
   - The `tool_use_id` of that event re-links a role launch to the right agent. This fixes the oldest-first linking of 4a Decision 5.
9. **Fable credit billing is not shown.** No hook or setting reports it. The fast-mode state is read from `~/.claude/settings.json` `fastMode`.
10. **Approval starts the coordinator automatically.**
    - When it cannot start (claude missing, plan path empty, terminal error), the approval still succeeds. Vedenie is told to run SDD itself.
    - The flow card offers „Spustiť Koordinátora“ for a later retry.

## Review Focus

1. **Approving twice, or approving after a coordinator already runs, starts a second one.** Expected: one coordinator per flow; the second start answers 409 and names the running tab.
2. **A worktree path or branch that already exists from an earlier, ended attempt.** Expected: it is reused, not a failure. A branch that exists without a worktree is checked out into the new worktree.
3. **A coordinator stops for a legitimate question while tasks remain.** Expected: at most 3 nudges per flow; none when no ledger exists yet (SDD not started); none after the ledger is gone.
4. **A session started outside the app** (no terminal, no `STRATUS_ROLE`). Expected: listed as „Spustená mimo appky“, compared with nothing, never treated as a coordinator.
5. **A setup command hangs** (for example `npm ci` waiting on the network). Expected: the user sees it in the coordinator tab and can press Ctrl+C. The run then continues to `claude`, because the setup runs in the foreground of that terminal.

---

### Task 1: Permission mode per session role

**Files:**
- Modify: `roles/table.go` (+ test)
- Modify: `roles/catalog.go` (`Validate`)
- Modify: `api/routes_roles.go`
- Modify: `api/routes_terminals.go` (`leadCommand` caller)
- Modify: `frontend/src/components/RolesTable.svelte`, `frontend/src/components/ModeMenu.svelte`, `frontend/src/lib/types.ts`, and their tests

**Interfaces:**
- Produces:
  - `roles.Setting{Model, Effort, Mode string}`, with `Mode` as `json:"mode,omitempty"`. It is used only on `Lead` and `Coordinator`.
  - `roles.Default()` gives Lead `{opus, high, default}` and Coordinator `{opus, medium, auto}`.
  - `roles.Validate` rejects a `mode` on a role cell, and a lead or coordinator mode outside the five modes. The message is `mode must be one of default, acceptEdits, plan, auto, bypassPermissions`.

- [ ] **Step 1: Failing tests**
  - `TestDefault_SessionModes`
  - `TestValidate_ModeOnlyOnSessionRoles`
  - `TestEffective_ModeLayered`: project coordinator mode `bypassPermissions` wins over global `auto`.
  - `TestRolesPut_BadMode400`
  - vitest:
    - RolesTable shows a mode select for Vedenie and Koordinátor with the Slovak labels ModeMenu uses.
    - ModeMenu preselects the lead mode from `GET /api/roles` when the user has not picked one.
- [ ] **Step 2: Run** `go test ./roles/ ./api/` and `cd frontend && npx vitest run src/components/RolesTable.test.ts src/components/ModeMenu.test.ts`. They should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** them again; they should PASS. Then run `npm run check`.
- [ ] **Step 5: Commit** `feat(roles): a default permission mode for Vedenie and Koordinátor`.

### Task 2: Coordinator terminals

**Files:**
- Modify: `terminal/meta.go`, `terminal/pty.go`, `terminal/host.go` if the env passes through it
- Test: `terminal/kinds_test.go`, `terminal/pty_test.go`

**Interfaces:**
- Produces:
  - `terminal.KindCoordinator = "coordinator"`.
  - `CreateOptions` gains `Env []string`, the extra `NAME=value` pairs the holder and its child get, appended after `holderEnv`, and `FlowID string`.
  - `Info` and the sidecar gain `FlowID string` as `json:"flow_id,omitempty"`, so a restarted server still knows which flow a coordinator tab belongs to.
  - `func (m *Manager) LiveForFlow(flowID string) (Info, bool)`.

- [ ] **Step 1: Failing tests**
  - `TestCreate_CoordinatorEnvAndFlow`: the child sees `STRATUS_ROLE=coordinator`, and `List()` shows kind `coordinator` and the flow id.
  - `TestSidecar_KeepsFlowID`: a new Manager over the same dir lists the flow id.
  - `TestLiveForFlow`.
- [ ] **Step 2: Run** `go test ./terminal/`. It should FAIL.
- [ ] **Step 3: Implement.** Keep the holder protocol unchanged: env and flow id travel in `CreateOptions` and the sidecar, not in the hello.
- [ ] **Step 4: Run** it again; it should PASS.
- [ ] **Step 5: Commit** `feat(terminal): coordinator terminals with their own environment and flow`.

### Task 3: Flow worktree and `stratus coordinator-run`

**Files:**
- Create: `worktree/worktree.go` (+ test)
- Modify: `config/config.go` (+ test)
- Modify: `api/routes_config.go` or wherever `/api/config/release` lives (+ test)
- Modify: `cmd/stratus/main.go` (subcommand and help)

**Interfaces:**
- Produces, in package `worktree`:
  - `func Prepare(ctx context.Context, root, flowID, existing string) (dir, branch string, created bool, err error)`.
    - Reuse rule: when `existing` is non-empty, differs from `root` and is a directory, it returns `existing` and its branch.
    - Otherwise it uses `<root>/.stratus/worktrees/<flowID>` on branch `flow/<flowID>`. It reuses either one if present, adds the worktree to an existing branch, and creates the branch from `HEAD` otherwise.
  - `func CopyIncludes(root, dir string) ([]string, error)`:
    - It reads `<root>/.worktreeinclude`, lists the candidates with `git ls-files --others --ignored --exclude-from=.worktreeinclude`, and keeps those that `git check-ignore --stdin` confirms are ignored.
    - It copies them, keeping their mode, and returns the copied relative paths.
    - A missing `.worktreeinclude` returns nil, nil.
  - `func SetupCommands(dir string, configured []string) []Step`, where `Step{Dir, Command string}`. It follows the detection rules in Global Constraints and is deterministic: root first, then first-level directories in name order.
  - `func Run(ctx context.Context, steps []Step, out io.Writer) []Result`. It runs each step with `sh -c`, streams output, and prints the failure line from Global Constraints.
- Config: `config.WorktreeConfig{SetupCommands []string \`json:"setup_commands"\`}`, under the key `worktree`, with `ValidateWorktreeConfig`. `GET/PUT /api/config/worktree` follows the `/api/config/release` pattern, including 400 on a missing field.
- CLI: `stratus coordinator-run --flow <id> -- <claude argv…>`. It:
  1. reads the flow from `GET /api/flows/{id}` on `STRATUS_PORT`;
  2. runs `Prepare`, `CopyIncludes` and `SetupCommands`/`Run`, printing calm Slovak progress lines: `Worktree: <dir> (vetva <branch>)`, `Skopírované zo .worktreeinclude: <n> súborov`, `Príprava: <cmd>`;
  3. posts `POST /api/flows/{id}/coordinator/ready {"worktree","branch"}`;
  4. does `os.Chdir(dir)`, then `syscall.Exec` of the claude argv.

  On a Prepare error it prints `Worktree sa nepodarilo pripraviť: <err>. Koordinátor sa nespustí.`, posts `ready` with `"error"`, and exits 1.

- [ ] **Step 1: Failing tests.** Each runs in a temp git repo.
  - `TestPrepare_CreatesBranchFromHead`
  - `TestPrepare_ReusesWorktreeAndBranch`
  - `TestPrepare_UsesExistingFlowWorktree`
  - `TestCopyIncludes_OnlyIgnoredMatches`: a tracked file that matches is not copied, an ignored file that does not match is not copied, and an ignored matching `.env` is copied.
  - `TestSetupCommands_DetectsRootAndFirstLevel` (`go.mod` + `frontend/package-lock.json`)
  - `TestSetupCommands_ConfiguredWins`
  - `TestRun_FailureContinues`
  - `TestConfigWorktree_Validation` (11 entries, a 301-char entry, an entry with `\n`, a missing field → 400)
- [ ] **Step 2: Run** `go test ./worktree/ ./config/ ./api/`. It should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** it again; it should PASS.
- [ ] **Step 5: Commit** `feat(worktree): prepare the flow worktree with .worktreeinclude and dependency setup`.

### Task 4: The Koordinátor definition and its agent restriction

**Files:**
- Create: `cmd/stratus/agents/koordinator.md`
- Modify: `hooks/agent_guard.go` (+ test)
- Modify: the agents invariant test that lists the shipped agents
- Modify: the tracked `.claude/agents/` copy, made equal to the embedded file, as Task 3 of 4a did

**Interfaces:**
- `koordinator.md` frontmatter has `name: koordinator` and a one-line `description`. It has no `tools`, `model`, `effort` or `permissionMode` (Decisions 1 and 2). Body (calm, Slovak, at most about 60 lines):
  - It realizes an approved plan with `superpowers:subagent-driven-development` and follows that skill.
  - Where the skill dispatches `general-purpose` agents, it uses the role agents:
    - the implementer → `implementacia`
    - the task, re-review and final reviewers → `kontrola`
    - a design or plan fix → `navrh-a-plan`
    - root-cause work → `diagnostika`
  - Each launch carries the `Stratus: …` line and the model and effort from the roles table, which arrive in the session context.
  - Checklist before ending a turn:
    - every plan task is complete in the ledger;
    - the final review and its single fix wave are done;
    - the finishing step offered the user the options through AskUserQuestion;
    - the result went to Vedenie through SendMessage.
  - Merge, push and deploy follow rule 3: the user approves.
  - The 4a sentence on low effort applies: keep going until the work is done and verify each change with a real check.
- `agent_guard` change: when `os.Getenv("STRATUS_ROLE") == "coordinator"` and `subagent_type` is not one of the five allowed, block without a server call. The reason (verbatim) is `V relácii Koordinátora bežia len agenti rolí a Explore. Namiesto <type> použi implementacia (úlohy), kontrola (kontroly), navrh-a-plan (plán) alebo diagnostika (príčina).`

- [ ] **Step 1: Failing tests**
  - `TestAgentGuard_CoordinatorDeniesGeneralPurpose` (`t.Setenv`)
  - `TestAgentGuard_CoordinatorAllowsExploreWithoutCheck`
  - `TestAgentGuard_LeadUnchanged`
  - `TestKoordinatorDefinition_Frontmatter`: name, no model, effort, tools or permissionMode, and no shouting words.
- [ ] **Step 2: Run** `go test ./hooks/ ./cmd/stratus/`. It should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** it again; it should PASS.
- [ ] **Step 5: Commit** `feat(agents): add the Koordinátor definition and keep its session to role agents`.

### Task 5: Start the coordinator on approval

**Files:**
- Create: `api/routes_coordinator.go` (+ test)
- Modify: `api/routes_flows.go` (approve)
- Modify: `api/routes_terminals.go` (lead env)
- Modify: `flow/flow.go` and `flow/tracker.go` (+ tests)
- Modify: `mcp/tools.go` (flow_approve result text) (+ test)
- Modify: `roles/instruction.go` (session text, + test)
- Modify: `frontend/src/components/FlowCard.svelte` (+ test)

**Interfaces:**
- Consumes:
  - Task 1 `Coordinator` setting
  - Task 2 `KindCoordinator`, `Env`, `FlowID`, `LiveForFlow`
  - Task 3 `stratus coordinator-run`
- Flow gains:
  - `Coordinator *CoordinatorInfo \`json:"coordinator,omitempty"\``, where `CoordinatorInfo{TerminalID, Label, SessionID, StartedAt, Error string; Nudges int}`;
  - `Tracker.SetCoordinator(id string, c CoordinatorInfo) (*Flow, error)`;
  - `Tracker.SetWorktree(id, dir, branch string) (*Flow, error)`.
  - History entries:
    - `Koordinátor spustený v záložke „<label>“`
    - `Worktree pripravený: <dir> (vetva <branch>)`
    - `Koordinátor sa nespustil: <reason>`
- `func (s *Server) startCoordinator(f *flow.Flow) (terminal.Info, error)`:
  - Errors are `errCoordinatorRunning` (carrying the live label), `errNotApproved` (no approval, or a stale one), `errNoPlan`, or a claude-not-found error.
  - It builds the argv from Global Constraints, with `os.Executable()` for `coordinator-run`.
  - The lead session name comes from the flow's `LeadSession` → its `claude_sessions.terminal_id` → the terminal label + ` · ` + `filepath.Base(projectRoot)`.
- Routes:
  - `POST /api/flows/{id}/coordinator` answers 201 `{terminal_id, label}`, or 409 with the Slovak reason for the cases above, or 500.
  - `POST /api/flows/{id}/coordinator/ready` takes `{worktree, branch, error}`, records it and broadcasts `flows_changed`.
- The approve handler, after a successful approval, calls `startCoordinator`. Its response gains `coordinator: {started bool, label, reason}`.
- The flow_approve tool text (verbatim):
  - Started: `Plán je schválený. Realizáciu robí Koordinátor v záložke „<label>“. Výsledok ti pošle správou; plán zatiaľ nerealizuj.`
  - Not started: `Plán je schválený, ale Koordinátor sa nespustil: <reason>. Realizuj plán sám skillom superpowers:subagent-driven-development.`
- `roles.Instruction` gains one calm sentence: `Po schválení plánu Realizáciu robí Koordinátor v novej záložke a výsledok ti pošle správou.`
- FlowCard:
  - With `coordinator.label` it shows the line `Koordinátor: <label>` and the button „Otvoriť terminál“.
  - With an approved plan and no live coordinator (no label, or an `error`) it shows the button „Spustiť Koordinátora“, which posts the route. A 409 shows the server message.

- [ ] **Step 1: Failing tests**
  - `TestApprove_StartsCoordinator`: a fake `lookClaude`. The terminal is created with kind `coordinator`, its argv contains `--agent koordinator --model opus --effort medium --permission-mode auto`, and its env contains the six coordinator variables.
  - `TestStartCoordinator_SecondStart409`
  - `TestStartCoordinator_StaleApproval409`
  - `TestApprove_CoordinatorFailureStillApproves` (claude missing)
  - `TestCoordinatorReady_RecordsWorktree`
  - `TestCoordinatorPrompt_LeadNameUnknown`
  - `TestFlowApproveTool_Texts`
  - vitest: the FlowCard coordinator line and the start button, including the 409 message.
- [ ] **Step 2: Run** `go test ./api/ ./flow/ ./mcp/ ./roles/` and the vitest file. They should FAIL.
- [ ] **Step 3: Implement.** The coordinator terminal uses the same `leadUnset` list as leads, so Remote Control blockers are dropped. Lead terminals also get `STRATUS_ROLE=lead`, `STRATUS_PORT` and `STRATUS_PROJECT_ROOT`.
- [ ] **Step 4: Run** them again; they should PASS.
- [ ] **Step 5: Commit** `feat(flow): start Koordinátor in the flow worktree when the plan is approved`.

### Task 6: Coordinator session identity and nudges

**Files:**
- Modify: `hooks/agent_activity.go` (+ test)
- Create: `hooks/coordinator_stop.go` (+ test)
- Modify: `cmd/stratus/main.go` (register)
- Modify: `cmd/stratus/mods/stratus/hooks/hooks.json` (Stop → `coordinator_stop`)
- Modify: `api/routes_coordinator.go` (+ test)
- Modify: `flow/tracker.go` (+ test)

**Interfaces:**
- **SessionStart.** When the env has `STRATUS_ROLE=coordinator` and `STRATUS_FLOW_ID`, `agent_activity` adds `role` and `flow_id` to the session event. The server then:
  - attaches the session to the flow (`flow_sessions`);
  - sets `Coordinator.SessionID`.

  So `RunningForSession` finds the flow for the coordinator's own agents.
- **Hook `coordinator_stop`** (Stop). It acts only in coordinator sessions and calls `POST /api/flows/{id}/nudge {"session_id"}`.
  - When the server answers `{"nudge": true, "reason": "…"}`, the hook continues the session: exit 2 with the reason on stderr.
  - Otherwise, and on any error, it allows. Nudging is help, not a rule.
- **`Tracker.Nudge(id string) (reason string, ok bool, err error)`**:
  - It returns ok only when all of these hold: the flow is running, it has a ledger, some plan task is not complete, and `Coordinator.Nudges < 3`.
  - On ok it increments `Nudges` and writes the history entry `Pripomienka Koordinátorovi (<n>/3)`.
  - The reason (verbatim) is `Realizácia ešte nie je hotová: chýbajú úlohy <comma list>. Pokračuj podľa záznamu SDD. Ak potrebuješ rozhodnutie používateľa, opýtaj sa cez AskUserQuestion.`

- [ ] **Step 1: Failing tests**
  - `TestSessionStart_CoordinatorAttachesToFlow`
  - `TestNudge_OnlyWhileTasksOpen`: no ledger → no nudge; 2 of 3 complete → nudge naming task 3; all complete → none.
  - `TestNudge_CapThree`
  - `TestCoordinatorStop_LeadSessionNoRequest`
  - `TestCoordinatorStop_ServerDownAllows`
  - `TestHooksJSON_CoordinatorStop`
- [ ] **Step 2: Run** `go test ./hooks/ ./flow/ ./api/ ./cmd/stratus/`. It should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** it again; it should PASS.
- [ ] **Step 5: Commit** `feat(flow): know the coordinator session and nudge it while plan tasks remain`.

### Task 7: Real model, effort and overrides of sessions

**Files:**
- Modify: `hooks/handler.go` (`HookEvent`: `Model`, `FromModel`, `ToModel`, `Source`)
- Modify: `hooks/agent_activity.go` (+ test)
- Modify: `cmd/stratus/mods/stratus/hooks/hooks.json` (PostModelSwitch → `agent_activity`)
- Modify: `db/claude_sessions.go` (+ test)
- Modify: `db/db.go` (migrations)
- Modify: `api/routes_sessions.go` (+ test)
- Create: `api/routes_session_check.go` (+ test)

**Interfaces:**
- **Session event payload** gains:
  - `model`: from SessionStart `model`, or PostModelSwitch `to_model` with `event: "model_switch"`;
  - `role`: from `STRATUS_ROLE`;
  - `overrides`: the `NAME=value` of the set Global Constraints variables, in list order;
  - `transcript_path`.
- **`claude_sessions`** gains `model`, `role`, `overrides` (JSON) and `tokens_in`/`tokens_out` (INTEGER DEFAULT 0), with `ALTER TABLE` lines in `migrations`.
  - `model_switch` is a valid session event that updates `model` only.
  - On `stop` and `session_end` the server reads the session transcript's usage with the existing `readAgentTranscript`. It does this at most once a minute per session, plus always at end, and stores the totals.
- **`GET /api/sessions/check`** returns `{sessions: [{session_id, terminal_label, role, model, expected_model, expected_effort, launched_effort, overrides, mismatch: [..], tokens_in, tokens_out, outside_app}], fast_mode_user: bool}`.
  - `expected` comes from the roles table's lead or coordinator.
  - `mismatch` holds Slovak lines:
    - `Model nesedí s tabuľkou: čakal sa <alias>, relácia hlási <model>.` A model id matches when it contains the alias, case-insensitive.
    - `Prepísané premennou <NAME>=<value>.`
  - `outside_app` is true when the session has no terminal or no role; such sessions get no `expected` and no mismatch.
  - `launched_effort` is the effort in the terminal's argv. Terminal meta keeps the requested `model`/`effort`: add `Model`, `Effort` to `CreateOptions`/`Info`/sidecar, following Task 2's FlowID.
  - `fast_mode_user` is `~/.claude/settings.json` `fastMode == true`.

- [ ] **Step 1: Failing tests**
  - `TestSessionEvent_ModelRoleOverrides` (`t.Setenv` on two variables)
  - `TestModelSwitch_UpdatesModel`
  - `TestSessionCheck_MismatchAndOutsideApp`
  - `TestSessionCheck_FastModeFromUserSettings` (temp HOME)
  - `TestSessionUsage_FromTranscript` (fixture JSONL)
  - `TestHooksJSON_PostModelSwitch`
- [ ] **Step 2: Run** `go test ./hooks/ ./db/ ./api/ ./cmd/stratus/`. It should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** it again; it should PASS.
- [ ] **Step 5: Commit** `feat(sessions): record the real model, overrides and usage of every session`.

### Task 8: Real model and usage of agents, and usage by flow and role

**Files:**
- Modify: `hooks/agent_activity.go` (+ test)
- Modify: `hooks/handler.go` (`ToolResponse json.RawMessage \`json:"tool_response,omitempty"\``)
- Modify: `api/routes_workflow_agents.go` and `api/routes_roles_check.go` (+ tests)
- Modify: `db/workflow_agents.go` (+ test)
- Modify: `db/db.go` (migrations)
- Create: `api/routes_usage.go` (+ test)

**Interfaces:**
- **Hook.** The main thread's PostToolUse of `Agent`/`Task` posts `{"event":"result","session_id","tool_use_id","agent_id":tool_response.agentId,"resolved_model","usage":{input,output,cache_creation,cache_read}}` to the agent-event route. Usage is absent for `status: async_launched`.
- **`workflow_agents`** gains `role`, `difficulty`, `model`, `effort` and `tool_use_id`. Today's start-time role link (4a) writes `role`/`difficulty`/`effort` and the requested `model`.
- **`result` event.** It finds the launch by `tool_use_id`.
  - When that launch was linked to a different agent, it moves the role fields to `agent_id` and clears them on the wrong row.
  - It sets `model = resolved_model`, and sets the tokens when usage is present.
- **`GET /api/usage?days=30`** (1..365, else 400) returns:
  - `{agents: [{flow_id, flow_title, role, difficulty, model, count, tokens_in, tokens_out}], sessions: [{role, model, flow_id, tokens_in, tokens_out}]}`;
  - grouped and sorted by `tokens_in+tokens_out` descending;
  - with tokens_in = input + cache_creation + cache_read, as today's usage.

- [ ] **Step 1: Failing tests**
  - `TestAgentResult_SetsResolvedModelAndUsage`
  - `TestAgentResult_RelinksByToolUseID`: two launches of `implementacia`; the second agent starts first; after both results each row has its own task.
  - `TestAgentResult_BackgroundKeepsTranscriptUsage`
  - `TestUsage_GroupsByFlowRoleDifficultyModel`
  - `TestUsage_DaysBounds400`
- [ ] **Step 2: Run** `go test ./hooks/ ./db/ ./api/`. It should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** it again; it should PASS.
- [ ] **Step 5: Commit** `feat(agents): record each agent's resolved model and usage by flow, role and level`.

### Task 9: Agenti live list and Tím sessions and usage

**Files:**
- Modify: `frontend/src/routes/Agents.svelte`
- Modify: `frontend/src/components/MissionControl.svelte`
- Modify: `frontend/src/routes/Overview.svelte`
- Modify: `frontend/src/routes/Team.svelte`
- Create: `frontend/src/components/SessionsCheck.svelte` and `frontend/src/components/UsageTable.svelte`
- Modify: `frontend/src/lib/{api,types}.ts`
- Tests: vitest for each

**Interfaces:**
- Consumes: Task 7 `GET /api/sessions/check`, Task 8 rows and `GET /api/usage`, and the 4a `/api/workflow-agents` role fields.
- **Agenti tab.** The first view is `Živé`, before the definitions views.
  - Sessions list: each row shows label, role, model, state, then the tokens.
  - Below it, MissionControl, moved out of Overview. Each running row shows `<role label> · úloha 6 · náročná · <model>/<effort>`, the last tool and the time; finished rows show the verdict and tokens. Rows of non-role agents show type and model.
- **Tím.** Under the roles table add two sections.
  - `Relácie` (SessionsCheck):
    - one line per session: label, role, model, effort, tokens;
    - the mismatch lines in an attention color;
    - `Spustená mimo appky` for outside sessions;
    - one line when `fast_mode_user` is true: `Fast mode je v nastaveniach používateľa zapnutý; Koordinátor ho má vypnutý.`
  - `Spotreba za 30 dní` (UsageTable):
    - an agents table (flow, rola, stupeň, model, počet, tokeny);
    - a sessions table (rola, model, flow, tokeny);
    - tokens formatted like MissionControl.
- A failed request in any of these shows one muted line and logs `console.error`. Nothing is swallowed.

- [ ] **Step 1: Failing tests** in vitest:
  - the Agenti `Živé` view lists sessions and a role row;
  - Overview no longer renders MissionControl;
  - SessionsCheck shows the mismatch, outside-app and fast-mode lines;
  - UsageTable groups render;
  - the error line appears on a 500 in each.
- [ ] **Step 2: Run** `npx vitest run`. It should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** it again; it should PASS. Then run `npm run check` and the scratchpad vite build.
- [ ] **Step 5: Commit** `feat(frontend): live agents with roles and models, sessions check and usage in Tím`.

### Task 10: Rule 3 follow-ups from 4a

**Files:**
- Modify: `release/release.go` (+ test)
- Modify: `hooks/release_guard.go` (+ test)
- Modify: `cmd/stratus/main.go` (refresh note) (+ test)

**Interfaces and fixes** (each from the 4a final review, now load-bearing because the coordinator runs in a worktree):
1. Deploy entries come from `<STRATUS_PROJECT_ROOT>/.stratus.json` when that variable is set. Otherwise they come from the nearest `.stratus.json` walking up from cwd, then from `CLAUDE_PROJECT_DIR`. A coordinator in a worktree without `.stratus.json` must still guard deploy commands.
2. Merge-main detection:
   - when a `cd` target is unknown, or a segment runs in a subshell, a later merge counts as merge-main if cwd or any directory tracked so far is on the main branch;
   - the directory resets at `)`;
   - `checkedOut` is keyed by the resolved path.
   - Tests: `(cd /feat && git status) && git merge feature` on main → merge-main; `cd /feat && cd - && git merge feature` → merge-main; `git checkout main && git -C "$PWD" merge feature` → merge-main.
3. The whole-command grant `allow` rejects any `>`/`<` redirect except `2>&1` and `>/dev/null`/`2>/dev/null`. `git push origin main > ~/.bashrc` gets a plain continue.
4. A deploy grant allows only a segment equal to the entry, or the entry followed by arguments that contain no `-f`, `--file`, `--makefile`, `-C`, `--directory`, `--eval`, `-E` or `VAR=` word. Otherwise it gets a plain continue. Test: `make release -f x.mk` → continue.
5. The refresh/init note also names `phase_guard` when it is missing.

- [ ] **Step 1: Failing tests** for items 1–5, named `TestDeployEntries_FromProjectRootEnv`, `TestDetectAll_SubshellAndCdDash`, `TestReleaseGuard_GrantRejectsRedirect`, `TestReleaseGuard_DeployGrantRejectsFileArgs` and `TestInactiveRulesNote_PhaseGuard`.
- [ ] **Step 2: Run** `go test ./release/ ./hooks/ ./cmd/stratus/`. It should FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** it again; it should PASS.
- [ ] **Step 5: Commit** `fix(release): guard deploys from worktrees, more merge forms, no redirects or file args under a grant`.

### Task 11: Docs and end to end

**Files:**
- Modify: `README.md`, `CLAUDE.md`
- Modify: `scripts/flow-smoke.sh`

- [ ] **Step 1: Docs.**
  - README and CLAUDE.md describe: the coordinator launch on approval, the worktree and `.worktreeinclude`, `worktree.setup_commands`, the coordinator env and restriction, nudges, the per-role permission mode, the Agenti `Živé` view, and the Tím sessions and usage.
  - They also list the new endpoints: `/api/flows/{id}/coordinator`, `…/coordinator/ready`, `…/nudge`, `/api/sessions/check`, `/api/usage`, `/api/config/worktree`.
  - They list the new hooks: `coordinator_stop`, and PostModelSwitch on `agent_activity`.
- [ ] **Step 2: Extend the smoke.** It runs in its own server and temp project, as in 4a.
  - **Setup:**
    - a fake `claude` on the server's PATH that writes its argv, cwd and the `STRATUS_*`/`CLAUDE_CODE_*` env to a file and sleeps;
    - a temp git repo with `.worktreeinclude` (`.env`) and an ignored `.env`;
    - a flow with a plan and an approval, made through the API as the 3b smoke does.
  - **Check:**
    - a coordinator terminal appears;
    - the fake claude's file shows cwd `<root>/.stratus/worktrees/<flow>`, `--agent koordinator`, `--permission-mode auto` and `STRATUS_ROLE=coordinator`;
    - `.env` exists in the worktree;
    - `GET /api/flows/{id}` shows the coordinator label and the worktree;
    - a second `POST …/coordinator` answers 409;
    - `stratus hook agent_guard` with `STRATUS_ROLE=coordinator` and `general-purpose` exits 2;
    - `stratus hook coordinator_stop` with an open task gives exit 2 three times, then exit 0;
    - `pgrep -f 'stratus serve'` is unchanged.
  - **Cleanup:** close the coordinator terminal through `DELETE /api/terminals/{id}` before the server stops.
- [ ] **Step 3: Run** the suites:
  - `go vet ./...`
  - `go test -race ./...`
  - `go build ./...`
  - `cd frontend && npx vitest run && npm run check`
  - `bash scripts/flow-smoke.sh`, which should print OK
  - `claude plugin validate cmd/stratus/mods/stratus`
- [ ] **Step 4: Commit** `test: check the coordinator launch, its rules and nudges end to end`.
