# Stage 3a: Switch from Stratus Workflows to the Superpowers Flow — Implementation Plan

> **For agentic workers:** Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stratus stops installing and enforcing its fixed spec/bug workflows and instead records a *flow* that it follows by itself from the Superpowers skills a session runs and the files they write, shows it in Prehľad and writes a Wiki page when the flow ends; it also shows the installed Superpowers version and can update it.

**Architecture:** A new `flow` package holds the step catalogue, the tolerant readers of Superpowers files (spec, plan, SDD ledger) and a `Tracker` that turns hook observations into flow state, persisted by `db/flows.go`. The `agent_activity` hook forwards only the few events a flow needs (Superpowers skill calls, writes under `docs/superpowers/` and `.superpowers/sdd/`, finish commands) to `POST /api/flows/observe`; Vedenie calls only `flow_start` and `flow_steps` over MCP. The old workflow guards, skills, rule and MCP write tools go; the orchestration package and its HTTP API stay so old workflows remain readable history.

**Tech Stack:** Go 1.26 (pure Go, modernc SQLite), Svelte 5 + TypeScript + Vitest, Claude Code hooks/MCP, Superpowers 7.0.2 and 7.1.0.

**Spec:** `docs/superpowers/specs/2026-12-16-native-app-design.md` — §6.1, §6.4, §6.10, §6.11 (stage 3), §6.12 (stage 3), §6.16 items 1, 12, 15, §8 („Formát súborov Superpowers sa môže zmeniť“).

## Global Constraints

- `stratus` stays pure Go without cgo; no new Go module dependency (no `golang.org/x/text`).
- The server listens on 127.0.0.1 only; new routes go through the existing local-only middleware (nothing to add).
- Hooks fail open: any error in the new observation path allows the tool call (`Decision{Continue: true}`); observation posts are best-effort.
- Every text Stratus injects into a session is calm: no MUST/NEVER/FORBIDDEN, no shouting (§6.16 item 12).
- UI copy is Slovak; code, identifiers, commit messages and model-facing instruction text are English.
- Wrap Go errors with context (`fmt.Errorf("…: %w", err)`); API maps invalid input to 400 with a specific message (`.claude/rules/config-validation.md`), unknown flow to 404.
- TDD for every new function (`.claude/rules/tdd-requirements.md`); Go test names `Test<Function>_<Scenario>`, TS `it('should … when …')`.
- Superpowers versions Stratus is verified with: `7.0.2` and `7.1.0` (exact strings).
- Step keys and their Slovak labels and skills (exact):
  - `clarify` — „Ujasnenie“ — `superpowers:brainstorming`
  - `diagnose` — „Príčina“ — `superpowers:systematic-debugging`
  - `plan` — „Plán“ — `superpowers:writing-plans`
  - `implement` — „Realizácia“ — `superpowers:subagent-driven-development`, `superpowers:executing-plans`
  - `finish` — „Zlúčenie“ — `superpowers:finishing-a-development-branch`
- Superpowers file shapes (identical in 7.0.2 and 7.1.0): specs `docs/superpowers/specs/*.md`; plans `docs/superpowers/plans/*.md` with task headings `### Task N: <name>`; ledger `<repo>/.superpowers/sdd/<plan-basename>[-suffix]/progress.md`, first line `# SDD ledger — plan: <plan path>`, completion lines `Task <N>: complete (commits <base7>..<head7>, review clean)` or `…, <K> parked)`, decision lines containing `Ruling:`; the executor deletes the workspace with `rm -rf <workspace>` after a clean final review, then runs finishing-a-development-branch.

## Decisions this plan makes (builder's calls, §7 of the spec)

