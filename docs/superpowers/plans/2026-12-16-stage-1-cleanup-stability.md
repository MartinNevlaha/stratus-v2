# Stage 1: Cleanup and Stability Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Remove every feature the native-app design retires except the fixed spec and bug workflows, move Memory and Retrieve into Wiki and Comms into Tím, keep terminal sessions alive across server restarts, and stop Vexor from reindexing the whole project after every edit.

**Architecture:** The removals come first, one feature family per task. Each removal is proven by a shared set of absence tests (API routes, MCP tool list, DB schema, UI files) and drops its tables in `db/schema.go`, as the Guardian removal did. The wiki runtime moves out of Insight into `internal/wikihost` before Insight goes. Each terminal moves into its own detached `stratus pty-host` process, which the server reaches over a versioned Unix-socket protocol, so the server can exit and attach again. Vexor indexing moves behind a scheduler that runs at most once per interval, at idle CPU and disk priority.

**Tech Stack:** Go 1.25, pure Go without cgo (modernc SQLite with FTS5, creack/pty, nhooyr.io/websocket). Svelte 5, TypeScript, Vite and Vitest. The stratus-hud mod is tested with `claude plugin test`.

**Spec:** `docs/superpowers/specs/2026-12-16-native-app-design.md`, sections:
- §6.1: what stays and what goes
- §6.3: terminals
- §6.7: the Tím and Wiki tabs
- §6.8: Vexor
- §6.9: Codex keeps only messaging
- §6.10: data and transition
- §6.11 and §6.12: stage 1 scope and success criteria
- §5 and §6.1: Claude Code Remote Control stays (a user requirement added after the plan was approved)

From §6.3, this stage builds the holder process and the reattachment. The terminal tab labels (role and Claude session name) and the `+` menu come in later stages, together with the roles and the native window.

Line numbers below refer to commit `b952105`. Earlier tasks shift them, so find code by the symbol named next to the number.

## Global Constraints

- `stratus` stays pure Go without cgo and must start fast, because hooks run it on every tool call (spec §3).
- **Claude Code Remote Control stays usable** (user requirement, spec §5, §6.1 and §6.3).
  - `claude remote-control` or `claude --remote-control` in a Stratus terminal survives a server restart like any other process.
  - Sessions started from claude.ai/code or the Claude app have no Stratus terminal. The hooks treat them like any other session.
  - No task changes how Claude sessions start.
- **Localhost only, as in v0.25.1.**
  - New HTTP endpoints sit behind the existing local-only guard.
  - Terminal sockets live in a directory with mode 0700, and each socket has mode 0600 (spec §3, §6.3).
- **Unchanged in this stage** (spec §6.11):
  - the fixed `spec` and `bug` workflows
  - their skills: `spec`, `spec-complex`, `bug`, `resume`, `summarize-workflow`
  - the `delivery-*` agents and the phase guards
- **Kept** (spec §6.1, §6.9):
  - STT
  - the Wiki, with vault sync, autodoc and link suggestions
  - onboarding
  - Vexor
  - governance docs and `retrieve`
  - the Agents tab
  - the statusline and the HUD
  - the mdview mod
  - comms peers and messages, including Codex sessions
- **Every removed feature must be absent** from the UI, the API, the MCP tool list and the DB schema, and the absence tests must prove it (spec §6.12).
- **Tables of removed features are dropped and their data deleted** (spec §6.10; user decision "3 A").
  - Drop them with `DROP TABLE IF EXISTS` in the `schema` const of `db/schema.go`.
  - Drop children before parents, because foreign keys are on (`db/db.go:23`).
  - Delete every migration in `db/db.go` that would create such a table again.
- The history of spec and bug workflows stays readable (spec §6.10).
- **New code follows TDD** (`.claude/rules/tdd-requirements.md`).
  - Go test names: `Test<Function>_<Scenario>`.
  - TypeScript test names: `it("should … when …")`.
  - Errors carry context (`.claude/rules/error-handling.md`).
- This worktree has no `node_modules`: run `cd frontend && npm ci` once before the first frontend step.
- **Do not commit `cmd/stratus/static/`.** `make release` rebuilds it and commits it.
  - To check that the frontend builds, run `npx vite build --outDir <scratch dir> --emptyOutDir`.
  - If a step must run `npm run build`, restore the directory afterwards with `git checkout -- cmd/stratus/static && git clean -fdq cmd/stratus/static`.
- **Installed copies in this repository:**
  - Do not run `stratus refresh` here.
  - Delete tracked installed copies of removed assets with `git rm`.
  - Leave every other installed copy under `.claude/` alone.
- **Docs:**
  - Each removal task updates the README.md and CLAUDE.md passages that describe what it removes.
  - Historical documents stay as written: `docs/adr`, `docs/bugs`, `docs/proposals`, `docs/testing`, the older plans and specs, the analysis notes in the repository root, and `STRATEGIC-ROADMAP-2026.md`.
- **Commits** are in English, in conventional style, and end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. **A `.stratus.json` written by v0.25.1** that still has `insight`, `managed_team` or `evolution` sections.
   - Expected: the server starts and `evolution.daily_token_budget` still sets the budget.
   - Expected: the wiki keeps running when `wiki.enabled` is true.
   - Test: Task 9, `TestLoad_IgnoresRemovedSections`; Task 8, `TestHandleWikiQuery_CallsWikiHost`.
2. **A v0.25.1 database with rows in the dropped tables**, including child rows that point at parent rows.
   - Expected: the first start drops everything without a foreign-key error, and the second start changes nothing.
   - Test: the fixture runner from Task 1, which every removal task extends.
   - Test: Task 14 runs it on copies of every local database.
3. **An installed file of a removed feature that the user edited**, for example a changed `.claude/skills/swarm/SKILL.md` or `.opencode/agents/*.md`.
   - Expected: refresh keeps the file and says so on every run, until the user deletes it.
   - Test: Task 2, `TestPruneRemovedAssets_KeepsModifiedOrphan`.
4. **A terminal socket whose holder is gone, or a holder that speaks another protocol version.**
   - Expected: the server starts, removes only the dead socket, and never kills a live holder.
   - Test: Task 12, `TestNewManager_RemovesStaleSocket` and `TestNewManager_LeavesUnknownHostAlone`.
5. **"Reindex now" during an automatic run, and edits during a run.**
   - Expected: never two runs at once, and the button gets 409.
   - Expected: edits made during a run are indexed at the next interval.
   - Test: Task 10, `TestIndexScheduler_IndexNowWhileRunning` and `TestIndexScheduler_EditsDuringRunWaitForNextInterval`.

## Order

| # | Task | Needs |
|---|---|---|
| 1 | Absence-test harness; unknown `/api/` paths answer 404 | — |
| 2 | `refresh` deletes installed files of assets this version no longer ships | — |
| 3 | Remove OpenCode | 1, 2 |
| 4 | Remove managed teams, swarm and project checks | 1, 2 |
| 5 | Reduce Codex to messaging | 4 |
| 6 | Remove shared tasks | 5 |
| 7 | Remove the E2E workflow and the Agent Teams hooks | 4, 5 |
| 8 | Move the wiki runtime out of Insight | — |
| 9 | Remove Insight, the CI panel and what Evolution left behind | 4, 8 |
| 10 | Vexor: interval, idle priority, status and "Reindex now" | 5 |
| 11 | Terminal holder process `stratus pty-host` | — |
| 12 | Terminal manager talks to holders and attaches again after a restart | 11 |
| 13 | Tabs: Wiki gets "Code & rules" and "Memory", Tím gets messages, Settings gets a Vexor card | 6, 9, 10 |
| 14 | Final verification and the pre-rollout check | all |

**Why this order:**
- Managed teams and swarm go together because they share worktree, gate and hand-off code: `api/checks.go`, `frontend/src/lib/gates.ts` and `teamChecksCache`. Removing them apart would need moves that the next task deletes again.
- The CI panel goes after both, because its redaction helpers serve their gates.
- Codex and shared tasks touch the comms code after teams are gone.
- The removals come before Vexor, the terminals and the tabs, so those tasks work on smaller code.

## Decisions this plan makes

These are the plan writer's calls; the user can override them:

1. **The wiki runtime runs on its own.**
   - New package `internal/wikihost`, started when `wiki.enabled` is true.
   - It uses the top-level `llm` settings and `daily_token_budget`. In every local project where the wiki runs today, Insight's LLM override equals the top-level one.
   - Ingest and maintenance run every hour. That is Insight's default; only stratus-v2 had 24 hours.
2. **Onboarding asset proposals go.** They only wrote to `insight_proposals`, and nothing reads them.
3. **The `evolution.daily_token_budget` fallback in `config.Load` stays.** Thirteen local projects keep their budget only there, seven of them with a value other than the default.
4. **Codex keeps only messaging.**
   - `mcp-serve --runtime codex` registers only the messaging tools.
   - The embedded `codex-assets` go.
   - Codex hooks shrink to SessionStart, UserPromptSubmit, PostToolUse and SessionEnd.
   - The migration marks workflows that Codex left open as aborted, and their history stays.
5. **Project checks go.** These are the `checks` setting in `.stratus.json` and `api/checks.go`. Their only users were swarm and managed teams.
6. **OpenCode leftovers are cleaned up.**
   - For `opencode.json`, refresh removes the entries Stratus wrote and deletes the file when nothing else is left.
   - Comms peers whose key starts with `opencode:` are deleted.
7. **Unknown `/api/` paths answer 404 JSON** instead of the dashboard page, so removed endpoints are really gone for API clients.
8. **Vexor timing and priority.**
   - The first automatic run comes one interval after the server starts. After that, it runs at most once per interval and only after an edit.
   - Runs use `ionice -c 3 nice -n 19`.
   - The time limit kills the whole process group.
9. **Terminals.**
   - One holder process per terminal, with its socket under `<project data dir>/pty/`.
   - Socket names are a hash of the terminal ID, so the path stays short.
   - Task 11 fixes protocol v1.
   - A detached terminal is never closed by a timeout. A terminal ends only when its shell exits or the user closes it (spec §6.3), so today's 24-hour reaper goes.
10. **Leftover tables of earlier removals are dropped too.** These are `openclaw_*`, `evolution_*`, `code_*`, `insight_agent_*`, `candidates`, `proposals` and `workflow_metrics`. `db/db.go` still recreates the `openclaw_*` tables on every start.

## New files

| File | Responsibility |
|---|---|
| `api/removed_routes_test.go`, `mcp/removed_tools_test.go`, `db/removed_tables_test.go`, `db/testdata/removed/*.sql`, `frontend/src/removed.test.ts` | Prove the removed features are absent (Task 1; each removal task appends to them) |
| `api/testhelpers_test.go`, `db/testhelpers_test.go` | Shared test DB helpers, moved out of files that Task 9 deletes |
| `cmd/stratus/prune.go` | Find and delete installed files of assets the binary no longer ships |
| `cmd/stratus/opencode_cleanup.go` | Remove Stratus's entries from `opencode.json` |
| `internal/wikihost/host.go`, `internal/wikihost/staleness.go` | The wiki runtime without Insight |
| `api/vexor_index.go` | The Vexor index scheduler and its status |
| `terminal/protocol.go` | Holder protocol v1: frames and messages |
| `terminal/host.go` | The `stratus pty-host` process: PTY, shell, scrollback, socket |
| `terminal/remote.go` | The server's session object, backed by a holder connection |
| `frontend/src/components/VexorIndexStatus.svelte` | Index status and the "Reindex now" button, used in Wiki and in Settings |

---

### Task 1: Absence-test harness; unknown API paths answer 404

**Files:**
- Create: `api/testhelpers_test.go`, which takes `setupTestDB` from `api/routes_insight_test.go:17-23`.
- Create: `db/testhelpers_test.go`, which takes `openTestDB` from `db/insight_scan_test.go:8-20`.
- Create: `api/removed_routes_test.go`, `mcp/removed_tools_test.go`, `db/removed_tables_test.go`, `db/testdata/removed/guardian.sql`, `frontend/src/removed.test.ts`.
- Modify: `api/server.go`, function `spaHandler` (about line 556).

**Interfaces:**
- **Produces the test-only lists that later tasks append to:**
  - In `api`: `var removedRoutes = []struct{ method, path string }{…}` and `func newRoutedTestHandler(t *testing.T) http.Handler`.
  - In `mcp`: `var removedToolPrefixes []string` and `var removedInstructionWords []string`.
  - In `db`: one fixture `db/testdata/removed/<feature>.sql` per removal.
    - The fixture holds the deleted `CREATE TABLE` statements plus at least one `INSERT` per table.
    - Parents come first, so every child row points at a parent row.
  - In `frontend/src/removed.test.ts`: `const removedComponents: string[]`, with `.svelte` file names, and `const removedApiExports: string[]`.
- **Produces in production code:** `spaHandler` answers any path that starts with `/api/` and that no route matched with status 404, `Content-Type: application/json` and body `{"error":"not found"}`. Other paths keep falling back to `index.html`.

