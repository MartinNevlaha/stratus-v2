package api

import (
	"log"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

// flowDocumenter writes the Wiki page of an ended flow by feeding it to the
// workflow autodoc pipeline.
type flowDocumenter struct {
	coord *orchestration.Coordinator
	db    *db.DB
	// suggest proposes a lesson for the ended flow; it is started in the background.
	suggest func(id string, sessions []string)
}

var _ flow.Documenter = (*flowDocumenter)(nil)

// DocumentFlow does not block: the agents are read with one indexed query and the
// Coordinator starts the pipeline in its own goroutine. Without agents the page is
// still written. The lesson to propose is built in a goroutine of its own, after the page
// is handed on, and cannot fail it.
func (d *flowDocumenter) DocumentFlow(f *flow.Flow) {
	agents, err := d.db.ListWorkflowAgents(f.ID)
	if err != nil {
		log.Printf("flow %s: list agents for the wiki page: %v", f.ID, err)
		agents = nil
	}
	d.coord.DocumentFlow(flowAsWorkflowState(f, agents))
	if d.suggest != nil {
		id, sessions := f.ID, append([]string(nil), f.Sessions...)
		go d.suggest(id, sessions)
	}
}

// flowAsWorkflowState shapes an ended flow like a completed workflow, so the autodoc
// pipeline can document it. Agents are grouped by the step they ran in.
func flowAsWorkflowState(f *flow.Flow, agents []db.WorkflowAgent) *orchestration.WorkflowState {
	w := &orchestration.WorkflowState{
		ID:          f.ID,
		Title:       f.Title,
		Type:        "flow",
		PlanContent: flowPlanContent(f),
		RunSummary:  flowRunSummary(f),
	}
	for _, t := range f.Tasks {
		status := "pending"
		if t.Status == "done" {
			status = "done"
		}
		w.Tasks = append(w.Tasks, orchestration.Task{Index: t.Index, Title: t.Title, Status: status})
	}
	w.TotalTasks = len(w.Tasks)
	if len(agents) > 0 {
		w.Delegated = map[string][]string{}
		for _, a := range agents {
			w.Delegated[a.Phase] = append(w.Delegated[a.Phase], a.AgentType)
		}
	}
	return w
}

func flowPlanContent(f *flow.Flow) string {
	var parts []string
	if f.DesignContent != "" {
		parts = append(parts, "## Návrh\n\n"+f.DesignContent)
	}
	if f.PlanContent != "" {
		parts = append(parts, "## Plán\n\n"+f.PlanContent)
	}
	return strings.Join(parts, "\n\n")
}

var flowOutcomeWords = map[string]string{
	"merged":    "zlúčené",
	"pr":        "otvorený PR",
	"discarded": "zahodené",
	"replaced":  "nahradený novým flow",
	"closed":    "ukončený používateľom",
}

func flowRunSummary(f *flow.Flow) string {
	var parts []string
	if f.Outcome != "" {
		word, ok := flowOutcomeWords[f.Outcome]
		if !ok {
			word = f.Outcome
		}
		parts = append(parts, "Výsledok: "+word)
	}
	if len(f.Rulings) > 0 {
		lines := []string{"Rozhodnutia:"}
		for _, r := range f.Rulings {
			lines = append(lines, "- "+r)
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n")
}