1. **Flow end** is detected, not reported: (a) while `finish` runs, a Bash `gh pr create` → outcome `pr`, `git merge <ref>` → `merged`, `git branch -D` → `discarded`; (b) the ledger workspace disappears while `implement` is the last step → `implemented`; (c) the same lead session starts a new flow → the old one ends `replaced`; (d) the user clicks „Ukončiť flow“ in Prehľad → `closed`. The „keep the branch“ choice of finishing has no observable command, so such a flow ends by (c) or (d).
2. **A skill run without `flow_start` still makes a flow:** a step skill in a session with no running flow creates one (title from the skill's args, reason „Stratus založil flow, lebo sa spustil skill …“). Nothing is lost when Vedenie forgets the call.
3. **A new session joins an existing flow** when its event names that flow's spec or plan (by repo-relative path, so git worktrees match): Skill args mentioning the path, a write to the file, or a ledger whose first line names the plan. This covers `/clear` and a fresh session running the plan.
4. **Old workflows stay readable:** the orchestration package and `/api/workflows*` stay; only the agent entry points go (skills, rule, guards, MCP write tools, the SessionStart line). Deleting that dead API is a later cleanup.
5. **Out of 3a (they are 3b):** plan card with editable difficulty, approval by permission request, questions in the window, HUD on flows. The HUD keeps showing old workflows only.
6. **Superpowers update** uses Claude Code's own `claude plugin marketplace update` + `claude plugin update`; when the plugin's marketplace still offers an older version than GitHub's latest release, the card says so and names the marketplace that has it (today `claude-plugins-official` pins 7.0.2 while `obra/superpowers-marketplace` has 7.1.0).

## Review Focus

- A session working in a git worktree sends absolute paths under the worktree; spec/plan/ledger matching must use the repo-relative path and still find the flow (Task 4 test `TestTrackerObserve_WorktreePathMatchesFlow`).
- Many subagent hooks arrive in parallel; flow updates must not be lost (Task 4 test `TestTrackerObserve_ConcurrentEventsKeepAllTasks` under `-race`).
- A plan without `### Task N:` headings or a ledger with an unexpected first line must show a warning on the card, not fail (Task 1/2 tests `TestParsePlanTasks_NoHeadings`, `TestFlowApplyLedger_ForeignFirstLine`).
- A project whose installed `hooks.json` still calls a removed hook name (`workflow_existence_guard`) must keep working (Task 8 test `TestRun_UnknownHookAllows`).
- A `/clear`-ed or fresh session that runs writing-plans with the spec path in its args joins the existing flow instead of creating a second one (Task 4 test `TestTrackerObserve_NewSessionJoinsBySpecPath`).

---

### Task 1: Step catalogue and Superpowers file readers

**Files:**
- Create: `flow/catalog.go`, `flow/superpowers.go`
- Create: `flow/testdata/plan-7.1.0.md`, `flow/testdata/ledger-7.0.2.md`, `flow/testdata/ledger-7.1.0.md` (short, hand-made in the exact shapes from Global Constraints; the 7.1.0 ledger also has a fix-round line and a `Task 2: Ruling: …` line)
- Test: `flow/catalog_test.go`, `flow/superpowers_test.go`

**Interfaces:**
- Produces:
  - `type StepKey string`; consts `Clarify, Diagnose, Plan, Implement, Finish StepKey` with values from Global Constraints
  - `func StepForSkill(skill string) (StepKey, bool)` — accepts `superpowers:<name>` and bare `<name>`
  - `func ParseStep(s string) (StepKey, bool)`, `func (k StepKey) Label() string`
  - `type PathKind int` with `PathNone, PathDesign, PathPlan, PathLedger`
  - `func ClassifyPath(p string) (PathKind, string)` — second value is the repo-relative path (`docs/superpowers/specs/x.md`, `docs/superpowers/plans/x.md`, `.superpowers/sdd/<dir>/progress.md`), found by the last occurrence of `docs/superpowers/` or `.superpowers/sdd/` in a slash-normalised path
  - `type PlanTask struct{ Index int; Title string }`; `func ParsePlanTasks(md string) []PlanTask`
  - `type Ledger struct{ PlanPath string; Done map[int]string; Rulings []string; Valid bool }` (`Done` value = `"<base7>..<head7>"` or `""`)
  - `func ParseLedger(md string) Ledger`
  - `func RefsIn(text string) []string` — repo-relative `docs/superpowers/(specs|plans)/*.md` paths mentioned in free text, deduplicated, in order
  - `func FinishOutcome(command string) string` — `"pr" | "merged" | "discarded" | ""`
  - `var VerifiedSuperpowers = []string{"7.0.2", "7.1.0"}`

- [ ] **Step 1: Write the failing tests**

```go
func TestStepForSkill_MapsEveryCatalogSkill(t *testing.T) // brainstorming→clarify, systematic-debugging→diagnose, writing-plans→plan,
	// subagent-driven-development and executing-plans→implement, finishing-a-development-branch→finish; both prefixed and bare; "superpowers:test-driven-development" → ok=false
func TestStepLabel_Slovak(t *testing.T) // Clarify.Label()=="Ujasnenie" … Finish.Label()=="Zlúčenie"
func TestClassifyPath_KindsAndRelative(t *testing.T)
	// "/home/u/p/docs/superpowers/specs/2026-12-17-x-design.md" → PathDesign, "docs/superpowers/specs/2026-12-17-x-design.md"
	// "/home/u/p/.worktrees/feat/docs/superpowers/plans/p.md" → PathPlan, "docs/superpowers/plans/p.md"
	// "/home/u/p/.superpowers/sdd/p/progress.md" → PathLedger, ".superpowers/sdd/p/progress.md"
	// "/home/u/p/.superpowers/sdd/p/task-1-brief.md", "/home/u/p/docs/plans/x.md", "/home/u/p/docs/superpowers/specs/notes.txt" → PathNone
func TestParsePlanTasks_Fixture710(t *testing.T) // testdata/plan-7.1.0.md → [{1,"…"},{2,"…"},{3,"…"}] exactly as written in the fixture
func TestParsePlanTasks_NoHeadings(t *testing.T) // "# Plan\n\nDo things." → empty slice, no panic
func TestParseLedger_Fixtures(t *testing.T) // both fixtures: Valid, PlanPath as in line 1, Done{1:"a1b2c3d..e4f5a6b",2:"…"}, Rulings holds every line containing "Ruling:" trimmed
func TestParseLedger_ForeignFirstLine(t *testing.T) // "# Notes\nTask 1: complete (commits a..b, review clean)" → Valid=false, Done still parsed
func TestRefsIn_FindsSpecAndPlanPaths(t *testing.T) // "execute /abs/docs/superpowers/plans/p.md per docs/superpowers/specs/s-design.md" → ["docs/superpowers/plans/p.md","docs/superpowers/specs/s-design.md"]
func TestFinishOutcome_Commands(t *testing.T)
	// "gh pr create --title x" → "pr"; "git merge feature/x" and "git -C /r merge feat" → "merged"
	// "git merge --abort" → ""; "git branch -D feat" → "discarded"; "git branch -d feat" → ""; "git push -u origin feat" → ""
```

- [ ] **Step 2: Run them and see them fail** — `go test ./flow/...` → FAIL (package has no non-test files / undefined).
- [ ] **Step 3: Implement** `flow/catalog.go` and `flow/superpowers.go`. Task heading regex: `(?m)^#{2,4}\s+Task\s+(\d+)\s*[:.]\s*(.+?)\s*$`. Ledger first line: `^# SDD ledger — plan: (.+)$` (em dash; also accept `-`). Completion: `(?m)^Task\s+(\d+):\s*complete\b(?:\s*\(commits\s+([0-9a-f]{4,40}\.\.[0-9a-f]{4,40}))?`.
- [ ] **Step 4: Run** `go test ./flow/...` → PASS.
- [ ] **Step 5: Commit** — `git add flow && git commit -m "Add the flow step catalogue and Superpowers file readers"`

### Task 2: Flow state and its transitions

**Files:**
- Create: `flow/flow.go`
- Test: `flow/flow_test.go`

**Interfaces:**
- Consumes: Task 1.
- Produces:
  - `type Step struct{ Key StepKey `json:"key"`; Status string `json:"status"`; StartedAt, EndedAt string }` — Status `pending|running|done|skipped`
  - `type HistoryEntry struct{ At, By, Change, Reason string }` — By `vedenie|stratus|používateľ`
  - `type Task struct{ Index int; Title, Status, Commits string }` — Status `pending|done`
  - `type Flow struct{ ID, Title, Reason, Status, Outcome, LeadSession string; Sessions []string; Steps []Step; History []HistoryEntry; DesignPath, DesignRel, DesignContent, PlanPath, PlanRel, PlanContent, LedgerPath, LedgerContent string; LedgerMTime int64; Tasks []Task; Rulings, Warnings []string; CreatedAt, UpdatedAt, EndedAt string }` — JSON tags snake_case; Status `running|done|abandoned`; Outcome `merged|pr|discarded|implemented|replaced|closed|""`
  - `func New(id, title, reason, lead string, steps []StepKey, by, at string) *Flow` — history entry `Change: "kroky: Ujasnenie → Plán → …"`
  - `func (f *Flow) SetSteps(steps []StepKey, reason, by, at string)` — keeps the status/times of keys that stay, new keys `pending`, history entry with the new order
  - `func (f *Flow) StartStep(k StepKey, why, at string)` — appends k (history By `stratus`, Reason `why`) when missing; every earlier `running` → `done`, earlier `pending` → `skipped`; k → `running` (a `done` k runs again)
  - `func (f *Flow) Current() *Step` — the running step or nil
  - `func (f *Flow) ApplyDesign(path, rel, content string)`, `func (f *Flow) ApplyPlan(path, rel, content string)` — tasks from `ParsePlanTasks`, keeping `done`/commits of tasks with the same index; no tasks → warning `"Plán nemá úlohy v tvare „### Task N: …“."` (once)
  - `func (f *Flow) ApplyLedger(path, content string, mtime int64)` — marks tasks from `Done`, sets `Rulings`; `!Valid` → warning `"Záznam SDD nemá prvý riadok „# SDD ledger — plan: …“."` (once); a done index above the plan's tasks adds a task `{Index, Title: "Úloha N"}`
  - `func (f *Flow) LedgerGone(at string)` — `implement` running → `done`
  - `func (f *Flow) End(status, outcome, at string)` — running steps → `done` (for `done` status) or stay as they are with `skipped` pending ones; sets Status, Outcome, EndedAt; no-op when already ended
  - `func (f *Flow) DoneTasks() int`

- [ ] **Step 1: Write the failing tests** — `TestNew_RecordsStepsAndHistory`, `TestSetSteps_KeepsProgressOfRemainingSteps`, `TestStartStep_ClosesEarlierAndSkipsPending` (steps clarify, plan, implement: start clarify then plan → clarify `done`, plan `running`; in a fresh flow start implement → clarify and plan `skipped`), `TestStartStep_AppendsUnknownStepWithStratusHistory`, `TestFlowApplyPlan_KeepsDoneTasks`, `TestFlowApplyPlan_WarnsOnceWithoutTasks`, `TestFlowApplyLedger_MarksTasksAndRulings` (use Task 1 fixtures), `TestFlowApplyLedger_ForeignFirstLine`, `TestLedgerGone_FinishesImplement`, `TestEnd_IsIdempotent`.
- [ ] **Step 2: Run** `go test ./flow/ -run 'New|SetSteps|StartStep|Flow|Ledger|End'` → FAIL (undefined).
- [ ] **Step 3: Implement** `flow/flow.go` (pure: no I/O, no clock — times are passed in).
- [ ] **Step 4: Run** `go test ./flow/...` → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Add flow state and its step transitions"`

### Task 3: Flow persistence

**Files:**
- Modify: `db/schema.go` (append to the schema string, after `claude_sessions`)
- Create: `db/flows.go`
- Test: `db/flows_test.go`

**Interfaces:**
- Produces:
  - Tables:
    ```sql
    CREATE TABLE IF NOT EXISTS flows (
        id TEXT PRIMARY KEY, status TEXT NOT NULL DEFAULT 'running',
        lead_session TEXT NOT NULL DEFAULT '', plan_rel TEXT NOT NULL DEFAULT '',
        design_rel TEXT NOT NULL DEFAULT '', state_json TEXT NOT NULL DEFAULT '{}',
        created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
    CREATE INDEX IF NOT EXISTS idx_flows_status ON flows(status);
    CREATE TABLE IF NOT EXISTS flow_sessions (
        flow_id TEXT NOT NULL, session_id TEXT NOT NULL, attached_at TEXT NOT NULL,
        PRIMARY KEY (flow_id, session_id));
    CREATE INDEX IF NOT EXISTS idx_flow_sessions_session ON flow_sessions(session_id);
    ```
  - `type FlowRow struct{ ID, Status, LeadSession, PlanRel, DesignRel, StateJSON, CreatedAt, UpdatedAt string }`
  - `var ErrFlowNotFound = errors.New("flow not found")`
  - `func (d *DB) SaveFlow(r FlowRow) error` (upsert by id)
  - `func (d *DB) GetFlow(id string) (FlowRow, error)` (`ErrFlowNotFound` wrapped)
  - `func (d *DB) ListFlows(status string, limit int) ([]FlowRow, error)` (`""` = all, newest `updated_at` first, limit ≤0 → 50)
  - `func (d *DB) RunningFlowForSession(sessionID string) (FlowRow, bool, error)`
  - `func (d *DB) RunningFlowByRel(rel string) (FlowRow, bool, error)` (matches `plan_rel` or `design_rel`; newest first)
  - `func (d *DB) AttachFlowSession(flowID, sessionID string) error` (insert-or-ignore)

- [ ] **Step 1: Write the failing tests** — `TestSaveFlow_UpsertAndGet`, `TestGetFlow_Missing` (`errors.Is(err, ErrFlowNotFound)`), `TestListFlows_FiltersAndOrders`, `TestRunningFlowForSession_IgnoresEnded`, `TestRunningFlowByRel_MatchesPlanOrDesign`, `TestAttachFlowSession_IsIdempotent`; use `openTestDB(t)`.
- [ ] **Step 2: Run** `go test ./db/ -run Flow` → FAIL.
- [ ] **Step 3: Implement** `db/flows.go` and the schema lines.
- [ ] **Step 4: Run** `go test ./db/...` → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Store flows and their sessions"`

### Task 4: Flow tracker

**Files:**
- Create: `flow/tracker.go`, `flow/slug.go`
- Test: `flow/tracker_test.go`, `flow/slug_test.go`

**Interfaces:**
- Consumes: Tasks 1–3 (`db.FlowRow` and the `DB` methods through an interface).
- Produces:
  - `type Store interface{ SaveFlow(db.FlowRow) error; GetFlow(string) (db.FlowRow, error); ListFlows(string, int) ([]db.FlowRow, error); RunningFlowForSession(string) (db.FlowRow, bool, error); RunningFlowByRel(string) (db.FlowRow, bool, error); AttachFlowSession(string, string) error }`
  - `type Documenter interface{ DocumentFlow(f *Flow) }`
  - `var ErrInvalid = errors.New("invalid flow input")`, `var ErrNotFound = errors.New("flow not found")`
  - `func NewTracker(s Store) *Tracker`; `func (t *Tracker) SetDocumenter(d Documenter)`; `func (t *Tracker) SetNotify(fn func(*Flow))`; test seams `t.now func() time.Time`, `t.readFile func(string) ([]byte, error)`, `t.stat func(string) (os.FileInfo, error)` defaulting to `time.Now`, `os.ReadFile`, `os.Stat`
  - `type StartInput struct{ Title, Reason, SessionID string; Steps []string }`
  - `func (t *Tracker) Start(in StartInput) (*Flow, error)` — Title 1..200 runes, Reason 1..1000, SessionID required, Steps 1..5 known keys without duplicates, else `ErrInvalid` wrapped with the specific problem; the session's running flow ends `abandoned`/`replaced` (or `done`/`replaced` when all its steps are done) and is documented; id `"flow-" + Slug(title)`, `-2`, `-3`… when taken; lead session attached; history By `vedenie`
  - `func (t *Tracker) SetSteps(id string, steps []string, reason string) (*Flow, error)` — same validation; ended flow → `ErrInvalid`
  - `type Observation struct{ SessionID, Cwd, Kind, Skill, Args, Command string; Paths []string }` — Kind `skill|file|bash`
  - `func (t *Tracker) Observe(o Observation) (*Flow, error)` — `nil, nil` when the event concerns no flow
  - `func (t *Tracker) Close(id string) (*Flow, error)` — user close: `done`/`closed`, history By `používateľ`
  - `func (t *Tracker) Get(id string) (*Flow, error)`, `func (t *Tracker) List(status string, limit int) ([]*Flow, error)`, `func (t *Tracker) RunningForSession(sessionID string) (*Flow, error)`
  - `func Slug(title string) string` — lowercase, Slovak/Czech diacritics folded by a fixed table (á ä č ď é ě í ĺ ľ ň ó ô ŕ ř š ť ú ů ý ž and capitals), non `[a-z0-9]` runs → `-`, trimmed, ≤ 60 bytes, empty → `"flow"`

**Observe rules** (all under one mutex; each changed flow is saved, `notify`-ed, and documented when it ends with design or plan content):
1. Resolve the flow: the session's running flow; else, if the event names a spec/plan rel (`ClassifyPath` of a path, `RefsIn(Args)`, or the ledger's `PlanPath` read from disk), `RunningFlowByRel` → attach the session; else, for `skill` mapping to a step, create a flow (Decision 2; title = first line of Args cut to 80 runes, else `"Flow " + step label`); else return nil.
2. `skill` → `StartStep(step, "spustil sa skill superpowers:<name>")`.
3. `file`/`bash` paths: `PathDesign` → read file (≤ 512 KiB) → `ApplyDesign`; `PathPlan` → `ApplyPlan`; `PathLedger` → `ApplyLedger` with mtime.
4. Every event of a flow with `LedgerPath`: stat it; changed mtime → re-read and `ApplyLedger`; missing while `LedgerContent != ""` → `LedgerGone`; when `implement` is the last step and done → `End("done","implemented")`.
5. `bash` with `FinishOutcome(Command) != ""` while `finish` is running → `End("done", outcome)`.