- [ ] **Step 1: Move the two helpers.**
  - Move `setupTestDB` to `api/testhelpers_test.go` and `openTestDB` to `db/testhelpers_test.go`, with the same bodies, and delete the originals.
  - Run: `go test ./api ./db -count=1`. Expected: PASS.
- [ ] **Step 2: Write the failing tests.**

```go
// api/removed_routes_test.go
var removedRoutes = []struct{ method, path string }{
	{"GET", "/api/guardian/alerts"}, // Guardian, removed in 9f4f9ce
	{"GET", "/api/decisions"},
}

// TestRemovedRoutes_AreNotServed: every row answers 404 or 405.
// TestUnknownAPIPath_Returns404JSON: GET /api/no-such-thing → 404, JSON {"error":"not found"}.
// TestUnknownPagePath_ServesDashboard: GET /wiki → 200 with the index.html body.
```

  - `newRoutedTestHandler`:
    - Builds the server the way `cmd/stratus/codex_e2e_test.go:62` does: `setupTestDB`, `orchestration.NewCoordinator`, `vexor.New("stratus-no-vexor", "", 1, 1)`, `NewHub()` and an `fstest.MapFS` that holds `index.html`.
    - Returns `srv.Handler()`.
    - It uses `srv.Handler()` directly. The local-only guard wraps the handler only in `Serve` (`api/server.go:550`), so the test requests need no special `Host`.
  - In `mcp`:
    - `TestToolsList_ExcludesRemovedTools`: no name in `newTestServer().tools` starts with an entry of `removedToolPrefixes`.
    - `TestInstructions_NameNoRemovedFeature`: `newTestServer().instructions` contains no entry of `removedInstructionWords`, compared case-insensitively.
    - Seed the lists with `"guardian_"` and `"guardian"`.
  - In `db`: `TestMigrate_DropsRemovedFeatureTables` runs once per fixture file, as a subtest:
    1. `Open` a new DB file in `t.TempDir()` and close it.
    2. Run the fixture through `database/sql` with the DSN that `Open` uses, including `foreign_keys(ON)`, and close it.
    3. `Open` again and require no error.
    4. Require that no table named in the fixture's `CREATE [VIRTUAL] TABLE [IF NOT EXISTS] <name>` statements remains in `sqlite_master`.
    5. `Open` a third time and require no error.
    - Seed `guardian.sql` with Guardian's old `guardian_alerts` DDL from `git show 9f4f9ce^:db/schema.go` and one row.
  - In `frontend/src/removed.test.ts`, `describe("removed features")` with two cases:
    - `it("should ship none of the removed components")` uses the file names from `import.meta.glob('./**/*.svelte')`.
    - `it("should export none of the removed API calls")` uses `Object.keys` of `import * as api from './lib/api'`.
    - Seed both lists with the files and functions that commit 9f4f9ce deleted (`git show --stat 9f4f9ce -- frontend/src`).
- [ ] **Step 3: Run them.**
  - Run: `go test ./api ./mcp ./db -run 'Removed|Unknown|DropsRemoved' -count=1` and `cd frontend && npm ci && npx vitest run src/removed.test.ts`.
  - Expected: `TestRemovedRoutes_AreNotServed` and `TestUnknownAPIPath_Returns404JSON` FAIL, because the dashboard page answers with 200. The others pass, because Guardian is already gone.
- [ ] **Step 4: Prove that the DB runner can fail.**
  - Comment out `DROP TABLE IF EXISTS guardian_alerts;` in `db/schema.go`.
  - Run: `go test ./db -run TestMigrate_DropsRemovedFeatureTables -count=1`. Expected: FAIL, naming `guardian_alerts`.
  - Restore the line.
- [ ] **Step 5: Implement the `/api/` 404 in `spaHandler`.**
- [ ] **Step 6: Run the tests again.**
  - Run: `go test ./... -count=1` and `cd frontend && npm test`. Expected: PASS.
- [ ] **Step 7: Commit.** Message: `test: check that removed features stay removed; answer unknown API paths with 404`.

### Task 2: `refresh` deletes installed files of assets this version no longer ships

**Files:**
- Create: `cmd/stratus/prune.go`, `cmd/stratus/prune_test.go`.
- Modify: `cmd/stratus/main.go`, function `cmdRefresh` (about line 1064).

**Interfaces:**
- Consumes: `sha256hex`, `saveSyncState(cfgPath string, apply func(*config.Config)) error` (main.go:1145), and the embedded file systems.
- Produces:

```go
// assetRoots maps an embedded root to the folder refresh installs it in,
// relative to the project root. Roots of removed features stay, so refresh
// can delete what they installed.
var assetRoots = map[string]string{
	"skills": ".claude/skills", "agents": ".claude/agents", "rules": ".claude/rules",
	"mods": ".claude/skills", "codex-assets": ".codex/stratus",
	"agents-opencode": ".opencode/agents", "commands-opencode": ".opencode/commands",
	"plugins-opencode": ".opencode/plugin", "prompts-opencode": ".opencode/prompts",
}

type pruneResult struct {
	Removed  []string // files deleted, relative to the project root
	Kept     []string // changed files left in place, relative to the project root
	DropKeys []string // sync_state.asset_hashes keys to delete
}

func shippedAssets() map[string]bool
func pruneRemovedAssets(projectRoot string, stored map[string]string, shipped map[string]bool) (pruneResult, error)
```

**`shippedAssets`:**
- Walks every embedded tree the binary carries: `skillsFS`, `agentsFS`, `rulesFS`, `modsFS`, `codexAssetsFS`, and the four OpenCode trees until Task 3.
- Returns the keys in `writeAssetsTo`'s format, for example `skills/spec/SKILL.md`.
- A later task that deletes an embedded tree deletes it from this function too.

**`pruneRemovedAssets`** looks only at stored keys that are not shipped and whose first path segment is in `assetRoots`. The disk path is `assetRoots[root]` joined with the rest of the key.
- **File missing:** the key goes to `DropKeys`.
- **The file's `sha256hex` equals the stored hash:**
  - Delete the file.
  - Delete the directories that became empty, up to but not including the root folder.
  - Add the file to `Removed` and the key to `DropKeys`.
- **Anything else:** the file goes to `Kept`, and its key stays so the next refresh reports it again.
- Keys under any other root are left alone.

- [ ] **Step 1: Write the failing tests in `cmd/stratus/prune_test.go`.**
  - `TestPruneRemovedAssets_DeletesUnchangedOrphan`:
    - Stored: `skills/learn/SKILL.md` with the hash of the file at `.claude/skills/learn/SKILL.md`. It is not shipped.
    - Expected: the file and `.claude/skills/learn/` are gone and `.claude/skills/` stays.
    - Expected: `Removed == [".claude/skills/learn/SKILL.md"]` and `DropKeys == ["skills/learn/SKILL.md"]`.
  - `TestPruneRemovedAssets_KeepsModifiedOrphan`:
    - The file's content differs from the stored hash.
    - Expected: the file stays, `Kept` holds its path, and `DropKeys` is empty.
  - `TestPruneRemovedAssets_DropsKeyOfMissingFile`.
  - `TestPruneRemovedAssets_LeavesShippedAndForeignKeys`: a shipped key and the key `notes/x.md` are untouched.
  - `TestPruneRemovedAssets_KeepsFolderWithOtherFiles`: `.opencode/agents/` also holds a file of the user's. Only our file goes, and the folder stays.
  - `TestPruneRemovedAssets_MapsEveryRoot` is a table:

    | Key | Path |
    |---|---|
    | `mods/stratus/hooks/hooks.json` | `.claude/skills/stratus/hooks/hooks.json` |
    | `codex-assets/workflows/e2e.md` | `.codex/stratus/workflows/e2e.md` |
    | `plugins-opencode/stratus.ts` | `.opencode/plugin/stratus.ts` |
    | `prompts-opencode/p.md` | `.opencode/prompts/p.md` |
    | `agents-opencode/a.md` | `.opencode/agents/a.md` |
    | `commands-opencode/c.md` | `.opencode/commands/c.md` |

  - `TestShippedAssets_CoversEveryEmbeddedTree`: the result contains `skills/spec/SKILL.md`, `agents/delivery-code-reviewer.md`, `mods/stratus/hooks/hooks.json` and `codex-assets/instructions.md`.
  - `TestShippedAssets_ExcludesRemovedTrees`: no key starts with an entry of `var removedAssetPrefixes = []string{"skills/learn/", "skills/team/"}`. Later tasks append to this list.
- [ ] **Step 2: Run them.**
  - Run: `go test ./cmd/stratus -run 'TestPrune|TestShipped' -count=1`.
  - Expected: FAIL, because the symbols are undefined.
- [ ] **Step 3: Implement both functions, then wire them into `cmdRefresh`.**
  - Do this before the target switch, so it runs for every target.
  - Read `sync_state.asset_hashes` from `.stratus.json` and call `pruneRemovedAssets(wd, stored, shippedAssets())`.
  - Delete `DropKeys` through `saveSyncState`.
  - Print `Removed N files of features this version no longer ships:` followed by each path.
  - Print `Kept N files you changed; delete them yourself if you no longer need them:` followed by each path.
- [ ] **Step 4: Run the tests again.**
  - Run: `go test ./cmd/stratus -count=1`. Expected: PASS.
- [ ] **Step 5: Commit.** Message: `feat(refresh): delete installed files of assets this version no longer ships`.

### Task 3: Remove OpenCode

**Files:**
- **Delete:**
  - `cmd/stratus/agents-opencode/`, `cmd/stratus/commands-opencode/`, `cmd/stratus/plugins-opencode/`, `cmd/stratus/prompts-opencode/`
  - the tracked copies `.opencode/`, `opencode.json` and `tests/opencode/`
- **Create:** `cmd/stratus/opencode_cleanup.go`, `cmd/stratus/opencode_cleanup_test.go`, `cmd/stratus/testdata/opencode-stratus-only.json`.
- **Modify `cmd/stratus/main.go`:**
  - the embeds (56-66) and `printUsage` (125, 128)
  - `parseInitFlags` (607-621) and `cmdInit` (632-635, 664-672)
  - delete `initOpenCode` (732-777)
  - the OpenCode parts of `printInitSummary` (813-852, 880-907)
  - `cmdRefresh` (1057-1105)
  - delete `refreshOpenCode` (1179-1225) and `writeOpenCodeConfig` (1264-1423)
- **Modify the rest of `cmd/stratus/`:** `prune.go` (`shippedAssets` drops the OpenCode trees, while `assetRoots` keeps them) and `codex.go:169-177`, the OpenCode plugin precheck.
- **Modify the Go packages:**
  - `agents/parser.go` (60-62, 98-148, 201-244, 317-380, 523-535, 587-625) and `api/routes_agents.go` (15, 44-54, 68-90, 146-155, 182-204, 220-228, 261-280). Only the Claude Code agent format remains.
  - `db/comms.go` (16-18, 61-66, 135-145), `db/schema.go` (comment at 706 and the peers cleanup) and `api/routes_comms.go` (15, 48, 81).
  - `mcp/comms.go` (27, 117) and the comments in `hooks/inbox.go:3` and `hooks/phase_guard.go:39`.
- **Modify the frontend:**
  - `frontend/src/lib/comms.ts:3`, `components/CommsPeers.svelte:85` and `lib/types.ts` (384, 401, 407, 597)
  - `routes/Agents.svelte` (60-141, 230, 395-435, 579-621, 680-710) and `lib/comms.test.ts:24-27`
- **Modify the skills and agents:**
  - `cmd/stratus/skills/create-agent/SKILL.md` (3, 8, 37-38, 87, 116-132, 164)
  - `skills/skill-creator/SKILL.md` (273-310) and `skills/summarize-workflow/SKILL.md:95`
  - `agents/delivery-skill-creator.md` (14, 55-69)
- **Modify the docs:** the README OpenCode lines (8, 20, 24, 71, 79, 98-116, 232-235, 247, 304-316, 320, 599-611, 725) and `CLAUDE.md:40`.
- **Tests to delete:**
  - `cmd/stratus/plugin_test.go` `TestInitOpenCode_SharesClaudeSkills`
  - `writehooks_test.go` `TestWriteOpenCodeConfig_DropsUnusedStratusExecutor`
  - `codex_test.go` `…OldOpenCodePluginNeedsRefresh` (75)
  - the OpenCode cases in `db/comms_test.go` and `db/comms_scope_test.go`
- **Tests to rewrite:** in `codex_e2e_test.go`, rewrite `…CLITargetMatrix` (275) and `…DisableLeavesLegacyUsable` (242) without `opencode` or `both`.
- The onboarding asset templates still mention OpenCode. Task 9 deletes them whole.

**Interfaces:**
- **`func checkTarget(target string) error`:**
  - `cmdInit` and `cmdRefresh` both use it.
  - It accepts `claude-code` and `codex`.
  - Anything else returns `OpenCode support was removed; use --target claude-code or --target codex` for `opencode` and `both`, or `unknown target "<t>"` otherwise.
  - The callers print the error and exit 1.
  - The default target is `claude-code`.
