# Etapa 4a: roly, náročnosť a tvrdé pravidlá — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every role agent runs with the model and effort the roles table sets for its role and the task's difficulty, the Kontrola agent writes nothing, Diagnostika writes only in its own copy, Implementácia runs only in a flow with an approved plan, and push, merge and deploy need the user's yes in every permission mode.

**Architecture:** A new `roles` package holds the table (defaults, a global file, a project override), the Claude Code model catalog, the launch-line parser and the pure launch check. Two new strict hooks (`agent_guard` on Agent, `release_guard` on Bash) and the tightened `phase_guard` run with `onFailure: "block"` and deny when their input cannot be read. The server answers the checks, records role launches for the agent cards, holds release commands of bypass-mode sessions for the window, and writes raises and grants into the flow. The window gets the roles table in Tím, role details on agent cards, a release card in „Čaká na teba“ and the deploy commands in Nastavenia.

**Tech Stack:** Go 1.x (`net/http`, `os/exec`), Svelte 5 + TypeScript (vitest), Claude Code plugin hooks (`hooks.json`), Claude Code subagent definitions (Markdown with YAML frontmatter).

**Spec:** `docs/superpowers/specs/2026-12-16-native-app-design.md` — §6.5, §6.6 rules 1–3, §6.7 (Agenti, Tím, Nastavenia), §6.11 stage 4, §6.12 stage 4, §6.15 (hard rules in every mode), §6.16 points 2, 6, 7, 12, 13, 14, 17, §7, §8.

## Scope: what 4a does and what 4b does

Stage 4 is split like stage 3. **4a (this plan):** the roles table and its catalog, the four role agents and Explore on Haiku, the replacement of the `delivery-*` agents, the Agent-tool check (role, difficulty, model, effort, rule 1 for Implementácia), rule 2 (Kontrola, Diagnostika, Návrh a plán), rule 3 (push, merge, PR merge, deploy) with „Povoliť do konca flow“ and the bypass-mode hold, the role instruction in every session start, the Tím table with block counts, role details on agent cards, deploy commands in Nastavenia, Vedenie launched from the table. Realizácia stays with Vedenie through SDD, now with role agents.

**4b (next plan):** the Koordinátor session (agent definition with `tools: Agent(...)`, launch after approval in its own tab with `CLAUDE_CODE_DISABLE_WORKFLOWS=1`, fast mode off, checklist and nudges, cross-session messages to Vedenie), the flow worktree with `.worktreeinclude` and dependency install, the default permission mode per role, the real model and effort of sessions and agents (`resolvedModel`, SessionStart, overriding env vars, PostModelSwitch), usage per flow, role, difficulty and model, the fast-mode state, and the Koordinátor-only agent restriction.

## Global Constraints