- [ ] **Step 1: Write the failing tests** (fake Store in memory, fake documenter recording calls, temp dir files):
  - `TestSlug_FoldsSlovak` — `"Oprava písma v termináli!"` → `"oprava-pisma-v-terminali"`; `"Ľadový čaj, ťava"` → `"ladovy-caj-tava"`; `""` → `"flow"`
  - `TestTrackerStart_ValidatesInput` — table: empty title, 201-rune title, empty reason, no steps, `"deploy"` step, duplicate step, no session → each `errors.Is(err, ErrInvalid)` and the message names the field
  - `TestTrackerStart_UniqueIDAndReplacesSessionFlow` — two starts with the same title in one session → ids `flow-x`, `flow-x-2`; first ends `abandoned`/`replaced`
  - `TestTrackerObserve_SkillStartsStep` and `TestTrackerObserve_SkillWithoutFlowCreatesOne`
  - `TestTrackerObserve_DesignPlanLedgerLifecycle` — writes spec, plan (3 tasks), ledger with tasks 1–2 complete → 2/3 done, rulings; delete the ledger dir → implement done; with implement last → flow `done`/`implemented`, documenter called once
  - `TestTrackerObserve_FinishOutcomeEndsFlow` — finish running + `gh pr create` → `done`/`pr`; the same command while plan runs → no end
  - `TestTrackerObserve_WorktreePathMatchesFlow` — flow plan at `/p/docs/superpowers/plans/x.md`; a new session writes `/p/.worktrees/f/.superpowers/sdd/x/progress.md` whose first line names `docs/superpowers/plans/x.md` → attached, tasks marked
  - `TestTrackerObserve_NewSessionJoinsBySpecPath` — session B runs writing-plans with args naming the flow's spec → joins, `plan` running, no second flow
  - `TestTrackerObserve_UnrelatedEventIgnored` — bash `ls` in a session without flow → nil, nil
  - `TestTrackerObserve_ConcurrentEventsKeepAllTasks` — 20 goroutines each append a ledger line and observe; final flow has 20 done tasks (`go test -race`)
  - `TestTrackerClose_UserClose` — `done`/`closed`, history By `používateľ`; second close → `ErrInvalid`