- **`func pruneOpenCodeConfig(projectRoot string) (changed bool, err error)`:**
  - It removes from `opencode.json` exactly what `writeOpenCodeConfig` wrote:
    - `mcp.stratus` and `mcp["playwright-test"]`
    - `tools["playwright*"]`
    - `agent["playwright-test-planner"]`, `agent["playwright-test-generator"]` and `agent["playwright-test-healer"]`
    - the `.opencode/plugin/stratus.ts` entry of `plugin`
  - Then it drops the sections left empty.
  - It deletes the file when only `$schema` is left, or nothing.
  - A missing file means no change.
  - `cmdRefresh` calls it for every target and prints `Cleaned opencode.json` when it changed something.
- **Migration:** `DELETE FROM peers WHERE session_key LIKE 'opencode:%';` in the `schema` const, after `CREATE TABLE IF NOT EXISTS peers`.

- [ ] **Step 1: Capture the fixture.**
  - Before deleting anything, call `writeOpenCodeConfig` on an empty temp folder, from a throwaway test that you do not commit.
  - Save the `opencode.json` it writes as `cmd/stratus/testdata/opencode-stratus-only.json`.
- [ ] **Step 2: Write the failing tests.**
  - `TestPruneOpenCodeConfig_DeletesFileWrittenOnlyByStratus`: the fixture is copied in, and afterwards the file is gone.
  - `TestPruneOpenCodeConfig_KeepsUserEntries`: the fixture plus `agent.reviewer` and `mcp.github`. Afterwards both user entries stay, ours are gone, and the file stays.
  - `TestPruneOpenCodeConfig_NoFileIsNoChange`.
  - `TestCheckTarget_RejectsOpenCode`, a table with `opencode`, `both`, `claude-code`, `codex` and `x`.
  - `TestMigrate_DeletesOpenCodePeers`, in `db/removed_tables_test.go`:
    - Insert the peer `opencode:a` and a Claude peer, keyed the way `RegisterPeer` keys Claude sessions, with raw SQL and the columns `peers` requires.
    - Reopen the DB. Expected: only the Claude peer is left.
  - Extend the absence lists:
    - `removedInstructionWords` gets `"OpenCode"`.
    - `removedAssetPrefixes` gets `agents-opencode/`, `commands-opencode/`, `plugins-opencode/` and `prompts-opencode/`.
  - In `lib/comms.test.ts`, expect `RUNTIMES` to be `['claude-code', 'codex']`.
- [ ] **Step 3: Run them.**
  - Run: `go test ./cmd/stratus ./db ./mcp -count=1` and `cd frontend && npx vitest run src/lib/comms.test.ts`.
  - Expected: FAIL on the new cases.
- [ ] **Step 4: Delete and edit everything listed under Files.**
  - Keep going until `go build ./... && go vet ./...` passes.
- [ ] **Step 5: Run everything.**
  - Run: `go test ./... -count=1`, then `cd frontend && npm test && npm run check`. Expected: PASS.
- [ ] **Step 6: Residue check.**
  - Run: `grep -rniE "opencode|open code" --include=*.go --include=*.ts --include=*.svelte --include=*.md cmd agents api db hooks mcp internal frontend/src README.md CLAUDE.md`.
  - Allowed hits:
    - `assetRoots`
    - `pruneOpenCodeConfig`, `checkTarget` and their tests and fixture
    - the peers cleanup and its test
    - the absence lists
    - `internal/insight/onboarding/asset_*`, which Task 9 deletes
- [ ] **Step 7: Commit.** Message: `feat!: remove OpenCode support`.

### Task 4: Remove managed teams, swarm and project checks

**Files:**
- **Delete the packages** `teams/`, `teamruntime/` (with `attachments/`) and `swarm/`.
- **Delete these files from `api/`, with their tests:**
  - team routes: `routes_teams.go`, `team_profiles.go`, `team_workflow.go`, `team_sync.go`, `team_approval_memory.go`
  - attachments: `team_attachment_broker.go`, `routes_team_attachments.go`
  - workspaces, checks and design review: `design_review.go`, `routes_teams_workspaces.go`, `team_workspaces.go`, `checks.go`
  - swarm routes: `routes_swarm.go`, `routes_swarm_handoff.go`, `routes_swarm_screenshots.go`
- **Also delete these test files from `api/`:**
  - `design_review_fixes_test.go`, `routes_team_approval_memory_test.go`, `team_attachment_integration_test.go`
  - `routes_checks_test.go`, `routes_swarm_close_test.go`, `routes_swarm_gates_test.go`
- **Delete from `mcp/`:** `teams.go`, `team_attachments.go`, `team_attachment_bridge.go`, `team_attachment_http.go`, with their tests. Also delete `invocation.go` and `ContextHandler` (server.go:47, 176-180) once nothing uses them.
- **Delete from the other Go packages:**
  - `db/swarm.go` and `db/swarm_evidence_revision_test.go`
  - `orchestration/delegation_scope.go` with its test
  - `config/managed_team_test.go`
- **Delete from `cmd/stratus/`:** `codex_attachment_config.go` with its test, `design_review_prompts_test.go` and `skills/swarm/`.
- **Delete from the frontend:**
  - `frontend/src/routes/Team.svelte` with its test, and `routes/Overview.test.ts`, whose only tests cover team chips
  - `lib/teams.ts` with its test, and `lib/gates.ts`
  - team and design-review components: `TeamHandoff.svelte` with its test, `WorkflowTeamLink.svelte`, `DesignReviewStatus.svelte` with its test, `DesignReviewOverride.svelte`
  - swarm components: `SwarmDetail.svelte`, `SwarmGraph.svelte`, `SignalBus.svelte`, `EvidenceTrail.svelte`, `MissionHandoff.svelte` with its test
- **Delete the docs and copies:** `docs/usage/managed-teams.md` and the tracked copy `.claude/skills/swarm/`.
- **Modify `api/`:**
  - **`api/server.go`:**
    - the imports (24-26) and fields (34-48, `swarm` at 68)
    - `NewServer` drops its `swarmStore` parameter
    - the team setup (127-147) and the `registerTeamRoutes` call (297)
    - the `// Swarm` routes (378-417)
    - change `corsMiddleware(s.managedTeamGuard(mux))` to `corsMiddleware(mux)` (527)
    - the `s.teams.SetRuntimeConfig` block in `Serve` (542-549)
  - **`api/brief.go:15,93`:** `teams.CanonicalRole(role) == "review"` becomes `isReviewRole(role)`.
  - **`api/routes_workflow_agents.go`:** drop the `closeSwarmTickets` call (101-103), the swarm block (156-288) and the `enrichTeamEvidenceAgents` wrapper (367, 415).
  - **`api/routes_orchestration.go`, `handleListPast`:** drop the mission items (466-490).
  - **`api/routes_github_ci.go`:** the team comment at 24-26 only.
- **Modify the comments** in `api/brief.go:46`, `db/workflow_agents.go:10`, `hooks/workflow_stop_guard.go:24` and `orchestration/delegation_test.go:12`.
- **Modify `cmd/stratus/`:**
  - **`main.go`:** the swarm import and `swarm.NewStore` (36, 256), the `NewServer` call, `srv.CloseTeams()` (374-376), and the team API base override in `cmdMCPServe` (565-567).
  - **`codex_config.go`:** `mergeCodexTOML` returns `mergeCodexRuntimeTOML(src)`.
  - **Tests:** `codex_e2e_test.go` (13, 62), and in `assets_test.go`, the `"swarm"` entries (45, 70) and `TestCoordinators_OfferAutopilotGoal`.
- **Modify `mcp/`:**
  - `comms.go:231`, the `registerTeamTools` call.
  - `tools.go`: the `managedHeaders` calls at 626, 645 and 664, and the swarm tools (344-550).
  - `runtime.go`: the `configureManagedTools` and `configureAttachmentTools` calls (24-27), and `managedHeaders` at 153.
  - `server.go`: the `attachments` field (36), `defer s.Close()` (66) and the instructions (23, 27).
  - **Tests:** `server_test.go:113-114` and the swarm cases in `runtime_test.go` (94-145, 182-212).
- **Modify `hooks/`:**
  - In `phase_guard.go`, drop the comments at 109-111 and 212-213.
  - Also drop the `.stratus/worktrees/<name>/` exception in `isProjectDoc` (215-217), with `hooks/architect_test.go:12,24`.
  - In `session_start.go`, drop 93 and 117-118.
- **Modify `db/`:**
  - In `schema.go`, the swarm DDL (104-229) becomes the DROP block below.
  - In `db.go`, delete the migrations at 196-197, 266-294 and 309-310.
- **Modify `config/config.go`:** delete `ManagedTeam` (173-174), `ManagedTeamConfig` and `ManagedTeamProfile` (180-192), and `Checks` (175-177) with `CheckConfig`.
- **Modify the frontend:**
  - **`routes/Overview.svelte`:**
    - team chips: 5-6, 14, 19-29, 142, 145-147, 221, 233, 447
    - swarm: 9, 11, 17, 31, 60, 65-66, 77-79, 155-173, 224, 230, 339-342, 427-438, 444, and the CSS at 510 and 598-613
    - 368-422: keep only `<WorkflowActivity {wf} />`
  - **`components/WorkflowDetail.svelte`:** 4, 7-8, 15, 19-21, 24, 111, 115, 133-135.
  - **`components/CiFailurePanel.svelte`:** the team-task button (3, 27-29, 72-75), and its test at 40, 72-87 and 145.
  - **`lib/store.svelte.ts`:**
    - `TabId` and `TAB_IDS` lose `'team'`
    - delete `pendingTeamTask`, `requestTeamTask` and `requestTeamSelect`, with their re-export in `lib/store.ts:4`
    - delete the swarm counters and events (16, 19, 47, 71, 74, 185-195)
  - **`App.svelte`:** the Tím tab (10-11, 25-26, 142-145).
  - **`lib/api.ts`:** 2, 15-17, 27-28, 173-181, 245-248.
  - **`lib/types.ts`:**
    - the design-review types (134-158)
    - the swarm types (217-311)
    - the team hand-off types (313-358)
    - `MissionHandoff` (360-375)
    - the `PastItem` `'mission'` variant (427)
    - `SwarmEvidence` (455-464)
  - **`App.test.ts:11`:** the swarm mock.
- **Modify the stratus-hud mod:**
  - `cmd/stratus/mods/stratus-hud/hooks/hud.ts`: 1, 4, 90-96, 110-114.
  - `hooks/register.tsx`: 4-5, 17, 81-82, 97, 150-168, 228-231, 257-275.
  - `types/index.d.ts`: 20-27, and `.claude-plugin/plugin.json:4`.
  - `hooks/hud.test.ts`: 5-6, 91, 95-110, 135-136, 234-248, 260, 303-305, 360.
- **Modify the skills and rules:**
  - The design-review gate paragraph in `cmd/stratus/skills/spec/SKILL.md:103` and `skills/spec-complex/SKILL.md:133`.
  - `skills/sync-stratus/SKILL.md:25`.
  - `rules/karpathy-principles.md:42,57` and `rules/workflow-governance.md:25,89`.
- **Modify the rest:** `.air.toml:21-22`, the README (teams 259-276 and 435-456; swarm 9, 30, 62-77, 126, 245, 249, 289, 311, 331-338, 396-434, 535, 564-570, 579-632, 726) and the `swarm` row of CLAUDE.md's package map.

**Interfaces:**
- **Produces `func isReviewRole(role string) bool` in `api/brief.go`.** It is true when the lower-cased, trimmed role contains `review` or `governance`.
- **Produces `api.NewServer`** with the `swarmStore` parameter removed. Every caller changes with it: `cmd/stratus/main.go`, `cmd/stratus/codex_e2e_test.go` and `newRoutedTestHandler`.
- **Drop block in `db/schema.go`.** Put it where the swarm DDL was, with the children first:

```sql
-- Removed features: swarm and managed teams. Their data goes with them.
DROP TABLE IF EXISTS forge_entries;
DROP TABLE IF EXISTS file_reservations;
DROP TABLE IF EXISTS swarm_evidence;
DROP TABLE IF EXISTS swarm_guardrails;
DROP TABLE IF EXISTS swarm_checkpoints;
DROP TABLE IF EXISTS signals;
DROP TABLE IF EXISTS tickets;
DROP TABLE IF EXISTS workers;
DROP TABLE IF EXISTS missions;
DROP TABLE IF EXISTS team_workflow_evidence;
DROP TABLE IF EXISTS managed_teams;
```

