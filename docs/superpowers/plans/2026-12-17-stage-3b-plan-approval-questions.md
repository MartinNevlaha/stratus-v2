# Stage 3b: Plan Card, Approval and Questions in the Window — Implementation Plan

> **For agentic workers:** Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stage 3 is finished in this plan.
- The flow card shows the plan's tasks with difficulty levels, and the user can change those levels until the plan is approved.
- The user approves the plan through Claude Code's own permission prompt, via the MCP tool `flow_approve`.
- Claude's questions (AskUserQuestion) and permission requests appear in Prehľad under „Čaká na teba“. Questions can be answered there by click.
- The flow knows its branch and worktree.
- A brainstorming run that happens before `flow_start` still counts.
- The HUD follows flows instead of the removed workflows.

**Architecture:**
- **Flow model.** The `flow` package gets difficulty parsing, an approval record and per-session memory of work done before a flow exists.
- **Waits.** A new in-memory `waits` package holds open questions and permission requests. `api/routes_waits.go` exposes it, and the session events the hooks already send close its entries.
- **Questions.** A new hook `ask_question` (PreToolUse on AskUserQuestion) opens a question. While the window is connected it holds the question and long-polls the server for the answer. It returns the answer through `permissionDecision: "allow"` with `updatedInput.answers`; otherwise it lets the question through to the terminal.
- **Approval.** `flow_approve` carries `_meta["anthropic/requiresUserInteraction"]: true`, so Claude Code asks the user in every permission mode.

**Tech Stack:** Go 1.26 (pure Go), Svelte 5 + TypeScript + Vitest, Claude Code hooks and MCP (Claude Code ≥ 2.1.199 for the MCP annotation; installed 2.1.352).

**Spec:** `docs/superpowers/specs/2026-12-16-native-app-design.md`. Sections: §6.4, §6.5 (Stupne náročnosti, Kto určí stupeň), §6.6 rule 1 and „Kde sa schvaľuje“, §6.7 Prehľad, §6.11 stage 3, §6.14, §8 („Hook drží otázku pre okno“, „Model vyplní odpovede do AskUserQuestion sám“), §7 („Úprava statusline a HUD na flow“).

**Built on:** branch `stage-3a-superpowers-flow` (07ca397). Read `flow/`, `api/routes_flows.go` and `hooks/agent_activity.go` there before starting.

## Probe done before this plan (spec §7, §8 „overiť skúškou na začiatku etapy 3“)

On 2026-12-17, an interactive `claude --model haiku` session (Claude Code 2.1.352) ran with a PreToolUse hook on AskUserQuestion. The hook returned this:

```json
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"questions":<the original array>,"answers":{"<question text>":"Blue"}}}}
```

Results:
- Claude Code printed „Answered Claude's questions: Which color do you prefer? → Blue“, and the model continued with `CHOSEN=Blue`.
- The hook's `tool_input` held only `questions`. The model did not fill `answers` itself.
- In `claude -p` without a permission host, AskUserQuestion is not offered at all, so end-to-end checks of this path need an interactive session.
- The docs (code.claude.com/docs/en/hooks, …/mcp, …/permission-modes) confirm two more facts. First, `answers` maps question text to the chosen label, and multi-select answers join labels with `", "`. Second, an MCP tool with `_meta["anthropic/requiresUserInteraction"]: true` prompts on every call, even in `auto` and `bypassPermissions`, and a hook `allow` cannot skip that prompt.

## Global Constraints

- Everything in the stage 3a plan's Global Constraints still holds:
  - pure Go, with no new module dependency;
  - hooks fail open;
  - calm injected text;
  - Slovak UI and English code;
  - error wrapping;
  - TDD with `Test<Function>_<Scenario>` / `it('should … when …')`;
  - the step keys and labels.
- **Difficulty levels**, as key, Slovak label and plan word:
  - `simple` — „jednoduchá“
  - `normal` — „bežná“
  - `hard` — „náročná“
  - The plan line is `**Náročnosť:** <stupeň> — <dôvod na jeden riadok>`.
  - Accepted words, case-insensitive, with or without diacritics:
    - jednoduchá, simple, easy → `simple`;
    - bežná, normal, standard, medium → `normal`;
    - náročná, hard, complex, difficult → `hard`.
  - A task without a level counts as `normal` and the card says so (§6.5).
- **Approval.**
  - It is recorded only when the MCP tool `flow_approve` runs.
  - Its `tools/list` entry carries `"_meta": {"anthropic/requiresUserInteraction": true}`, where the value is the JSON boolean `true`.
  - Stratus never approves, answers or writes into a terminal by itself (§6.6).
- **Question wait.**
  - Setting `questions.wait_seconds` in `.stratus.json`: default `60`, allowed `0..600`.
  - `0` means questions go straight to the terminal.
  - A question is held only while at least one dashboard WebSocket client is connected (the app window or a browser tab), and it is released within about 2 s after the last client leaves (§6.14).
- **Hook timeout.** The `ask_question` entry in `hooks.json` has `"timeout": 660`. That is the 600 s maximum wait plus grace, under Claude Code's 600 s default being lifted by the explicit value.
- **Slovak copy, used verbatim:**
  - Section title „Čaká na teba“.
  - Buttons:
    - „Odpovedať v termináli“
    - „Otvoriť terminál“
    - „Odoslať odpoveď“
    - „Iná odpoveď…“
  - Approval lines:
    - „Plán schválený <HH:MM> · <summary>“
    - „Čaká na schválenie: Vedenie zavolá flow_approve a Claude Code sa ťa opýta v termináli.“
  - Warnings:
    - „Niektoré úlohy nemajú stupeň náročnosti, berú sa ako bežné.“
    - „Plán sa po schválení zmenil; treba ho schváliť znova.“
    - „Realizácia beží bez schváleného plánu.“

