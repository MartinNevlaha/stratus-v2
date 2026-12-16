package api

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/events"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

func (s *Server) handleStartWorkflow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID              string `json:"id"`
		Type            string `json:"type"`       // "spec" | "bug" | "e2e"
		Complexity      string `json:"complexity"` // "simple" | "complex"
		Title           string `json:"title"`
		SessionID       string `json:"session_id"` // Claude Code session — optional
		Runtime         string `json:"runtime"`
		NativeSessionID string `json:"runtime_session_id"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if body.ID == "" {
		jsonErr(w, http.StatusBadRequest, "id is required")
		return
	}
	wtype := orchestration.WorkflowSpec
	if body.Type == "bug" {
		wtype = orchestration.WorkflowBug
	} else if body.Type == "e2e" {
		wtype = orchestration.WorkflowE2E
	}
	complexity := orchestration.ComplexitySimple
	if body.Complexity == "complex" {
		complexity = orchestration.ComplexityComplex
	}
	owner := orchestration.WorkflowOwner{Runtime: body.Runtime, NativeSessionID: body.NativeSessionID}
	if body.Runtime == "codex" {
		key, e := orchestration.SessionKey(owner)
		if e != nil || (body.SessionID != "" && body.SessionID != key) {
			jsonErr(w, 400, "invalid Codex session identity")
			return
		}
	} else if body.Runtime != "" {
		jsonErr(w, 400, "unsupported runtime")
		return
	}
	state, err := s.coordinator.StartOwned(body.ID, wtype, complexity, body.Title, owner)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, orchestration.ErrOwnershipConflict) {
			status = 409
		}
		jsonErr(w, status, err.Error())
		return
	}
	if body.SessionID != "" && body.Runtime == "" {
		if err2 := s.coordinator.SetSessionID(body.ID, body.SessionID); err2 == nil {
			state.SessionID = body.SessionID
		}
	}
	if commit, err2 := runGit(s.projectRoot, "rev-parse", "HEAD"); err2 == nil {
		commit = strings.TrimSpace(commit)
		if err2 := s.coordinator.SetBaseCommit(body.ID, commit); err2 == nil {
			state.BaseCommit = commit
		}
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	s.hub.BroadcastJSON("workflow_started", map[string]any{
		"workflow_id": body.ID,
		"type":        body.Type,
		"complexity":  body.Complexity,
		"title":       body.Title,
	})
	json200(w, state)
}

func (s *Server) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	state, err := s.coordinator.Get(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	json200(w, state)
}

func (s *Server) handleTransitionPhase(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Phase string `json:"phase"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	// Phase names are canonical lowercase constants. Normalize the incoming value
	// so agent-supplied casing/whitespace (e.g. "Plan" from a skill heading) still
	// matches the state machine instead of failing with "invalid transition".
	phase := orchestration.Phase(strings.ToLower(strings.TrimSpace(body.Phase)))
	state, err := s.coordinator.Transition(id, phase)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	s.hub.BroadcastJSON("phase_changed", map[string]any{
		"workflow_id": id,
		"phase":       body.Phase,
	})
	s.emitEvent(events.EventPhaseTransition, "orchestration", map[string]any{
		"workflow_id":   state.ID,
		"workflow_type": string(state.Type),
		"to_phase":      string(state.Phase),
		"title":         state.Title,
	})
	if body.Phase == "complete" {
		s.hub.BroadcastJSON("workflow_completed", map[string]any{
			"workflow_id": id,
			"success":     true,
		})
		s.storeRunSummary(state)
		go s.generateChangeSummary(id, state.BaseCommit)
	}
	json200(w, state)
}