- [ ] **Step 1: Extend the absence checks.**
  - **`removedRoutes`:**
    - teams: `GET /api/teams`, `POST /api/teams`, `GET /api/teams/preflight`, `PUT /api/teams/profiles`
    - team messaging: `GET /api/team-context`, `POST /api/team-delegate`, `POST /api/team-message`, `POST /api/team-request`
    - design review: `GET /api/workflows/x/design-review`
    - swarm: `GET /api/swarm/missions`, `POST /api/swarm/missions`
  - **`removedToolPrefixes`:** `team_` and `swarm_`.
  - **`removedInstructionWords`:** `swarm`.
  - **Fixture `swarm.sql`:**
    - The nine swarm tables, with DDL copied from `db/schema.go:104-229` and the `db/db.go` migrations.
    - Rows: one mission, one worker, and one ticket, forge entry, signal, reservation, checkpoint, evidence row and guardrail row that point at them.
  - **Fixture `managed_teams.sql`:** the DDL from `teams/manager.go:64` and `api/team_workflow.go:22-28`, with one row each.
  - **`removedComponents`:** every component deleted above, except `Team.svelte`. Task 13 gives that file name to the Tím tab again.
  - **`removedApiExports`:** `listMissions`, `getMission`, `getMissionHandoff`, `missionScreenshotUrl`, `getMissionFiles`, `deleteMission`, `getMissionSignals` and `getTicketEvidence`.
  - **`removedAssetPrefixes`:** `skills/swarm/`.
  - **New test `TestIsReviewRole`:** `review`, `delivery-code-reviewer` and `Governance` are true; `implementation`, `lead` and `""` are false.
- [ ] **Step 2: Run the absence tests.**
  - Run: `go test ./api ./mcp ./db ./cmd/stratus -run 'Removed|DropsRemoved|Shipped|IsReviewRole' -count=1` and `cd frontend && npx vitest run src/removed.test.ts`.
  - Expected: FAIL on the new rows.
- [ ] **Step 3: Delete everything listed under Files.**
  - Edit the files that stay until `go build ./... && go vet ./...` passes.
  - If a kept test needs a helper from a deleted test file, move that helper into the kept test file.
- [ ] **Step 4: Run everything.**
  - Run: `go test ./... -count=1`.
  - Run: `cd frontend && npm test && npm run check`.
  - Run: `claude plugin test cmd/stratus/mods/stratus-hud`.
  - Expected: PASS.
- [ ] **Step 5: Residue check.**
  - Run: `grep -rniE "swarm|managed.?team|teamruntime|team_(status|delegate|message|join|leave|ack|result|request)|design.?review|mission" --include=*.go --include=*.ts --include=*.tsx --include=*.svelte --include=*.md --include=*.json cmd api db hooks mcp orchestration config internal frontend/src README.md CLAUDE.md`.
  - Allowed hits:
    - the DROP block, the fixtures and the absence lists
    - `hooks/phase_guard.go`'s workflow ID pattern
    - `MissionControl.svelte`, which is not swarm
    - words in unrelated prose. Each one must be justified in the task report.
- [ ] **Step 6: Commit.** Message: `feat!: remove managed teams, swarm and project checks`.

### Task 5: Reduce Codex to messaging

**Files:**
- **Delete from `api/`:**
  - `routes_codex.go`, with `routes_codex_test.go`, `codex_roles_test.go`, `codex_review_cycles_test.go` and `routes_runtime_test.go`
- **Delete from the other Go packages:**
  - `orchestration/runtime.go` with its test
  - `db/codex_review.go` and `db/integration_events.go`, with their tests
  - `integrations/events.go`
  - `hooks/policy_bridge.go` with its test
- **Delete from `integrations/codex/`:** `native_tools.go`, `policy.go`, `events_test.go` and `native_events_test.go`.
- **Delete from `cmd/stratus/`:** `codex-assets/` and `codexAssetsFS` (`codex.go:15`).
- **Modify `integrations/codex/hooks.go`, function `Run`:**
  - Only three kinds remain:
    - `context` carries only the comms notice.
    - `inbox` is unchanged.
    - `activity` covers the main agent only: SessionEnd calls `commsEnd`, and PostToolUse calls `commsInbox`.
  - Delete the `post` telemetry, `state()`, the `guard` case and the workflow notices.
  - Any other kind, including `guard` from older installs, exits 0 and prints nothing.
- **Trim the rest of `integrations/codex/`:**
  - `events.go` keeps only `HookEvent` and `Decode`.
  - `worktrees.go` keeps only `canonicalPath`, `gitIdentity` and `linkedProjectConfig`.
  - `tools.go` keeps only `ProjectPath`.
  - In `hooks_test.go`, keep and adapt `TestCodexHook_ProjectRootWithSpaces` and `TestCodexHook_UnknownSchema`, and delete the guard and telemetry cases.
- **Modify `cmd/stratus/`:**
  - **`codex.go`:**
    - `codexHooksJSON` registers SessionStart → `context`, UserPromptSubmit → `inbox`, and PostToolUse and SessionEnd → `activity`.
    - `installCodex` stops writing `.codex/stratus/`. Refresh's prune deletes the old copies through the `codex-assets` root.
  - **`prune.go`:** `shippedAssets` stops walking `codexAssetsFS`.
  - **`codex_config.go:14`:** `managedHookCommand` matches `(context|activity|guard|inbox)$`. This fixes the extra `inbox` handler added on every refresh.
  - **`codex_hook.go`:** the usage text.
  - **`codex_e2e_test.go`:** delete `…MCPAndEvents` (167), `…MixedRuntimes` (204), `…StopDoesNotComplete` (225) and `…LiveBrowser` (311).
  - **`codex_test.go`:** adapt the cases at 12, 35, 44, 59, 89 and 101.
- **Modify `mcp/`:**
  - **`runtime.go`:**
    - With `--runtime codex`, register only `registerCommsTools(codexSession)` and set `s.instructions = commsInstructions`.
    - Delete 33-126, `codexSessionArgs`, `guardMutation`, `workflowMutation`, `swarmMutationWorkflow` and `missionHasTicket`.
    - Keep `apiClient.patch`.
    - In `runtime_test.go`, keep `TestSearchTool_RequestsCompactResults` and delete the rest.
  - **`comms.go:39-43`, `codexSession`:**
    - Inline the key rule: strip one leading `codex:`.
    - Reject an empty ID or one that contains `${`.
    - Return `codex:` plus the ID.
  - **`comms_test.go`:** delete `…NotWrappedByGuardMutation` (335).
- **Modify `api/`:**
  - `server.go`: delete the routes at 364-366.
  - `routes_workflow_agents.go`: `codexTranscript` (314-315), `runtimeAgents` (367, 415) and `CodexReview` (416-417).
  - `routes_workflow_insights.go:97-98`.
  - `brief.go`: 110-124 and 181. Also delete the Codex tests in `brief_test.go` at 569 and 661.
  - `routes_orchestration.go`:
    - In `handleStartWorkflow`, drop `runtime` and `native_session_id` and call plain `Start` (22-23, 43-62).
    - In `handleSetWorkflowSession`, drop `BindOwner` (319-336).
- **Modify `orchestration/coordinator.go`:**
  - Drop `Runtime` and `RuntimeSessionID` (40-41) and fold `StartOwned` into `Start`.
  - Delete `ListActiveForRuntime` and the Codex rejections in `SetSessionID` and `UpdateSessionID`.
  - Delete the Codex `ReviewGeneration` block in `save()` (875-890) and the uses of `ErrOwnershipConflict`.
- **Modify `hooks/phase_guard.go`:** drop the `runtime == "codex"` skips (976-978, 1054) and their cases in `phase_guard_test.go`.
- **Modify `db/schema.go`:** drop `integration_event_receipts` (8), `codex_agent_roles` (654-661) and the comment at 706, and add the update below.
- **Modify the frontend:**
  - `frontend/src/lib/runtime.ts`: the Codex continuation.
  - `components/WorkflowActivity.svelte`: 18, 80, 88.
  - The Codex chip in `routes/Overview.svelte` (353-354) and in `components/WorkflowDetail.svelte` (113, 116).
  - The Codex fixtures in `lib/runtime.test.ts`, `ReviewPanel.test.ts` and `AgentTranscript.test.ts`.
- **Modify the README:** replace "## Codex adapter" (732-742) with a short "Codex messaging" section. `stratus init --target codex` installs the MCP entry and the hooks for messages between Claude and Codex sessions, and nothing else.

**Interfaces:**
- Produces Codex hook kinds `context`, `inbox` and `activity`; every other kind is a no-op.
- Produces the `mcp-serve --runtime codex` tool set: `peers_list`, `peer_rename`, `message_send`, `message_inbox` and `message_wait`, plus `shared_task_*` until Task 6.
- Produces `Coordinator.Start`, which keeps its current signature.
- **Migration**, placed right after `CREATE TABLE IF NOT EXISTS workflows`:

```sql
-- Codex no longer runs workflows: close the ones it left open. Their history stays.
UPDATE workflows SET state_json = json_set(state_json, '$.aborted', json('true'))
 WHERE json_extract(state_json, '$.runtime') = 'codex'
   AND COALESCE(json_extract(state_json, '$.aborted'), 0) = 0
   AND phase <> 'complete';
```

- [ ] **Step 1: Write the failing tests.**
  - `TestCodexRuntime_RegistersOnlyCommsTools` (mcp):
    - Every tool of a server started for the codex runtime is in the list above, and `message_send` is among them.
    - `instructions` equals `commsInstructions`.
  - `TestCodexHook_GuardIsANoOp`: kind `guard` with a PreToolUse payload exits 0 with empty stdout.
  - `TestCodexHook_ContextCarriesOnlyComms`: the output has the comms notice and no `register_workflow`.
  - `TestCodexHooksJSON_RegistersOnlyMessagingEvents`: the events are exactly SessionStart, UserPromptSubmit, PostToolUse and SessionEnd.
  - `TestMergeCodexHooks_InboxIsIdempotent`: merging twice leaves one `inbox` handler.
  - `TestMergeCodexHooks_StripsRemovedEvents`:
    - Start with an existing `hooks.json` that has Stratus `guard` on PreToolUse, Stratus `activity` on SubagentStop and a user hook on PreToolUse.
    - Expected: only the user hook is left on those events.
  - `TestMigrate_AbortsOpenCodexWorkflows` (db):
    - Workflows: an open Codex one, an aborted Codex one, a completed Codex one and an open Claude one.
    - Expected: after a reopen, only the open Codex workflow has changed, and it is now aborted.
  - **Absence lists:**
    - `removedRoutes`: `POST /api/integrations/codex/events`, `GET /api/integrations/codex/agents/role` and `GET /api/integrations/codex/workflows`.
    - `removedToolPrefixes`: `bind_`.
    - Fixture `codex.sql`: `codex_agent_roles` and `integration_event_receipts`, one row each.
    - `removedAssetPrefixes`: `codex-assets/`.
    - `TestShippedAssets_CoversEveryEmbeddedTree` (Task 2) no longer expects `codex-assets/instructions.md`.
- [ ] **Step 2: Run them.**
  - Run: `go test ./mcp ./integrations/... ./cmd/stratus ./db ./api -count=1`.
  - Expected: FAIL on the new cases.
- [ ] **Step 3: Implement the changes and the deletions.**
  - Keep going until `go build ./... && go vet ./...` passes.
- [ ] **Step 4: Run everything.**
  - Run: `go test ./... -count=1`, then `cd frontend && npm test && npm run check`. Expected: PASS.
- [ ] **Step 5: Residue check.**
  - Run: `grep -rniE "codex" --include=*.go --include=*.ts --include=*.svelte --include=*.md api orchestration db hooks mcp frontend/src README.md CLAUDE.md`.
  - Allowed hits:
    - comms: `codex:` keys, `RuntimeForKey`, the Codex runtime chip on peers and `codexSession`
    - the migration and the absence lists
    - the messaging section of the README
- [ ] **Step 6: Commit.** Message: `feat!: reduce Codex to messaging between sessions`.

### Task 6: Remove shared tasks

**Files:**
- **Delete from the frontend:** `frontend/src/components/CommsTasks.svelte` and `components/CommsTaskCard.svelte`.
- **Modify `db/`:**
  - **`schema.go`:** the `shared_tasks` table (736-746) becomes a DROP. The column `messages.task_id` stays for history.
  - **`db.go:190`:** delete the migration.
  - **`comms.go`:**
    - declarations: 16, 31-32, 46-50, 56, 58-59, 92, 97-123
    - `sendMessage`: 378, 394-398, 418-419
    - `SendMessage`: 438-444
    - the task column in `messageSelect` and `queryMessages` (454, 465-470)
    - delete 591-835
  - **`comms_scope.go`:** delete `checkTaskProject`, `ListSharedTasksForSession` and `CreateSharedTaskInProject`.
- **Modify `api/`:**
  - `routes_comms.go`: 15, 50, 54, 57, 149, 159, and delete 261-341.
  - `server.go`: 314 and the routes at 323-325.
- **Modify `mcp/comms.go`:** 27, 118, 124, 136-138, the three tools (179-230) and `copyStringArgs` (255-261).
- **Modify `hooks/comms.go`:** 32, 157-158 and 184.
- **Modify the frontend:**
  - `routes/Comms.svelte`: 3, 8-9, 13, 30, 34, 41, 46, 50 and 63. Its grid at 70 and 74 goes to two columns.
  - `lib/api.ts`: 44-45, 327, 366-373.
  - `lib/types.ts`: 598-599, 620, 630-649.
  - `lib/comms.ts`: 1, 4, 8, 10, 18-24.
  - `components/CommsFeed.svelte:88`.
