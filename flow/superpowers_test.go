package flow

import (
	"os"
	"reflect"
	"testing"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(b)
}

func TestClassifyPath_KindsAndRelative(t *testing.T) {
	cases := []struct {
		in   string
		kind PathKind
		rel  string
	}{
		{"/home/u/p/docs/superpowers/specs/2026-12-17-x-design.md", PathDesign, "docs/superpowers/specs/2026-12-17-x-design.md"},
		{"/home/u/p/.worktrees/feat/docs/superpowers/plans/p.md", PathPlan, "docs/superpowers/plans/p.md"},
		{"/home/u/p/.superpowers/sdd/p/progress.md", PathLedger, ".superpowers/sdd/p/progress.md"},
		{"docs/superpowers/plans/p.md", PathPlan, "docs/superpowers/plans/p.md"},
		{`C:\u\p\docs\superpowers\specs\s.md`, PathDesign, "docs/superpowers/specs/s.md"},
		{`C:\u\p\.superpowers\sdd\p\progress.md`, PathLedger, ".superpowers/sdd/p/progress.md"},
		{"/home/u/p/.superpowers/sdd/p/task-1-brief.md", PathNone, ""},
		{"/home/u/p/docs/plans/x.md", PathNone, ""},
		{"/home/u/p/docs/superpowers/specs/notes.txt", PathNone, ""},
		{"/home/u/p/docs/superpowers/specs/sub/x.md", PathNone, ""},
		{"", PathNone, ""},
	}
	for _, c := range cases {
		kind, rel := ClassifyPath(c.in)
		if kind != c.kind || rel != c.rel {
			t.Errorf("ClassifyPath(%q) = %v, %q; want %v, %q", c.in, kind, rel, c.kind, c.rel)
		}
	}
}

