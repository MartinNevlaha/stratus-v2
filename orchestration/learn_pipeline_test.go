package orchestration

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
)

type recordingEventStore struct {
	mu     sync.Mutex
	events []db.SaveEventInput
}

func (r *recordingEventStore) SaveEvent(in db.SaveEventInput) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, in)
	return int64(len(r.events)), nil
}

func (r *recordingEventStore) snapshot() []db.SaveEventInput {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]db.SaveEventInput, len(r.events))
	copy(out, r.events)
	return out
}

// TestRunLearnPipeline_RunsAutodocOnly requires that the pipeline runs the wiki autodoc
// step and nothing else: the summary event names that one step and carries no
// artifact references.
func TestRunLearnPipeline_RunsAutodocOnly(t *testing.T) {
	store := &recordingEventStore{}
	wiki := &stubAutodocStore{}
	state := &WorkflowState{ID: "spec-wf-1", Type: WorkflowSpec, Phase: PhaseLearn}

	RunLearnPipeline(context.Background(), LearnPipelineDeps{
		State:      state,
		WikiStore:  wiki,
		EventStore: store,
		Timeout:    5 * time.Second,
	})

	if !wiki.called {
		t.Error("the autodoc step did not write the wiki page")
	}
	events := store.snapshot()
	if len(events) != 1 {
		t.Fatalf("expected 1 summary event, got %d", len(events))
	}
	ev := events[0]
	if ev.Type != "learn_pipeline" {
		t.Errorf("Type: got %q want learn_pipeline", ev.Type)
	}
	if ev.Text != "autodoc: ok" {
		t.Errorf("Text: got %q want only the autodoc step", ev.Text)
	}
	if got, _ := ev.Refs["workflow_id"].(string); got != "spec-wf-1" {
		t.Errorf("Refs.workflow_id: got %v want spec-wf-1", ev.Refs["workflow_id"])
	}
	for _, key := range []string{"artifact_id", "problem_class", "repo_type"} {
		if _, ok := ev.Refs[key]; ok {
			t.Errorf("Refs carries %q, which only the removed artifact step set", key)
		}
	}
}

// TestRunLearnPipeline_AutodocFailed_RecordsFailure requires that a failing autodoc step
// shows in the summary event with its error.
func TestRunLearnPipeline_AutodocFailed_RecordsFailure(t *testing.T) {
	store := &recordingEventStore{}
	state := &WorkflowState{ID: "bug-wf-3", Type: WorkflowBug, Phase: PhaseLearn}

	RunLearnPipeline(context.Background(), LearnPipelineDeps{
		State:      state,
		WikiStore:  &stubAutodocStore{returnErr: errors.New("db unavailable")},
		EventStore: store,
		Timeout:    5 * time.Second,
	})

	events := store.snapshot()
	if len(events) != 1 {
		t.Fatalf("expected 1 summary event, got %d", len(events))
	}
	if !strings.Contains(events[0].Text, "autodoc: failed") || !strings.Contains(events[0].Text, "db unavailable") {
		t.Errorf("Text should record the failed autodoc with its error: %q", events[0].Text)
	}
}

func TestRunLearnPipeline_NoEventStore_NoCrash(t *testing.T) {
	state := &WorkflowState{ID: "wf-4", Type: WorkflowSpec, Phase: PhaseLearn}

	// Should not panic and should not require an event store.
	RunLearnPipeline(context.Background(), LearnPipelineDeps{
		State:   state,
		Timeout: 5 * time.Second,
	})
}

func TestRunLearnPipeline_DefaultTimeoutApplied(t *testing.T) {
	// Sanity: zero timeout falls back to a positive default rather than
	// cancelling immediately.
	store := &recordingEventStore{}
	state := &WorkflowState{ID: "wf-5", Type: WorkflowSpec, Phase: PhaseLearn}

	RunLearnPipeline(context.Background(), LearnPipelineDeps{
		State:      state,
		EventStore: store,
		// Timeout: 0 → default.
	})

	events := store.snapshot()
	if len(events) != 1 {
		t.Fatalf("expected 1 summary event, got %d", len(events))
	}
}