- **Tests to edit:**
  - `api/routes_comms_test.go`: delete 164-196 and 262-274.
  - `api/routes_comms_scope_test.go`: 22-33.
  - `db/comms_test.go` and `db/comms_scope_test.go`: delete the shared task tests. Every `SendMessage` call loses its last argument.
  - `mcp/comms_test.go`: 56, 98-99, 127-135, 232-275, 286-310.
  - `hooks/comms_test.go:22-24`.
  - `frontend/src/lib/comms.test.ts`: 2-18 and the `groupTasks` block.

**Interfaces:**
- **`(*DB).SendMessage`** becomes `SendMessage(fromKey, to, kind, body string) (*Message, []string, error)`.
- **`db.MessageKinds`** loses `task_assigned`, `task_update` and `task_done`. Old messages of those kinds still list and render as plain messages.
- **The Codex tool list from Task 5** loses `shared_task_*`.

- [ ] **Step 1: Extend the absence checks and write the new test.**
  - `removedRoutes`: `GET /api/shared-tasks`, `POST /api/shared-tasks` and `PATCH /api/shared-tasks/1`.
  - `removedToolPrefixes`: `shared_task_`.
  - `removedInstructionWords`: `shared_task`.
  - Fixture `shared_tasks.sql`.
  - `removedComponents`: `CommsTasks.svelte` and `CommsTaskCard.svelte`.
  - `removedApiExports`: `listSharedTasks`, `createSharedTask` and `updateSharedTask`.
  - New `TestListMessages_ShowsOldTaskMessages` (db): a row inserted with kind `task_done` and a `task_id` still comes back from `ListMessages`.
  - `TestCodexRuntime_RegistersOnlyCommsTools` (Task 5) no longer allows `shared_task_*`.
- [ ] **Step 2: Run them.**
  - Run: `go test ./api ./mcp ./db -count=1` and `cd frontend && npx vitest run src/removed.test.ts`.
  - Expected: FAIL on the new rows.
- [ ] **Step 3: Delete and edit everything listed under Files.**
  - Keep going until `go build ./... && go vet ./...` passes.
- [ ] **Step 4: Run everything.**
  - Run: `go test ./... -count=1`, then `cd frontend && npm test && npm run check`. Expected: PASS.
- [ ] **Step 5: Residue check.**
  - Run: `grep -rniE "shared.?task|task_assigned|task_update|task_done|groupTasks" --include=*.go --include=*.ts --include=*.svelte --include=*.md api db hooks mcp frontend/src README.md`.
  - Allowed hits: the DROP, the fixture, the absence lists and the new history test.
- [ ] **Step 6: Commit.** Message: `feat!: remove the shared task board`.

### Task 7: Remove the E2E workflow and the Agent Teams hooks

**Files:**
- **Delete:**
  - `cmd/stratus/skills/e2e/` and the tracked copy `.claude/skills/e2e/`
  - `hooks/teammate_idle.go` and `hooks/teammate_idle_test.go`. First move `TestNudgeDecisionSerialisesAsStopHookBlock` (277-293) into `hooks/handler_test.go`.
- **Modify `orchestration/`:**
  - **`state.go`:** 27-30, 39, 71-77, 99-100. `PhasePlan` stays.
  - **`coordinator.go`:** 211-212 and `validateE2EPhaseReadiness` (329-372).
  - **Keep:** the `e2e-` prefix in `wiki_autodoc.go:34` and in the workflow ID pattern of `hooks/phase_guard.go:38-40`, for old IDs.
- **Modify `api/`:**
  - `routes_orchestration.go`: 18 and 36-37.
  - `prefetch.go`: 136 and 150-154, with `prefetch_test.go:64-72`.
- **Modify `mcp/`:** `tools.go:196,199` and `server.go:23`.
- **Modify `hooks/`:**
  - `phase_guard.go:1093-1099`: delete `TaskCompleted`.
  - `handler.go`: `TeammateName` and `TeamName` (35-38), and the comment at 48.
  - `workflow_stop_guard.go:30`.
  - Delete the e2e row in `phase_guard_test.go:295`.
- **Modify `cmd/stratus/`:**
  - `main.go:598,600`, the `hookHandlers` entries.
  - `mods/stratus/hooks/hooks.json:35-41`.
  - `rules/workflow-governance.md:20,25`.
  - `assets_test.go`, the `"e2e"` entries.
  - The stratus-hud mod: `hud.ts` 12, 37, 56, 111-114, and `hud.test.ts` 29, 71, 86-89.
- **Modify the frontend:**
  - `lib/types.ts:38`.
  - `components/PhaseTimeline.svelte`: 3, 13 and 16.
  - `routes/Overview.svelte`: `class:e2e` and its CSS at 512.
- **Modify the docs:** the E2E line and the hooks list in CLAUDE.md, and the README (9, 57, 98-117, 191, 250, 290, 312, 354, 534).

**Interfaces:**
- **`handleStartWorkflow` accepts only `spec` and `bug`.** Any other type answers 400 with `unknown workflow type "<type>"`. Today an unknown type quietly becomes `spec`.
- **Stored e2e workflows keep loading, listing, aborting and deleting.** Only their phase transitions are refused.
- **`PhaseTimeline`** shows the current phase name alone when the workflow type has no phase list.

- [ ] **Step 1: Write the failing tests.**
  - `TestHandleStartWorkflow_RejectsUnknownType` (api): POST `/api/workflows` with type `e2e` answers 400 with that message, and type `bug` still answers success.
  - `TestCoordinator_AbortsStoredE2EWorkflow` (orchestration): a stored workflow of type `e2e` and phase `generate` can be aborted, and `Transition` refuses it with an error.
  - `TestPluginHooks_OmitAgentTeamsEvents` (cmd/stratus): `hooks.json` has no `TeammateIdle` and no `TaskCompleted`, and `hookHandlers` has no `teammate_idle` and no `task_completed`.
  - `it("should show the current phase when the workflow type has no phase list")` in a `PhaseTimeline` test.
  - Absence lists: `removedInstructionWords` gets `e2e`, and `removedAssetPrefixes` gets `skills/e2e/`.
- [ ] **Step 2: Run them.**
  - Run: `go test ./api ./orchestration ./cmd/stratus ./mcp -count=1` and `cd frontend && npx vitest run src/components`.
  - Expected: FAIL on the new cases.
- [ ] **Step 3: Delete and edit everything listed under Files.**
- [ ] **Step 4: Run everything.**
  - Run: `go test ./... -count=1`.
  - Run: `cd frontend && npm test && npm run check`.
  - Run: `claude plugin test cmd/stratus/mods/stratus-hud`.
  - Expected: PASS.
- [ ] **Step 5: Residue check.**
  - Run: `grep -rniE "\be2e\b|playwright|teammate|TaskCompleted|task_completed" --include=*.go --include=*.ts --include=*.svelte --include=*.md --include=*.json cmd api orchestration hooks mcp frontend/src README.md CLAUDE.md`.
  - Allowed hits:
    - the ID pattern and the autodoc prefix
    - `cmd/stratus/codex_e2e_test.go` and `STRATUS_E2E_BINARY`, which are Codex end-to-end tests
    - the `task_completed` WebSocket event of workflow tasks in `lib/store.svelte.ts`
    - `writeHooks`, which removes `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS`, and its tests
    - the absence lists
- [ ] **Step 6: Commit.** Message: `feat!: remove the e2e workflow and the Agent Teams hooks`.

### Task 8: Move the wiki runtime out of Insight

**Files:**
- **Create:** `internal/wikihost/host.go`, `internal/wikihost/host_test.go`, `internal/wikihost/staleness.go` and `internal/wikihost/staleness_test.go`.
  - Port the cases from `insight/engine_wiki_test.go` and `insight/engine_staleness_test.go`, then delete those two files.
- **Modify `insight/`:**
  - **`engine.go`:** cut the code that moves:
    - `initWikiEngine` (185-196)
    - `startClusterTicker` (251-273) and `startInboxWatcher` (277-293)
    - `SetProjectRoot` (333), `runGitCmd` (340) and `checkStartupStaleness` (352-436)
    - the wiki accessors (199-205, 899-970) and the wiki fields
    - `Start` and `Stop` no longer touch them
    - keep the signature of `NewEngineWithFullConfig`; Task 9 deletes it
  - **`scheduler.go`:** delete the wiki block (76-89).
- **Modify `api/`:**
  - `server.go`: add the field `wiki *wikihost.Host` and `func (s *Server) SetWikiHost(h *wikihost.Host)`.
  - `routes_wiki.go:284-289` and `routes_ingest.go` (42-52, 83-87): use `s.wiki`.
  - `routes_wiki_test.go`: 383-411 and 635-668.
- **Modify `cmd/stratus/main.go`:** start the host, and stop it on shutdown.

**Interfaces:**
- Consumes `internal/insight/llm`, `wiki_engine`, `ingest`, `db.GetBaseline`, `db.SetBaseline` and `db.FindPagesBySourceFiles`.
- Produces:

```go
package wikihost

var ErrNoLLM = errors.New("no LLM configured (set llm.provider and llm.model in .stratus.json)")

// NewLLMClient returns nil, nil when cfg.Provider or cfg.Model is empty.
func NewLLMClient(cfg config.LLMConfig, database *db.DB, dailyBudget int) (llm.Client, error)

func New(database *db.DB, cfg config.WikiConfig, client llm.Client, projectRoot string) *Host
func (h *Host) Start(ctx context.Context)
func (h *Host) Stop()
func (h *Host) SynthesizeWikiAnswer(ctx context.Context, query string, maxSources int, persist bool) (*wiki_engine.SynthesisResult, error)
func (h *Host) Ingest(ctx context.Context, source string, opts ingest.Options) (*ingest.Result, error)
func (h *Host) RunClusterSynthesis(ctx context.Context) (*wiki_engine.ClusterResult, error)
```

- **`NewLLMClient`:**
  - Builds `llm.Config` from `cfg` the same way the autodoc block in `main.go:293-305` does, including `.WithEnv()`.
  - Wraps the client with `llm.NewBudgetedClient(client, database, dailyBudget)`.
  - Never falls back to `llm.DefaultConfig()`.
- **`Start` always runs the startup staleness check**, moved unchanged with the baseline key `wiki_last_head_sha`.
- **With a client, `Start` also starts everything `insight.Engine` ran for the wiki:**
  - every hour (`const maintenanceInterval = time.Hour`), `RunIngest` and then `RunMaintenance`
  - the cluster ticker, set by `ClusterSynthesisEnabled` and `ClusterIntervalMinutes`. Under 5 minutes means 6 hours, as today.
  - the inbox watcher, set by `VaultPath` and `InboxWatcherEnabled`
- **Without a client:** no LLM jobs start, and the three calls return `ErrNoLLM`.
- **In `main.go`**, when `cfg.Wiki.Enabled`:
  1. `client, err := wikihost.NewLLMClient(cfg.LLM, database, cfg.DailyTokenBudget)`. If it fails, log it and go on with `nil`.
  2. `host := wikihost.New(database, cfg.Wiki, client, cfg.ProjectRoot)`.
  3. `host.Start(bgCtx)`, then `srv.SetWikiHost(host)`.
  4. The signal handler calls `host.Stop()`.
- **API errors:**
  - When `s.wiki` is nil, the answer is 503 `{"error":"wiki runtime is off (set wiki.enabled in .stratus.json)"}`.
  - When `errors.Is(err, wikihost.ErrNoLLM)`, the answer is 503 with `ErrNoLLM`'s text.

- [ ] **Step 1: Write the failing tests.**
  - `TestHost_WithoutLLM_ReturnsErrNoLLM`: all three calls.
  - `TestHost_SynthesizeWikiAnswer_UsesWikiPages`: ported, with a fake `llm.Client`.
  - The staleness cases, ported.
  - `TestNewLLMClient_EmptyProviderReturnsNil`.
  - `TestHandleWikiQuery_WikiOff_Returns503`, `TestHandleWikiQuery_NoLLM_Returns503` and `TestHandleWikiQuery_CallsWikiHost`.
  - `TestHandleIngest_WikiOff_Returns503` and `TestHandleClusterRun_WikiOff_Returns503`.
- [ ] **Step 2: Run them.**
  - Run: `go test ./internal/wikihost ./api -count=1`.
  - Expected: FAIL, because the package and symbols are undefined.
- [ ] **Step 3: Implement the package.**
  - Move the code; do not copy it.
  - Rewire the routes and `main.go`.
- [ ] **Step 4: Run everything.**
  - Run: `go test ./... -count=1`. Expected: PASS.
- [ ] **Step 5: Commit.** Message: `feat(wiki): run the wiki runtime on its own, switched by wiki.enabled`.

### Task 9: Remove Insight, the CI panel and what Evolution left behind

**Files:**
- **Delete the packages:**
  - the rest of `insight/`
  - `internal/insight/{artifacts,knowledge_engine,trajectory_engine,workflow_synthesis,product_intelligence}/`
  - `internal/scheduler/`
