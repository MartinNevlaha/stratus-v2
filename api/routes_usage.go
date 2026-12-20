package api

import (
	"cmp"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/planusage"
)

// defaultUsageDays is the window GET /api/usage sums over when days is not given;
// maxUsageDays is the longest it accepts.
const (
	defaultUsageDays = 30
	maxUsageDays     = 365
)

// flowAgentUsage is the usage of the agents of one flow that share a role, a level and a model.
type flowAgentUsage struct {
	db.AgentUsage
	FlowTitle string `json:"flow_title"`
}

// sessionUsage is the usage of the sessions that share a role, a model and a flow.
type sessionUsage struct {
	Role      string `json:"role"`
	Model     string `json:"model"`
	FlowID    string `json:"flow_id"`
	TokensIn  int    `json:"tokens_in"`
	TokensOut int    `json:"tokens_out"`
	// CostUSD is the sum of the sessions' costs as the status line reported them.
	CostUSD float64 `json:"cost_usd"`
}

func (s *Server) registerUsageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/usage", s.handleUsage)
	mux.HandleFunc("GET /api/plan-usage", s.handlePlanUsage)
}

// planUsageResponse is the plan's limit windows; a field is null when there is no figure.
type planUsageResponse struct {
	FiveHour  *planusage.Window `json:"five_hour"`
	SevenDay  *planusage.Window `json:"seven_day"`
	UpdatedAt *time.Time        `json:"updated_at"`
}

// handlePlanUsage returns the subscription's limit windows the status line saved last.
func (s *Server) handlePlanUsage(w http.ResponseWriter, r *http.Request) {
	u, err := planusage.Load(s.cfg.DataDir)
	if err != nil {
		log.Printf("plan usage: %v", err)
		jsonErr(w, http.StatusInternalServerError, "read plan usage failed")
		return
	}
	out := planUsageResponse{FiveHour: u.FiveHour, SevenDay: u.SevenDay}
	if !u.UpdatedAt.IsZero() {
		out.UpdatedAt = &u.UpdatedAt
	}
	json200(w, out)
}

// handleUsage sums the token usage of the last ?days (default 30, 1..365): the agents by
// flow, role, level and model, and the sessions by role, model and flow, the largest first.
func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	days := defaultUsageDays
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxUsageDays {
			jsonErr(w, http.StatusBadRequest, "days must be a whole number from 1 to 365")
			return
		}
		days = n
	}
	since := time.Now().AddDate(0, 0, -days)

	agents, err := s.db.SumWorkflowAgentUsage(since)
	if err != nil {
		log.Printf("usage: %v", err)
		jsonErr(w, http.StatusInternalServerError, "sum agent usage failed")
		return
	}
	sessions, err := s.db.ListSessionUsage(since)
	if err != nil {
		log.Printf("usage: %v", err)
		jsonErr(w, http.StatusInternalServerError, "sum session usage failed")
		return
	}
	json200(w, map[string]any{"agents": s.withFlowTitles(agents), "sessions": groupSessionUsage(sessions)})
}

// withFlowTitles adds the title of each flow; ids that are not flows (workflows) get none.
func (s *Server) withFlowTitles(usage []db.AgentUsage) []flowAgentUsage {
	titles := map[string]string{}
	out := make([]flowAgentUsage, len(usage))
	for i, u := range usage {
		title, seen := titles[u.FlowID]
		if !seen && s.flows != nil {
			f, err := s.flows.Get(u.FlowID)
			switch {
			case err == nil:
				title = f.Title
			case !errors.Is(err, flow.ErrNotFound):
				log.Printf("usage: title of %s: %v", u.FlowID, err)
			}
			titles[u.FlowID] = title
		}
		out[i] = flowAgentUsage{AgentUsage: u, FlowTitle: title}
	}
	return out
}

// groupSessionUsage sums session rows by role, model and flow, the largest total first.
func groupSessionUsage(rows []db.SessionUsageRow) []sessionUsage {
	type key struct{ role, model, flowID string }
	sums := map[key]*sessionUsage{}
	for _, r := range rows {
		k := key{r.Role, r.Model, r.FlowID}
		if sums[k] == nil {
			sums[k] = &sessionUsage{Role: r.Role, Model: r.Model, FlowID: r.FlowID}
		}
		sums[k].TokensIn += r.TokensIn
		sums[k].TokensOut += r.TokensOut
		sums[k].CostUSD += r.CostUSD
	}
	out := make([]sessionUsage, 0, len(sums))
	for _, g := range sums {
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b sessionUsage) int {
		return cmp.Or(
			cmp.Compare(b.TokensIn+b.TokensOut, a.TokensIn+a.TokensOut),
			cmp.Compare(a.Role, b.Role), cmp.Compare(a.Model, b.Model), cmp.Compare(a.FlowID, b.FlowID),
		)
	})
	return out
}