func (s *Server) handleRecordDelegation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		AgentID    string `json:"agent_id"`
		WorkflowID string `json:"workflow_id"`
		Phase      string `json:"phase"`
		TaskIndex  *int   `json:"task_index"`
		SessionID  string `json:"session_id"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if body.WorkflowID != "" && body.WorkflowID != id {
		jsonErrCode(w, http.StatusBadRequest, "WORKFLOW_ID_MISMATCH", "workflow_id does not match URL workflow", map[string]any{
			"requested_workflow_id": body.WorkflowID,
			"resolved_workflow_id":  id,
			"resolution_source":     "explicit_tool",
			"candidates":            []string{id, body.WorkflowID},
		})
		return
	}
	current, err := s.coordinator.Get(id)
	if err != nil {
		jsonErrCode(w, http.StatusNotFound, "WORKFLOW_NOT_FOUND", err.Error(), map[string]any{
			"requested_workflow_id": id,
			"resolution_source":     "explicit_tool",
			"candidates":            []string{},
		})
		return
	}
	if current.Aborted || current.Phase == orchestration.PhaseComplete {
		jsonErrCode(w, http.StatusBadRequest, "WORKFLOW_NOT_RESOLVED", "workflow is not active", map[string]any{
			"requested_workflow_id": id,
			"resolution_source":     "explicit_tool",
			"candidates":            []string{id},
		})
		return
	}
	if body.SessionID != "" && current.SessionID != "" && body.SessionID != current.SessionID {
		jsonErrCode(w, http.StatusForbidden, "WORKFLOW_SESSION_MISMATCH", "session does not own workflow", map[string]any{
			"requested_workflow_id": id,
			"resolution_source":     "explicit_tool",
			"session_id":            body.SessionID,
			"candidates":            []string{id},
		})
		return
	}
	if body.Phase != "" && body.Phase != string(current.Phase) {
		jsonErrCode(w, http.StatusBadRequest, "WORKFLOW_PHASE_MISMATCH", "workflow phase does not match delegation phase", map[string]any{
			"requested_workflow_id": id,
			"resolution_source":     "explicit_tool",
			"requested_phase":       body.Phase,
			"resolved_phase":        current.Phase,
			"candidates":            []string{id},
		})
		return
	}
	if body.TaskIndex != nil {
		idx := *body.TaskIndex
		if idx < 0 || idx >= len(current.Tasks) {
			jsonErrCode(w, http.StatusBadRequest, "WORKFLOW_TASK_NOT_IN_PROGRESS", "task index out of range", map[string]any{
				"requested_workflow_id": id,
				"resolution_source":     "explicit_tool",
				"task_index":            idx,
				"candidates":            []string{id},
			})
			return
		}
		if current.Tasks[idx].Status != "in_progress" {
			jsonErrCode(w, http.StatusBadRequest, "WORKFLOW_TASK_NOT_IN_PROGRESS", "task is not in_progress", map[string]any{
				"requested_workflow_id": id,
				"resolution_source":     "explicit_tool",
				"task_index":            idx,
				"task_status":           current.Tasks[idx].Status,
				"candidates":            []string{id},
			})
			return
		}
	}
	state, err := s.coordinator.RecordDelegation(id, body.AgentID)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.emitEvent(events.EventAgentSpawned, "orchestration", map[string]any{
		"requested_workflow_id": body.WorkflowID,
		"resolved_workflow_id":  id,
		"resolution_source":     "explicit_tool",
		"session_id":            body.SessionID,
		"agent_id":              body.AgentID,
		"task_index":            body.TaskIndex,
	})
	s.hub.BroadcastJSON("workflow_updated", state)
	json200(w, state)
}

func (s *Server) handleSetTasks(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Tasks     []string `json:"tasks"`
		DependsOn [][]int  `json:"depends_on"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	state, err := s.coordinator.SetTasksWithDeps(id, body.Tasks, body.DependsOn)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	json200(w, state)
}

func (s *Server) handleStartTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid task index")
		return
	}
	state, err := s.coordinator.StartTask(id, index)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	s.hub.BroadcastJSON("task_started", map[string]any{
		"workflow_id": id,
		"task_index":  index,
	})
	json200(w, state)
}

func (s *Server) handleCompleteTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid task index")
		return
	}
	state, err := s.coordinator.CompleteTask(id, index)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	s.hub.BroadcastJSON("task_completed", map[string]any{
		"workflow_id": id,
		"task_index":  index,
	})
	json200(w, state)
}

func (s *Server) handleAbortWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	state, err := s.coordinator.Abort(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_aborted", map[string]string{"id": id})
	json200(w, state)
}