- **Delete the single files:**
  - `events/store.go` with its test, and `orchestration/synthesis_router.go`
  - `config/llm_resolve.go` with its test
- **Delete from `api/`:**
  - `routes_insight.go` with its test, and `routes_insight_config_test.go`
  - `routes_product_intelligence.go` and `routes_knowledge.go`
  - `routes_github_ci.go` with its test
- **Delete from `db/`:**
  - `artifacts.go`, `knowledge.go` with its test, `trajectory.go`, `workflow_synthesis.go`, `insight.go`
  - `lifecycle.go` with its test, and `scan_helpers.go`
  - `insight_scan_test.go` and `schema_insight_proposals_test.go`
- **Delete the onboarding asset proposals:** `internal/insight/onboarding/asset_dedup.go`, `asset_proposals.go` and `asset_templates.go`, with their tests.
- **Delete from the frontend:** `components/KnowledgeBase.svelte`, and `components/CiFailurePanel.svelte` with its test.
- **Modify `api/`:**
  - **`server.go`:**
    - the imports (18, 21) and the fields `ciExec`, `ciGuard` (46-48), `insight` (69) and `piEngine` (71)
    - `NewServer` drops `insightEngine`
    - delete `SetProductIntelligenceEngine`
    - delete the routes at 367, 420-444, 498 and 501-504
  - **`routes_onboarding.go`:** 17, 202-222, 250-333, with `routes_onboarding_test.go:318`.
- **Modify the onboarding orchestrator** (`internal/insight/onboarding/orchestrator.go`): 38-40, 55 and 213-223.
- **Modify the Evolution leftovers:**
  - `api/routes_retrieval.go:90-94`, with its test at 380-456
  - `internal/insight/wiki_engine/synthesizer.go:132-137`, with its tests
  - `db/wiki.go:53,71`, with `wiki_test.go:945`
  - `internal/insight/llm/budget.go:18-19,26,28`, with `subsystem_client_test.go:44-49`
  - `internal/insight/prompts/prompts.go:24,26`, with its tests
  - `db/llm_usage_test.go:55`
- **Modify `orchestration/`:**
  - **`learn_pipeline.go`:**
    - delete `LearnArtifact`, `LearnArtifactBuilder` and `LearnKnowledgeEngine` (13-37)
    - delete the fields at 50-51 and steps 1-2 (89-129)
    - drop `emitSummaryEvent`'s artifact parameter
    - keep the autodoc step
    - edit the tests
  - **`coordinator.go`:** 82-83, 108-114 and 405-406.
- **Modify `cmd/stratus/`:**
  - `main.go`:
    - the import (29) and `ResolveLLMConfig` (258-259)
    - the Insight start (262-276), the `NewServer` call and `SetProductIntelligenceEngine` (282-284)
    - the adapters (182-219, 316-320) and the Insight shutdown (378-383)
  - `codex_e2e_test.go:62`.
- **Modify `config/config.go`:**
  - Delete `InsightConfig` (76-80), `Config.Insight` (168) and its `Default()` block (240-250).
  - Reword the `LearnConfig` comment (84-86).
  - Keep `applyLegacyDailyTokenBudget`; only its comment changes.
- **Modify `db/`:**
  - In `schema.go`, 242-254 and 275-564 become the DROP block below.
  - In `db.go`, delete 198, 199-254 and 295-301.
- **Modify the frontend:**
  - **`routes/Settings.svelte`:**
    - the Insight card and its state: 4-5, 13, 34-48, 72-82, 138-156, 329-433, and the CSS at 456-460 and 560-564
    - the Global LLM text at 199-200
  - **`lib/api.ts`:** 25, 29-32, 46, 129-130, 241-243, 250-267.
  - **`lib/types.ts`:** 449-453, 466-502, 590 and 651-671.
  - **`routes/Retrieval.svelte`:** the knowledge-base tab: 5, 8, 48-57, 110 and 116-134.
  - **`routes/Overview.svelte`:** 16 and 215.
- **Modify the skills:** the artifact and knowledge steps in `cmd/stratus/skills/spec/SKILL.md:200-206`, `spec-complex/SKILL.md:293-299` and `resume/SKILL.md:83`.
- **Modify the README:** 118-122, 373-379, 453 and 559-560.

**Interfaces:**
- **`api.NewServer`** loses `insightEngine`. Every caller changes with it: `cmd/stratus/main.go`, `cmd/stratus/codex_e2e_test.go` and `newRoutedTestHandler`. The wiki comes from `SetWikiHost` (Task 8).
- **`RunLearnPipeline`** runs only the autodoc step and still emits its summary event.
- **DROP block** for `db/schema.go`, in this order:

```sql
-- Removed features: Insight and its family, and tables earlier removals left behind.
DROP TABLE IF EXISTS insight_experiment_results;
DROP TABLE IF EXISTS insight_workflow_experiments;
DROP TABLE IF EXISTS insight_workflow_candidates;
DROP TABLE IF EXISTS pi_feature_proposals;
DROP TABLE IF EXISTS pi_feature_gaps;
DROP TABLE IF EXISTS pi_market_features;
DROP TABLE IF EXISTS pi_project_features;
DROP TABLE IF EXISTS pi_projects;
DROP TABLE IF EXISTS insight_trajectory_patterns;
DROP TABLE IF EXISTS insight_trajectories;
DROP TABLE IF EXISTS insight_problem_stats;
DROP TABLE IF EXISTS insight_solution_patterns;
DROP TABLE IF EXISTS insight_artifacts;
DROP TABLE IF EXISTS insight_events;
DROP TABLE IF EXISTS insight_feedback;
DROP TABLE IF EXISTS insight_proposals;
DROP TABLE IF EXISTS insight_agent_experiment_results;
DROP TABLE IF EXISTS insight_agent_experiments;
DROP TABLE IF EXISTS insight_agent_candidates;
DROP TABLE IF EXISTS evolution_hypotheses;
DROP TABLE IF EXISTS evolution_runs;
DROP TABLE IF EXISTS insight_state;
DROP TABLE IF EXISTS insight_patterns;
DROP TABLE IF EXISTS insight_analyses;
DROP TABLE IF EXISTS insight_agent_scorecards;
DROP TABLE IF EXISTS insight_workflow_scorecards;
DROP TABLE IF EXISTS insight_routing_recommendations;
DROP TABLE IF EXISTS insight_workflow_metrics;
DROP TRIGGER IF EXISTS code_findings_ai;
DROP TRIGGER IF EXISTS code_findings_au;
DROP TRIGGER IF EXISTS code_findings_ad;
DROP TABLE IF EXISTS code_findings_fts;
DROP TABLE IF EXISTS code_findings;
DROP TABLE IF EXISTS code_analysis_runs;
DROP TABLE IF EXISTS code_quality_metrics;
DROP TABLE IF EXISTS code_file_cache;
DROP TABLE IF EXISTS openclaw_feedback;
DROP TABLE IF EXISTS openclaw_state;
DROP TABLE IF EXISTS openclaw_patterns;
DROP TABLE IF EXISTS openclaw_analyses;
DROP TABLE IF EXISTS proposals;
DROP TABLE IF EXISTS candidates;
DROP TABLE IF EXISTS workflow_metrics;
```

**Keep:** `guardian_baselines` (it holds the wiki staleness baseline), `wiki_*`, `llm_token_usage` and `daily_metrics`.

- [ ] **Step 1: Write the failing tests.**
  - **`removedRoutes`:**
    - Insight: `GET /api/insight/config`, `GET /api/insight/proposals`, `POST /api/insight/llm/test`
    - product intelligence: `GET /api/pi/projects`, `GET /api/pi/dashboard`
    - knowledge base: `GET /api/kb/solutions`, `GET /api/kb/stats`
    - CI: `GET /api/integrations/github/ci/failure`
    - onboarding: `POST /api/onboarding/propose-assets`
  - **Fixture `insight.sql`:** the DDL of the 15 tables from `db/schema.go:242-564`, with one row per table. `insight_feedback` gets a row that points at an `insight_proposals` row.
  - **Fixture `legacy.sql`:** the orphan tables.
    - Copy their DDL from a local database that still has them, opened read-only with `python3 -c "import sqlite3; …"` and `mode=ro`.
    - Add a row in each child that points at its parent.
  - **`removedComponents`:** `KnowledgeBase.svelte` and `CiFailurePanel.svelte`.
  - **`removedApiExports`:** `getInsightConfig`, `updateInsightConfig`, `listKBSolutions`, `listKBProblems`, `getKBRecommendation`, `getKBStats` and `getCiFailure`.
  - **`it("should not show an Insight card in Settings")`:** in `removed.test.ts`, `import settings from './routes/Settings.svelte?raw'` must not match `/Insight/`.
  - **`TestLoad_IgnoresRemovedSections` (config):**
    - A `.stratus.json` with `insight`, `managed_team` and `evolution: {"daily_token_budget": 2500000}`.
    - Expected: it loads, and `DailyTokenBudget == 2500000`.
  - **`TestRunLearnPipeline_RunsAutodocOnly`**, which replaces `…AllStepsOK`.
- [ ] **Step 2: Run them.**
  - Run: `go test ./api ./db ./config ./orchestration -count=1` and `cd frontend && npx vitest run src/removed.test.ts`.
  - Expected: FAIL on the new rows. `TestLoad_IgnoresRemovedSections` may already pass, because it pins behaviour that must survive.
- [ ] **Step 3: Delete and edit everything listed under Files.**
  - Keep going until `go build ./... && go vet ./...` passes.
- [ ] **Step 4: Run everything.**
  - Run: `go test ./... -count=1`, then `cd frontend && npm test && npm run check`.
  - Expected: PASS, including Task 8's wiki tests.
- [ ] **Step 5: Residue check.**
  - Run: `grep -rniE "insight\b|insightEngine|product.?intel|knowledge.?(base|engine)|trajector|workflow_synthesis|evolution|openclaw|github/ci|CiFailure" --include=*.go --include=*.ts --include=*.svelte --include=*.md api cmd config db events internal orchestration frontend/src README.md CLAUDE.md`.
  - Allowed hits:
    - the package path `internal/insight/` and the import alias `insightllm`
    - `applyLegacyDailyTokenBudget` and its test
    - the DROP block, the fixtures and the absence lists
- [ ] **Step 6: Commit.** Message: `feat!: remove Insight, the CI panel and what Evolution left behind`.

### Task 10: Vexor: interval, idle priority, status and "Reindex now"

**Files:**
- **Create:** `api/vexor_index.go` and `api/vexor_index_test.go`.
- **Modify `vexor/`:** `client.go` (`Index`) and `client_test.go`.
- **Modify `config/config.go`:** add `VexorConfig.IndexIntervalMin` and set it in `Default()`.
- **Modify `api/`:**
  - **`server.go`:**
    - `dirtyFiles`, `dirtyCh` and `indexWorker` give way to the scheduler.
    - `markDirty` keeps its signature and calls `MarkDirty`, but only when `s.vexor.Available()`.
    - Start the scheduler where `indexWorker` started.
    - Add the route `POST /api/retrieve/vexor-index`.
  - **`routes_retrieval.go`:** the status field and the new handler.
- **Modify the docs:** the Vexor part of the README covers the interval setting and the button.

**Interfaces:**

```go
// api/vexor_index.go
type VexorIndexStatus struct {
	Indexing       bool       `json:"indexing"`
	Pending        bool       `json:"pending"` // files changed since the last run started
	LastStartedAt  *time.Time `json:"last_started_at,omitempty"`
	LastDurationMs int64      `json:"last_duration_ms,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	NextRunAt      *time.Time `json:"next_run_at,omitempty"` // only while pending
	IntervalMin    int        `json:"interval_min"`
}

func newIndexScheduler(interval time.Duration, run func(context.Context) error, notify func(VexorIndexStatus)) *indexScheduler
func (s *indexScheduler) MarkDirty()
func (s *indexScheduler) IndexNow() bool // false when a run is going
func (s *indexScheduler) Status() VexorIndexStatus
func (s *indexScheduler) Run(ctx context.Context)

// config
IndexIntervalMin int `json:"index_interval_min"` // default 30
func (c VexorConfig) IndexInterval() time.Duration // 30 minutes when IndexIntervalMin <= 0