- [ ] **Step 2: Run** `go test -race ./flow/` → FAIL.
- [ ] **Step 3: Implement** `flow/tracker.go`, `flow/slug.go` (store `Flow` as JSON in `StateJSON`; columns mirror `Status`, `LeadSession`, `PlanRel`, `DesignRel`).
- [ ] **Step 4: Run** `go test -race ./flow/` → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Track flows from Superpowers skills and files"`

### Task 5: Wiki page when a flow ends

**Files:**
- Modify: `orchestration/wiki_autodoc.go` (`typePrefixes` gets `"flow-"`), `orchestration/coordinator.go`
- Create: `api/flow_documenter.go`
- Test: `orchestration/wiki_autodoc_test.go` (add), `api/flow_documenter_test.go`

**Interfaces:**
- Consumes: `flow.Flow`, `flow.Documenter`; `db.ListWorkflowAgents(workflowID)` (existing — check its exact name in `db/workflow_agents.go` and use it).
- Produces:
  - `func (c *Coordinator) DocumentFlow(w *WorkflowState)` — runs `go RunLearnPipeline(...)` with the coordinator's wiki store, enricher, event store and timeout, exactly as the `learn → complete` transition does
  - `type flowDocumenter struct{ coord *orchestration.Coordinator; db *db.DB }` implementing `flow.Documenter`
  - `func flowAsWorkflowState(f *flow.Flow, agents []db.WorkflowAgent) *orchestration.WorkflowState` — ID, Title; `Type: "flow"`; `PlanContent` = `"## Návrh\n\n"+DesignContent+"\n\n## Plán\n\n"+PlanContent` (sections only when non-empty); `Tasks` from flow tasks (`done`→`done`, else `pending`); `Delegated` = agent types grouped by their `Phase` (the step key); `RunSummary` = outcome + rulings as a bullet list

