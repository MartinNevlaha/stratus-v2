package flow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

const (
	t0 = "2026-12-17T10:00:00Z"
	t1 = "2026-12-17T11:00:00Z"
	t2 = "2026-12-17T12:00:00Z"
)

func newFlow() *Flow {
	return New("f1", "Title", "why", "sess-1", []StepKey{Clarify, Plan, Implement}, "vedenie", t0)
}

func stepOf(f *Flow, k StepKey) Step {
	for _, s := range f.Steps {
		if s.Key == k {
			return s
		}
	}
	return Step{}
}

func TestNew_RecordsStepsAndHistory(t *testing.T) {
	f := newFlow()
	if f.Status != "running" || f.CreatedAt != t0 || f.UpdatedAt != t0 || f.LeadSession != "sess-1" {
		t.Fatalf("unexpected header: %+v", f)
	}
	if len(f.Steps) != 3 {
		t.Fatalf("steps = %d", len(f.Steps))
	}
	for _, s := range f.Steps {
		if s.Status != "pending" {
			t.Fatalf("step %s status = %q", s.Key, s.Status)
		}
	}
	if len(f.History) != 1 {
		t.Fatalf("history = %+v", f.History)
	}
	h := f.History[0]
	if h.By != "vedenie" || h.At != t0 || h.Change != "kroky: Ujasnenie → Plán → Realizácia" {
		t.Fatalf("history entry = %+v", h)
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"sessions":["sess-1"]`, `"tasks":[]`, `"rulings":[]`, `"warnings":[]`, `"lead_session"`, `"created_at"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("json lacks %s: %s", want, b)
		}
	}
	if strings.Contains(string(b), `"outcome"`) || strings.Contains(string(b), `"ended_at"`) {
		t.Errorf("empty optional fields should be omitted: %s", b)
	}
}

func TestSetSteps_KeepsProgressOfRemainingSteps(t *testing.T) {
	f := newFlow()
	f.StartStep(Clarify, "", t1)
	f.StartStep(Plan, "", t2)
	f.SetSteps([]StepKey{Plan, Implement, Finish}, "no clarify needed", "používateľ", t2)

	if len(f.Steps) != 3 {
		t.Fatalf("steps = %+v", f.Steps)
	}
	p := stepOf(f, Plan)
	if p.Status != "running" || p.StartedAt != t2 {
		t.Errorf("plan lost progress: %+v", p)
	}
	if s := stepOf(f, Finish); s.Status != "pending" {
		t.Errorf("new step should be pending: %+v", s)
	}
	if stepOf(f, Clarify).Key != "" {
		t.Errorf("clarify should be gone")
	}
	h := f.History[len(f.History)-1]
	if h.By != "používateľ" || h.Reason != "no clarify needed" || h.Change != "kroky: Plán → Realizácia → Zlúčenie" {
		t.Errorf("history = %+v", h)
	}
}

func TestStartStep_ClosesEarlierAndSkipsPending(t *testing.T) {
	f := newFlow()
	f.StartStep(Clarify, "", t1)
	f.StartStep(Plan, "", t2)
	if s := stepOf(f, Clarify); s.Status != "done" || s.EndedAt != t2 {
		t.Errorf("clarify = %+v", s)
	}
	if s := stepOf(f, Plan); s.Status != "running" || s.StartedAt != t2 {
		t.Errorf("plan = %+v", s)
	}
	if f.Current() == nil || f.Current().Key != Plan {
		t.Errorf("current = %+v", f.Current())
	}
	if f.UpdatedAt != t2 {
		t.Errorf("updated_at = %q", f.UpdatedAt)
	}

	g := newFlow()
	g.StartStep(Implement, "", t1)
	if stepOf(g, Clarify).Status != "skipped" || stepOf(g, Plan).Status != "skipped" {
		t.Errorf("earlier pending steps should be skipped: %+v", g.Steps)
	}
	if stepOf(g, Implement).Status != "running" {
		t.Errorf("implement should run: %+v", g.Steps)
	}
}