// vexor/client.go
func indexCommand(binary string, args []string, lookPath func(string) (string, error)) (name string, argv []string)
```

**Scheduler rules:**
- An automatic run starts only when files changed. It does not start before the last start plus the interval.
  - The "last start" begins as the time the scheduler was created, so the first automatic run comes at least one interval after the server starts.
- Edits made during a run make it pending again. They wait for the last start plus the interval.
- `IndexNow` starts a run at once, unless one is going. It counts as a start.
- Never two runs at once.
- A failed run records `LastError`. The next attempt still waits one interval, so the old 30-minute backoff goes.
- `notify` is called when a run starts and when it ends. The server passes `s.hub.BroadcastJSON("vexor_index", st)`.
- Each run logs `vexor index: run started (auto|manual)` and, when it ends, `vexor index: finished in <d>` or `vexor index: failed after <d>: <err>`.

**`indexCommand`:**
- With `ionice` and `nice` both on PATH: `ionice -c 3 nice -n 19 <binary> <args…>`.
- With only `nice`: `nice -n 19 <binary> <args…>`.
- With neither: `<binary> <args…>`.
- `Index` runs the command in its own process group (`Setpgid: true`).
- When `indexTimeout` passes, `cmd.Cancel` sends SIGKILL to the whole group (`-pid`), with `cmd.WaitDelay` set to 5 seconds.

**API:**
- `GET /api/retrieve/status` adds `"vexor_index": VexorIndexStatus`.
- `POST /api/retrieve/vexor-index` answers one of three ways:
  - 202 with the status, when the run starts.
  - 409 `{"error":"an index run is already going"}`.
  - 503 `{"error":"vexor is not available"}`.

- [ ] **Step 1: Write the failing tests.**
  - `TestIndexCommand_UsesIdlePriorityWhenAvailable`: a table of lookPath results.
  - `TestIndex_TimeoutKillsProcessGroup`:
    - The fake binary is a shell script in `t.TempDir()` that starts `sleep 30 &`, writes `$!` into a file and waits.
    - Run it with `indexTimeoutSec` set to 1.
    - Expected: within 2 seconds after `Index` returns, `syscall.Kill(pid, 0)` reports `ESRCH`.
  - `TestIndexScheduler_NoEditsNoRun`: the interval is 50 ms, and after 300 ms there are no runs.
  - `TestIndexScheduler_FirstAutomaticRunWaitsOneInterval`: the interval is 200 ms and `MarkDirty` is called right away. Expected: no run before 150 ms, and one run by 400 ms.
  - `TestIndexScheduler_ManyEditsRunAtMostOncePerInterval`: the interval is 100 ms and `MarkDirty` is called every 5 ms for 450 ms. Expected: consecutive run starts are at least 100 ms apart.
  - `TestIndexScheduler_IndexNowWhileRunning`:
    - The run blocks on a channel. The first `IndexNow` returns true and the second returns false.
    - Expected: the most concurrent runs seen is 1.
  - `TestIndexScheduler_EditsDuringRunWaitForNextInterval`:
    - The interval is 200 ms. Call `IndexNow`; the run takes 50 ms. `MarkDirty` is called during the run.
    - Expected: the second run starts at least 200 ms after the first, and `Status().Pending` is true until then.
  - `TestIndexScheduler_FailureIsReportedAndRetriedNextInterval`.
  - `TestHandleVexorIndexNow_Returns409WhenRunning`, `TestHandleVexorIndexNow_Returns503WithoutVexor` and `TestHandleRetrieveStatus_IncludesVexorIndex`.
  - `TestVexorConfig_IndexIntervalDefaults`: `0` and `-5` give 30 minutes, and `Default()` has 30.
- [ ] **Step 2: Run them.**
  - Run: `go test ./vexor ./api ./config -count=1`.
  - Expected: FAIL, because the symbols are undefined.
- [ ] **Step 3: Implement the scheduler, wire it in, and remove `indexWorker` with its fields.**
- [ ] **Step 4: Run everything.**
  - Run: `go test ./api ./vexor ./config -count=1 -race`, then `go test ./... -count=1`. Expected: PASS.
- [ ] **Step 5: Measure whether Vexor reuses embeddings (spec §6.8).**
  1. Export the tree: `git archive HEAD | tar -x -C <scratch>/vexor-measure`.
  2. Run `time vexor index --path <scratch>/vexor-measure` twice, without changing any file.
  3. Read `vexor index --help` for exclude options.
  4. Write both timings, and whether the second run was much faster, into the commit body.
  5. If the second run is much faster, Vexor reuses embeddings and walking the files is the load. Then list the exclude options from step 3 in the task report as a follow-up. Do not add a setting for them in this task.
- [ ] **Step 6: Commit.** Message: `feat(vexor): index at most once per interval, at idle priority, with a "Reindex now" endpoint`.

### Task 11: Terminal holder process `stratus pty-host`

**Files:**
- **Create:** `terminal/protocol.go`, `terminal/host.go` and `terminal/host_test.go`.
- **Modify `cmd/stratus/main.go`:**
  - Add `case "pty-host":` to the command switch (about line 85).
  - It takes the flags `--socket` and `--id` and calls `terminal.RunHost`.
  - Leave it out of `printUsage`; it is internal.

**Interfaces.** Protocol v1 is the contract every later server must keep, because a running holder never changes (spec §6.3, §8).

```go
const ProtocolVersion = 1

func ValidSessionID(id string) bool        // ^[A-Za-z0-9._-]{1,64}$
func SocketPath(dir, id string) string     // dir + "/" + first 16 hex chars of sha256(id) + ".sock"
func writeFrame(w io.Writer, typ byte, payload []byte) error
func readFrame(r io.Reader) (typ byte, payload []byte, err error)

type HostOptions struct {
	Socket string // the socket's folder is created with mode 0700 when missing
	ID     string
	Shell  string // "" means $SHELL, else /bin/bash
}
func RunHost(opts HostOptions) error
```

**Frame layout:**
- One type byte.
- A 4-byte big-endian payload length.
- The payload, at most 1 MiB. A longer length is a protocol error and closes the connection.
- Unknown frame types are ignored by both sides.

| Type | Direction | Payload |
|---|---|---|
| `0x01` hello | server → holder | JSON `{"version":1}` |
| `0x02` hello reply | holder → server | JSON `{"version":1,"id":"…","pid":123,"started_at":"…","last_detached_at":"…"}`; `last_detached_at` is omitted while attached or never attached |
| `0x03` attach | server → holder | none |
| `0x04` detach | server → holder | none |
| `0x05` input | server → holder | raw bytes |
| `0x06` resize | server → holder | JSON `{"rows":24,"cols":80}` |
| `0x07` replay | holder → server | raw scrollback, the last 256 KiB |
| `0x08` output | holder → server | raw bytes |
| `0x09` exit | holder → server | JSON `{"code":0}` |
| `0x0A` kill | server → holder | none |
| `0x0B` error | holder → server | JSON `{"message":"…"}` |

**Holder rules:**
- **The first frame on a connection must be hello.**
  - The holder answers with a hello reply carrying the version it speaks.
  - A client that does not speak that version sends nothing more and closes the connection.
  - A hello with a version below 1 gets an error frame, and then the connection closes.
- **One client at a time.** A new connection closes the previous one, which counts as a detach.
- **Attach.** The holder sends one replay frame, then output frames, until a detach, a new connection or a close.
  - Output produced while detached only goes into the scrollback.
- **The shell.**
  - It is started like today's `Manager.Create`: `TERM=xterm-256color`, the holder's environment and working directory, through `pty.Start`.
  - Kill closes the PTY and kills the shell, like today's `Session.Close`.
- **The holder ends in only two cases,** never because no client is attached:
  - When the shell exits, it sends exit to the attached client.
  - On kill.
  - In both cases it removes its socket and its log, then returns nil.
- **Files.**
  - The socket has mode 0600.
  - The log goes to the socket path with `.log` in place of `.sock`, and is truncated at start.

- [ ] **Step 1: Write the failing tests in `terminal/host_test.go`.**
  - Run `RunHost` in a goroutine, with `Shell: "/bin/sh"`.
  - `TestRunHost_EchoesInputAndReplaysScrollback`:
    1. Connect, hello, attach, and send `echo marker-1\n`.
    2. Read until `marker-1` appears.
    3. Detach and reconnect.
    4. Hello and attach. Expected: the replay contains `marker-1`.
  - `TestRunHost_NewConnectionReplacesOld`: the first connection reads EOF.
  - `TestRunHost_ShellExitSendsExitAndCleansUp`:
    - Send `exit 3\n`.
    - Expected: an exit frame with `code` 3, `RunHost` returns nil, and the socket and log are gone.
  - `TestRunHost_KillEndsShell`: afterwards the shell PID from the hello reply is gone.
  - `TestRunHost_KeepsShellWithoutClient`: close the only connection and wait 1 second. Expected: `RunHost` is still running, and a new connection can attach and run `echo still-here`.
  - `TestRunHost_SocketIsPrivate`: the folder has mode 0700 and the socket 0600.
  - `TestRunHost_IgnoresUnknownFrames`: frame type `0x7F` changes nothing.
  - `TestRunHost_RejectsHelloBelowVersion1`.
  - `TestValidSessionID` and `TestSocketPath_IsShortAndStable`.
- [ ] **Step 2: Run them.**
  - Run: `go test ./terminal -run 'RunHost|ValidSessionID|SocketPath' -count=1`.
  - Expected: FAIL, because the symbols are undefined.
- [ ] **Step 3: Implement `protocol.go`, `host.go` and the `pty-host` command.**
- [ ] **Step 4: Run the tests again.**
  - Run: `go test ./terminal -count=1 -race`. Expected: PASS.
  - The existing terminal tests still pass.
- [ ] **Step 5: Commit.** Message: `feat(terminal): add the pty-host holder process and protocol v1`.

### Task 12: Terminal manager talks to holders and attaches again after a restart

**Files:**
- **Create:** `terminal/remote.go` and `cmd/stratus/terminal_restart_e2e_test.go`.
- **Modify `terminal/`:**
  - **`pty.go`:**
    - `Manager` now uses holders.
    - The in-process PTY code moves into `host.go` or goes away.
    - Delete the server-side reaper `reapStale` and `detachedTTL`.
  - **`ws_terminal.go`:** only if the compiler asks; the browser protocol stays.
  - **`pty_test.go` and `ws_terminal_test.go`:** use a test manager.
- **Modify the callers of `terminal.NewManager`:**
  - `cmd/stratus/main.go:242` passes `filepath.Join(cfg.ProjectDataDir(), "pty")`. It exits with a fatal error if that fails, and it calls `termMgr.Disconnect()` in the signal handler before `os.Exit`.
  - `api/local_only_test.go:26,113`, `cmd/stratus/codex_e2e_test.go:62` and `newRoutedTestHandler` (Task 1) pass `t.TempDir()`.

**Interfaces.** These keep their shapes, so `ServeWS` does not change:
- `Create(id string) (*Session, error)`
- `Get(id string) (*Session, bool)`
- `Adopt(attach func(*Session)) bool`
- `Session.Write([]byte) error`
- `Session.Attach(sub func([]byte)) (replay []byte, detach func())`
- `Session.Resize(rows, cols uint16) error`
- `Session.Exited() <-chan struct{}`
- `Session.Done() <-chan struct{}`
- `Session.Close() error`

New:

```go
func NewManager(dir string) (*Manager, error)
func (m *Manager) Disconnect()   // closes every holder connection without a kill frame
func (s *Session) PID() int      // the shell's PID, from the hello reply
```

**`NewManager`:**
- Creates `dir` with mode 0700.
- Returns an error when `SocketPath(dir, "x")` is longer than 100 bytes.
- **For each `*.sock` in `dir`,** it dials with a timeout of 1 second:
  - **The connection is refused, or the file is gone:** delete the socket.
  - **The hello reply has version 1:** register the session under the reply's `id`, as detached.
  - **Anything else:** log it and leave the socket and the holder alone. It never sends a kill.

**`Create`:**
- Rejects IDs that fail `ValidSessionID`.
- Starts `m.hostCmd(SocketPath(dir, id), id)`. In production that is `os.Executable()` with the arguments `pty-host --socket … --id …`, `SysProcAttr{Setsid: true}`, stdin and stdout set to nil, and `go cmd.Wait()`.
- Dials every 20 ms for up to 3 seconds, then sends hello.
- `hostCmd` is an unexported field that tests in the same package replace.

**The remote session:**
- One reader goroutine per session.
  - Output frames go to the current subscriber. They are generation-guarded, as today.
  - A replay frame answers the pending `Attach`.
  - An exit frame, or EOF on the connection, closes `Exited()` and `Done()`.
- `Attach` sends attach and waits up to 3 seconds for the replay. Its `detach` sends detach only if it is still the current generation.
- `Close` sends kill.
- `Adopt` picks the detached session with the newest last-detached time. A holder that was never attached counts with its `started_at`.

- [ ] **Step 1: Write the failing tests.**
  - **`TestMain` in `terminal`:**
    - When `STRATUS_TEST_PTY_HOST=1`, it parses `--socket` and `--id` from `os.Args[1:]`, runs `RunHost`, and exits before `m.Run()`.
    - The test helper `newTestManager(t)` sets `hostCmd` to `os.Args[0]` with that variable.
  - **`TestManager_ReattachesAfterRestart`:**
    1. `m1`: create `t1`, attach, write `echo before-restart\n`, and wait for it. Note `PID()`.
    2. Call `m1.Disconnect()`.
    3. `m2 := NewManager(sameDir)`.
    4. Expected: `m2.Get("t1")` exists, the `Attach` replay contains `before-restart`, and the PID is alive (`syscall.Kill(pid, 0) == nil`).
    5. Write `echo after-restart\n`. Expected: it reaches the new subscriber.
    6. `Close()`. Expected: `Done()` closes.
  - **`TestNewManager_RemovesStaleSocket`:** a Unix listener with `SetUnlinkOnClose(false)`, closed, leaves a dead socket file. Expected: the file is gone.
  - **`TestNewManager_LeavesUnknownHostAlone`:**
    - A fake listener answers hello with `{"version":2}`.
    - Expected: it is not registered, the socket stays, and the fake sees no kill frame.
  - **`TestManager_CreateRejectsInvalidID`.**
  - **`TestNewManager_RejectsTooLongDir`.**
  - **`TestManager_CloseEndsHost`.**
  - **`TestManager_AdoptPicksMostRecentlyDetached`.**
  - **`TestTerminal_SurvivesServerRestart`** (cmd/stratus) runs only when `STRATUS_E2E_BINARY` is set. A missing variable means `t.Skip`.
    - **Setup:** start `<binary> serve` in a temp project folder with `STRATUS_PORT` set to a free port and `STRATUS_DATA_DIR` set to a temp folder.
    - **First server:**
      1. Open `/api/terminal/ws` with `nhooyr.io/websocket`, with the Host `127.0.0.1:<port>` and no Origin.
      2. Send create `{"id":"t-e2e"}`.
      3. Run `i=0; while :; do i=$((i+1)); echo tick-$i; sleep 0.2; done` and read until `tick-3`.
    - **Restart:** SIGTERM the server, wait for it to exit, and start it again with the same environment.
    - **Second server:**
      1. Create `{"id":"t-e2e"}` again.
      2. Expected: the output contains `tick-3`, which comes from the replay, and then a higher tick number.
    - **Cleanup:** send Ctrl-C and `exit\n`.
- [ ] **Step 2: Run them.**
  - Run: `go test ./terminal -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement the changes and wire them into `main.go`.**