- [ ] **Step 1: Write the failing tests** — `TestFeatureSlugFromID_StripsFlowPrefix` (`"flow-oprava-pisma"` → `"oprava-pisma"`); `TestFlowAsWorkflowState_MapsContentTasksAgents`; `TestCoordinatorDocumentFlow_WritesWikiPage` (fake wiki store, wait for the upsert with a 2 s timeout, page title = flow title, `source` = `workflow:flow-…`).
- [ ] **Step 2: Run** `go test ./orchestration/ ./api/ -run 'Flow'` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Write a Wiki page when a flow ends"`

### Task 6: Flow HTTP API, dashboard state and agents

**Files:**
- Create: `api/routes_flows.go`
- Modify: `api/server.go` (field `flows *flow.Tracker`, created in `NewServer` with `flow.NewTracker(database)`, documenter `flowDocumenter{coord, database}`, notify → `s.hub.BroadcastJSON("flow_updated", f)`; routes), `api/routes_dashboard.go` (`"flows"`: running flows), `api/routes_workflow_agents.go`
- Test: `api/routes_flows_test.go`, `api/routes_workflow_agents_test.go` (add)

**Interfaces:**
- Consumes: Task 4 `Tracker`.
- Produces routes:
  - `POST /api/flows` body `{title, steps[], reason, session_id}` → 201 flow; `ErrInvalid` → 400 with the message
  - `PUT /api/flows/{id}/steps` body `{steps[], reason}` → 200 flow; 400/404
  - `POST /api/flows/observe` body = `flow.Observation` JSON (`session_id, cwd, kind, skill, args, command, paths`) → 200 `{"recorded": bool, "flow_id": "…"}`; `kind` outside `skill|file|bash` → 400
  - `GET /api/flows?status=running|done|abandoned|all&limit=1..200` (default `all`, 50; out of range → 400) → `{"flows": [...]}`
  - `GET /api/flows/{id}` → flow; 404
  - `POST /api/flows/{id}/close` → 200 flow; 404; already ended → 400
  - dashboard state key `"flows"` (running flows, `[]` not null)
- Agents: `handleWorkflowAgentEvent` uses an owner `{ID, Title, Phase string; TaskIndex *int}` resolved from the active workflow, else from `s.flows.RunningForSession` (Phase = current step key, TaskIndex nil); `handleListAllAgents` also lists agents of running flows with `workflow_title` = flow title.

- [ ] **Step 1: Write the failing tests** — `TestFlowRoutes_StartStepsGetClose`, `TestFlowRoutes_StartRejectsInvalid` (400 body names the field), `TestFlowRoutes_ListValidatesQuery`, `TestFlowRoutes_ObserveRecordsSkill`, `TestFlowRoutes_ObserveRejectsUnknownKind`, `TestDashboardState_IncludesRunningFlows`, `TestHandleWorkflowAgentEvent_RecordsAgentOfFlow`.
- [ ] **Step 2: Run** `go test ./api/ -run 'Flow|Dashboard|WorkflowAgentEvent'` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./api/...` → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Serve flows over HTTP and attribute agents to them"`

### Task 7: MCP — flow tools in, workflow write tools out

**Files:**
- Modify: `mcp/tools.go`, `mcp/server.go` (instructions), `mcp/removed_tools_test.go`, `mcp/server_test.go` / `mcp/task_deps_test.go` (delete tests of removed tools), `cmd/stratus/codex_e2e_test.go` (the `register_workflow` call goes; assert on another tool)
- Test: `mcp/flow_tools_test.go`