func TestStartStep_RunningStepIsNoOp(t *testing.T) {
	f := newFlow()
	f.StartStep(Plan, "", t1)
	before := *f
	hist := len(f.History)
	f.StartStep(Plan, "again", t2)
	if len(f.History) != hist || f.UpdatedAt != before.UpdatedAt || stepOf(f, Plan).StartedAt != t1 {
		t.Errorf("starting a running step changed the flow: %+v", f)
	}
}

func TestStartStep_RestartBackwardsClosesLaterRunning(t *testing.T) {
	f := newFlow()
	f.StartStep(Implement, "", t1)
	f.StartStep(Plan, "", t2)
	if s := stepOf(f, Implement); s.Status != "done" || s.EndedAt != t2 {
		t.Errorf("implement = %+v", s)
	}
	// a done step starts again
	g := newFlow()
	g.StartStep(Plan, "", t1)
	g.StartStep(Implement, "", t1)
	g.StartStep(Plan, "", t2)
	if s := stepOf(g, Plan); s.Status != "running" || s.StartedAt != t2 || s.EndedAt != "" {
		t.Errorf("plan restarted = %+v", s)
	}
}

func TestStartStep_AppendsUnknownStepWithStratusHistory(t *testing.T) {
	f := newFlow()
	f.StartStep(Finish, "skill finishing-a-development-branch", t1)
	if len(f.Steps) != 4 || f.Steps[3].Key != Finish || f.Steps[3].Status != "running" {
		t.Fatalf("steps = %+v", f.Steps)
	}
	for _, k := range []StepKey{Clarify, Plan, Implement} {
		if stepOf(f, k).Status != "skipped" {
			t.Errorf("%s should be skipped", k)
		}
	}
	h := f.History[len(f.History)-1]
	if h.By != "stratus" || h.Reason != "skill finishing-a-development-branch" || h.At != t1 ||
		h.Change != "kroky: Ujasnenie → Plán → Realizácia → Zlúčenie" {
		t.Errorf("history = %+v", h)
	}
}

const planMD = "# Plan\n\n### Task 1: One\n\n**Náročnosť:** bežná\n\nx\n\n### Task 2: Two\n\n**Náročnosť:** bežná\n\ny\n"

func TestFlowApplyPlan_KeepsDoneTasks(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("/r/docs/superpowers/plans/p.md", "docs/superpowers/plans/p.md", planMD)
	if len(f.Tasks) != 2 || f.Tasks[0].Title != "One" || f.Tasks[0].Status != "pending" {
		t.Fatalf("tasks = %+v", f.Tasks)
	}
	if f.PlanPath != "/r/docs/superpowers/plans/p.md" || f.PlanRel != "docs/superpowers/plans/p.md" || f.PlanContent != planMD {
		t.Errorf("plan fields = %q %q", f.PlanPath, f.PlanRel)
	}
	f.Tasks[0].Status = "done"
	f.Tasks[0].Commits = "abc1234..def5678"
	f.ApplyPlan("/r/docs/superpowers/plans/p.md", "docs/superpowers/plans/p.md", planMD+"\n### Task 3: Three\n")
	if len(f.Tasks) != 3 {
		t.Fatalf("tasks = %+v", f.Tasks)
	}
	if f.Tasks[0].Status != "done" || f.Tasks[0].Commits != "abc1234..def5678" {
		t.Errorf("done task lost: %+v", f.Tasks[0])
	}
	if f.Tasks[2].Status != "pending" || f.Tasks[2].Title != "Three" {
		t.Errorf("new task = %+v", f.Tasks[2])
	}
}

func TestFlowApplyPlan_WarnsOnceWithoutTasks(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", "# no tasks here")
	f.ApplyPlan("p", "r", "# still none")
	want := []string{"Plán nemá úlohy v tvare „### Task N: …“."}
	if !reflect.DeepEqual(f.Warnings, want) {
		t.Errorf("warnings = %q", f.Warnings)
	}
	if len(f.Tasks) != 0 {
		t.Errorf("tasks = %+v", f.Tasks)
	}
}

