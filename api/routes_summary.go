package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

// ── Handlers ──────────────────────────────────────────────────────────────────

// handleGetSummary returns the change summary for a completed workflow.
func (s *Server) handleGetSummary(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	state, err := s.coordinator.Get(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	if state.ChangeSummary == nil {
		json200(w, map[string]string{"status": "pending"})
		return
	}
	json200(w, state.ChangeSummary)
}

// handleGetSummaryMD returns the change summary as a Markdown document.
func (s *Server) handleGetSummaryMD(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	state, err := s.coordinator.Get(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	if state.ChangeSummary == nil {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		fmt.Fprintf(w, "# Change Summary — %s\n\n_Analysis pending._\n", state.Title)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	fmt.Fprint(w, renderSummaryMD(state))
}

// renderSummaryMD converts a ChangeSummary to a Markdown string.
func renderSummaryMD(state *orchestration.WorkflowState) string {
	cs := state.ChangeSummary
	var b strings.Builder

	fmt.Fprintf(&b, "# Change Summary — %s\n\n", state.Title)
	fmt.Fprintf(&b, "**%d files changed**, +%d / -%d lines\n\n",
		cs.FilesChanged, cs.LinesAdded, cs.LinesRemoved)

	if cs.TestCoverageDelta != "" {
		fmt.Fprintf(&b, "**Test coverage delta:** %s\n\n", cs.TestCoverageDelta)
	}

	if len(cs.CapabilitiesAdded) > 0 {
		b.WriteString("## Capabilities Added\n\n")
		for _, c := range cs.CapabilitiesAdded {
			fmt.Fprintf(&b, "- %s\n", c)
		}
		b.WriteByte('\n')
	}
	if len(cs.CapabilitiesModified) > 0 {
		b.WriteString("## Capabilities Modified\n\n")
		for _, c := range cs.CapabilitiesModified {
			fmt.Fprintf(&b, "- %s\n", c)
		}
		b.WriteByte('\n')
	}
	if len(cs.CapabilitiesRemoved) > 0 {
		b.WriteString("## Capabilities Removed\n\n")
		for _, c := range cs.CapabilitiesRemoved {
			fmt.Fprintf(&b, "- %s\n", c)
		}
		b.WriteByte('\n')
	}
	if len(cs.DownstreamRisks) > 0 {
		b.WriteString("## Downstream Risks\n\n")
		for _, r := range cs.DownstreamRisks {
			fmt.Fprintf(&b, "- %s\n", r)
		}
		b.WriteByte('\n')
	}
	if len(cs.GovernanceCompliance) > 0 {
		b.WriteString("## Governance\n\n")
		for _, g := range cs.GovernanceCompliance {
			fmt.Fprintf(&b, "- %s\n", g)
		}
		b.WriteByte('\n')
	}

	if cs.GeneratedAt != "" {
		fmt.Fprintf(&b, "_Generated at %s_\n", cs.GeneratedAt)
	}

	return b.String()
}