- [ ] **Step 4: Run the unit tests.**
  - Run: `go test ./terminal -count=1 -race` and `go test ./api -count=1`. Expected: PASS.
- [ ] **Step 5: Run the end-to-end test.**
  - Run: `go build -o <scratch>/stratus ./cmd/stratus && STRATUS_E2E_BINARY=<scratch>/stratus go test ./cmd/stratus -run TestTerminal_SurvivesServerRestart -count=1 -v`.
  - Expected: PASS.
  - The embedded UI may be stale; this test does not use it.
- [ ] **Step 6: Run everything.**
  - Run: `go test ./... -count=1`. Expected: PASS.
- [ ] **Step 7: Commit.** Message: `feat(terminal): keep terminals running across server restarts`.

### Task 13: Tabs: Wiki gets "Code & rules" and "Memory", Tím gets messages, Settings gets a Vexor card

**Files:**
- **Move:**
  - `git mv frontend/src/routes/Comms.svelte frontend/src/routes/Team.svelte`, and title its section "Messages".
  - `git mv frontend/src/routes/Retrieval.svelte frontend/src/components/WikiCode.svelte`. It keeps search and the governance reindex button.
  - `git mv frontend/src/routes/Memory.svelte frontend/src/components/WikiMemory.svelte`.
- **Create:** `frontend/src/components/VexorIndexStatus.svelte`, `VexorIndexStatus.test.ts` and `frontend/src/lib/tabs.test.ts`.
- **Modify:**
  - **`App.svelte`:** the tabs, in order: `overview` "Overview", `agents` "Agents", `team` "Tím", `wiki` "Wiki", `settings` "Settings".
  - **`lib/store.svelte.ts`:**
    - `TabId` and `TAB_IDS` lose `comms`, `memory` and `retrieval` and get `team` back.
    - Export `loadActiveTab`, which maps the saved IDs `memory` and `retrieval` to `wiki`, and `comms` to `team`.
  - **`routes/Wiki.svelte`:** `activeView` gets `code`, labelled "Code & rules", which shows `<VexorIndexStatus />` above `<WikiCode />`, and `memory`, labelled "Memory", which shows `<WikiMemory />`.
  - **`routes/Settings.svelte`:** a "Code index (Vexor)" card with `<VexorIndexStatus />`.
  - **`lib/api.ts`:**
    - `getRetrieveStatus` returns `vexor_index: VexorIndexStatus`.
    - New: `triggerVexorIndex = () => post<VexorIndexStatus>('/retrieve/vexor-index')`.
  - **`lib/types.ts`:** `VexorIndexStatus`, matching Task 10's JSON.
  - **`App.test.ts:11`:** `activeTab='wiki'`.

**Interfaces:**
- **`VexorIndexStatus.svelte` takes no props.**
  - On mount it loads `getRetrieveStatus()` and shows whether Vexor is available, whether it is indexing or has pending changes, the last run (time, duration and error), the next run and the interval.
  - It loads the status again on the WebSocket event `vexor_index`, through `wsClient.on`, the way the store subscribes.
  - The "Reindex now" button calls `triggerVexorIndex()`. On 409 it shows "Already indexing", and on 503 it shows "Vexor is not installed".

- [ ] **Step 1: Write the failing tests.**
  - `tabs.test.ts`:
    - `it("should open Wiki when the saved tab was memory")`, and the same for `retrieval`.
    - `it("should open Tím when the saved tab was comms")`.
    - `it("should fall back to Overview for an unknown saved tab")`.
  - `VexorIndexStatus.test.ts`:
    - `it("should show the last run and the next run")`.
    - `it("should post to /retrieve/vexor-index when Reindex now is clicked")`.
    - `it("should say Already indexing when the server answers 409")`.
  - `removed.test.ts`: `removedComponents` gets `Comms.svelte`, `Memory.svelte` and `Retrieval.svelte`. These are their old route files.
- [ ] **Step 2: Run them.**
  - Run: `cd frontend && npx vitest run src/lib/tabs.test.ts src/components/VexorIndexStatus.test.ts src/removed.test.ts`.
  - Expected: FAIL.
- [ ] **Step 3: Implement the changes.**
- [ ] **Step 4: Run the checks.**
  - Run: `cd frontend && npm test && npm run check && npx vite build --outDir <scratch>/ui --emptyOutDir`. Expected: PASS.
- [ ] **Step 5: Commit.** Message: `feat(ui): move Memory and Retrieve into Wiki and messages into Tím; show the Vexor index`.

### Task 14: Final verification and the pre-rollout check

**Files:**
- **Create:** `db/real_copies_test.go`.
  - `TestMigrate_RealDatabaseCopies` skips unless `STRATUS_DB_COPIES` names a folder.
  - For each `*.db` in that folder:
    1. Record the row counts of `workflows`, `wiki_pages`, `events`, `peers` and `messages`.
    2. Call `Open` twice.
    3. Expected: no table named in any `db/testdata/removed/*.sql` fixture is left.
    4. Expected: those five counts are unchanged.

- [ ] **Step 1: Run the full suites.**
  - Run: `go vet ./... && go test ./... -count=1`.
  - Run: `cd frontend && npm test && npm run check && npx vite build --outDir <scratch>/ui --emptyOutDir`.
  - Run: `claude plugin test cmd/stratus/mods/stratus-hud`.
  - Expected: everything passes.
- [ ] **Step 2: Run the migration on copies of the real databases.**
  - Copy every `~/.stratus/data/*/stratus.db` into `<scratch>/db-copies/<hash>.db` with Python's `sqlite3` backup API. The source is opened read-only (`file:…?mode=ro`).
  - Run: `STRATUS_DB_COPIES=<scratch>/db-copies go test ./db -run TestMigrate_RealDatabaseCopies -count=1 -v`.
  - Expected: PASS for every copy.
- [ ] **Step 3: Build the binary with the current UI.**
  - Run: `cd frontend && npm run build && cd .. && go build -o <scratch>/stratus ./cmd/stratus`.
  - Then restore the static folder: `git checkout -- cmd/stratus/static && git clean -fdq cmd/stratus/static`.
  - Expected: `git status --short` is empty.
- [ ] **Step 4: Check that terminals survive a restart with that binary.**
  - Run the terminal restart test (Task 12, Step 5). Expected: PASS.
  - **Remote Control check (user requirement). It needs the user:**
    1. Start `<scratch>/stratus serve` in a scratch git repository, with `STRATUS_PORT` set to a free port and `STRATUS_DATA_DIR` set to a scratch folder.
    2. Ask the user to open that dashboard, run `claude --remote-control stage1-check` in one of its terminals, open the session on claude.ai/code or in the Claude app, and send a message.
    3. Restart the scratch server: SIGTERM by the PID you started, then start it again with the same environment.
    - Expected: the user's next message from the phone is answered, and the dashboard terminal shows both exchanges after it attaches again.
    4. The user closes the session; then stop the scratch server by its PID.
- [ ] **Step 5: Check refresh on a copy of a real project.**
  1. Copy `.claude/`, `.opencode/`, `.codex/`, `opencode.json` and `.stratus.json` of `~/Documents/projects/uvo_docs_v2` into `<scratch>/refresh-check/`.
  2. In the copy, set `port` to `49999`.
  3. Run `<scratch>/stratus refresh` there.
  - **Expected:**
    - It lists the removed files, and `.opencode/agents/` and `.claude/skills/swarm/` are gone.
    - `opencode.json` is gone or keeps only entries that Stratus did not write.
    - `sync_state.asset_hashes` holds no key under a removed prefix.
    - A file you edited before the run is reported as kept.
- [ ] **Step 6: Check Vexor under load (spec §6.12).**
  1. Export the tree into `<scratch>/vexor-load` with `git archive`.
  2. Add a `.stratus.json` with `{"port": 49998, "vexor": {"index_interval_min": 1}}`.
  3. Start `<scratch>/stratus serve` there with `STRATUS_DATA_DIR=<scratch>/data` and its log redirected to a file.
  4. For 4 minutes, POST `{"paths":["README.md"]}` to `/api/retrieve/dirty` every 5 seconds.
  5. While a run is going, check its priority with `ps -o ni= -p <vexor pid>` and `ionice -p <vexor pid>`.
  6. Stop the server by the PID you started.
  - **Expected:**
    - At most 4 log lines `vexor index: run started (auto)`, at least one minute apart.
    - The priority check prints `19` and `idle`.
- [ ] **Step 7: Run the pre-rollout check (spec §6.10).**
  - Write a read-only Python script in `<scratch>`. Do not commit it.
  - For each `~/.stratus/data/*/project_info.json` and its database, it lists:
    - open swarm missions
    - open e2e workflows
    - open managed teams
    - open Codex workflows, which the migration will abort
    - open shared tasks
    - the folders under `<project_root>/.stratus/worktrees/`
    - the `swarm/*` branches
  - Expected: a list for the user. The user finishes or aborts that work before rollout.
- [ ] **Step 8: Final residue check.**
  - Run each earlier task's grep once more on the whole branch.
  - Every hit is either allowed by its task or explained in the report.
- [ ] **Step 9: Commit.** Message: `test(db): check the migration against copies of real databases`.
- [ ] **Step 10: Write the release notes text for the user, in the final report.**
  - What was removed, and that its tables and data are deleted on the first start.
  - Terminals that run under the old server end once at this rollout. Holders exist only from this version on.
    - This includes Remote Control sessions in Stratus terminals. `claude --resume`, or `claude remote-control --continue` within about 4 hours, picks them up again.
  - `stratus refresh` deletes installed files of removed features and keeps the ones the user changed.
  - `--target opencode` is gone, and `stratus refresh --target codex` updates the Codex hooks.
  - The wiki runtime follows `wiki.enabled`.
  - The new setting `vexor.index_interval_min`, and the "Reindex now" button.
  - The list from Step 7.

## Acceptance coverage (spec §6.12, stage 1)

| Criterion | Where it is proven |
|---|---|
| Removed features are absent from the UI, the API, the MCP tool list and the DB schema, and tests prove it | Absence harness (Task 1), extended by Tasks 3–7, 9 and 13; residue checks; Task 14, Steps 2 and 8 |
| Tests of what stays pass | Each task's "Run everything" step; Task 14, Step 1 |
| `claude` or a long process keeps running across a server restart, and the terminal attaches again with its last output | `TestManager_ReattachesAfterRestart` and `TestTerminal_SurvivesServerRestart` (Task 12); Task 14, Step 4 |
| A `claude --remote-control` session in a terminal can still be controlled from the phone after a server restart (user requirement) | Task 14, Step 4, with the user |
| Ten minutes of edits do not reindex more often than the interval, and reindexing runs at low priority | `TestIndexScheduler_*` and `TestIndexCommand_*` (Task 10); Task 14, Step 6 |
| Spec §6.10: `refresh` deletes OpenCode files it wrote once | Tasks 2 and 3; Task 14, Step 5 |
| Spec §6.10: running missions and workflows are listed before release | Task 14, Steps 7 and 10 |

## Side findings, outside this plan

Report these only; do not change them:
- Once `db/swarm.go` goes, `daily_metrics` has no reader or writer, apart from its migration.
- `cmd/stratus/skills/sync-stratus/SKILL.md:56-57` hard-codes a list of skills.
- `.codex/config.toml` in projects keeps the `env_vars` that the attachment setup added. They do no harm.
- `WikiConfig.IngestOnEvent` has no reader.