func TestFlowApplyPlan_WarnsOnDuplicateTaskNumbers(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", planMD+"\n### Task 2: Two again\n")
	if len(f.Tasks) != 2 || f.Tasks[1].Title != "Two" {
		t.Fatalf("tasks = %+v", f.Tasks)
	}
	want := []string{"Plán má viac úloh s rovnakým číslom „### Task N“; platí prvá z nich."}
	if !reflect.DeepEqual(f.Warnings, want) {
		t.Fatalf("warnings = %q", f.Warnings)
	}
	f.ApplyPlan("p", "r", planMD)
	if len(f.Warnings) != 0 {
		t.Errorf("stale warning kept: %q", f.Warnings)
	}
}

func TestFlowApplyDesign_SetsFields(t *testing.T) {
	f := newFlow()
	f.ApplyDesign("/r/d.md", "docs/superpowers/specs/d.md", "# D")
	if f.DesignPath != "/r/d.md" || f.DesignRel != "docs/superpowers/specs/d.md" || f.DesignContent != "# D" {
		t.Errorf("design = %+v", f)
	}
}

func TestFlowApplyLedger_MarksTasksAndRulings(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", readFixture(t, "plan-7.1.0.md"))
	f.ApplyLedger("/r/.superpowers/sdd/x/progress.md", readFixture(t, "ledger-7.1.0.md"), 42)
	if f.DoneTasks() != 2 {
		t.Fatalf("done = %d, tasks = %+v", f.DoneTasks(), f.Tasks)
	}
	if f.Tasks[0].Status != "done" || f.Tasks[0].Commits != "a1b2c3d..e4f5a6b" {
		t.Errorf("task 1 = %+v", f.Tasks[0])
	}
	if f.Tasks[2].Status != "pending" {
		t.Errorf("task 3 = %+v", f.Tasks[2])
	}
	if len(f.Rulings) != 1 || !strings.Contains(f.Rulings[0], "Ruling:") {
		t.Errorf("rulings = %q", f.Rulings)
	}
	if f.LedgerPath != "/r/.superpowers/sdd/x/progress.md" || f.LedgerMTime != 42 || f.LedgerContent == "" {
		t.Errorf("ledger fields = %q %d", f.LedgerPath, f.LedgerMTime)
	}
	// The 7.1.0 plan fixture states no difficulty levels; nothing else is wrong.
	if !reflect.DeepEqual(f.Warnings, []string{warnNoDifficulty}) {
		t.Errorf("warnings = %q", f.Warnings)
	}
}

func TestFlowApplyLedger_AddsTaskAbovePlan(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", planMD)
	f.ApplyLedger("l", "# SDD ledger — plan: p\n\nTask 5: complete (commits aaaaaaa..bbbbbbb, review clean)\n", 1)
	if len(f.Tasks) != 3 || f.Tasks[2].Index != 5 || f.Tasks[2].Title != "Úloha 5" || f.Tasks[2].Status != "done" {
		t.Errorf("tasks = %+v", f.Tasks)
	}
}

func TestFlowApplyLedger_ForeignFirstLine(t *testing.T) {
	f := newFlow()
	md := "# Something else\n\nTask 1: complete (commits aaaaaaa..bbbbbbb, review clean)\n"
	f.ApplyLedger("l", md, 1)
	f.ApplyLedger("l", md, 2)
	want := []string{"Záznam SDD nemá prvý riadok „# SDD ledger — plan: …“."}
	if !reflect.DeepEqual(f.Warnings, want) {
		t.Errorf("warnings = %q", f.Warnings)
	}
}

func TestLedgerGone_FinishesImplement(t *testing.T) {
	f := newFlow()
	f.StartStep(Implement, "", t1)
	f.LedgerGone(t2)
	if s := stepOf(f, Implement); s.Status != "done" || s.EndedAt != t2 {
		t.Errorf("implement = %+v", s)
	}
	if f.UpdatedAt != t2 {
		t.Errorf("updated_at = %q", f.UpdatedAt)
	}
}

