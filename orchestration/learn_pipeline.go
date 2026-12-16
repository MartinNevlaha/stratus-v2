package orchestration

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
)

// LearnEventStore persists summary memory events emitted by the pipeline so
// that pipeline outcomes are observable in the workflow timeline. Optional —
// pipeline runs unchanged if nil.
type LearnEventStore interface {
	SaveEvent(in db.SaveEventInput) (int64, error)
}

type LearnPipelineDeps struct {
	State      *WorkflowState
	WikiStore  WikiAutodocStore
	Enricher   WikiEnricher
	EventStore LearnEventStore
	// Timeout caps the total pipeline duration. Zero falls back to 180s.
	Timeout time.Duration
}

type stepStatus struct {
	name   string
	state  string // ok | skipped | failed | disabled
	detail string
}

func (s stepStatus) String() string {
	if s.detail == "" {
		return fmt.Sprintf("%s: %s", s.name, s.state)
	}
	return fmt.Sprintf("%s: %s (%s)", s.name, s.state, s.detail)
}

func RunLearnPipeline(ctx context.Context, deps LearnPipelineDeps) {
	timeout := deps.Timeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	id := deps.State.ID
	start := time.Now()

	defer func() {
		if r := recover(); r != nil {
			log.Printf("warn: learn pipeline %s panicked: %v", id, r)
		}
	}()

	steps := make([]stepStatus, 0, 1)

	// Wiki autodoc
	if deps.WikiStore == nil {
		steps = append(steps, stepStatus{name: "autodoc", state: "disabled", detail: "wiki off"})
	} else {
		log.Printf("learn pipeline %s: generating wiki page", id)
		if err := AutodocWorkflow(ctx, deps.WikiStore, deps.Enricher, deps.State); err != nil {
			log.Printf("warn: learn pipeline %s: autodoc failed: %v", id, err)
			steps = append(steps, stepStatus{name: "autodoc", state: "failed", detail: err.Error()})
		} else {
			log.Printf("learn pipeline %s: wiki page generated", id)
			steps = append(steps, stepStatus{name: "autodoc", state: "ok"})
		}
	}

	durationMs := time.Since(start).Milliseconds()
	log.Printf("learn pipeline %s: complete (%dms)", id, durationMs)

	if deps.EventStore != nil {
		emitSummaryEvent(deps.EventStore, deps.State, steps, durationMs)
	}
}

func emitSummaryEvent(store LearnEventStore, state *WorkflowState, steps []stepStatus, durationMs int64) {
	parts := make([]string, 0, len(steps))
	for _, s := range steps {
		parts = append(parts, s.String())
	}

	refs := map[string]any{
		"workflow_id": state.ID,
		"duration_ms": durationMs,
	}

	tags := []string{"learn", "pipeline", string(state.Type)}

	_, err := store.SaveEvent(db.SaveEventInput{
		Actor:      "coordinator",
		Scope:      "workflow",
		Type:       "learn_pipeline",
		Title:      fmt.Sprintf("Learn pipeline: %s", state.ID),
		Text:       strings.Join(parts, " | "),
		Tags:       tags,
		Refs:       refs,
		Importance: 0.4,
	})
	if err != nil {
		log.Printf("warn: learn pipeline %s: summary event save failed: %v", state.ID, err)
	}
}