func (s *Server) handleSetWorkflowSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		SessionID       string `json:"session_id"`
		Runtime         string `json:"runtime"`
		NativeSessionID string `json:"runtime_session_id"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if body.SessionID == "" {
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	var state *orchestration.WorkflowState
	var err error
	if body.Runtime == "codex" {
		owner := orchestration.WorkflowOwner{Runtime: body.Runtime, NativeSessionID: body.NativeSessionID}
		key, e := orchestration.SessionKey(owner)
		if e != nil || key != body.SessionID {
			jsonErr(w, 400, "invalid Codex session identity")
			return
		}
		state, err = s.coordinator.BindOwner(id, owner)
	} else if body.Runtime != "" {
		jsonErr(w, 400, "unsupported runtime")
		return
	} else {
		state, err = s.coordinator.UpdateSessionID(id, body.SessionID)
	}
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, orchestration.ErrWorkflowNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, orchestration.ErrOwnershipConflict) {
			status = 409
		}
		jsonErr(w, status, err.Error())
		return
	}
	json200(w, state)
}

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	workflows, err := s.coordinator.ListAll()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if workflows == nil {
		workflows = []*orchestration.WorkflowState{}
	}
	json200(w, workflows)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.coordinator.Delete(id); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, orchestration.ErrWorkflowNotFound) {
			status = http.StatusNotFound
		}
		jsonErr(w, status, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_deleted", map[string]string{"id": id})
	json200(w, map[string]bool{"deleted": true})
}

func (s *Server) handleSetPlanContent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	state, err := s.coordinator.SetPlanContent(id, body.Content)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, orchestration.ErrWorkflowNotFound) {
			status = http.StatusNotFound
		}
		jsonErr(w, status, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	json200(w, state)
}

func (s *Server) handleSetDesignContent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	state, err := s.coordinator.SetDesignContent(id, body.Content)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, orchestration.ErrWorkflowNotFound) {
			status = http.StatusNotFound
		}
		jsonErr(w, status, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	json200(w, state)
}

func (s *Server) handleDispatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	state, err := s.coordinator.Get(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	phase := string(state.Phase)
	delegated := state.Delegated[phase]
	if delegated == nil {
		delegated = []string{}
	}
	resp := map[string]any{
		"workflow_id":      id,
		"type":             state.Type,
		"phase":            phase,
		"delegated_agents": delegated,
		"total_tasks":      state.TotalTasks,
		"current_task":     state.CurrentTask,
		"tasks":            state.Tasks,
	}
	if brief := s.buildBrief(id, "", time.Time{}); brief != "" {
		resp["brief"] = brief
	}
	json200(w, resp)
}

type pastItem struct {
	Kind      string      `json:"kind"`
	Data      interface{} `json:"data"`
	UpdatedAt string      `json:"-"`
}

func (s *Server) handleListPast(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)
	offset := queryInt(r, "offset", 0)
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	wfCount, err := s.coordinator.CountPastWorkflows()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	mCount, err := s.swarm.CountPastMissions()
	if err != nil {
		mCount = 0
	}
	total := wfCount + mCount

	fetchLimit := offset + limit

	workflows, err := s.coordinator.ListPastWorkflows(0, fetchLimit)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	missions, err := s.swarm.ListPastMissions(0, fetchLimit)
	if err != nil {
		missions = nil
	}

	items := make([]pastItem, 0, len(workflows)+len(missions))
	for _, wf := range workflows {
		items = append(items, pastItem{Kind: "workflow", Data: wf, UpdatedAt: wf.UpdatedAt})
	}
	for _, m := range missions {
		items = append(items, pastItem{Kind: "mission", Data: m, UpdatedAt: m.UpdatedAt})
	}

	sort.Slice(items, func(i, j int) bool {
		ti, _ := time.Parse(time.RFC3339Nano, items[i].UpdatedAt)
		tj, _ := time.Parse(time.RFC3339Nano, items[j].UpdatedAt)
		return ti.After(tj)
	})

	if offset > len(items) {
		offset = len(items)
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	page := items[offset:end]
	if page == nil {
		page = []pastItem{}
	}

	json200(w, map[string]any{
		"items":  page,
		"total":  total,
		"offset": offset,
		"limit":  limit,
	})
}