## Decisions this plan makes (builder's calls, §7)

1. **Approval is recorded by the API call `flow_approve` makes.** The call only runs after the user's yes, and Claude Code forces that prompt in every mode. A model with Bash could still `curl` the endpoint itself. Blocking Realizácia without approval is stage 4 (hook on the Agent tool). In 3b, Realizácia without approval only puts a warning on the card.
2. **"The window is open" means at least one dashboard WebSocket client is connected.** A browser tab counts, because the user sees the card there too.
3. **Waits live in memory.** If the server restarts, they are dropped; a held hook then gets an error and falls back to the terminal.
4. **Difficulty changes are stored on the flow** (`difficulty_overrides`), not written into the plan file. Re-reading the plan keeps them.
5. **A plan that changes after approval** makes the approval stale (warning). Difficulty becomes editable again, and `flow_approve` can be called again.
6. **Work done before `flow_start`.** For each session the tracker remembers, for 12 hours and for at most 500 sessions:
   - the last Ujasnenie/Príčina skill it ran without a flow;
   - the spec it wrote without a flow.
   The next flow that session starts or auto-creates marks that step done and takes the spec. This fixes the item parked in 3a.
7. **Branch and worktree** come from the ledger path, or from the plan path while there is no ledger. Stratus reads `<root>/.git` (a file `gitdir: …` in a worktree, or a directory) and then `HEAD`. It runs no git process.
8. **The HUD shows this session's running flow only:** title, step, tasks and approval. The workflow actions (abort, phase), Autopilot and the `/resume` hint go, because they target removed skills.

## Review Focus

- **Multi-question answers from the window.** A question with several sub-questions, or with multiSelect, answered from the window must arrive keyed by the exact question text, with multi-select labels joined by `", "`. Tests: Task 5 `TestStoreAnswer_MultiSelectJoined` and Task 9 WaitCard test.
- **Window closes while a question is held.** The question must be released to the terminal within about 2 s, not after the full wait. Test: Task 6 `TestHandleAwaitWait_ReleasesWhenNoClients`.
- **Server unreachable while the hook holds.** The hook must allow at once, so the terminal shows the question. Test: Task 7 `TestAskQuestion_ServerDownAllows`.
- **Subagent tool events.** A subagent's tool events (same `session_id`, own `agent_id`) must not close the lead's held question. Test: Task 5 `TestStoreCloseTool_OtherAgentKeepsQuestion`.
- **Plan edited after approval.** The approval goes stale and difficulty becomes editable again. Test: Task 2 `TestFlowApplyPlan_ChangedAfterApprovalMarksStale`.

---

### Task 1: Difficulty levels in plans

**Files:**
- Modify: `flow/catalog.go`, `flow/superpowers.go` (ParsePlanTasks), `flow/flow.go` (Task, Flow, ApplyPlan, warnings)
- Create: `flow/testdata/plan-difficulty.md`. It has three tasks:
  - Task 1: `**Náročnosť:** jednoduchá — jeden súbor`
  - Task 2: `- **Náročnosť**: narocna - migrácia dát` (list item, colon outside the bold, no diacritics, hyphen)
  - Task 3: no line
- Test: `flow/catalog_test.go`, `flow/superpowers_test.go`, `flow/flow_test.go`

**Interfaces:**
- Produces:
  - `type Difficulty string`; consts `Simple Difficulty = "simple"`, `Normal = "normal"`, `Hard = "hard"`
  - `func ParseDifficulty(word string) (Difficulty, bool)` accepts the words from Global Constraints.
  - `func (d Difficulty) Label() string` returns „jednoduchá“, „bežná“ or „náročná“.
  - `PlanTask` gains `Difficulty Difficulty` and `DifficultyReason string`.
  - `Task` gains:
    - `Difficulty Difficulty json:"difficulty"`
    - `DifficultyReason string json:"difficulty_reason,omitempty"`
    - `DifficultyBy string json:"difficulty_by"`, one of `"plan"`, `"default"` or `"používateľ"`
  - `Flow` gains `DifficultyOverrides map[int]Difficulty json:"difficulty_overrides,omitempty"`.
  - Warning const `warnNoDifficulty = "Niektoré úlohy nemajú stupeň náročnosti, berú sa ako bežné."`

- [ ] **Step 1: Write the failing tests**
  - `TestParseDifficulty_Synonyms`: every word in Global Constraints maps to its key, including upper case and words without diacritics. `"x"` gives `false`.
  - `TestParsePlanTasks_Difficulty`: on the testdata plan, task 1 is `simple`/„jeden súbor“, task 2 is `hard`/„migrácia dát“, task 3 has `""`/`""`. The level line is searched only between a task heading and the next task heading, and lines inside code fences are skipped, as headings already are.
  - `TestFlowApplyPlan_DefaultDifficultyWarns`:
    - Task 3 has `Difficulty == Normal` and `DifficultyBy == "default"`, and the flow has `warnNoDifficulty`.
    - The same plan with all levels present clears the warning.
  - `TestFlowApplyPlan_OverrideWins`: with `DifficultyOverrides{3: Hard}`, task 3 is `Hard` with by `"používateľ"`, and the override survives a second `ApplyPlan`.
