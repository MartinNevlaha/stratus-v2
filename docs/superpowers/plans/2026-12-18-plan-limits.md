# Plan limits in the dashboard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show the subscription's five-hour and weekly limits, as Claude Code reports them to the status line, on the dashboard's Tím page.

**Architecture:** `stratus statusline` saves `rate_limits` to `<data_dir>/plan_usage.json`; `GET /api/plan-usage` serves it; a Svelte panel shows it.

**Tech Stack:** Go, Svelte 5, Vitest.

**Spec:** `docs/superpowers/specs/2026-12-18-plan-limits-design.md`

## Global Constraints

- File name `plan_usage.json` in `config.DataDir`; JSON keys `five_hour`, `seven_day`, `used_percentage`, `resets_at`, `updated_at`.
- The status line must print even when saving fails.
- UI copy in Slovak; colours green < 70 % ≤ yellow < 90 % ≤ red.

## Review Focus

- `resets_at` in the past: the panel must not show the old percent as current.
- No file yet, or a session without a subscription (no `rate_limits`): an explanatory empty state, no error.
- Concurrent status lines writing at once: the reader never sees a half-written file.

---

### Task 1: planusage package and the statusline save

**Náročnosť:** bežná — new package plus a change in the statusline.

**Files:** Create `planusage/planusage.go`, `planusage/planusage_test.go`; modify `cmd/stratus/statusline.go`, `cmd/stratus/statusline_test.go`.

- [ ] Tests: `TestSaveLoad_RoundTrip`, `TestLoad_NoFileIsEmpty`, `TestLoad_CorruptFileErrors`, `TestSave_LeavesNoTempFiles`; `TestRecordPlanUsage_SavesBothWindows`, `TestRecordPlanUsage_NothingWithoutRateLimits`.
- [ ] `func Save(dir string, u Usage) error`, `func Load(dir string) (Usage, error)`; `func recordPlanUsage(dir string, in slInput, now time.Time) error` in the statusline.

### Task 2: GET /api/plan-usage

**Náročnosť:** jednoduchá — one handler.

**Files:** Modify `api/routes_usage.go`, `api/routes_usage_test.go`.

- [ ] Tests: `TestPlanUsage_ReturnsSavedWindows`, `TestPlanUsage_NoFileIsNulls`.
- [ ] `func (s *Server) handlePlanUsage(w http.ResponseWriter, r *http.Request)`.

### Task 3: Tím panel

**Náročnosť:** bežná — component, helpers, API client.

**Files:** Create `frontend/src/lib/planLimits.ts` (+ test), `frontend/src/components/PlanLimits.svelte` (+ test); modify `frontend/src/lib/api.ts`, `frontend/src/lib/types.ts`, `frontend/src/routes/Team.svelte`.

- [ ] Tests: `formatReset`, `formatAgo`, `limitLevel`; panel rows, past reset, empty state, failed load.
- [ ] `getPlanUsage()`, `PlanUsage` type, `<PlanLimits />` above `<UsageTable />`.
