package orchestration

import (
	"strings"
	"testing"
)

func TestSkipTask_MarksSkippedAndDoesNotBlockVerify(t *testing.T) {
	coord := newBugCoord(t)
	const id = "spec-skip"
	_, _ = coord.Start(id, WorkflowSpec, ComplexitySimple, "Skip")
	_, _ = coord.SetTasks(id, []string{"a", "b"})
	_, _ = coord.StartTask(id, 0)
	_, _ = coord.CompleteTask(id, 0)

	st, err := coord.SkipTask(id, 1)
	if err != nil {
		t.Fatalf("SkipTask: %v", err)
	}
	if st.Tasks[1].Status != "skipped" || st.Tasks[1].CompletedAt == "" {
		t.Fatalf("task = %+v", st.Tasks[1])
	}
	if warns := validatePhaseReadiness(st, PhaseVerify); containsWarning(warns, "task 2") {
		t.Errorf("skipped task still reported incomplete: %v", warns)
	}
}

func TestSkipTask_RejectsFinishedAndOutOfRange(t *testing.T) {
	coord := newBugCoord(t)
	const id = "spec-skip2"
	_, _ = coord.Start(id, WorkflowSpec, ComplexitySimple, "Skip")
	_, _ = coord.SetTasks(id, []string{"a"})
	_, _ = coord.StartTask(id, 0)
	_, _ = coord.CompleteTask(id, 0)
	if _, err := coord.SkipTask(id, 0); err == nil {
		t.Error("skipping a done task must fail")
	}
	if _, err := coord.SkipTask(id, 5); err == nil {
		t.Error("out of range must fail")
	}
}

func containsWarning(warns []string, sub string) bool {
	for _, w := range warns {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

func TestSetRunSummary_Persists(t *testing.T) {
	coord := newBugCoord(t)
	const id = "spec-sum"
	_, _ = coord.Start(id, WorkflowSpec, ComplexitySimple, "Sum")
	if _, err := coord.SetRunSummary(id, "## done"); err != nil {
		t.Fatalf("SetRunSummary: %v", err)
	}
	st, _ := coord.Get(id)
	if st.RunSummary != "## done" {
		t.Errorf("RunSummary = %q", st.RunSummary)
	}
}

// Workflows of the removed e2e type stay in the database: they can still be
// listed, aborted and deleted, but no phase transition is allowed any more.
func TestCoordinator_AbortsStoredE2EWorkflow(t *testing.T) {
	coord := newBugCoord(t)
	const id = "e2e-stored"
	stored := &WorkflowState{
		ID: id, Type: WorkflowType("e2e"), Phase: Phase("generate"), Complexity: ComplexitySimple,
		Delegated: map[string][]string{}, Tasks: []Task{}, Title: "Stored",
		CreatedAt: "2026-01-01T00:00:00Z",
	}
	if err := coord.save(stored); err != nil {
		t.Fatalf("save: %v", err)
	}

	if _, err := coord.Transition(id, Phase("heal")); err == nil {
		t.Error("Transition of a stored e2e workflow must be refused")
	}
	aborted, err := coord.Abort(id)
	if err != nil {
		t.Fatalf("Abort: %v", err)
	}
	if !aborted.Aborted {
		t.Errorf("Aborted = false, want true")
	}
	if err := coord.Delete(id); err != nil {
		t.Errorf("Delete: %v", err)
	}
}