func TestEnd_IsIdempotent(t *testing.T) {
	f := newFlow()
	f.StartStep(Plan, "", t1)
	f.End("done", "merged", t2)
	if f.Status != "done" || f.Outcome != "merged" || f.EndedAt != t2 {
		t.Fatalf("flow = %+v", f)
	}
	if stepOf(f, Plan).Status != "done" || stepOf(f, Clarify).Status != "skipped" || stepOf(f, Implement).Status != "skipped" {
		t.Errorf("steps = %+v", f.Steps)
	}
	f.End("abandoned", "discarded", "later")
	if f.Status != "done" || f.Outcome != "merged" || f.EndedAt != t2 {
		t.Errorf("second End changed the flow: %+v", f)
	}
}

func TestEnd_AbandonedLeavesRunningStep(t *testing.T) {
	f := newFlow()
	f.StartStep(Plan, "", t1)
	f.End("abandoned", "closed", t2)
	if s := stepOf(f, Plan); s.Status != "running" {
		t.Errorf("plan = %+v", s)
	}
	if stepOf(f, Implement).Status != "skipped" {
		t.Errorf("pending should be skipped")
	}
	if f.Status != "abandoned" || f.Outcome != "closed" {
		t.Errorf("flow = %+v", f)
	}
}

func TestFlowApplyPlan_ClearsNoTasksWarning(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", "# half written")
	if len(f.Warnings) != 1 {
		t.Fatalf("warnings = %q", f.Warnings)
	}
	f.ApplyPlan("p", "r", planMD)
	if len(f.Warnings) != 0 {
		t.Errorf("stale warning kept: %q", f.Warnings)
	}
	b, _ := json.Marshal(f)
	if !strings.Contains(string(b), `"warnings":[]`) {
		t.Errorf("warnings should marshal as []: %s", b)
	}
}

func TestFlowApplyLedger_ClearsForeignHeaderWarning(t *testing.T) {
	f := newFlow()
	f.ApplyLedger("l", "# Something else\n", 1)
	if len(f.Warnings) != 1 {
		t.Fatalf("warnings = %q", f.Warnings)
	}
	f.ApplyLedger("l", "# SDD ledger — plan: p\n\nTask 1: complete (commits aaaaaaa..bbbbbbb, review clean)\n", 2)
	if len(f.Warnings) != 0 {
		t.Errorf("stale warning kept: %q", f.Warnings)
	}
	b, _ := json.Marshal(f)
	if !strings.Contains(string(b), `"warnings":[]`) {
		t.Errorf("warnings should marshal as []: %s", b)
	}
}

func TestFlowApplyPlan_KeepsLedgerOnlyDoneTasks(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", planMD)
	f.ApplyLedger("l", "# SDD ledger — plan: p\n\nTask 5: complete (commits aaaaaaa..bbbbbbb, review clean)\n", 1)
	f.ApplyPlan("p", "r", planMD)
	if len(f.Tasks) != 3 || f.Tasks[2].Index != 5 || f.Tasks[2].Status != "done" || f.Tasks[2].Commits != "aaaaaaa..bbbbbbb" {
		t.Errorf("ledger-only task dropped: %+v", f.Tasks)
	}
	// a plan that now has the task takes its title
	f.ApplyPlan("p", "r", planMD+"\n### Task 5: Five\n")
	if len(f.Tasks) != 3 || f.Tasks[2].Title != "Five" || f.Tasks[2].Status != "done" {
		t.Errorf("tasks = %+v", f.Tasks)
	}
}