**Interfaces:**
- Consumes: Task 6 routes.
- Produces: tools `flow_start` (req `title` string, req `steps` array, req `reason` string, req `session_id` string → `POST /api/flows`) and `flow_steps` (req `flow_id`, req `steps` array, req `reason` → `PUT /api/flows/{flow_id}/steps`). Descriptions say: steps are any of `clarify, diagnose, plan, implement, finish` in the order they will run; small changes need no flow; Stratus follows the rest from the skills and files.
- Removed tools: `register_workflow`, `transition_phase`, `delegate_agent`, `start_task`, `complete_task`, `delivery_dispatch` (and their now-unused helpers such as `resolveDispatchWorkflowID`). `get_workflow` and `list_workflows` stay (history).
- Instructions (exact text before `commsInstructions`):
  ```
  Stratus tracks this project's flows (larger changes done with Superpowers skills), memory, governance docs, and wiki.
  - For a larger change, call flow_start once with a title, the steps you chose and why; when you change the steps, call flow_steps with the reason. Stratus follows the rest from the skills you run and the files they write.
  - Before planning, implementing or reviewing, use retrieve for code, governance and wiki context; search, timeline and get_observations recall past decisions.
  ```

- [ ] **Step 1: Write the failing tests** — `TestFlowStart_PostsToAPI` and `TestFlowSteps_PutsToAPI` (httptest server records method, path, body); extend `removedToolPrefixes` with an exact-name list check for the six removed tools and `removedInstructionWords` with `"register_workflow"`, `"transition_phase"`, `"delivery-"`.
- [ ] **Step 2: Run** `go test ./mcp/ ./cmd/stratus/` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./mcp/... ./cmd/stratus/...` → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Offer flow_start and flow_steps over MCP; drop the workflow write tools"`

### Task 8: Hooks — observe flows, tell sessions about them, drop the workflow guards

**Files:**
- Create: `hooks/flow_observe.go`, `hooks/flow_context.go`
- Modify: `hooks/handler.go` (`Prompt string `json:"prompt,omitempty"``), `hooks/agent_activity.go` (post the observation), `hooks/session_start.go` (replace `workflowContext`), `hooks/phase_guard.go` (delete `WorkflowExistenceGuard`, `DelegationGuard`, `BashWriteGuard`, the phase part of `PhaseGuard` and everything only they use; keep `architectWriteDenial` and the Bash write classifier it needs), delete `hooks/workflow_stop_guard.go` and its test, `cmd/stratus/main.go` (`hookHandlers`), `cmd/stratus/mods/stratus/hooks/hooks.json` (drop the four entries)
- Test: `hooks/flow_observe_test.go`, `hooks/flow_context_test.go`, `hooks/handler_test.go` (add), existing guard tests pruned to what stays

**Interfaces:**
- Consumes: `flow.StepForSkill`, `flow.ClassifyPath`, `flow.FinishOutcome`; Task 6 routes.
- Produces:
  - `func flowObservation(e HookEvent) (map[string]any, bool)`:
    - PostToolUse `Skill` with `tool_input.skill` starting `superpowers:` → `{session_id, cwd, kind:"skill", skill, args}` (`args` = `tool_input.args` string)
    - UserPromptSubmit whose `prompt` starts with `/superpowers:<name>` → kind `skill`, args = rest of the line
    - PostToolUse `Write|Edit|MultiEdit|NotebookEdit` with a path (`watcherExtractPaths`) whose `ClassifyPath` ≠ none → kind `file`, `paths` absolute (relative ones joined to `cwd`)
    - PostToolUse `Bash` when `bashWrittenPaths` has a classified path, the command contains `.superpowers/sdd`, or `FinishOutcome(command) != ""` → kind `bash`, `command` (≤ 500 bytes), `paths`
  - `func flowContext(e HookEvent) string` — the instruction below, plus, when `GET /api/flows?status=running` has a flow with `e.SessionID` in its sessions, a line `Your running flow: <title> (<id>). Steps: <Label> ✓, <Label> (beží), <Label>. Plan: <plan_rel>, <done>/<total> tasks done.` (parts only when present)
  - Instruction (exact):
    ```
    Stratus flow: make small changes (a fix you can show whole in one message) directly, without a flow. For a larger change, start a flow with mcp__stratus__flow_start: a short title, the steps you chose and one sentence on why; pass session_id from the Stratus comms line. The steps and their Superpowers skills:
    - clarify: superpowers:brainstorming (design in docs/superpowers/specs/)
    - diagnose: superpowers:systematic-debugging
    - plan: superpowers:writing-plans (plan in docs/superpowers/plans/)
    - implement: superpowers:subagent-driven-development or superpowers:executing-plans
    - finish: superpowers:finishing-a-development-branch
    A new feature usually goes clarify → plan → implement → finish, a bug diagnose → plan → implement → finish. When you change the steps, call mcp__stratus__flow_steps with the reason. Stratus records the progress from the skills and files by itself; the old /spec and /bug workflows and their tools are gone.
    ```
  - `SessionStart` context = MCP-disabled notice (its text now names `flow_start` instead of `register_workflow, transition_phase`) + `flowContext` + comms; the `Register a workflow…` line is gone.

- [ ] **Step 1: Write the failing tests** — `TestFlowObservation_SkillCall`, `TestFlowObservation_SlashCommandPrompt`, `TestFlowObservation_WriteUnderSuperpowers` (relative path joined to cwd), `TestFlowObservation_IgnoresOtherWrites`, `TestFlowObservation_BashLedgerAndFinish` (`rm -rf /p/.superpowers/sdd/x`, `gh pr create` → kind bash), `TestFlowContext_InstructionAndRunningFlow` (httptest API), `TestFlowContext_NoAPI` (instruction only), `TestFlowContext_IsCalm` (no `MUST`, `NEVER`, `FORBIDDEN`, `REQUIRED`), `TestSessionStart_NoWorkflowRegistrationLine`, `TestRun_UnknownHookAllows` (pipe an event into `Run("workflow_existence_guard", hookHandlersWithoutIt)` and assert allow), `TestAgentActivity_PostsFlowObservation`.
- [ ] **Step 2: Run** `go test ./hooks/ ./cmd/stratus/` → FAIL.
- [ ] **Step 3: Implement**; delete the removed guards and their tests; keep architect tests passing.
- [ ] **Step 4: Run** `go test ./hooks/... ./cmd/stratus/...` → PASS; `grep -rn "workflow_existence_guard\|delegation_guard\|bash_write_guard\|workflow_stop_guard" --include=*.go --include=*.json . | grep -v _test` → nothing outside docs.
- [ ] **Step 5: Commit** — `git commit -m "Observe flows in hooks and drop the workflow guards"`

