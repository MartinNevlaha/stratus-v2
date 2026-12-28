package api

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

// maxFlowBody caps the body of the flow routes; observations carry file paths and a
// shell command, never a document.
const maxFlowBody = 1 << 20

// initFlows creates the flow tracker, documents ended flows through the workflow
// autodoc pipeline and announces every change to the dashboard.
func (s *Server) initFlows() {
	s.flows = flow.NewTracker(s.db)
	s.flows.SetDocumenter(&flowDocumenter{coord: s.coordinator, db: s.db, suggest: s.suggestLesson})
	s.flows.SetNotify(func(f *flow.Flow) { s.hub.BroadcastJSON("flow_updated", withoutContents(f)) })
}

func (s *Server) registerFlowRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/flows", s.handleStartFlow)
	mux.HandleFunc("POST /api/flows/observe", s.handleObserveFlow)
	mux.HandleFunc("GET /api/flows", s.handleListFlows)
	mux.HandleFunc("GET /api/flows/{id}", s.handleGetFlow)
	mux.HandleFunc("GET /api/flows/{id}/agents", s.handleFlowAgents)
	mux.HandleFunc("PUT /api/flows/{id}/steps", s.handleSetFlowSteps)
	mux.HandleFunc("POST /api/flows/{id}/close", s.handleCloseFlow)
	mux.HandleFunc("POST /api/flows/{id}/approve", s.handleApproveFlow)
	mux.HandleFunc("POST /api/flows/{id}/coordinator", s.handleStartCoordinator)
	mux.HandleFunc("GET /api/flows/{id}/lead", s.handleGetFlowLead)
	mux.HandleFunc("POST /api/flows/{id}/lead", s.handleStartFlowLead)
	mux.HandleFunc("POST /api/flows/{id}/fresh-context", s.handleFreshContext)
	mux.HandleFunc("POST /api/flows/{id}/resume", s.handleResumeFlow)
	mux.HandleFunc("POST /api/flows/{id}/coordinator/ready", s.handleCoordinatorReady)
	mux.HandleFunc("POST /api/flows/nudge", s.handleNudge)
	mux.HandleFunc("POST /api/flows/{id}/verify", s.handleRecordVerify)
	mux.HandleFunc("PUT /api/flows/{id}/reminders", s.handleSetReminders)
	mux.HandleFunc("POST /api/flows/{id}/suggestion", s.handleFlowSuggestion)
	mux.HandleFunc("PUT /api/flows/{id}/tasks/{index}/difficulty", s.handleSetTaskDifficulty)
}

// withoutContents returns a copy of f without the spec, plan and ledger texts, which run
// to tens of KB and are polled every few seconds; the stored flow keeps them.
func withoutContents(f *flow.Flow) *flow.Flow {
	c := *f
	c.DesignContent, c.PlanContent, c.LedgerContent = "", "", ""
	return &c
}

// flowError maps a tracker error to a response: invalid input to 400 with its message,
// a state that forbids the change to 409 with its message, an unknown flow to 404, anything else to a generic 500 (the detail goes to the log).
func flowError(w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, flow.ErrInvalid):
		jsonErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, flow.ErrConflict):
		jsonErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, flow.ErrNotFound):
		jsonErr(w, http.StatusNotFound, "flow not found")
	default:
		log.Printf("flows: %s: %v", op, err)
		jsonErr(w, http.StatusInternalServerError, op+" failed")
	}
}

func decodeFlowBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFlowBody)
	if err := decodeBody(r, v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			jsonErr(w, http.StatusBadRequest, "body is larger than 1 MiB")
			return false
		}
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return false
	}
	return true
}

func (s *Server) handleStartFlow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title     string   `json:"title"`
		Reason    string   `json:"reason"`
		SessionID string   `json:"session_id"`
		Steps     []string `json:"steps"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	f, err := s.flows.Start(flow.StartInput{Title: in.Title, Reason: in.Reason, SessionID: in.SessionID, Steps: in.Steps})
	if err != nil {
		flowError(w, "start flow", err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	json200(w, f)
}

func (s *Server) handleSetFlowSteps(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Steps  []string `json:"steps"`
		Reason string   `json:"reason"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	f, err := s.flows.SetSteps(r.PathValue("id"), in.Steps, in.Reason)
	if err != nil {
		flowError(w, "set flow steps", err)
		return
	}
	json200(w, f)
}

func (s *Server) handleObserveFlow(w http.ResponseWriter, r *http.Request) {
	var in flow.Observation
	if !decodeFlowBody(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.SessionID) == "" {
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	if in.Kind != "skill" && in.Kind != "file" && in.Kind != "bash" {
		jsonErr(w, http.StatusBadRequest, "kind must be one of: skill, file, bash")
		return
	}
	f, err := s.flows.Observe(in)
	if err != nil {
		flowError(w, "observe flow", err)
		return
	}
	if f == nil {
		json200(w, map[string]any{"recorded": false, "flow_id": ""})
		return
	}
	json200(w, map[string]any{"recorded": true, "flow_id": f.ID})
}

func (s *Server) handleListFlows(w http.ResponseWriter, r *http.Request) {
	status := "all"
	if v := queryStr(r, "status"); v != "" {
		status = v
	}
	switch status {
	case "running", "done", "abandoned", "all":
	default:
		jsonErr(w, http.StatusBadRequest, "status must be one of: running, done, abandoned, all")
		return
	}
	limit := 50
	if v := queryStr(r, "limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			jsonErr(w, http.StatusBadRequest, "limit must be a number from 1 to 200")
			return
		}
		limit = n
	}
	flows, err := s.flows.List(status, limit)
	if err != nil {
		flowError(w, "list flows", err)
		return
	}
	json200(w, map[string]any{"flows": blankedFlows(flows)})
}