func TestFlowApplyPlan_DefaultDifficultyWarns(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", readFixture(t, "plan-difficulty.md"))
	want := []struct {
		d  Difficulty
		by string
	}{{Simple, "plan"}, {Hard, "plan"}, {Normal, "default"}}
	if len(f.Tasks) != len(want) {
		t.Fatalf("tasks = %+v", f.Tasks)
	}
	for i, w := range want {
		if f.Tasks[i].Difficulty != w.d || f.Tasks[i].DifficultyBy != w.by {
			t.Errorf("task %d = %q by %q; want %q by %q", i+1, f.Tasks[i].Difficulty, f.Tasks[i].DifficultyBy, w.d, w.by)
		}
	}
	if f.Tasks[1].DifficultyReason != "migrácia dát" {
		t.Errorf("reason = %q", f.Tasks[1].DifficultyReason)
	}
	if !hasWarning(f, warnNoDifficulty) {
		t.Errorf("warnings = %v; want %q", f.Warnings, warnNoDifficulty)
	}

	full := strings.Replace(readFixture(t, "plan-difficulty.md"),
		"### Task 3: Update the docs\n", "### Task 3: Update the docs\n\n**Náročnosť:** bežná — text only\n", 1)
	f.ApplyPlan("p", "r", full)
	if hasWarning(f, warnNoDifficulty) {
		t.Errorf("warnings = %v; want %q cleared", f.Warnings, warnNoDifficulty)
	}
	if f.Tasks[2].Difficulty != Normal || f.Tasks[2].DifficultyBy != "plan" {
		t.Errorf("task 3 = %+v", f.Tasks[2])
	}
}

func TestFlowApplyPlan_OverrideWins(t *testing.T) {
	f := newFlow()
	f.DifficultyOverrides = map[int]Difficulty{3: Hard}
	plan := readFixture(t, "plan-difficulty.md")
	for range 2 {
		f.ApplyPlan("p", "r", plan)
		if got := f.Tasks[2]; got.Difficulty != Hard || got.DifficultyBy != "používateľ" {
			t.Errorf("task 3 = %+v; want hard by používateľ", got)
		}
		if got := f.Tasks[0]; got.Difficulty != Simple || got.DifficultyBy != "plan" {
			t.Errorf("task 1 = %+v; want simple by plan", got)
		}
	}
	if hasWarning(f, warnNoDifficulty) {
		t.Errorf("warnings = %v; an overridden task is no longer missing a level", f.Warnings)
	}
	if f.DifficultyOverrides[3] != Hard {
		t.Errorf("overrides = %v", f.DifficultyOverrides)
	}
}

func hasWarning(f *Flow, w string) bool {
	for _, x := range f.Warnings {
		if x == w {
			return true
		}
	}
	return false
}

func planFlow(t *testing.T) *Flow {
	t.Helper()
	f := newFlow()
	f.ApplyPlan("/r/p.md", "docs/superpowers/plans/p.md", planMD)
	return f
}

func TestFlowApprove_RecordsPlanHash(t *testing.T) {
	f := planFlow(t)
	f.warn(warnStaleApproval)
	f.warn(warnNoApproval)
	if err := f.Approve("vyzerá dobre", t1); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(planMD))
	want := Approval{At: t1, By: "používateľ", Summary: "vyzerá dobre", PlanRel: "docs/superpowers/plans/p.md",
		PlanSHA: hex.EncodeToString(sum[:]), Tasks: 2}
	if f.Approval == nil || *f.Approval != want {
		t.Fatalf("approval = %+v; want %+v", f.Approval, want)
	}
	last := f.History[len(f.History)-1]
	if last != (HistoryEntry{At: t1, By: "používateľ", Change: "plán schválený", Reason: "vyzerá dobre"}) {
		t.Errorf("history = %+v", last)
	}
	if hasWarning(f, warnStaleApproval) || hasWarning(f, warnNoApproval) {
		t.Errorf("warnings = %v", f.Warnings)
	}
	if f.UpdatedAt != t1 {
		t.Errorf("updated_at = %q", f.UpdatedAt)
	}
	b, err := json.Marshal(f.Approval)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"at"`, `"by"`, `"summary"`, `"plan_rel"`, `"plan_sha"`, `"tasks"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("json lacks %s: %s", key, b)
		}
	}
	if strings.Contains(string(b), `"stale"`) {
		t.Errorf("stale should be omitted: %s", b)
	}
}

func TestFlowApprove_NoPlanInvalid(t *testing.T) {
	f := newFlow()
	if err := f.Approve("x", t1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no plan err = %v", err)
	}
	f.ApplyPlan("/r/p.md", "p.md", "# no tasks here")
	if err := f.Approve("x", t1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no tasks err = %v", err)
	}
	if f.Approval != nil {
		t.Fatalf("approval = %+v", f.Approval)
	}
}