- [ ] **Step 2: Run** `go test ./flow/ -run 'Difficulty|ApplyPlan'`. Expected: FAIL (undefined symbols).
- [ ] **Step 3: Implement.**
  - The line pattern accepts `**Náročnosť:**`, `**Náročnosť**:`, `**Narocnost:**` and `**Difficulty:**`. A list marker `-`/`*` is optional.
  - The separator between the level and the reason is `—`, `–` or `-`.
  - An unknown word counts as missing.
- [ ] **Step 4: Run** `go test -race ./flow/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Read difficulty levels from plan tasks`.

### Task 2: Approval and difficulty edits

**Files:**
- Modify: `flow/flow.go`, `flow/tracker.go`
- Test: `flow/flow_test.go`, `flow/tracker_test.go`

**Interfaces:**
- Consumes: Task 1 `Difficulty`, `ParseDifficulty`, `DifficultyOverrides`.
- Produces:
  - `type Approval struct{ At, By, Summary, PlanRel, PlanSHA string; Tasks int; Stale bool }`. JSON tags: `at`, `by`, `summary`, `plan_rel`, `plan_sha`, `tasks`, `stale,omitempty`.
  - `Flow.Approval *Approval json:"approval,omitempty"`
  - `var ErrConflict = errors.New("conflict")`, next to `ErrInvalid` and `ErrNotFound`.
  - `func (f *Flow) Approve(summary, at string) error`
    - Returns `ErrInvalid` (wrapped) when the flow has no plan or no tasks.
    - Returns `ErrConflict` when it is approved and not stale.
    - Otherwise it sets `Approval{By: "používateľ", PlanSHA: hex sha256 of PlanContent, Tasks: len(Tasks), PlanRel}` and appends history `{By: "používateľ", Change: "plán schválený", Reason: summary}`.
    - It removes `warnStaleApproval` and `warnNoApproval`.
  - `func (f *Flow) SetDifficulty(index int, d Difficulty, at string) error`
    - Returns `ErrConflict` when the approval exists and is not stale.
    - Returns `ErrInvalid` for an unknown task index.
    - Otherwise it sets the override, updates the task, and appends history `{By: "používateľ", Change: "stupeň úlohy <N>: <old label> → <new label>"}`.
  - `func (t *Tracker) Approve(id, summary string) (*Flow, error)`: running flows only (else `ErrInvalid`); summary 1–500 runes.
  - `func (t *Tracker) SetDifficulty(id string, index int, difficulty string) (*Flow, error)`: `difficulty` must be exactly one of the keys `simple`, `normal` or `hard`, else `ErrInvalid`.
  - Warning consts:
    - `warnStaleApproval = "Plán sa po schválení zmenil; treba ho schváliť znova."`
    - `warnNoApproval = "Realizácia beží bez schváleného plánu."`

- [ ] **Step 1: Write the failing tests**
  - `TestFlowApprove_RecordsPlanHash`: sets the approval fields and the history entry.
  - `TestFlowApprove_NoPlanInvalid`
  - `TestFlowApprove_TwiceConflicts`
  - `TestFlowSetDifficulty_AfterApprovalConflicts`
  - `TestFlowSetDifficulty_UnknownTaskInvalid`
  - `TestFlowApplyPlan_ChangedAfterApprovalMarksStale`: changed content gives `Stale == true` and `warnStaleApproval`. After that, `SetDifficulty` succeeds and `Approve` succeeds again and clears the warning.
  - `TestFlowApplyPlan_SameContentKeepsApproval`
  - `TestTrackerObserve_ImplementWithoutApprovalWarns`: the implement skill on an unapproved flow adds `warnNoApproval`, and a later `Approve` removes it.
  - `TestTrackerApprove_ClosedFlowInvalid`
  - `TestTrackerSetDifficulty_BadKeyInvalid` (`"bežná"` is rejected: the API takes keys).