// blankedFlows is the list payload: never null, without the long texts.
func blankedFlows(flows []*flow.Flow) []*flow.Flow {
	out := make([]*flow.Flow, len(flows))
	for i, f := range flows {
		out[i] = withoutContents(f)
	}
	return out
}

func (s *Server) handleGetFlow(w http.ResponseWriter, r *http.Request) {
	f, err := s.flows.Get(r.PathValue("id"))
	if err != nil {
		flowError(w, "get flow", err)
		return
	}
	json200(w, f)
}

func (s *Server) handleCloseFlow(w http.ResponseWriter, r *http.Request) {
	f, err := s.flows.Close(r.PathValue("id"))
	if err != nil {
		flowError(w, "close flow", err)
		return
	}
	json200(w, f)
}

// coordinatorOutcome tells the approval's caller whether a Koordinátor carries out the plan:
// started with the label of its tab, or the reason it did not start.
type coordinatorOutcome struct {
	// Requested says the approval asked for the Koordinátor; without it Vedenie carries out
	// the plan, unless one already runs (Started with its Label).
	Requested bool   `json:"requested"`
	Started   bool   `json:"started"`
	Label     string `json:"label"`
	Reason    string `json:"reason"`
	// Warning is for the user, for example that the roles table's bypass mode was not used.
	Warning string `json:"warning,omitempty"`
}

// handleApproveFlow records the approval. Vedenie carries out the plan, unless the approval
// asks for the Koordinátor ("coordinator": true), which it then starts; one that does not start
// leaves the approval in place and the response says why, so Vedenie runs the plan. Without
// the request a Koordinátor that already runs for the flow is named, so the plan is not carried
// out twice. The response is the flow with "coordinator" holding the outcome in place of the
// flow's own coordinator info.
func (s *Server) handleApproveFlow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Summary     string `json:"summary"`
		PlanPath    string `json:"plan_path"`
		Coordinator bool   `json:"coordinator"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	f, err := s.flows.Approve(r.PathValue("id"), in.Summary, in.PlanPath)
	if err != nil {
		flowError(w, "approve flow", err)
		return
	}
	var out coordinatorOutcome
	if in.Coordinator {
		var info startedCoordinator
		f, info, err = s.launchCoordinator(f)
		out = coordinatorOutcome{Requested: true, Started: err == nil, Label: info.Label, Warning: strings.Join(info.Warnings, " ")}
		var running errCoordinatorRunning
		switch {
		case errors.As(err, &running):
			// Approved again while one runs: that one carries out the plan.
			out = coordinatorOutcome{Requested: true, Started: true, Label: running.label}
		case err != nil:
			out.Reason, _ = coordinatorReason(err)
		}
	} else if s.terminals != nil {
		if live, ok := s.terminals.LiveForFlow(f.ID); ok {
			out = coordinatorOutcome{Started: true, Label: live.Label}
		}
	}
	json200(w, struct {
		*flow.Flow
		Coordinator coordinatorOutcome `json:"coordinator"`
	}{f, out})
}

func (s *Server) handleSetTaskDifficulty(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "index must be the number of a task in the plan")
		return
	}
	var in struct {
		Difficulty string `json:"difficulty"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	f, err := s.flows.SetDifficulty(r.PathValue("id"), index, in.Difficulty)
	if err != nil {
		flowError(w, "set task difficulty", err)
		return
	}
	json200(w, f)
}

// handleSetReminders switches the reminders at a stop of a running flow off or on.
func (s *Server) handleSetReminders(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Off *bool `json:"off"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	if in.Off == nil {
		jsonErr(w, http.StatusBadRequest, "off is required (true or false)")
		return
	}
	f, err := s.flows.SetRemindersOff(r.PathValue("id"), *in.Off)
	if err != nil {
		flowError(w, "set reminders", err)
		return
	}
	json200(w, withoutContents(f))
}

// agentOwner is what a subagent is attributed to: the active workflow or running flow of
// its session. TaskIndex is nil for a flow.
type agentOwner struct {
	ID, Title, Phase string
	TaskIndex        *int
}

// agentOwnerForSession returns the active workflow of the session, else its running flow,
// else nil.
func (s *Server) agentOwnerForSession(sessionID string) *agentOwner {
	if wf := s.activeWorkflowForSession(sessionID); wf != nil {
		return &agentOwner{ID: wf.ID, Title: wf.Title, Phase: string(wf.Phase), TaskIndex: wf.CurrentTask}
	}
	if sessionID == "" || s.flows == nil {
		return nil
	}
	f, err := s.flows.RunningForSession(sessionID)
	if err != nil {
		log.Printf("flows: running flow of session: %v", err)
		return nil
	}
	if f == nil {
		return nil
	}
	return flowOwner(f)
}

// flowOwner attributes agents to the running step, or to the last step that was started
// when none runs.
func flowOwner(f *flow.Flow) *agentOwner {
	o := &agentOwner{ID: f.ID, Title: f.Title}
	if c := f.Current(); c != nil {
		o.Phase = string(c.Key)
		return o
	}
	for i := len(f.Steps) - 1; i >= 0; i-- {
		if f.Steps[i].Status != "pending" {
			o.Phase = string(f.Steps[i].Key)
			break
		}
	}
	return o
}