func TestFlowApprove_TwiceConflicts(t *testing.T) {
	f := planFlow(t)
	if err := f.Approve("x", t1); err != nil {
		t.Fatal(err)
	}
	if err := f.Approve("y", t2); !errors.Is(err, ErrConflict) {
		t.Fatalf("second approve err = %v", err)
	}
	if f.Approval.Summary != "x" || f.Approval.At != t1 {
		t.Errorf("approval changed: %+v", f.Approval)
	}
}

func TestFlowSetDifficulty_AfterApprovalConflicts(t *testing.T) {
	f := planFlow(t)
	if err := f.Approve("x", t1); err != nil {
		t.Fatal(err)
	}
	if err := f.SetDifficulty(1, Hard, t2); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if len(f.DifficultyOverrides) != 0 {
		t.Errorf("overrides = %v", f.DifficultyOverrides)
	}
}

func TestFlowSetDifficulty_UnknownTaskInvalid(t *testing.T) {
	f := planFlow(t)
	if err := f.SetDifficulty(9, Hard, t1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	if len(f.DifficultyOverrides) != 0 {
		t.Errorf("overrides = %v", f.DifficultyOverrides)
	}
}

func TestFlowSetDifficulty_RecordsOverride(t *testing.T) {
	f := newFlow()
	f.ApplyPlan("p", "r", readFixture(t, "plan-difficulty.md"))
	if !hasWarning(f, warnNoDifficulty) {
		t.Fatalf("warnings = %v", f.Warnings)
	}
	if err := f.SetDifficulty(3, Hard, t1); err != nil {
		t.Fatal(err)
	}
	if got := f.Tasks[2]; got.Difficulty != Hard || got.DifficultyBy != "používateľ" {
		t.Errorf("task 3 = %+v", got)
	}
	if f.DifficultyOverrides[3] != Hard {
		t.Errorf("overrides = %v", f.DifficultyOverrides)
	}
	last := f.History[len(f.History)-1]
	want := HistoryEntry{At: t1, By: "používateľ", Change: "stupeň úlohy 3: " + Normal.Label() + " → " + Hard.Label()}
	if last != want {
		t.Errorf("history = %+v; want %+v", last, want)
	}
	if hasWarning(f, warnNoDifficulty) {
		t.Errorf("warnings = %v; the overridden task is no longer default", f.Warnings)
	}
	if f.UpdatedAt != t1 {
		t.Errorf("updated_at = %q", f.UpdatedAt)
	}
	// The override survives a re-read of the plan.
	f.ApplyPlan("p", "r", readFixture(t, "plan-difficulty.md"))
	if got := f.Tasks[2]; got.Difficulty != Hard || got.DifficultyBy != "používateľ" {
		t.Errorf("task 3 after re-read = %+v", got)
	}
}

func TestFlowApplyPlan_ChangedAfterApprovalMarksStale(t *testing.T) {
	f := planFlow(t)
	if err := f.Approve("x", t1); err != nil {
		t.Fatal(err)
	}
	f.ApplyPlan("/r/p.md", "docs/superpowers/plans/p.md", planMD+"\n### Task 3: Three\n\n**Náročnosť:** bežná\n")
	if f.Approval == nil || !f.Approval.Stale || !hasWarning(f, warnStaleApproval) {
		t.Fatalf("approval = %+v warnings = %v", f.Approval, f.Warnings)
	}
	if err := f.SetDifficulty(1, Hard, t2); err != nil {
		t.Fatalf("SetDifficulty on stale approval: %v", err)
	}
	if err := f.Approve("znova", t2); err != nil {
		t.Fatalf("Approve again: %v", err)
	}
	if f.Approval.Stale || f.Approval.Tasks != 3 || f.Approval.Summary != "znova" {
		t.Errorf("approval = %+v", f.Approval)
	}
	if hasWarning(f, warnStaleApproval) {
		t.Errorf("warnings = %v", f.Warnings)
	}
}

func TestFlowApplyPlan_SameContentKeepsApproval(t *testing.T) {
	f := planFlow(t)
	if err := f.Approve("x", t1); err != nil {
		t.Fatal(err)
	}
	f.ApplyPlan("/r/p.md", "docs/superpowers/plans/p.md", planMD)
	if f.Approval == nil || f.Approval.Stale || hasWarning(f, warnStaleApproval) {
		t.Fatalf("approval = %+v warnings = %v", f.Approval, f.Warnings)
	}
}

func TestFlowRecordRaise_AppendsHistory(t *testing.T) {
	f := newFlow()
	before := len(f.History)
	f.RecordRaise("Zvýšený stupeň pre Implementácia: jednoduchá → bežná", "BLOCKED twice", t1)
	if len(f.History) != before+1 {
		t.Fatalf("history = %+v", f.History)
	}
	h := f.History[before]
	if h.By != "vedenie" || h.At != t1 || h.Change != "Zvýšený stupeň pre Implementácia: jednoduchá → bežná" || h.Reason != "BLOCKED twice" {
		t.Errorf("entry = %+v", h)
	}
	if f.UpdatedAt != t1 {
		t.Errorf("UpdatedAt = %q", f.UpdatedAt)
	}
}

// TestFlow_IgnoresReleaseGrantsOfAnOlderVersion: a flow stored while rule 3 existed loads,
// and its grants are not sent on.
func TestFlow_IgnoresReleaseGrantsOfAnOlderVersion(t *testing.T) {
	var f Flow
	stored := `{"id":"flow-1","title":"A","status":"running","release_grants":{"push":{"at":"2026-12-18T10:00:00Z","by":"používateľ"}}}`
	if err := json.Unmarshal([]byte(stored), &f); err != nil {
		t.Fatalf("unmarshal a flow with release_grants: %v", err)
	}
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "release_grants") {
		t.Errorf("flow %s still carries release_grants", raw)
	}
}