### Task 9: Assets and docs — stop shipping the workflow skills and rule

**Files:**
- Delete: `cmd/stratus/skills/spec/`, `cmd/stratus/skills/spec-complex/`, `cmd/stratus/skills/bug/`, `cmd/stratus/skills/resume/`, `cmd/stratus/skills/summarize-workflow/`, `cmd/stratus/rules/workflow-governance.md`
- Modify: `cmd/stratus/skills/sync-stratus/SKILL.md` (the hook check names the hooks that remain; no `/spec`/`/bug` coordinator rules), `README.md` (workflow sections → a short "Flow" section; hook table; command table), `CLAUDE.md` (Workflow Phase Transitions → Flow section; hook list in the package map), any test that lists shipped assets (`cmd/stratus/assets_test.go`)
- Test: `cmd/stratus/prune_test.go` (add)

**Interfaces:** none new; `pruneRemovedAssets` already deletes pristine installed copies of assets no longer shipped.

- [ ] **Step 1: Write the failing test** — `TestRefresh_PrunesWorkflowSkillsAndRule`: a temp project whose `sync_state.asset_hashes` hold the shipped hashes of `skills/spec/SKILL.md`, `skills/bug/SKILL.md`, `rules/workflow-governance.md` (installed pristine) → after the refresh path, the files are gone and the keys dropped; a user-modified `skills/bug/SKILL.md` is kept and reported.
- [ ] **Step 2: Run** `go test ./cmd/stratus/ -run Prune` → FAIL (assets still shipped).
- [ ] **Step 3: Delete the assets, update the docs.**
- [ ] **Step 4: Run** `go test ./cmd/stratus/...` → PASS; `grep -rnE "register_workflow|transition_phase|/spec\b|/bug\b" README.md CLAUDE.md cmd/stratus/skills cmd/stratus/rules` → only historical mentions you deliberately kept (none expected).
- [ ] **Step 5: Commit** — `git commit -m "Stop shipping the spec/bug workflow skills and rule"`

### Task 10: Status line shows the flow

**Files:**
- Modify: `cmd/stratus/statusline.go`
- Test: `cmd/stratus/statusline_test.go` (add)

**Interfaces:**
- Consumes: dashboard state `flows` (Task 6).
- Produces: `slDashboard.Flows []*slFlow` (`id, title, sessions, steps[{key,status}], tasks[{status}]`); `fmtStratus(state, sessionID)` shows the running flow that lists this session, else the first running flow, as `◆ <title ≤ 30 runes…> · <Label of running step> <done>/<total>` (count only when the flow has tasks); with no flows it keeps today's workflow segment.