- Roles (key → label → agent name): `plan` → „Návrh a plán“ → `navrh-a-plan`; `diagnose` → „Diagnostika“ → `diagnostika`; `implement` → „Implementácia“ → `implementacia`; `review` → „Kontrola“ → `kontrola`. Single settings: `lead` → „Vedenie“, `coordinator` → „Koordinátor“.
- Difficulty keys and words come from `flow.Difficulty` (`simple` jednoduchá, `normal` bežná, `hard` náročná) and `flow.ParseDifficulty`.
- Models are the Agent tool's aliases only: `fable`, `opus`, `sonnet`, `haiku`. Effort levels: `low`, `medium`, `high`, `xhigh`, `max`.
- Default table (spec §6.7, Vedenie per the user's decision of 2026-12-17, v0.27.2):

  | Rola | simple | normal | hard |
  |---|---|---|---|
  | plan | fable · low | fable · medium | fable · high |
  | diagnose | opus · low | opus · medium | fable · high |
  | implement | sonnet · low | sonnet · medium | sonnet · high |
  | review | opus · low | opus · medium | opus · high |
  | lead | opus · high (one setting) | | |
  | coordinator | opus · medium (one setting) | | |

- The global table lives at `$XDG_CONFIG_HOME/stratus/roles.json` (an absolute `XDG_CONFIG_HOME`, else `~/.config/stratus/roles.json`); the project override is the `roles` key of `.stratus.json`, cell by cell. Effective cell = project, else global, else default.
- Launch line (one line in the agent prompt, keywords case-insensitive, first matching line wins): `Stratus: task 6`, `Stratus: tasks 3, 4`, `Stratus: difficulty normal` (any word `flow.ParseDifficulty` accepts), `Stratus: final`, each optionally followed by `; raise: <reason>`.
- Raise: one level up, capped at `hard`, reason required, written to the flow history.
- `agent_guard`, `release_guard` (PreToolUse) and `phase_guard` carry `"onFailure": "block"` in `hooks.json` and deny when their stdin cannot be parsed. `release_guard` and `agent_guard` deny when the Stratus API does not answer. Every other hook stays fail-open.
- Release hold: at most 600 s; `release_guard`'s PreToolUse entry has `"timeout": 660`.
- Deploy commands: `.stratus.json` `release.deploy_commands`, at most 20 entries, each 1–200 characters after trimming, no newline; default none.
- Copy that Stratus puts into sessions is calm: no MUSÍŠ, NIKDY, MUST, NEVER, capitals for emphasis (spec §6.16 point 12). UI copy is Slovak.
- Never run `npm run build` (it writes tracked `cmd/stratus/static`); build the frontend for checks with `npx vite build --outDir <scratch dir> --emptyOutDir`.
- Commit trailers on every commit:
  ```
  Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_01GBsriF1rb5FTW8kL9DFmru
  ```

## Decisions (builder, recorded for the user)

1. **Split into 4a and 4b** as above. Why: 4a alone is the size of 3b, and every 4a rule is useful while Vedenie still runs SDD itself.
2. **Vedenie defaults to opus · high**, not the spec's fable · high. Why: the user changed it on 2026-12-17 („Fable žerie tokeny“, released as v0.27.2).
3. **Effort is checked from the Agent call.** The Agent tool takes `model` and `effort` (Claude Code docs, Agent tool input), so the hook sees both and generated per-difficulty definitions are not needed (spec §6.5 fallback unused). Role definitions carry no `model` or `effort`. Cost if wrong: skills that fork into a role agent (`code-review` → `kontrola`) run on the session's model; parked for 4b's real-model view.
4. **Bypass mode is held for the window, no probe.** The probe of a hook `ask` in `--dangerously-skip-permissions` was refused by the auto-mode check. `release_guard` therefore treats `permission_mode: bypassPermissions` as "the prompt is skipped" and holds the command for a click in the window, which spec §6.15 already prescribes. Cost if wrong: a bypass-mode user clicks in the window where the terminal prompt would have sufficed.
5. **Role launches are kept in memory** (last 500), linked to agent cards on SubagentStart by session and agent type, oldest first. A server restart forgets them; the cards then show no role.
6. **Diagnostika uses `isolation: worktree`.** Its copy starts from the default branch unless the user set `worktree.baseRef: head`, so its definition tells it to `git checkout --detach <commit>` with the commit Vedenie gives in the prompt. Stratus does not change the user's settings.
7. **Release detection is local in the hook** (no API call for ordinary Bash). Only a detected release command contacts the server. Commands hidden in scripts (`bash -c`, `make release`) are caught only when the user lists them as deploy commands.

## Review Focus

1. A Bash command that only mentions push (`echo "git push"`, `git log --grep push`, `grep -r "gh pr merge" .`) must not be held or asked about — test in Task 6.
2. Two role launches of the same role in one session must not both be told "allowed" with the stale difficulty after a plan edit made the approval stale — test in Task 5 (stale approval denies task lines).
3. A roles save that names an effort the chosen model does not list (`haiku` with `xhigh` when the catalog lists no efforts for haiku) must be rejected with 400, not saved — test in Task 2.
4. A release hold whose window closes mid-wait must end with a deny that says why, not hang until the hook timeout — test in Task 7.
5. `stratus hook agent_guard` given malformed stdin must deny (exit 2), not allow — test in Task 4.

---

### Task 1: The roles table

**Files:**
- Create: `roles/table.go`, `roles/table_test.go`
- Modify: `config/config.go` (add `SaveSection`), `config/save_test.go`

**Interfaces:**
- Produces:
  ```go
  package roles
  type Role string
  const (Plan Role = "plan"; Diagnose Role = "diagnose"; Implement Role = "implement"; Review Role = "review")
  var AgentRoles = []Role{Plan, Diagnose, Implement, Review}
  func (r Role) Label() string            // "Návrh a plán", "Diagnostika", "Implementácia", "Kontrola"
  func (r Role) Agent() string            // "navrh-a-plan", "diagnostika", "implementacia", "kontrola"
  func RoleForAgent(subagentType string) (Role, bool)
  type Setting struct { Model string `json:"model"`; Effort string `json:"effort"` }
  type Table struct {
      Agents      map[Role]map[flow.Difficulty]Setting `json:"agents,omitempty"`
      Lead        *Setting `json:"lead,omitempty"`
      Coordinator *Setting `json:"coordinator,omitempty"`
  }
  func Default() Table
  func GlobalPath() string                // $XDG_CONFIG_HOME/stratus/roles.json or ~/.config/stratus/roles.json
  func LoadGlobal(path string) (Table, error)        // missing file → empty Table, nil
  func SaveGlobal(path string, t Table) error        // creates the directory, writes atomically
  func LoadProject(stratusJSON string) (Table, error) // the "roles" key; missing → empty Table
  func SaveProject(stratusJSON string, t Table) error // via config.SaveSection(path, "roles", …)
  type Source string                      // "default" | "global" | "project"
  func Effective(global, project Table) (Table, map[string]Source) // keys "implement.hard", "lead", "coordinator"
  func (t Table) For(r Role, d flow.Difficulty) Setting
  ```
- `config.SaveSection(path, key string, value json.RawMessage) error` — rewrites one top-level key of `.stratus.json` under the same lock `SaveLocked` uses and keeps every other key; a nil/empty value removes the key.

- [ ] **Step 1: Write the failing tests** in `roles/table_test.go`:
  - `TestDefault_MatchesSpecTable`: all 12 agent cells and lead/coordinator equal the Global Constraints table.
  - `TestEffective_ProjectOverGlobalOverDefault`: global sets `implement.hard` to opus·high, project sets `implement.hard` to sonnet·max and `lead` to fable·high → effective `implement.hard` = sonnet·max with source `project`, `implement.normal` = sonnet·medium source `default`, `lead` = fable·high source `project`, `coordinator` source `default`.
  - `TestLoadGlobal_MissingFileIsEmpty` and `TestSaveGlobal_RoundTrip` (in `t.TempDir()`, with `XDG_CONFIG_HOME` set through `t.Setenv`; `GlobalPath()` ends in `stratus/roles.json` under it; a relative `XDG_CONFIG_HOME` is ignored).
  - `TestSaveProject_KeepsOtherKeys`: a `.stratus.json` with `{"port": 41799, "stt": {"x": 1}}` keeps both after `SaveProject`, and `LoadProject` returns what was saved.
  - `TestRoleForAgent`: `"implementacia"` → Implement, true; `"delivery-code-reviewer"` → false; `"general-purpose"` → false.
  - In `config/save_test.go`: `TestSaveSection_ReplacesOnlyThatKey`, `TestSaveSection_EmptyRemovesKey`.
- [ ] **Step 2: Run** `go test ./roles/ ./config/` — expect FAIL (package/func missing).
- [ ] **Step 3: Implement** `roles/table.go` and `config.SaveSection`.
- [ ] **Step 4: Run** `go test ./roles/ ./config/` — expect PASS.
- [ ] **Step 5: Commit** `feat(roles): add the roles table with global and project layers`.

### Task 2: Catalog, roles API and Vedenie from the table

**Files:**
- Create: `roles/catalog.go`, `roles/catalog_test.go`, `roles/testdata/initialize.json`, `api/routes_roles.go`, `api/routes_roles_test.go`
- Modify: `api/server.go` (routes, catalog cache field), `api/routes_terminals.go` (`leadCommand`), its test

**Interfaces:**
- Consumes: Task 1.
- Produces:
  ```go
  type Model struct { Alias string `json:"model"`; Efforts []string `json:"efforts"` }
  func ParseInitialize(raw []byte) ([]Model, error)   // the control_response payload of "initialize"
  func FetchCatalog(ctx context.Context, claudeBin, dir string) ([]Model, error)
  func StaticCatalog() []Model                        // fable/opus/sonnet: low..max; haiku: none
  func Validate(t Table, catalog []Model) error       // unknown role/difficulty, model or effort → error naming the cell
  ```
  - `GET /api/roles` → `{"table": Table (effective), "global": Table, "project": Table, "sources": {...}, "catalog": [Model], "catalog_error": "", "labels": {"plan": "Návrh a plán", …}}`
  - `PUT /api/roles?scope=global|project` with a partial `Table` body → 400 on invalid scope, unknown keys (`DisallowUnknownFields`), or `Validate` error; else save and answer like GET. `{}` with `scope=project` clears the override.
  - `leadCommand(claudeBin, rcName, mode string, lead roles.Setting) []string` — `--model <lead.Model> --effort <lead.Effort>` (omit `--effort` when empty).

- [ ] **Step 1: Capture the fixture.** Run `claude -p --input-format stream-json --output-format stream-json --verbose --setting-sources user,project,local` in a scratch directory, send one line `{"type":"control_request","request_id":"1","request":{"subtype":"initialize","hooks":null}}`, read lines until the `control_response` with `request_id` `"1"`, then close stdin and kill the process. No user message is sent, so no model turn runs. Save that response line to `roles/testdata/initialize.json`. The old implementation is in git history: `git show 957d8cb~1:teamruntime/stream.go` (fields `models[].value`, `models[].resolvedModel`, `models[].supportedEffortLevels`).
- [ ] **Step 2: Write the failing tests:**
  - `TestParseInitialize_Fixture`: returns at least `opus` and `sonnet`, each with non-empty efforts; entries whose `value`/`resolvedModel` maps to none of the four aliases are dropped (an alias maps when `value` equals it or `resolvedModel` contains `-<alias>-`).
  - `TestValidate_RejectsEffortTheModelLacks`: `implement.hard` = haiku·xhigh against a catalog where haiku has no efforts → error containing `implement.hard`; haiku with `""` effort passes.
  - `TestValidate_RejectsUnknownModel` (`gpt-5`) and `TestValidate_RejectsUnknownDifficulty` (`"extreme"`).
  - `routes_roles_test.go`: `TestRolesGet_ReportsSources`, `TestRolesPut_InvalidScope400`, `TestRolesPut_UnknownField400`, `TestRolesPut_BadEffort400`, `TestRolesPut_ProjectEmptyClears`. Inject the catalog through a server field (`s.rolesCatalog func(ctx) ([]roles.Model, error)`) so tests never run `claude`.
  - `TestLeadCommand_UsesTable`: lead fable·high → args contain `--model fable --effort high`.
- [ ] **Step 3: Run** `go test ./roles/ ./api/ -run 'Roles|Initialize|Validate|LeadCommand'` — expect FAIL.
- [ ] **Step 4: Implement.** `FetchCatalog` uses a 15 s context and the claude binary the terminals already resolve. The server caches a successful catalog for 1 h; on error it serves `StaticCatalog()` and sets `catalog_error` to the error text, and `PUT` validates against whichever catalog GET would show. The lead terminal reads the effective table at launch.
- [ ] **Step 5: Run** the tests again — PASS; then `go test ./api/ ./roles/`.
- [ ] **Step 6: Commit** `feat(roles): read the model catalog and serve the roles table`.

### Task 3: Role agents, Explore on Haiku, and the end of the delivery agents

**Files:**
- Create: `cmd/stratus/agents/navrh-a-plan.md`, `diagnostika.md`, `implementacia.md`, `kontrola.md`, `Explore.md`
- Delete: `cmd/stratus/agents/delivery-*.md` (14 files) and this repository's tracked copies `.claude/agents/delivery-*.md` (`git rm`, as stage 3a did for removed skills)
- Modify: `cmd/stratus/skills/{code-review,security-review,run-tests,find-bugs,explain-architecture,create-architecture}/SKILL.md` (`agent:` and text), `cmd/stratus/skills/{create-agent,sync-stratus}/SKILL.md` (text naming delivery agents), `cmd/stratus/main.go` (help text listing agents), Go code that treats the `delivery-` prefix as "a Stratus agent" (`api/brief.go`, `api/routes_workflow_agents.go`, `api/routes_workflow_insights.go`, `orchestration/coordinator.go` — where it gates recording or delegation, accept `roles.RoleForAgent` too; leave read-only history code that only displays old names), `cmd/stratus/*_test.go` that list embedded agents.

**Frontmatter (exact):**
```yaml
# navrh-a-plan.md
name: navrh-a-plan
description: Návrh a plán — návrh riešenia, ADR a plán úloh so stupňom náročnosti pri každej úlohe. Zapisuje len Markdown do docs/.
tools: Read, Grep, Glob, Bash, Write, Edit, mcp__stratus
# diagnostika.md
name: diagnostika
description: Diagnostika — hľadá príčinu chyby. Zapisuje len do svojej dočasnej kópie projektu, výsledok a test odovzdá ako text.
tools: Read, Grep, Glob, Bash, Write, Edit, mcp__stratus
isolation: worktree
# implementacia.md
name: implementacia
description: Implementácia — urobí jednu úlohu schváleného plánu s testami a commitom.
tools: Read, Grep, Glob, Bash, Write, Edit, mcp__stratus
# kontrola.md
name: kontrola
description: Kontrola — porovná zmenu s plánom a návrhom a hľadá chyby, ktoré menia správnosť. Nič nezapisuje.
tools: Read, Grep, Glob, Bash, mcp__stratus
# Explore.md
name: Explore
description: Read-only search agent for broad codebase searches; runs on Haiku.
model: haiku
disallowedTools: Edit, Write, NotebookEdit
```

**Bodies** (Slovak, calm, each under 40 lines). They say:
- all four: what the role does, that the prompt's `Stratus:` line is for Stratus, and to report status (DONE / DONE_WITH_CONCERNS / BLOCKED / NEEDS_CONTEXT) with what was verified;
- `implementacia` and `navrh-a-plan` (spec §6.16 point 7): „Pokračuj, kým nie je úloha celá hotová. Zmenu over skutočnou kontrolou (test, build alebo príkaz) a v správe uveď, čo si spustil a čo vyšlo.“;
- `navrh-a-plan`: each plan task gets `**Náročnosť:** <jednoduchá|bežná|náročná> — <dôvod na jeden riadok>` (spec §6.5);
- `kontrola` (spec §6.16 point 6): „Porovnaj zmenu s plánom a návrhom. Hľadaj len chyby, ktoré menia správnosť voči nim. Štýl a vkus nie sú nález. „Bez nálezov“ je platný výsledok. Opravu spustí len nález must_fix.“ plus the verdict format of `review-verdict-format.md`;
- `diagnostika` (spec §6.6 rule 2, Decision 6): works in its own copy; first `git checkout --detach <commit>` when the prompt names a commit; adds diagnostic prints or a failing test there; nothing from the copy is merged; the test goes back in the report as text.
- `Explore` body: one paragraph on read-only searching, thoroughness levels quick/medium/very thorough.

- [ ] **Step 1: Write the failing tests:** in the existing embed/asset test file of `cmd/stratus` (where embedded agents are listed), `TestEmbeddedAgents_AreTheRoleAgents`: the embedded `agents/` holds exactly the five files above, each parses with `name` equal to its file stem, `kontrola`'s `tools` contain no `Write`/`Edit`, `Explore` has `model: haiku`, `diagnostika` has `isolation: worktree`, and no body contains `MUSÍŠ`, `NIKDY`, `MUST` or `NEVER`. `TestSkills_ForkIntoRoleAgents`: the six skills' `agent:` values are `kontrola` (code-review, security-review, run-tests), `diagnostika` (find-bugs), `navrh-a-plan` (explain-architecture, create-architecture).
- [ ] **Step 2: Run** `go test ./cmd/stratus/ -run 'EmbeddedAgents|ForkIntoRoleAgents'` — FAIL.
- [ ] **Step 3: Implement** the files, deletions and references. `grep -rn "delivery-" --include=*.go --include=*.md cmd/ api/ hooks/ orchestration/ README.md CLAUDE.md` afterwards lists only history/display code and docs about old workflows.
- [ ] **Step 4: Run** `go test ./...` — PASS. Check that `refresh` prunes pristine installed `delivery-*` copies through the existing `pruneRemovedAssets` (an existing prune test or a new case in `prune_test.go` with one delivery agent).
- [ ] **Step 5: Commit** `feat(agents): replace the delivery agents with four role agents and Explore on Haiku`.

### Task 4: Strict hooks and rule 2

**Files:**
- Modify: `hooks/handler.go` (strict names, `PermissionDecisionReason`), `hooks/phase_guard.go`, `hooks/phase_guard_test.go`, `hooks/handler_test.go`, `cmd/stratus/mods/stratus/hooks/hooks.json`, `cmd/stratus/plugin_test.go` or the hooks.json test that pins entries

**Interfaces:**
- Produces:
  - `PreToolUseOutput` gains `PermissionDecisionReason string \`json:"permissionDecisionReason,omitempty"\``.
  - `var strictHooks = map[string]bool{"phase_guard": true, "agent_guard": true, "release_guard": true}`; `Run` blocks (exit 2, reason `Stratus: vstup hooku <name> sa nedá prečítať, akcia sa preto zablokovala.`) when `ReadEvent` fails for a strict name, and allows as today for others.
  - `PhaseGuard` rules by `agent_type`: `navrh-a-plan` keeps the docs-only rule (today's `docsOnlyAgents`, now only this agent); `kontrola` may not use Write/Edit/NotebookEdit and may not run a Bash write command (`isWriteBashCommand` after `stripScratchpadWrites`, `/dev/null` and fd dups removed); `diagnostika` may write a file only inside a git worktree of the same repository whose top is not the project root's top (`sameRepoWorktree`), and may run a Bash write command only when `event.Cwd` is inside such a worktree and every redirect and `mkdir` target resolves inside that same worktree.
  - Deny reasons (exact):
    - kontrola: `Kontrola nič nezapisuje. Nález opíš v správe; opraví ho Implementácia.`
    - diagnostika: `Diagnostika zapisuje len vo svojej kópii projektu (isolation: worktree). Výpis alebo test pridaj tam a test odovzdaj v správe ako text.`
    - navrh-a-plan: today's architect message with the agent name `navrh-a-plan`.
  - `hooks.json`: the `phase_guard` entry gains `"onFailure": "block"`.

- [ ] **Step 1: Write the failing tests:** `TestRun_StrictHookBlocksUnreadableInput` (run the `Run` path through the existing test seam or a subprocess with `os.Args`; malformed stdin to `agent_guard` → exit code 2 and the reason on stderr; same stdin to `watcher` → `{"continue":true}`), `TestPhaseGuard_KontrolaCannotWrite` (Write → deny; Bash `go test ./...` → allow; Bash `sed -i s/a/b/ x.go` → deny; Bash `go test ./... > /tmp/out.txt` → allow), `TestPhaseGuard_DiagnostikaWritesOnlyInItsWorktree` (a temp repo with a second worktree via `git worktree add`: Write inside the second → allow; inside the project → deny; Bash `echo x > dbg.txt` with Cwd = second worktree → allow, with Cwd = project → deny), `TestPhaseGuard_NavrhAPlanDocsOnly` (docs/x.md allow, main.go deny), `TestPhaseGuard_OldDeliveryArchitectNoLongerSpecial`, `TestHooksJSON_StrictEntriesBlockOnFailure` (phase_guard has `onFailure: block`).
- [ ] **Step 2: Run** `go test ./hooks/ ./cmd/stratus/` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./hooks/ ./cmd/stratus/` — PASS.
- [ ] **Step 5: Commit** `feat(hooks): enforce rule 2 for the role agents and block when a rule hook cannot read its input`.

### Task 5: The launch check

**Files:**
- Create: `roles/launch.go`, `roles/launch_test.go`, `api/routes_roles_check.go`, `api/routes_roles_check_test.go`
- Modify: `flow/flow.go`, `flow/tracker.go` (raise history), their tests; `api/server.go`

**Interfaces:**
- Consumes: Tasks 1–2; `flow.Tracker.RunningForSession`, `flow.Difficulty.Label()`.
- Produces:
  ```go
  type Marker struct { Tasks []int; Difficulty flow.Difficulty; Final bool; Raise string }
  var ErrNoMarker = errors.New("no Stratus line")
  func ParseMarker(prompt string) (Marker, error)
  type FlowView struct { Running, Approved, Stale bool; Current flow.StepKey; Tasks map[int]flow.Difficulty }
  type Launch struct { Role Role; Model, Effort, Prompt string }
  type Verdict struct { Allow bool; Reason string; Tasks []int; Difficulty, From flow.Difficulty; Raised string; Model, Effort string }
  func Check(t Table, in Launch, fv FlowView) Verdict
  func ViewOf(f *flow.Flow) FlowView   // nil → zero view
  ```
  - `func (t *Tracker) RecordRaise(sessionID string, change, reason string) error` — appends `HistoryEntry{By: "Vedenie", Change: change, Reason: reason}` to the session's running flow and saves.
  - `POST /api/roles/check` body `{"session_id","tool_use_id","subagent_type","model","effort","prompt"}` → `{"allow": bool, "reason": string}`; 400 on a non-role `subagent_type`. On allow it stores a `RoleLaunch{SessionID, ToolUseID, Role, Tasks, Difficulty, Model, Effort, Raised, At}` in a 500-entry in-memory list and, when raised, calls `RecordRaise` with change `Zvýšený stupeň pre <Label>: <from label> → <to label>`.

**Check order and exact reasons** (`<L>` = role label, `<d>` = difficulty label, `<m>`/`<e>` = expected model/effort):
1. `ParseMarker` error → `<L>: do promptu pridaj jeden riadok pre Stratus, napríklad „Stratus: task 6“ (úloha zo schváleného plánu), „Stratus: difficulty normal“ (mimo Realizácie) alebo „Stratus: final“ (záverečná kontrola). <detail>` where `<detail>` is the parse error text.
2. Role `implement` without a running flow whose approval exists and is not stale → `Implementácia beží len vo flow so schváleným plánom. Malú zmenu urob priamo, väčšiu najprv naplánuj a nechaj schváliť cez flow_approve.`
3. Task line without such a flow → `Úlohy z plánu sa dajú uviesť až po schválení plánu.`; unknown index → `Úloha <n> v schválenom pláne nie je.` Difficulty = hardest of the tasks.
4. Difficulty line while the flow's current step is `implement` → `V Realizácii uveď číslo úlohy („Stratus: task N“); stupeň sa vezme zo schváleného plánu.`
5. `final` → `hard`.
6. Raise → one level up, capped at `hard`; an empty reason after `raise:` is a parse error.
7. Model or effort differ from `t.For(role, difficulty)`:
   - one task: `<L>, úloha <n> je <d>: model <m>, úroveň <e>.`
   - several: `<L>, úlohy <n1>, <n2> (najťažšia je <d>): model <m>, úroveň <e>.`
   - difficulty line: `<L>, stupeň <d>: model <m>, úroveň <e>.`
   - final: `<L>, záverečná kontrola je náročná: model <m>, úroveň <e>.`
   - raised: append ` Stupeň je zvýšený o jeden.`
   - always append ` Zavolaj agenta s model: "<m>" a effort: "<e>".` (when `<e>` is empty: ` Zavolaj agenta s model: "<m>" bez effort.`)
8. Otherwise allow.

- [ ] **Step 1: Write the failing tests** (table-driven in `launch_test.go`): every reason above with exact strings, including `TestCheck_SpecExample` — implement, task 6 hard, call sonnet·medium → reason starts `Implementácia, úloha 6 je náročná: model sonnet, úroveň high.`; `TestCheck_StaleApprovalDeniesTaskLine`; `TestCheck_BatchTakesHardest` (tasks 3 simple, 4 hard → hard); `TestCheck_RaiseCapsAtHard`; `TestCheck_ReviewWithDifficultyOutsideRealizacia` (no flow, `difficulty hard`, opus·high → allow); `TestParseMarker` cases (`Stratus: tasks 3,4`, `stratus: TASK 6 ; raise: BLOCKED twice`, `Stratus: difficulty náročná`, `Stratus: final`, `Stratus: task six` → error, no line → `ErrNoMarker`, the first matching line wins). In `routes_roles_check_test.go`: `TestRolesCheck_RecordsLaunch`, `TestRolesCheck_RaiseWritesFlowHistory`, `TestRolesCheck_NonRoleAgent400`.
- [ ] **Step 2: Run** `go test ./roles/ ./api/ ./flow/ -run 'Check|Marker|RecordRaise'` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the tests — PASS; `go test ./...`.
- [ ] **Step 5: Commit** `feat(roles): check role, difficulty, model and effort of every role agent launch`.

### Task 6: The agent guard and the release detector

**Files:**
- Create: `hooks/agent_guard.go`, `hooks/agent_guard_test.go`, `release/release.go`, `release/release_test.go`
- Modify: `flow/git.go` (export `GitBranch`), its callers; `cmd/stratus/main.go` (register `agent_guard`, `release_guard`; help text); `hooks.json`

**Interfaces:**
- Consumes: `POST /api/roles/check` (Task 5), `roles.RoleForAgent`.
- Produces:
  ```go
  package release
  type Kind string
  const (Push Kind = "push"; MergeMain Kind = "merge-main"; PRMerge Kind = "pr-merge"; Deploy Kind = "deploy")
  func (k Kind) Label() string // "push", "zlúčenie do hlavnej vetvy", "zlúčenie PR", "nasadenie"
  func Detect(command, branch string, deploy []string) (Kind, string) // kind and the matching segment; "" when none
  ```
  - `Detect` splits the command into segments on `&&`, `||`, `;`, `|` and newlines (outside quotes and heredoc bodies), drops leading `VAR=value` assignments, and reads `git` global options (`-C <path>`, `-c <k=v>`, `--no-pager`) before the subcommand. `git push` → Push; `gh pr merge` → PRMerge; `git merge` (not `--abort`/`--continue`) → MergeMain when `branch` is `main` or `master` or an earlier segment is `git checkout|switch main|master`; a segment that starts with a deploy entry on a word boundary → Deploy.
  - `AgentGuard(event HookEvent) Decision`: tool `Agent` or `Task` with a role `subagent_type` → POST the check; allow → `Decision{Continue: true}`; deny → `blockAudited(event, "agent_guard", reason, nil)`; API error → block with `Stratus server neodpovedá, preto sa agent roly nespustí. Spusti server (stratus serve) a skús znova.` Any other tool or agent type → allow without a request.
  - `hooks.json` PreToolUse gains `{"matcher": "Agent|Task", "hooks": [{"type": "command", "command": "stratus hook agent_guard", "onFailure": "block"}]}`.

- [ ] **Step 1: Write the failing tests:** `release_test.go` — `TestDetect_Push` (`git push`, `git -C ../x push origin HEAD`, `FOO=1 git push`, `make test && git push`), `TestDetect_NotRelease` (`echo "git push"`, `git log --grep push`, `grep -r "gh pr merge" .`, `git merge-base a b`, `git merge --abort` on main), `TestDetect_MergeMain` (on main: `git merge feature` → MergeMain; on `feature`: `git merge main` → none; `git checkout main && git merge feature` on feature → MergeMain), `TestDetect_PRMerge`, `TestDetect_DeployPrefix` (`make release VERSION=1.2.3` with deploy `["make release"]` → Deploy; `make releases` → none), `TestDetect_HeredocBodyIgnored`. `agent_guard_test.go` with an `httptest` server: allow passes through, deny blocks with the server's reason, server down blocks with the exact text, `general-purpose` makes no request.
- [ ] **Step 2: Run** `go test ./release/ ./hooks/ -run 'Detect|AgentGuard'` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** — PASS; `go test ./...`.
- [ ] **Step 5: Commit** `feat(hooks): check role agent launches and detect push, merge and deploy commands`.

### Task 7: Rule 3 — ask, hold for the window, grant until the end of the flow

**Files:**
- Create: `hooks/release_guard.go`, `hooks/release_guard_test.go`, `api/routes_release.go`, `api/routes_release_test.go`
- Modify: `config/config.go` (`ReleaseConfig`, `ValidateReleaseConfig`), `api/routes_config*.go` (GET/PUT `/api/config/release`), `waits/waits.go` (release kind), `flow/flow.go` + `flow/tracker.go` (grant, record), `api/routes_waits.go` (annotate permission waits with `release_kind`), `hooks.json`

**Interfaces:**
- Consumes: `release.Detect` (Task 6), waits Await route (3b), `Tracker.RunningForSession`.
- Produces:
  - `config.ReleaseConfig{DeployCommands []string \`json:"deploy_commands"\`}` at `Config.Release` (`json:"release"`); `ValidateReleaseConfig` per Global Constraints; `GET/PUT /api/config/release` (PUT with a missing `deploy_commands` → 400).
  - `flow.Grant{At, By string}`; `Flow.ReleaseGrant *Grant \`json:"release_grant,omitempty"\``; `func (f *Flow) GrantRelease(at string) error` (not running → error); history change `Pravidlo 3: push, zlúčenie a nasadenie povolené do konca flow`, By `používateľ`. `Tracker.GrantRelease(id string) (*Flow, error)` (`ErrConflict` when not running); `Tracker.RecordRelease(sessionID string, kind release.Kind, command string) error` → history change `Pravidlo 3: <label> prebehol`, reason the command (first 200 runes).
  - `waits`: `Wait.Kind` gains `"release"` with fields `ReleaseKind string \`json:"release_kind,omitempty"\`` and `Command string \`json:"command,omitempty"\``; `func (s *Store) OpenRelease(sessionID, agentID, terminalID string, kind release.Kind, command string) Wait`; `func (s *Store) Decide(id, decision string) error` with decision `once|flow|deny` (others → `ErrInvalid`); `Result` gains `Decision string \`json:"decision,omitempty"\``. Permission waits gain `ReleaseKind` when their Bash detail is a release command.
  - `POST /api/release/check` `{"session_id","agent_id","command","kind","permission_mode"}` → `{"decision": "allow"|"ask"|"hold", "reason", "wait_id"}`: running flow with a grant → allow; `permission_mode == "bypassPermissions"` → open a release wait (annotated with the flow) → hold; else ask with reason `Stratus, pravidlo 3: <label> potrebuje tvoj súhlas. Povoľ to tu v termináli alebo cez Remote Control.`
  - `POST /api/waits/{id}/decide` `{"decision"}` → 404/409/400 like answer; `flow` also calls `GrantRelease` on the wait's flow (409 when it has none).
  - `POST /api/flows/{id}/release-grant` → the flow; 409 when not running.
  - `POST /api/release/record` `{"session_id","command","kind"}` → `RecordRelease`.
  - `ReleaseGuard(event HookEvent) Decision`: PreToolUse Bash → `Detect` with the branch from `flow.GitBranch(cwd)` and deploy entries read from `<CLAUDE_PROJECT_DIR or cwd>/.stratus.json`; none → allow without a request; allow → `PreToolUse{PermissionDecision: "allow", PermissionDecisionReason: "Stratus: povolené do konca flow."}`; ask → `PreToolUse{PermissionDecision: "ask", PermissionDecisionReason: reason}`; hold → `GET /api/waits/{id}/await?timeout=600s` (the 3b route), then `once`/`flow` → allow, otherwise block with:
    - deny: `Používateľ <label> v okne Stratusu nepovolil.`
    - timeout: `Na povolenie v okne sa čakalo 10 minút. Opýtaj sa používateľa a príkaz zopakuj, keď súhlasí.`
    - released because no window is connected: `Relácia beží v režime bez povolení a okno Stratusu nie je otvorené, preto <label> čaká na povolenie v okne. Otvor okno a príkaz zopakuj.`
    - API error at any point: `Stratus server neodpovedá, preto <label> čaká. Spusti server (stratus serve) a príkaz zopakuj.`
  - PostToolUse Bash → `Detect`; a release command → `POST /api/release/record` (fail-open).
  - `hooks.json`: PreToolUse `{"matcher": "Bash", "hooks": [{"type": "command", "command": "stratus hook release_guard", "timeout": 660, "onFailure": "block"}]}`; PostToolUse `{"matcher": "Bash", "hooks": [{"type": "command", "command": "stratus hook release_guard"}]}`.

- [ ] **Step 1: Write the failing tests:** `TestReleaseCheck_AskByDefault`, `TestReleaseCheck_AllowWithFlowGrant`, `TestReleaseCheck_HoldInBypassMode` (a wait of kind release appears in `GET /api/waits` with the command and flow title), `TestWaitsDecide_FlowGrantsTheFlow`, `TestWaitsDecide_InvalidDecision400`, `TestReleaseGrant_EndedFlow409`, `TestReleaseRecord_WritesHistory`, `TestConfigRelease_Validation` (21 entries, a 201-char entry, an entry with `\n`, missing field → 400), `TestReleaseGuard_*` with `httptest` for allow/ask/hold-once/hold-deny/hold-timeout/no-window/server-down (exact texts), `TestReleaseGuard_NonReleaseMakesNoRequest`, `TestStore_OpenReleaseAndDecide` (Await returns `Decision`), `TestPermissionWait_GetsReleaseKind`.
- [ ] **Step 2: Run** `go test ./hooks/ ./api/ ./waits/ ./flow/ ./config/` — FAIL.
- [ ] **Step 3: Implement.** The hold reuses the 3b await route unchanged, so a window that disconnects releases the wait within a second (Review Focus 4).
- [ ] **Step 4: Run** — PASS; `go test -race ./waits/ ./api/`.
- [ ] **Step 5: Commit** `feat(release): ask before push, merge and deploy, hold them for the window in bypass mode`.

### Task 8: The role instruction in every session

**Files:**
- Modify: `hooks/flow_context.go` (+ test), `mcp/server.go` or wherever the MCP instructions text lives (+ test), `README.md`, `CLAUDE.md` (hook list, agents, rule 3), `cmd/stratus/rules/` only if a shipped rule names delivery agents

**Interfaces:**
- Consumes: `GET /api/roles` (Task 2) for the effective table; falls back to `roles.Default()` when the API is down.
- Produces: `func rolesInstruction(t roles.Table) string` appended to the SessionStart context (all sources: startup, resume, clear, compact — the flow instruction already fires on each) and mirrored in the MCP server instructions with the default table.

**Copy (exact, table rows generated):**
```
Agenti rolí Stratusu: navrh-a-plan (Návrh a plán), diagnostika (Diagnostika), implementacia (Implementácia) a kontrola (Kontrola). Keď skill Superpowers spúšťa agenta general-purpose, použi namiesto neho agenta roly: implementer je implementacia, kontrola úlohy aj opakovaná kontrola je kontrola, záverečná kontrola je kontrola a jej oprava implementacia.
Pri každom spustení agenta roly zadaj model a effort z tabuľky a do promptu daj jeden riadok pre Stratus:
- „Stratus: task 6“ pre úlohu zo schváleného plánu, pri dávke „Stratus: tasks 3, 4“; stupeň sa vezme z plánu,
- „Stratus: final“ pre záverečnú kontrolu celej vetvy a opravu jej nálezov (náročná),
- „Stratus: difficulty normal“ pre prácu mimo Realizácie, napríklad Diagnostiku príčiny,
- „; raise: dôvod“ na konci riadku, keď treba silnejší model (4. a 5. kolo opráv alebo BLOCKED); stupeň sa zvýši o jeden.
Implementácia beží vo flow so schváleným plánom. Kontrola nezapisuje, Diagnostika zapisuje vo svojej kópii projektu (daj jej v prompte commit, z ktorého má vychádzať) a Návrh a plán do docs/. Push, zlúčenie a nasadenie schvaľuje používateľ.
Tabuľka (rola: jednoduchá | bežná | náročná):
Návrh a plán: fable/low | fable/medium | fable/high
Diagnostika: opus/low | opus/medium | fable/high
Implementácia: sonnet/low | sonnet/medium | sonnet/high
Kontrola: opus/low | opus/medium | opus/high
```
(`<model>/<effort>`, `<model>` alone when the effort is empty.)

- [ ] **Step 1: Write the failing tests:** `TestRolesInstruction_DefaultTable` (exact text above), `TestRolesInstruction_ProjectOverride` (implement.hard sonnet/max appears), `TestSessionStart_IncludesRolesOnCompact` (source `compact`), `TestRolesInstruction_NoShouting` (none of `MUSÍŠ`, `NIKDY`, `MUST`, `NEVER`), the MCP instructions test asserts the same first sentence.
- [ ] **Step 2: Run** `go test ./hooks/ ./mcp/` — FAIL.
- [ ] **Step 3: Implement**, update README/CLAUDE.md (hooks table: `agent_guard`, `release_guard`; agents: the four roles and Explore; rule 3 and deploy commands).
- [ ] **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** `feat(hooks): give every session the roles table and the launch line`.

### Task 9: Tím — the roles table and the blocks

**Files:**
- Create: `frontend/src/components/RolesTable.svelte`, `frontend/src/components/RolesTable.test.ts`, `api/routes_roles_blocks.go` (+ test)
- Modify: `frontend/src/routes/Team.svelte`, `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`

**Interfaces:**
- Consumes: `GET/PUT /api/roles` (Task 2).
- Produces: `GET /api/roles/blocks` → `{"days": 30, "counts": {"<hook name>": n}}` from `<data dir>/hook_denials.jsonl` lines of the last 30 days (unreadable lines skipped). `api.ts`: `getRoles()`, `saveRoles(scope, table)`, `getRoleBlocks()`; types `RolesResponse`, `RoleSetting`, `RolesTable`.

**UI (Slovak):** a section „Roly a náročnosť“ above the comms grid in Tím: rows Návrh a plán, Diagnostika, Implementácia, Kontrola × columns jednoduchá, bežná, náročná, each cell a model select and an effort select whose options come from `catalog` (no effort select when the model lists none); rows Vedenie and Koordinátor with one cell and the note „(jedno nastavenie; v relácii ho zmeníš cez /model a /effort)“. A scope switch „Pre všetky projekty“ / „Len tento projekt“; cells whose source is `project` are marked „projekt“. Buttons „Uložiť“ and, in project scope, „Zrušiť nastavenie projektu“. A `catalog_error` shows as a line „Katalóg modelov sa nepodarilo načítať, ponuka je predvolená: <error>“. Under the table „Blokovania za 30 dní“: „Pravidlo 2 (zápisy rolí): n · Model a stupeň agenta: n · Pravidlo 3 (push a nasadenie): n“ for `phase_guard`, `agent_guard`, `release_guard`. Save errors show the server message (`messageOf`).

- [ ] **Step 1: Write the failing tests:** `RolesTable.test.ts` — renders 4×3 cells plus Vedenie and Koordinátor from a mocked response; changing `implement.hard` effort and clicking „Uložiť“ sends `PUT /api/roles?scope=global` with that cell; project scope sends `scope=project`; a 400 shows its message; haiku shows no effort select; block counts render. Go: `TestRoleBlocks_CountsLast30Days`.
- [ ] **Step 2: Run** `cd frontend && npx vitest run src/components/RolesTable.test.ts` and `go test ./api/ -run RoleBlocks` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** — PASS; `npm run check` (0 errors).
- [ ] **Step 5: Commit** `feat(frontend): edit the roles table in Tím and show how often each rule blocked`.

### Task 10: Agent cards, the release card and deploy commands

**Files:**
- Modify: `api/routes_workflow_agents.go` (link launches on start, add fields to the list), `frontend/src/components/AgentCard.svelte`, `frontend/src/components/WaitCard.svelte`, `frontend/src/components/FlowCard.svelte`, `frontend/src/routes/Settings.svelte`, `frontend/src/lib/{api,types}.ts`, their tests

**Interfaces:**
- Consumes: `RoleLaunch` list (Task 5), waits of kind release and `release_kind` (Task 7), `POST /api/waits/{id}/decide`, `POST /api/flows/{id}/release-grant`, `GET/PUT /api/config/release`, `Flow.release_grant`.
- Produces: `GET /api/workflow-agents` rows gain `role`, `role_label`, `tasks`, `difficulty`, `model`, `effort`, `raised` when a launch is linked. On an agent `start` event whose `agent_type` is a role agent, the oldest unlinked launch of the same session and role is linked to that agent (Decision 5).

**UI (Slovak):**
- AgentCard: a line `<role label> · úloha 6 · náročná · sonnet/high` (`úlohy 3, 4` for a batch, `záverečná kontrola` for final, `zvýšené` badge when raised).
- WaitCard, kind release: title `<session label>: <label> v režime bez povolení`, the command in monospace, buttons „Povoliť raz“, „Povoliť do konca flow“ (only with a flow), „Zamietnuť“, and „Otvoriť terminál“ when there is a terminal; double click safe like 3b.
- WaitCard, kind permission with `release_kind` and a flow: button „Povoliť do konca flow“ and under it „Túto žiadosť povoľ v termináli; ďalšie pôjdu bez pýtania.“; after success „Povolené do konca flow“.
- FlowCard: line „Push, zlúčenie a nasadenie povolené do konca flow“ when `release_grant` is set.
- Settings: section „Príkazy na nasadenie“ — one command per line, help „Stratus sa pred každým z nich opýta (pravidlo 3). Napríklad make release.“, save through `PUT /api/config/release`, server errors shown.

- [ ] **Step 1: Write the failing tests:** Go `TestAgentList_ShowsLinkedRole` (check → start event → list row has role fields); vitest for AgentCard role line, WaitCard release buttons (decide calls with `once`/`flow`/`deny`, flow button hidden without flow), permission card grant button, FlowCard grant line, Settings deploy commands save and 400 message.
- [ ] **Step 2: Run** the Go and vitest tests — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** — PASS; `npm run check`; `npx vite build --outDir /tmp/claude-1000/s/351779857904/scratchpad/vite-4a --emptyOutDir`.
- [ ] **Step 5: Commit** `feat(frontend): show roles on agent cards, the release card and the deploy commands`.

### Task 11: End to end

**Files:**
- Modify: `scripts/flow-smoke.sh`

- [ ] **Step 1: Extend the smoke script** (it starts its own server on a free port in a temp project, as in 3b) with:
  - `GET /api/roles` has 4 roles and `lead`; `PUT` an invalid effort → 400; `PUT scope=project` `implement.hard` sonnet·max → GET shows source `project`.
  - `stratus hook agent_guard` with an Agent payload for `implementacia` without a flow → exit 2 and the rule-1 text; for `kontrola` with `Stratus: difficulty hard`, opus·high → exit 0; with sonnet·high → exit 2 and the reason naming `model opus, úroveň high`; malformed stdin → exit 2.
  - `stratus hook release_guard` with `git push` in `default` mode → stdout `permissionDecision` `ask`; with `echo "git push"` → `{"continue":true}`; in `bypassPermissions` mode with a python WS client connected → a release wait appears, `POST /api/waits/{id}/decide {"decision":"once"}` → hook stdout `allow`; same with no WS client → exit 2 with the no-window text.
  - `stratus hook phase_guard` with `agent_type` `kontrola` and `Write` → exit 2.
  - `pgrep 'stratus serve'` identical before and after.
- [ ] **Step 2: Run** `bash scripts/flow-smoke.sh` — expect `OK`.
- [ ] **Step 3: Run the suites:** `go vet ./...`, `go test -race ./...`, `go build ./...`, `cd frontend && npx vitest run && npm run check`, `claude plugin test cmd/stratus/mods/stratus-hud`, `claude plugin validate cmd/stratus/mods/stratus`.
- [ ] **Step 4: Commit** `test: check roles, rule 2 and rule 3 end to end`.