// remindFlow is a flow with a ledger and the given task statuses ("done" or "pending").
func remindFlow(statuses ...string) *Flow {
	f := newFlow()
	f.LedgerPath = "/p/.superpowers/sdd/x/progress.md"
	for i, s := range statuses {
		f.Tasks = append(f.Tasks, Task{Index: i + 1, Title: "T", Status: s})
	}
	return f
}

func TestRemind_ThreeInARowWithoutProgress(t *testing.T) {
	f := remindFlow("done", "pending", "pending")
	for n := 1; n <= 3; n++ {
		if _, ok := f.Remind("Vedeniu", t1); !ok {
			t.Fatalf("reminder %d: ok = false, want true", n)
		}
	}
	if reason, ok := f.Remind("Vedeniu", t1); ok || reason != "" {
		t.Fatalf("4th reminder = %q %v, want none", reason, ok)
	}
	if f.Reminders.Count != 3 {
		t.Errorf("count = %d, want 3", f.Reminders.Count)
	}
	if h := f.History[len(f.History)-1]; h.Change != "Pripomienka Vedeniu (3/3)" || h.By != "stratus" {
		t.Errorf("last history = %+v", h)
	}
}

func TestRemind_ProgressResetsTheCount(t *testing.T) {
	f := remindFlow("done", "pending", "pending", "pending")
	f.Remind("Vedeniu", t1)
	f.Remind("Vedeniu", t1)
	f.Tasks[1].Status = "done"
	if _, ok := f.Remind("Vedeniu", t2); !ok {
		t.Fatal("reminder after progress: ok = false")
	}
	if f.Reminders.Count != 1 || f.Reminders.Done != 2 {
		t.Errorf("reminders = %+v, want count 1 and done 2", f.Reminders)
	}
	if h := f.History[len(f.History)-1]; h.Change != "Pripomienka Vedeniu (1/3)" {
		t.Errorf("last history = %+v", h)
	}
}