- [ ] **Step 1: Write the failing tests** — `TestFmtStratus_FlowOfThisSession`, `TestFmtStratus_FirstRunningFlow`, `TestFmtStratus_NoFlowsKeepsWorkflowSegment`.
- [ ] **Step 2: Run** `go test ./cmd/stratus/ -run FmtStratus` → FAIL.
- [ ] **Step 3: Implement** (session id comes from the status line's stdin JSON `session_id`).
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Show the running flow in the status line"`

### Task 11: Prehľad shows flows

**Files:**
- Modify: `frontend/src/lib/types.ts` (`Flow`, `FlowStep`, `FlowHistoryEntry`, `FlowTask`; `DashboardState.flows: Flow[]`), `frontend/src/lib/api.ts` (`listFlows(status?: 'running'|'done'|'abandoned'|'all', limit?: number)`, `closeFlow(id: string)`), `frontend/src/lib/store.svelte.ts` (`'flow_updated'` in `updateTypes`), `frontend/src/routes/Overview.svelte`
- Create: `frontend/src/components/FlowCard.svelte`, `frontend/src/lib/flow.ts` (`STEP_LABELS`, `stepClass(status)`, `taskProgress(flow)`)
- Test: `frontend/src/components/FlowCard.test.ts`, `frontend/src/lib/flow.test.ts`

**Interfaces:**
- Consumes: Task 6 JSON (snake_case fields as in Task 2 tags).
- Produces: `FlowCard` props `{ flow: Flow }`: title, status/outcome badge (Slovak: „beží“, „hotový“, „opustený“; outcomes „zlúčené“, „PR“, „zahodené“, „zrealizované“, „nahradený“, „ukončený“), step chips with labels and state, the reason, task list `done/total` with commits, design and plan paths, warnings in a visible warning box, collapsible history (`čas · kto · zmena — dôvod`), button „Ukončiť flow“ for running flows (asks `confirm('Ukončiť flow „<title>“?')`, then `closeFlow`).
- Overview: section „Flowy“ first (running flows from `appState.dashboard.flows`; empty text „Žiadny bežiaci flow. Väčšiu zmenu začni v relácii Vedenia, Stratus ju sleduje sám.“), then „Hotové flowy“ (`listFlows('all', 20)` minus running, collapsed cards), then the old active-workflow block retitled „Staré workflowy (len na čítanie)“ and shown only when there are any; the text „No active workflows. Use /spec or /bug…“ goes.

- [ ] **Step 1: Write the failing tests** — `flow.test.ts`: `it('should count done tasks when tasks exist')`, `it('should label every step key in Slovak')`; `FlowCard.test.ts`: `it('should show steps with the running one marked')`, `it('should show warnings when the flow has some')`, `it('should close the flow when the user confirms')`, `it('should not close the flow when the user cancels')`.
- [ ] **Step 2: Run** `cd frontend && npx vitest run src/components/FlowCard.test.ts src/lib/flow.test.ts` → FAIL.
- [ ] **Step 3: Implement**; match the card styles of the existing workflow cards in `Overview.svelte`.
- [ ] **Step 4: Run** `npx vitest run` and `npm run check` → PASS, 0 errors.
- [ ] **Step 5: Commit** — `git commit -m "Show flows in Prehľad"`

### Task 12: Superpowers version and update

**Files:**
- Create: `api/routes_superpowers.go`, `frontend/src/components/SuperpowersCard.svelte`
- Modify: `api/server.go` (routes; fields for the cached latest release and the update lock; `runCommand` seam), `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/routes/Settings.svelte` (card after „General“), `frontend/src/lib/store.svelte.ts` (`superpowers_update` events)
- Test: `api/routes_superpowers_test.go`, `frontend/src/components/SuperpowersCard.test.ts`

**Interfaces:**
- Consumes: `flow.VerifiedSuperpowers`; `findClaude` / `s.lookClaude`.
- Produces:
  - `type superpowersInstall struct{ Scope, Version, Marketplace, ProjectPath string }` (JSON snake_case)
  - `func readSuperpowersInstalls(home string) ([]superpowersInstall, error)` — `~/.claude/plugins/installed_plugins.json`, every `plugins["superpowers@<mkt>"]` entry; missing file → empty, nil
  - `func marketplaceSuperpowersVersion(home, mkt string) string` — `~/.claude/plugins/marketplaces/<mkt>/.claude-plugin/marketplace.json`, the `superpowers` entry's `version` (`""` when absent or null)
  - `GET /api/superpowers` → `{installed[], latest, latest_url, verified[], marketplaces: {<mkt>: <version>}, update_available, updating}`; latest from `https://api.github.com/repos/obra/superpowers/releases/latest`, cached 6 h, GitHub failure → `latest: ""` (not an error)
  - `POST /api/superpowers/update` → 202 `{accepted: true}`, 409 while running; in the background for each distinct marketplace: `claude plugin marketplace update <mkt>`, then per install `claude plugin update superpowers@<mkt> --scope <scope> --json` (project scope runs with `Dir = project_path`); each line of output and the end go out as WS `superpowers_update` `{msg}` / `{done: true, error?}`
  - `SuperpowersCard`: installed rows („používateľ“ / „projekt <cesta>“, version, marketplace), latest version with link, „overené so Stratusom: 7.0.2, 7.1.0“, warning when an installed version is not verified („Stratus túto verziu Superpowers nepozná; čítanie plánov a záznamov môže zlyhať.“), note when a marketplace offers less than the latest („Marketplace <mkt> ponúka <v>. Verziu <latest> má marketplace obra/superpowers-marketplace: `claude plugin marketplace add obra/superpowers-marketplace`.“), button „Aktualizovať“ with the log, and after `done` „Reštartuj relácie Claude, aby načítali novú verziu.“

- [ ] **Step 1: Write the failing tests** — Go: `TestReadSuperpowersInstalls_UserAndProject`, `TestReadSuperpowersInstalls_MissingFile`, `TestMarketplaceSuperpowersVersion_NullAndSet`, `TestSuperpowersStatus_UpdateAvailable` (fake GitHub via an injectable URL/client), `TestSuperpowersUpdate_RunsCommandsInOrder` (fake `runCommand` records `name args dir`), `TestSuperpowersUpdate_ConflictWhileRunning`. TS: `it('should warn when the installed version is not verified')`, `it('should name the marketplace that has the latest version')`, `it('should start the update when the user clicks Aktualizovať')`.
- [ ] **Step 2: Run** `go test ./api/ -run Superpowers` and `npx vitest run src/components/SuperpowersCard.test.ts` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./api/...`, `npx vitest run`, `npm run check` → PASS.
- [ ] **Step 5: Commit** — `git commit -m "Show the Superpowers version and update it from Settings"`

### Task 13: End-to-end check and release notes

**Files:**
- Create: `scripts/flow-smoke.sh` (headless end-to-end check, documented at its top)
- Create (git-ignored, never committed): `.superpowers/releases/stage-3a-release-notes.md` in the main checkout `/home/martin/Documents/projects/stratus-v2`

- [ ] **Step 1: Full suites** — `go vet ./... && go test -race ./...`; `cd frontend && npx vitest run && npm run check && npm run build`; `go build ./...` → all green.
- [ ] **Step 2: Write `scripts/flow-smoke.sh`**: temp project dir with `.stratus.json` (free port, temp `data_dir`), start `go run ./cmd/stratus serve` in it, then pipe hook JSON into `go run ./cmd/stratus hook agent_activity` (env `STRATUS_PORT`) and `curl` the API: `flow_start` (POST `/api/flows`), Skill brainstorming, Write spec, Skill writing-plans, Write plan with 2 tasks, Skill subagent-driven-development, Write ledger with both tasks complete, Bash `rm -rf <ws>` (delete it for real), Skill finishing-a-development-branch, Bash `gh pr create` → assert with `jq`: flow `done`, outcome `pr`, 2/2 tasks, steps clarify/plan/implement/finish done; `stratus hook session_start` output contains `mcp__stratus__flow_start` and not `register_workflow`; within 10 s a wiki page exists whose metadata source is `workflow:<flow id>`. Exit non-zero on any failed assertion; kill the server on exit.
- [ ] **Step 3: Run it** — `bash scripts/flow-smoke.sh` → `OK`.
- [ ] **Step 4: Release notes (private)** — list per running project server (ports from each project's `.stratus.json`) the workflows still active (`GET /api/workflows` where phase ≠ complete and not aborted), what disappears (skills, rule, guards, MCP tools), what the user does after the upgrade (`stratus refresh` runs on restart; finish or abort the listed workflows in Prehľad; optionally switch Superpowers to 7.1.0).
- [ ] **Step 5: Commit** — `git add scripts/flow-smoke.sh && git commit -m "Add a headless end-to-end check of the flow"`