- [ ] **Step 2: Run** `go test ./flow/ -run 'Approve|Difficulty|Stale|WithoutApproval'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `ApplyPlan` compares the sha256 of the new content with `Approval.PlanSHA`.
  - `skillRan` adds `warnNoApproval` when it starts `Implement` while `Approval == nil || Approval.Stale`.
  - The tracker methods follow the `SetSteps` pattern (lock, load, mutate, save, publish).
- [ ] **Step 4: Run** `go test -race ./flow/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Record plan approval and difficulty edits on the flow`.

### Task 3: Branch, worktree and work done before the flow

**Files:**
- Create: `flow/git.go`
- Modify: `flow/flow.go` (fields), `flow/tracker.go` (pre-flow memory, auto-create design from args)
- Test: `flow/git_test.go`, `flow/tracker_test.go`

**Interfaces:**
- Produces:
  - `Flow.Branch string json:"branch,omitempty"` and `Flow.Worktree string json:"worktree,omitempty"`
  - `func gitBranch(root string) string` returns the branch name from `refs/heads/<name>`, or `""` when HEAD is detached or unreadable. It reads `<root>/.git`, which is either a directory or a file `gitdir: <dir>` (relative paths resolve against root), and then `HEAD` in that git dir.
  - Tracker:
    - an unexported `pre map[string]preFlow`, where `preFlow{step StepKey; designPath, designRel string; at time.Time}`;
    - TTL `12 * time.Hour`;
    - cap 500, dropping the oldest;
    - the clock injectable through the existing tracker time source. If there is none, add a `now func() time.Time` field that `NewTracker` sets to `time.Now`.

- [ ] **Step 1: Write the failing tests**
  - `TestGitBranch_Directory`
  - `TestGitBranch_WorktreeFile` (a `.git` file with a relative `gitdir:`)
  - `TestGitBranch_Detached` (a sha in HEAD gives `""`)
  - `TestTrackerObserve_LedgerSetsWorktreeAndBranch`:
    - A ledger write under `<tmp>/wt/.superpowers/sdd/x/progress.md` sets `Worktree == <tmp>/wt` and `Branch == "feat"` (`<tmp>/wt/.git` → HEAD `ref: refs/heads/feat`).
    - A later plan write from the main checkout does not overwrite them.
  - `TestTrackerStart_TakesBrainstormingBeforeStart`:
    - In session S, without a flow: a brainstorming skill event, then a file event writing `docs/superpowers/specs/a.md`.
    - Then `Start` with steps clarify, plan.
    - Expected: clarify is `done`, `DesignRel == "docs/superpowers/specs/a.md"`, and the history has `{By: "stratus", Change: "Ujasnenie prebehlo pred založením flow"}`.
  - `TestTrackerObserve_AutoFlowTakesSpecFromArgs`: writing-plans with args `docs/superpowers/specs/a.md` (file exists) auto-creates a flow whose `DesignRel` is that path.
  - `TestTrackerStart_PreFlowMemoryExpires`: after 13 h on the injected clock, nothing is taken.
- [ ] **Step 2: Run** `go test ./flow/ -run 'GitBranch|Worktree|BeforeStart|SpecFromArgs|Expires'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - The root is the absolute path minus its repo-relative part from `ClassifyPath`.
  - Once a ledger has set them, only a ledger sets `Worktree` and `Branch`.
  - The pre-flow memory is consumed only when a flow is created (Start's new-flow path and auto-create), not on adopt or join.
  - The history change text is `"<Label> prebehlo pred založením flow"`.
- [ ] **Step 4: Run** `go test -race ./flow/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Know the flow's branch and worktree and the work done before it`.

### Task 4: Approval and difficulty over API and MCP, and the instructions

**Files:**
- Modify:
  - `api/routes_flows.go` (two routes; `flowError` maps `flow.ErrConflict` → 409)
  - `mcp/server.go` (`Tool.Meta`)
  - `mcp/tools.go` (`flow_approve`)
  - `mcp/server.go` instructions
  - `hooks/flow_context.go` (`flowInstruction`, `runningFlowLine`)
  - `README.md` and `CLAUDE.md` flow sections
- Test: `api/routes_flows_test.go`, `mcp/server_test.go` (or the existing tools test file), `hooks/flow_context_test.go`

**Interfaces:**
- Consumes: Task 2 `Tracker.Approve` and `Tracker.SetDifficulty`.
- Produces:
  - `POST /api/flows/{id}/approve` with body `{"summary": "…"}`.
    - Returns 200 with the flow.
    - Returns 400 when there is no plan or tasks, or the summary is bad.
    - Returns 404 for an unknown flow.
    - Returns 409 when it is already approved.
  - `PUT /api/flows/{id}/tasks/{index}/difficulty` with body `{"difficulty": "simple|normal|hard"}`.
    - Returns 200 with the flow.
    - Returns 400 for a bad key or index.
    - Returns 404 for an unknown flow.
    - Returns 409 when the flow is approved.
  - `mcp.Tool` gains `Meta map[string]any` (no JSON tag). When it is non-nil, the `tools/list` entry gets `"_meta": t.Meta`.
  - MCP tool `flow_approve`:
    - Required `flow_id` and `summary`.
    - `Meta: {"anthropic/requiresUserInteraction": true}`.
    - Handler: `POST /api/flows/<id>/approve {summary}`.
    - Description: "Ask the user to approve the flow's plan before implementation starts. Claude Code shows the user a permission prompt for this call and runs it only after the user agrees; Stratus then records the approval. Call it once the plan is written and before implementing, with a one-sentence summary of what the plan does and how many tasks it has. If the user declines, talk the plan over with them and call it again."
  - Text appended to `flowInstruction`, as its own paragraph:
    "In the plan, give each task a line `**Náročnosť:** jednoduchá|bežná|náročná — <reason in one line>` (simple: 1–2 files with exact steps; normal: several files fitting into existing code; hard: design decisions, concurrency, security or data migration). When the plan is written, call mcp__stratus__flow_approve with the flow id and a one-sentence summary before implementing; Claude Code asks the user to approve it."
  - `runningFlowLine` appends ` Plan approved.` or ` Plan not approved yet.` when the flow has a plan.
  - The same two sentences about approval go into the MCP `instructions` const.

- [ ] **Step 1: Write the failing tests**
  - `TestHandleApproveFlow_RecordsApproval`
  - `TestHandleApproveFlow_TwiceConflict` (409)
  - `TestHandleApproveFlow_NoPlanBadRequest`
  - `TestHandleSetTaskDifficulty_Updates`
  - `TestHandleSetTaskDifficulty_ApprovedConflict`
  - `TestHandleSetTaskDifficulty_BadIndexBadRequest`
  - `TestToolsList_FlowApproveRequiresUserInteraction`: decode `tools/list` and assert `_meta["anthropic/requiresUserInteraction"] == true` as a Go `bool`. No other tool has `_meta`.
  - `TestFlowContext_MentionsApprovalAndDifficulty`
  - `TestRunningFlowLine_ApprovalState`
- [ ] **Step 2: Run** `go test ./api/ ./mcp/ ./hooks/ -run 'Approve|Difficulty|FlowApprove|Approval'`. Expected: FAIL.
- [ ] **Step 3: Implement.** The routes are registered in `registerFlowRoutes`, next to the close route.
- [ ] **Step 4: Run** `go vet ./... && go test ./api/ ./mcp/ ./hooks/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Approve the plan through a Claude Code permission prompt`.

### Task 5: The waits store

**Files:**
- Create: `waits/waits.go`
- Test: `waits/waits_test.go`

**Interfaces:**
- Produces package `waits`:
  - `type Option struct{ Label string json:"label"; Description string json:"description"; Preview string json:"preview,omitempty" }`
  - `type Question struct{ Question string json:"question"; Header string json:"header"; Options []Option json:"options"; MultiSelect bool json:"multiSelect" }` (the AskUserQuestion shape, field names as Claude Code sends them)
  - `type Wait struct{ ID, Kind, SessionID, AgentID, TerminalID, FlowID, FlowTitle, ToolName, Detail, State, CreatedAt string; Questions []Question }`.
    - JSON tags in snake_case: `id`, `kind`, `session_id`, `agent_id,omitempty`, `terminal_id,omitempty`, `flow_id,omitempty`, `flow_title,omitempty`, `tool_name,omitempty`, `detail,omitempty`, `state`, `created_at`, `questions,omitempty`.
    - Kinds: `"question"` and `"permission"`. States: `"held"` and `"terminal"`.
  - `type Result struct{ Answers map[string]string json:"answers,omitempty"; Released bool json:"released" }`
  - Errors: `ErrNotFound`, `ErrNotHeld`, `ErrInvalid`
  - `func NewStore(now func() time.Time) *Store`
  - `func (s *Store) SetOnChange(fn func())`
  - `func (s *Store) OpenQuestion(sessionID, agentID, terminalID string, qs []Question, hold bool) (Wait, error)`
    - Requires 1–4 questions, each with non-empty, unique question text.
    - State is `held` when `hold`, else `terminal`.
  - `func (s *Store) OpenPermission(sessionID, agentID, terminalID, toolName, detail string) Wait`. Detail is cut to 300 runes.
  - `func (s *Store) Annotate(id, flowID, flowTitle string)` sets the flow fields.
  - `func (s *Store) Answer(id string, answers map[string]string) error`
    - Returns `ErrNotFound`.
    - Returns `ErrNotHeld` when the state is not held.
    - Returns `ErrInvalid` unless there is exactly one non-empty answer of at most 2000 runes for every question text.
  - `func (s *Store) Release(id string) error` sets held to terminal.
  - `func (s *Store) Await(ctx context.Context, id string, timeout time.Duration) (Result, error)`
    - Blocks until an answer, a release, ctx done or the timeout.
    - On timeout it sets the state to terminal and returns `Released: true`.
    - When the wait is closed while awaited, it returns `Released: true`.
  - `func (s *Store) CloseTool(sessionID, agentID, toolName string)`
    - Closes that (session, agent)'s permissions on any tool.
    - Closes its questions only when `toolName == "AskUserQuestion"`.
  - `func (s *Store) CloseTurn(sessionID string)` closes the session's waits that have `AgentID == ""`.
  - `func (s *Store) CloseSession(sessionID string)` closes all of the session's waits.
  - `func (s *Store) List() []Wait` lists open waits, oldest first.
  - Every change calls the `OnChange` callback outside the lock.

- [ ] **Step 1: Write the failing tests**
  - `TestStoreOpenQuestion_Validates`: 0 or 5 questions, empty text or duplicate text all give `ErrInvalid`.
  - `TestStoreAwait_ReturnsAnswers`
  - `TestStoreAnswer_MultiSelectJoined`: the stored answer `"A, B"` comes back unchanged.
  - `TestStoreAwait_TimeoutReleases`: the state becomes terminal.
  - `TestStoreRelease_ThenAnswerNotHeld`
  - `TestStoreAnswer_MissingQuestionInvalid`
  - `TestStoreCloseTool_AskUserQuestionClosesQuestion`
  - `TestStoreCloseTool_OtherAgentKeepsQuestion`
  - `TestStoreCloseTool_PermissionClosesOnAnyTool`
  - `TestStoreCloseTurn_OnlyThatSession`
  - `TestStoreCloseSession_ClosesAgentsToo`
  - `TestStoreAwait_ClosedWhileAwaitingReleases`
  - `TestStore_ConcurrentAnswerAndClose` (under `-race`)
- [ ] **Step 2: Run** `go test ./waits/`. Expected: FAIL (package missing).
- [ ] **Step 3: Implement.**
  - Use one mutex.
  - Each held wait has a buffered `chan Result` (size 1), which Answer, Release and Close send on.
  - IDs are `w-<unix ms>-<4 hex>`.
  - `CreatedAt` is RFC3339 UTC.
- [ ] **Step 4: Run** `go test -race ./waits/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Hold open questions and permission requests in a waits store`.

### Task 6: Waits API, question setting and closing on session events

**Files:**
- Create: `api/routes_waits.go`
- Modify:
  - `api/server.go` (`waits *waits.Store` field, routes, wiring `SetOnChange` → `s.hub.BroadcastJSON("waits_changed", map[string]any{"count": n})`)
  - `api/routes_dashboard.go` (`"waits": s.waits.List()`)
  - `api/routes_sessions.go`: `sessionEventInput` gains `ToolName string json:"tool_name"` and `AgentID string json:"agent_id"`. After `ApplySessionEvent`:
    - `tool` → `CloseTool`;
    - `stop`, `prompt`, `stop_failure` → `CloseTurn`;
    - `session_end` → `CloseSession`.
  - `config/config.go`:
    - `Questions QuestionsConfig json:"questions"`
    - `QuestionsConfig{ WaitSeconds int json:"wait_seconds" }`
    - default 60
    - `func ValidateQuestionsConfig(q QuestionsConfig) error` (0..600)
  - `api/routes_config.go` (GET/PUT `/api/config/questions`, following `handlePutLanguage`)
- Test: `api/routes_waits_test.go`, `api/routes_sessions_test.go`, `config/config_test.go`, `api/routes_config_test.go`

**Interfaces:**
- Consumes: Task 5 store; `s.flows.RunningForSession` for `Annotate`; `s.hub.ClientCount()`.
- Produces (routes):
  - `POST /api/waits/questions`
    - Body `{session_id, agent_id, terminal_id, questions}`.
    - Returns 201 `{"id", "hold", "wait_seconds"}`.
    - `hold` is `cfg.Questions.WaitSeconds > 0 && hub.ClientCount() > 0`.
    - Returns 400 for invalid questions or an empty session_id.
  - `GET /api/waits/{id}/await` returns `waits.Result`.
    - It awaits in 1 s slices for up to `WaitSeconds`.
    - When a slice ends with `ClientCount() == 0` it calls `Release`.
    - Unknown id returns 404.
  - `POST /api/waits/{id}/answer` with body `{answers}`.
    - Returns 200 `{"ok": true}`.
    - Returns 400 for invalid answers.
    - Returns 404 for an unknown id.
    - Returns 409 when the wait is not held.
  - `POST /api/waits/{id}/release` returns 200 or 404.
  - `POST /api/waits/permissions` with body `{session_id, agent_id, terminal_id, tool_name, detail}` returns 201 `{"id"}`.
  - `GET /api/waits` returns `{"waits": [...]}`.
  - `GET /api/config/questions` and `PUT /api/config/questions`, both with body `{"wait_seconds": n}`. PUT returns 400 outside 0..600.
  - WS type `waits_changed`. Dashboard state field `waits`.

- [ ] **Step 1: Write the failing tests**
  - `TestHandleOpenQuestion_HoldsWithClient`: one fake WS client gives `hold: true`; none gives `false`. If the hub cannot fake a client, use a small `clientCount func() int` seam on Server.
  - `TestHandleOpenQuestion_ZeroWaitNeverHolds`
  - `TestHandleAwaitWait_ReturnsAnswer`
  - `TestHandleAwaitWait_ReleasesWhenNoClients`: it returns `released: true` in under 3 s with the wait at 60 s.
  - `TestHandleAnswerWait_NotHeldConflict`
  - `TestHandleOpenQuestion_AnnotatesFlow`
  - `TestHandleSessionEvent_ToolClosesQuestion`
  - `TestHandleSessionEvent_SubagentToolKeepsQuestion`
  - `TestHandleSessionEvent_StopClosesTurn`
  - `TestHandlePutQuestionsConfig_Bounds`: -1 and 601 give 400; 0 and 600 give 200 and are saved.
  - `TestDashboardState_IncludesWaits`
- [ ] **Step 2: Run** `go test ./api/ ./config/ -run 'Wait|Question|SessionEvent|Dashboard'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go vet ./... && go test -race ./api/ ./config/ ./waits/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Serve open questions and permission requests to the window`.

### Task 7: Hooks that hold questions and report permission requests

**Files:**
- Create: `hooks/ask_question.go`
- Modify:
  - `hooks/handler.go` (`Decision.PreToolUse`, output in `Run`)
  - `hooks/agent_activity.go`: PermissionRequest → `POST /api/waits/permissions`. `sessionEvent` adds `tool_name` and `agent_id`, and maps PermissionRequest to nothing new: Notification `permission_prompt` already marks waiting.
  - `cmd/stratus/main.go` (`hookHandlers["ask_question"] = hooks.AskQuestion`, help text)
  - `cmd/stratus/mods/stratus/hooks/hooks.json`:
    - add `{"type":"command","command":"stratus hook ask_question","timeout":660}` to the AskUserQuestion matcher;
    - add `"PermissionRequest": [{"matcher":"","hooks":[{"type":"command","command":"stratus hook agent_activity"}]}]`.
- Test: `hooks/ask_question_test.go`, `hooks/handler_test.go`, `hooks/agent_activity_test.go`, `cmd/stratus/writehooks_test.go`

**Interfaces:**
- Consumes: Task 6 routes.
- Produces:
  - `type PreToolUseOutput struct{ PermissionDecision string json:"permissionDecision"; UpdatedInput map[string]any json:"updatedInput,omitempty" }`
  - `Decision.PreToolUse *PreToolUseOutput` (`json:"-"`). When it is set, `Run` writes `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":…,"updatedInput":…}}` and exits 0.
  - `func AskQuestion(event HookEvent) Decision`, a wrapper over `func askQuestion(event HookEvent, base, terminalID string, client *http.Client) Decision`. Steps:
    1. If `tool_input.answers` is already present, or `questions` is missing, allow.
    2. Open the question with a 2 s client. If it is not held, allow.
    3. Await with a client timeout of `wait_seconds + 10 s`.
    4. With answers, return `PreToolUse{PermissionDecision: "allow", UpdatedInput: {"questions": <original tool_input.questions>, "answers": <answers>}}`. Otherwise allow.
    - Every error allows.
- [ ] **Step 1: Write the failing tests** (httptest server as the API):
  - `TestRun_WritesPreToolUseDecision`: exact JSON.
  - `TestAskQuestion_AnswersFromWindow`
  - `TestAskQuestion_NoHoldAllows`
  - `TestAskQuestion_ReleasedAllows`
  - `TestAskQuestion_ServerDownAllows`: a closed port returns `Continue` within 3 s.
  - `TestAskQuestion_AnswersAlreadySetAllows`: no API call.
  - `TestAgentActivity_PermissionRequestOpensWait`: body has tool_name and detail from `toolSummary`.
  - `TestSessionEvent_CarriesToolAndAgent`
  - The `writehooks_test` handler/hooks.json name check stays green with `ask_question`. A new `TestHooksJSON_AskQuestionTimeout` asserts 660.
- [ ] **Step 2: Run** `go test ./hooks/ ./cmd/stratus/ -run 'PreToolUse|AskQuestion|PermissionRequest|CarriesTool|HooksJSON|WriteHooks'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go vet ./... && go test -race ./hooks/ ./cmd/stratus/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Hold Claude's questions for the window and report permission requests`.

### Task 8: Plan card on the flow card

**Files:**
- Modify:
  - `frontend/src/lib/types.ts`:
    - `Difficulty = 'simple'|'normal'|'hard'`
    - `FlowTask` gains `difficulty`, `difficulty_reason?`, `difficulty_by`
    - `Flow` gains `approval?: {at, by, summary, plan_rel, plan_sha, tasks, stale?}`, `branch?`, `worktree?`, `plan_rel?`
  - `frontend/src/lib/api.ts` (`setTaskDifficulty(flowId: string, index: number, difficulty: Difficulty): Promise<Flow>`)
  - `frontend/src/lib/flow.ts` (`DIFFICULTY_LABELS`)
  - `frontend/src/components/FlowCard.svelte`
- Test: `frontend/src/components/FlowCard.test.ts`, `frontend/src/lib/flow.test.ts`

**Interfaces:**
- Consumes: Task 4 route `PUT /api/flows/{id}/tasks/{index}/difficulty`.

- [ ] **Step 1: Write the failing tests**
  - "should show a difficulty select per task when the plan is not approved": the options are the three Slovak labels, and a default task shows „bežná (predvolená)“.
  - "should call setTaskDifficulty with the task index and key when the select changes"
  - "should show difficulty as text without a select when the plan is approved"
  - "should show the approval line with time and summary when approved": the text matches `Plán schválený \d\d:\d\d · <summary>`.
  - "should show the waiting-for-approval line when a plan exists without approval": the exact copy from Global Constraints.
  - "should allow editing again when the approval is stale"
  - "should show branch and worktree when known": „Vetva <branch> · <worktree>“.
- [ ] **Step 2: Run** `cd frontend && npx vitest run src/components/FlowCard.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - A select change calls the API. The error shows in the card's existing error box.
  - The card refreshes via `flow_updated`.
- [ ] **Step 4: Run** `npx vitest run && npm run check` (0 errors, no new warnings in touched files). Expected: PASS.
- [ ] **Step 5: Commit** with the message `Show the plan's difficulty and approval on the flow card`.

### Task 9: „Čaká na teba“ and the question setting

**Files:**
- Create: `frontend/src/components/WaitCard.svelte`
- Modify:
  - `frontend/src/lib/types.ts` (`Wait`, `WaitQuestion`, `WaitOption`; `DashboardState.waits: Wait[]`)
  - `frontend/src/lib/api.ts`:
    - `answerWait(id: string, answers: Record<string,string>)`
    - `releaseWait(id: string)`
    - `getQuestionsConfig(): Promise<{wait_seconds: number}>`
    - `updateQuestionsConfig(c: {wait_seconds: number})`
  - `frontend/src/lib/store.svelte.ts` (`'waits_changed'` in `updateTypes`)
  - `frontend/src/routes/Overview.svelte` (section „Čaká na teba“ above „Flowy“, shown only when there are waits)
  - `frontend/src/components/TerminalTabs.svelte` (the WaitCards whose `terminal_id` is the active terminal, above it)
  - `frontend/src/routes/Settings.svelte`: section „Otázky od Clauda“ with a number input 0–600. Help text: „Koľko sekúnd čaká otázka na odpoveď v okne; 0 = hneď do terminálu.“
- Test: `frontend/src/components/WaitCard.test.ts`

**Interfaces:**
- Consumes: Task 6 routes and the dashboard `waits`; `terminalFocus` from `$lib/terminalFocus.svelte`.

WaitCard behaviour:
- **Who.** The header shows `flow_title`, else „Relácia <first 8 of session_id>“.
- **Question, held.**
  - Exactly one question without multiSelect: clicking an option answers it at once.
  - Otherwise: radio or checkbox per question, an „Iná odpoveď…“ text field per question, and „Odoslať odpoveď“, which is enabled when every question has an answer.
  - Multi-select labels are joined with `", "`.
  - „Odpovedať v termináli“ calls `releaseWait`.
- **Question in state terminal.** The text „Otázka je v termináli.“
- **Permission.**
  - „Povolenie: <tool_name>“
  - `detail` in `<code>`
  - „Povoľuje sa v termináli.“
- **„Otvoriť terminál“.** Shown on every kind when `terminal_id` is set. It sets `terminalFocus.id = terminal_id`.

- [ ] **Step 1: Write the failing tests**
  - "should answer at once when a single-select option is clicked": `answerWait(id, {q: 'v2'})`.
  - "should join multi-select labels with a comma and space"
  - "should send the custom answer typed into Iná odpoveď"
  - "should keep Odoslať odpoveď disabled until every question has an answer"
  - "should release the question when Odpovedať v termináli is clicked"
  - "should set terminalFocus when Otvoriť terminál is clicked"
  - "should not show Otvoriť terminál when the wait has no terminal"
  - "should show the command of a permission request"
- [ ] **Step 2: Run** `cd frontend && npx vitest run src/components/WaitCard.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npx vitest run && npm run check`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Show what Claude waits for and answer questions in the window`.

### Task 10: HUD on flows

**Files:**
- Modify: `cmd/stratus/mods/stratus-hud/hooks/hud.ts`, `hooks/register.tsx`, `types/index.d.ts`, `hooks/hud.test.ts`

**Interfaces:**
- Consumes: `GET /api/dashboard/state` field `flows` (Task 4 fields `approval`, `tasks[].difficulty`).
- Produces in `hud.ts`:
  - `pickFlow(flows: readonly Flow[], sessionId: string): Flow | null` returns the running flow whose `sessions` include the session, or null. There is no fallback to other sessions' flows.
  - `flowBand(f: Flow): string` gives `◆ <title, ≤40 chars then …> · <running step label, else last done> · úlohy <done>/<total> · <approval>`.
    - The approval part is one of „plán schválený“, „čaká na schválenie“ or „schválenie neplatí“ (stale).
    - The tasks part is shown only when there are tasks.
    - The approval part is shown only when there is a plan.
- Removed:
  - `PHASES`, `pickWorkflow`, `steps`, `nextPhases`, `goalCondition`;
  - the abort/phase actions, Autopilot and the `/resume` hint in `register.tsx`.
  - Denial toasts (`denialsOf`, `freshDenials`) stay.

- [ ] **Step 1: Write the failing tests** in `hud.test.ts`:
  - `pickFlow` returns the session's flow;
  - `pickFlow` returns null for another session's flow;
  - `flowBand` gives the exact strings for: approved with tasks; not approved; stale; no plan; a 45-char title cut;
  - the register wiring renders the band from a mocked dashboard state with `flows` and has no workflow actions.
- [ ] **Step 2: Run** `claude plugin test cmd/stratus/mods/stratus-hud` (today: 27 pass). Expected: FAIL on the new tests.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `claude plugin test cmd/stratus/mods/stratus-hud && go test ./cmd/stratus/`. Expected: PASS.
- [ ] **Step 5: Commit** with the message `Show the session's flow in the HUD`.

### Task 11: End-to-end check, suites and docs

**Files:**
- Modify: `scripts/flow-smoke.sh`
- Modify: `README.md` / `CLAUDE.md` only if Task 4 left the „Čaká na teba“ or question setting unmentioned (one sentence each).

- [ ] **Step 1: Extend the smoke script.** Keep the existing assertions and the clean-env, empty-PATH server, and kill only its own PID.
  - Plan tasks carry `**Náročnosť:**` lines (one task without).
  - Assert:
    - `difficulty`;
    - `difficulty_by` `default` for the task without a line;
    - the warning;
    - `PUT …/tasks/2/difficulty {"difficulty":"hard"}` → 200;
    - `POST …/approve {"summary":"…"}` → 200 and `approval.tasks == 2`;
    - a second approve → 409.
  - Question round trip:
    - Open a WebSocket client to `/api/ws` with `python3 -I -c` (raw HTTP upgrade over a socket, kept open in the background).
    - Run `stratus hook ask_question` in the background with an AskUserQuestion PreToolUse payload.
    - Poll `GET /api/waits` until a `held` question appears (≤ 5 s), then `POST /api/waits/<id>/answer`.
    - Assert that the hook's stdout JSON has `.hookSpecificOutput.permissionDecision == "allow"` and the answer under `.hookSpecificOutput.updatedInput.answers`.
  - No-window path:
    - Stop the WebSocket client and run the hook again.
    - Assert that it returns `{"continue":true}` within 3 s and the wait's state is `terminal`.
    - Then a PostToolUse AskUserQuestion payload through `agent_activity` closes it (the `GET /api/waits` list is empty).
  - Permission path:
    - A PermissionRequest payload through `agent_activity` opens a `permission` wait with the command as detail.
    - A PostToolUse payload for the same session closes it.
- [ ] **Step 2: Run** `bash scripts/flow-smoke.sh`. Expected: `OK`. `pgrep -f 'stratus serve'` must show the same PIDs before and after.
- [ ] **Step 3: Full suites:**
  - `go vet ./... && go test -race ./...`
  - `cd frontend && npx vitest run && npm run check`
  - `npx vite build --outDir <temp> --emptyOutDir` (not `npm run build`, which writes the tracked static files)
  - `go build ./...`
  - Expected: all green.
- [ ] **Step 4: Commit** with the message `Check approval, questions and permission waits end to end`.