func TestRemind_OffOrNoLedgerOrAllDoneSendsNothing(t *testing.T) {
	off := remindFlow("done", "pending")
	off.Reminders = &Reminders{Off: true}
	noLedger := remindFlow("done", "pending")
	noLedger.LedgerPath = ""
	allDone := remindFlow("done", "done")
	for name, f := range map[string]*Flow{"off": off, "no ledger": noLedger, "all done": allDone} {
		before := len(f.History)
		if reason, ok := f.Remind("Vedeniu", t1); ok || reason != "" {
			t.Errorf("%s: Remind = %q %v, want none", name, reason, ok)
		}
		if len(f.History) != before {
			t.Errorf("%s: history grew: %+v", name, f.History)
		}
	}
	if off.Reminders.Count != 0 {
		t.Errorf("off: count = %d, want 0", off.Reminders.Count)
	}
}

func TestRemind_NamesOpenTasksAndTheWayOut(t *testing.T) {
	f := remindFlow("done", "done", "pending", "pending")
	reason, ok := f.Remind("Koordinátorovi", t1)
	want := "Realizácia ešte nie je hotová: chýbajú úlohy 3, 4. Pokračuj podľa záznamu SDD. " +
		"Otvorené body rozhodni sám a rozhodnutie zapíš do záznamu; cez AskUserQuestion sa pýtaj len pred nevratným krokom, zlúčením, pushom alebo nasadením. " +
		"Ak ťa používateľ požiadal prestať, skonči bez ďalšej práce."
	if !ok || reason != want {
		t.Errorf("Remind = %q %v, want %q", reason, ok, want)
	}
	if h := f.History[len(f.History)-1]; h.Change != "Pripomienka Koordinátorovi (1/3)" {
		t.Errorf("last history = %+v", h)
	}
}

func TestVerifyDue_OnlyWhenAllTasksAreDone(t *testing.T) {
	noLedger := remindFlow("done", "done")
	noLedger.LedgerPath = ""
	noTasks := remindFlow()
	failedTwice := remindFlow("done")
	failedTwice.Verify = &Verify{Status: "failed", Failures: 2}
	failedThrice := remindFlow("done")
	failedThrice.Verify = &Verify{Status: "failed", Failures: MaxVerifyFailures}
	passed := remindFlow("done")
	passed.Verify = &Verify{Status: "passed"}
	for name, c := range map[string]struct {
		f    *Flow
		want bool
	}{
		"all done, never run": {remindFlow("done", "done"), true},
		"a task open":         {remindFlow("done", "pending"), false},
		"no ledger":           {noLedger, false},
		"no tasks":            {noTasks, false},
		"failed twice":        {failedTwice, true},
		"failed three times":  {failedThrice, false},
		"passed already":      {passed, false},
	} {
		if got := c.f.VerifyDue(); got != c.want {
			t.Errorf("%s: VerifyDue = %v, want %v", name, got, c.want)
		}
	}
}

func TestRecordVerify_KeepsTheTailAndCounts(t *testing.T) {
	f := remindFlow("done")
	f.RecordVerify(false, "first", t1)
	f.RecordVerify(false, strings.Repeat("x", 3000)+"END", t2)
	if f.Verify.Status != "failed" || f.Verify.Failures != 2 || f.Verify.At != t2 {
		t.Errorf("verify = %+v, want failed twice at %s", f.Verify, t2)
	}
	if n := len([]rune(f.Verify.Tail)); n != MaxVerifyTail || !strings.HasSuffix(f.Verify.Tail, "END") {
		t.Errorf("tail has %d characters, ends %q; want %d characters, the end kept", n, f.Verify.Tail[len(f.Verify.Tail)-3:], MaxVerifyTail)
	}
	if h := f.History[len(f.History)-1]; h.Change != "Overenie zlyhalo (2/3)." || h.By != "stratus" {
		t.Errorf("last history = %+v", h)
	}
	f.RecordVerify(true, "ignored", t2)
	if f.Verify.Status != "passed" || f.Verify.Failures != 0 || f.Verify.Tail != "" {
		t.Errorf("verify after a pass = %+v, want passed with no failures and no tail", f.Verify)
	}
	if h := f.History[len(f.History)-1]; h.Change != "Overenie prešlo." {
		t.Errorf("last history = %+v", h)
	}
}
