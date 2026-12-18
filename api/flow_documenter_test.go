package api

import (
	"reflect"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
)

func TestFlowAsWorkflowState_MapsContentTasksAgents(t *testing.T) {
	f := &flow.Flow{
		ID:            "flow-oprava-pisma",
		Title:         "Oprava písma",
		Outcome:       "merged",
		DesignContent: "design text",
		PlanContent:   "plan text",
		Tasks: []flow.Task{
			{Index: 0, Title: "A", Status: "done"},
			{Index: 1, Title: "B", Status: "pending"},
		},
		Rulings: []string{"keep it small", "no new dep"},
	}
	agents := []db.WorkflowAgent{
		{AgentType: "delivery-backend-engineer", Phase: "implement"},
		{AgentType: "delivery-code-reviewer", Phase: "implement"},
		{AgentType: "delivery-system-architect", Phase: "plan"},
	}

	w := flowAsWorkflowState(f, agents)

	if w.ID != f.ID || w.Title != f.Title || w.Type != "flow" {
		t.Errorf("identity = %q/%q/%q", w.ID, w.Title, w.Type)
	}
	if want := "## Návrh\n\ndesign text\n\n## Plán\n\nplan text"; w.PlanContent != want {
		t.Errorf("PlanContent = %q, want %q", w.PlanContent, want)
	}
	if len(w.Tasks) != 2 || w.Tasks[0].Status != "done" || w.Tasks[1].Status != "pending" || w.Tasks[1].Title != "B" || w.Tasks[1].Index != 1 {
		t.Errorf("Tasks = %+v", w.Tasks)
	}
	wantDel := map[string][]string{
		"implement": {"delivery-backend-engineer", "delivery-code-reviewer"},
		"plan":      {"delivery-system-architect"},
	}
	if !reflect.DeepEqual(w.Delegated, wantDel) {
		t.Errorf("Delegated = %v, want %v", w.Delegated, wantDel)
	}
	wantSummary := "Výsledok: zlúčené\n\nRozhodnutia:\n- keep it small\n- no new dep"
	if w.RunSummary != wantSummary {
		t.Errorf("RunSummary = %q, want %q", w.RunSummary, wantSummary)
	}
}

func TestFlowAsWorkflowState_OmitsEmptySectionsAndRulings(t *testing.T) {
	w := flowAsWorkflowState(&flow.Flow{ID: "flow-x", Title: "X", Outcome: "discarded", PlanContent: "only plan"}, nil)
	if w.PlanContent != "## Plán\n\nonly plan" {
		t.Errorf("PlanContent = %q", w.PlanContent)
	}
	if w.RunSummary != "Výsledok: zahodené" {
		t.Errorf("RunSummary = %q", w.RunSummary)
	}
	w = flowAsWorkflowState(&flow.Flow{ID: "flow-y", Title: "Y", DesignContent: "only design"}, nil)
	if strings.Contains(w.PlanContent, "Plán") || !strings.HasPrefix(w.PlanContent, "## Návrh") {
		t.Errorf("PlanContent = %q", w.PlanContent)
	}
}

func TestFlowOutcomeWord_AllOutcomes(t *testing.T) {
	cases := map[string]string{
		"merged": "zlúčené", "pr": "otvorený PR", "discarded": "zahodené",
		"replaced": "nahradený novým flow", "closed": "ukončený používateľom",
	}
	for outcome, want := range cases {
		w := flowAsWorkflowState(&flow.Flow{ID: "flow-z", Outcome: outcome}, nil)
		if w.RunSummary != "Výsledok: "+want {
			t.Errorf("%s: RunSummary = %q", outcome, w.RunSummary)
		}
	}
}

func TestFlowAsWorkflowState_EmptyOutcomeOmitsResultLine(t *testing.T) {
	w := flowAsWorkflowState(&flow.Flow{ID: "flow-x", Rulings: []string{"r1"}}, nil)
	if w.RunSummary != "Rozhodnutia:\n- r1" {
		t.Errorf("RunSummary = %q", w.RunSummary)
	}
	w = flowAsWorkflowState(&flow.Flow{ID: "flow-y"}, nil)
	if w.RunSummary != "" {
		t.Errorf("RunSummary = %q, want empty", w.RunSummary)
	}
}