func TestParsePlanTasks_Fixture710(t *testing.T) {
	got, dups := ParsePlanTasks(readFixture(t, "plan-7.1.0.md"))
	want := []PlanTask{
		{Index: 1, Title: "Add the parser"},
		{Index: 2, Title: "Wire the parser into the server"},
		{Index: 3, Title: "Document the feature"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePlanTasks = %+v; want %+v", got, want)
	}
	if len(dups) != 0 {
		t.Errorf("duplicates = %v; want none", dups)
	}
}

func TestParsePlanTasks_NoHeadings(t *testing.T) {
	got, _ := ParsePlanTasks("# Plan\n\nDo things.")
	if len(got) != 0 {
		t.Errorf("want empty, got %+v", got)
	}
}

func TestParsePlanTasks_DuplicateIndices(t *testing.T) {
	md := "### Task 1: One\n\n### Task 2: Two\n\n### Task 2: Two again\n\n### Task 3: Three\n\n### Task 1: One again\n"
	got, dups := ParsePlanTasks(md)
	want := []PlanTask{{Index: 1, Title: "One"}, {Index: 2, Title: "Two"}, {Index: 3, Title: "Three"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePlanTasks = %+v; want %+v", got, want)
	}
	if !reflect.DeepEqual(dups, []int{2, 1}) {
		t.Errorf("duplicates = %v; want [2 1]", dups)
	}
}

func TestParsePlanTasks_SkipsFencedCode(t *testing.T) {
	md := "### Task 1: Real\n\n" +
		"```markdown\n### Task 9: In backticks\n```\n\n" +
		"~~~\n### Task 8: In tildes\n~~~\n\n" +
		"````markdown\n```go\n### Task 7: In a longer fence\n```\n### Task 6: Still inside\n````\n\n" +
		"  ```\n### Task 5: In an indented fence\n  ```\n\n" +
		"### Task 2: Also real\n"
	got, dups := ParsePlanTasks(md)
	want := []PlanTask{{Index: 1, Title: "Real"}, {Index: 2, Title: "Also real"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePlanTasks = %+v; want %+v", got, want)
	}
	if len(dups) != 0 {
		t.Errorf("duplicates = %v; want none", dups)
	}
}

func TestParseLedger_Fixtures(t *testing.T) {
	for _, name := range []string{"ledger-7.0.2.md", "ledger-7.1.0.md"} {
		l := ParseLedger(readFixture(t, name))
		if !l.Valid {
			t.Errorf("%s: want Valid", name)
		}
		if l.PlanPath != "docs/superpowers/plans/2026-12-17-example.md" {
			t.Errorf("%s: PlanPath = %q", name, l.PlanPath)
		}
		want := map[int]string{1: "a1b2c3d..e4f5a6b", 2: "1234abc..9f8e7d6"}
		if !reflect.DeepEqual(l.Done, want) {
			t.Errorf("%s: Done = %v; want %v", name, l.Done, want)
		}
		if len(l.Rulings) != 1 || l.Rulings[0] == "" {
			t.Errorf("%s: Rulings = %q", name, l.Rulings)
		}
	}
	l := ParseLedger(readFixture(t, "ledger-7.1.0.md"))
	if l.Rulings[0] != "Task 2: Ruling: keep the existing error type, do not introduce a new one" {
		t.Errorf("Rulings[0] = %q", l.Rulings[0])
	}
}

func TestParseLedger_ForeignFirstLine(t *testing.T) {
	l := ParseLedger("# Notes\nTask 1: complete (commits a1b2c3d..e4f5a6b, review clean)")
	if l.Valid {
		t.Error("foreign first line must not be Valid")
	}
	if l.Done[1] != "a1b2c3d..e4f5a6b" {
		t.Errorf("Done = %v", l.Done)
	}
}

func TestParseLedger_CRLFAndBareComplete(t *testing.T) {
	l := ParseLedger("# SDD ledger - plan: docs/superpowers/plans/p.md\r\nTask 1: complete\r\nTask 2: complete (commits abcd123..ef45678, review clean)\r\n")
	if !l.Valid || l.PlanPath != "docs/superpowers/plans/p.md" {
		t.Errorf("Valid=%v PlanPath=%q", l.Valid, l.PlanPath)
	}
	if v, ok := l.Done[1]; !ok || v != "" {
		t.Errorf("Done[1] = %q, %v; want empty, present", v, ok)
	}
	if l.Done[2] != "abcd123..ef45678" {
		t.Errorf("Done[2] = %q", l.Done[2])
	}
}

func TestRefsIn_FindsSpecAndPlanPaths(t *testing.T) {
	got := RefsIn("execute /abs/docs/superpowers/plans/p.md per docs/superpowers/specs/s-design.md and again docs/superpowers/plans/p.md")
	want := []string{"docs/superpowers/plans/p.md", "docs/superpowers/specs/s-design.md"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RefsIn = %v; want %v", got, want)
	}
	if got := RefsIn("nothing here"); len(got) != 0 {
		t.Errorf("want empty, got %v", got)
	}
}

func TestFinishOutcome_Commands(t *testing.T) {
	cases := []struct{ cmd, want string }{
		{"gh pr create --title x", "pr"},
		{"cd /r && gh pr create --title x --body y", "pr"},
		{"git merge feature/x", "merged"},
		{"git -C /r merge feat", "merged"},
		{"cd /r && git merge --no-ff feat", "merged"},
		{"git merge --abort", ""},
		{"git merge --continue", ""},
		{"git merge --quit", ""},
		{"git branch -D feat", "discarded"},
		{"git branch -d feat", ""},
		{"git push -u origin feat", ""},
		{"git status", ""},
		{"echo git merge x", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := FinishOutcome(c.cmd); got != c.want {
			t.Errorf("FinishOutcome(%q) = %q; want %q", c.cmd, got, c.want)
		}
	}
}

func TestVerifiedSuperpowers_ExactVersions(t *testing.T) {
	if !reflect.DeepEqual(VerifiedSuperpowers, []string{"7.0.2", "7.1.0"}) {
		t.Errorf("VerifiedSuperpowers = %v", VerifiedSuperpowers)
	}
}

func TestParsePlanTasks_Difficulty(t *testing.T) {
	got, dups := ParsePlanTasks(readFixture(t, "plan-difficulty.md"))
	want := []PlanTask{
		{Index: 1, Title: "Rename the helper", Difficulty: Simple, DifficultyReason: "jeden súbor"},
		{Index: 2, Title: "Migrate the data", Difficulty: Hard, DifficultyReason: "migrácia dát"},
		{Index: 3, Title: "Update the docs"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePlanTasks = %+v; want %+v", got, want)
	}
	if len(dups) != 0 {
		t.Errorf("duplicates = %v; want none", dups)
	}
}

func TestParsePlanTasks_DifficultyScope(t *testing.T) {
	md := "**Náročnosť:** náročná — before any task\n\n" +
		"### Task 1: In a fence only\n\n" +
		"```markdown\n**Náročnosť:** náročná — inside a fence\n```\n\n" +
		"### Task 2: Unknown word\n\n**Difficulty:** huge — no such level\n\n" +
		"### Task 3: English\n\n**Difficulty:** Easy\n\n" +
		"### Task 3: Duplicate heading\n\n**Náročnosť:** náročná — belongs to the duplicate\n\n" +
		"### Task 4: Next task\n"
	got, _ := ParsePlanTasks(md)
	want := []PlanTask{
		{Index: 1, Title: "In a fence only"},
		{Index: 2, Title: "Unknown word"},
		{Index: 3, Title: "English", Difficulty: Simple},
		{Index: 4, Title: "Next task"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePlanTasks = %+v; want %+v", got, want)
	}
}
