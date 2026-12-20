package api

import (
	"cmp"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// defaultIdleWindow is the minimum gap between idle_prompt notifications of one workflow.
const defaultIdleWindow = 3 * time.Minute

// waitingThrottle allows one event per key per window. The zero value uses defaultIdleWindow.
type waitingThrottle struct {
	mu     sync.Mutex
	window time.Duration
	last   map[string]time.Time
}

func newWaitingThrottle(window time.Duration) *waitingThrottle {
	return &waitingThrottle{window: window}
}

func (t *waitingThrottle) allow(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	window := t.window
	if window <= 0 {
		window = defaultIdleWindow
	}
	if t.last == nil {
		t.last = map[string]time.Time{}
	}
	now := time.Now()
	if prev, ok := t.last[key]; ok && now.Sub(prev) < window {
		return false
	}
	t.last[key] = now
	return true
}

// agentEventInput is posted by the SubagentStart / SubagentStop / PostToolUse hooks.
type agentEventInput struct {
	Event                string   `json:"event"` // start | tool | stop | waiting | result
	SessionID            string   `json:"session_id"`
	AgentID              string   `json:"agent_id"`
	AgentType            string   `json:"agent_type"`
	ToolName             string   `json:"tool_name"`
	Files                []string `json:"files"`
	Summary              string   `json:"summary"`
	TranscriptPath       string   `json:"transcript_path"`
	AgentTranscriptPath  string   `json:"agent_transcript_path"`
	Message              string   `json:"message"`
	NotificationType     string   `json:"notification_type"`
	LastAssistantMessage string   `json:"last_assistant_message"`
	// ToolUseID, ResolvedModel and Usage come with a result: the main thread's Agent call
	// that ran the agent, the model it ran on and, for a foreground agent, its whole usage.
	ToolUseID     string         `json:"tool_use_id"`
	ResolvedModel string         `json:"resolved_model"`
	Usage         *agentRunUsage `json:"usage"`
	// Effort is the effort level the agent reports in its own tool calls and its stop.
	Effort string `json:"effort"`
}

// agentRunUsage is the token usage of an agent's whole run, as its Agent call reports it.
type agentRunUsage struct {
	Input         int `json:"input"`
	Output        int `json:"output"`
	CacheCreation int `json:"cache_creation"`
	CacheRead     int `json:"cache_read"`
}

// activeWorkflowForSession finds the active workflow owned by a Claude session.
func (s *Server) activeWorkflowForSession(sessionID string) *orchestration.WorkflowState {
	if sessionID == "" {
		return nil
	}
	active, err := s.coordinator.ListActive()
	if err != nil {
		return nil
	}
	for _, wf := range active {
		if wf.SessionID == sessionID {
			return wf
		}
	}
	return nil
}

// handleWorkflowAgentEvent records subagent lifecycle and activity for the workflow the
// session owns. Sessions without an active workflow are ignored (200), so hooks stay cheap.
func (s *Server) handleWorkflowAgentEvent(w http.ResponseWriter, r *http.Request) {
	var in agentEventInput
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if !slices.Contains([]string{"start", "tool", "stop", "waiting", "result"}, in.Event) {
		jsonErr(w, http.StatusBadRequest, "event must be one of: start, tool, stop, waiting, result")
		return
	}
	if in.Event != "waiting" && in.AgentID == "" {
		jsonErr(w, http.StatusBadRequest, "agent_id is required")
		return
	}
	if in.Event == "result" {
		s.recordAgentResult(w, in)
		return
	}
	var launch RoleLaunch
	if in.Event == "start" {
		// Before the owner lookup: a launch in a session without a flow must not be left
		// for a later agent of the same role.
		launch, _ = s.linkRoleLaunch(in.SessionID, in.AgentType, in.AgentID)
	}
	wf := s.agentOwnerForSession(in.SessionID)
	if wf == nil {
		json200(w, map[string]any{"recorded": false})
		return
	}

	switch in.Event {
	case "waiting":
		// An idle prompt fires after every finished turn; one toast per window is enough.
		// Permission prompts and questions block the work, so they always go out.
		if in.NotificationType == "idle_prompt" && !s.idleThrottle.allow(wf.ID) {
			json200(w, map[string]any{"recorded": false, "throttled": true})
			return
		}
		s.hub.BroadcastJSON("workflow_waiting", map[string]any{
			"workflow_id": wf.ID, "title": wf.Title, "message": in.Message, "notification_type": in.NotificationType,
		})
	case "start":
		err := s.db.StartWorkflowAgent(db.WorkflowAgent{
			ID: in.AgentID, WorkflowID: wf.ID, SessionID: in.SessionID, AgentType: in.AgentType,
			Phase: wf.Phase, TaskIndex: wf.TaskIndex, TranscriptPath: in.TranscriptPath,
			Role: string(launch.Role), Difficulty: string(launch.Difficulty), Model: launch.Model,
			Effort: launch.Effort, ToolUseID: launch.ToolUseID,
		})
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "record agent start failed")
			return
		}
		s.hub.BroadcastJSON("agent_started", map[string]any{"workflow_id": wf.ID, "agent_id": in.AgentID, "agent_type": in.AgentType})
	case "tool":
		if err := s.db.TouchWorkflowAgent(in.AgentID, in.ToolName, in.Files); err != nil {
			jsonErr(w, http.StatusInternalServerError, "record agent activity failed")
			return
		}
		entry, err := s.db.SaveWorkflowLog(wf.ID, in.SessionID, in.ToolName, in.Summary)
		if err == nil {
			s.hub.BroadcastJSON("workflow_log", entry)
		}
		s.storeReportedEffort(in)
		s.hub.BroadcastJSON("agent_activity", map[string]any{"workflow_id": wf.ID, "agent_id": in.AgentID, "tool_name": in.ToolName})
	case "stop":
		verdict := parseReviewVerdict(in.LastAssistantMessage)
		if err := s.db.StopWorkflowAgent(in.AgentID, "done", verdict); err != nil {
			jsonErr(w, http.StatusInternalServerError, "record agent stop failed")
			return
		}
		s.recordAgentUsage(wf.ID, in)
		s.storeReportedEffort(in)
		s.hub.BroadcastJSON("agent_status", map[string]any{
			"workflow_id": wf.ID, "agent_id": in.AgentID, "agent_type": in.AgentType,
			"status": "done", "verdict": verdict.Verdict,
		})
	}
	json200(w, map[string]any{"recorded": true, "workflow_id": wf.ID})
}

// storeReportedEffort keeps the effort level the agent reported with the event, if any. A
// failure is logged: the event itself is already recorded.
func (s *Server) storeReportedEffort(in agentEventInput) {
	level := effortLevel(in.Effort)
	if level == "" {
		return
	}
	if err := s.db.SetWorkflowAgentReportedEffort(in.AgentID, level); err != nil {
		log.Printf("agents: effort of %s: %v", in.AgentID, err)
	}
}

// recordAgentResult applies the result of the main thread's Agent call to the agent it ran.
// The role launch of the call moves to that agent when the start-time link gave it to
// another one, whose role fields are cleared. The model becomes the one the call resolved
// to, and the call's usage, which only a foreground agent has, replaces the transcript's.
// Agents without a row (no workflow or flow owned them) are not recorded.
func (s *Server) recordAgentResult(w http.ResponseWriter, in agentEventInput) {
	launch, previous, linked := s.relinkRoleLaunch(in.SessionID, in.ToolUseID, in.AgentID)
	// Even when the agent has no row yet (a background agent that has not started), the
	// row the launch was guessed for no longer shows it.
	if previous != "" {
		if err := s.db.SetWorkflowAgentRole(previous, db.AgentRole{}); err != nil {
			log.Printf("agents: result of %s: clear role of %s: %v", in.AgentID, previous, err)
			jsonErr(w, http.StatusInternalServerError, "record agent result failed")
			return
		}
	}
	a, found, err := s.db.FindWorkflowAgent(in.AgentID)
	if err != nil {
		log.Printf("agents: result of %s: %v", in.AgentID, err)
		jsonErr(w, http.StatusInternalServerError, "record agent result failed")
		return
	}
	if !found {
		json200(w, map[string]any{"recorded": false})
		return
	}
	if err := s.applyAgentResult(in, launch, linked); err != nil {
		log.Printf("agents: result of %s: %v", in.AgentID, err)
		jsonErr(w, http.StatusInternalServerError, "record agent result failed")
		return
	}
	s.hub.BroadcastJSON("agent_activity", map[string]any{"workflow_id": a.WorkflowID, "agent_id": in.AgentID})
	json200(w, map[string]any{"recorded": true, "workflow_id": a.WorkflowID})
}

// applyAgentResult writes a result to the agent's row: the role launch linked to it, the
// model it ran on and the usage of the run when the result has one.
func (s *Server) applyAgentResult(in agentEventInput, launch RoleLaunch, linked bool) error {
	if linked {
		r := db.AgentRole{Role: string(launch.Role), Difficulty: string(launch.Difficulty),
			Model: cmp.Or(in.ResolvedModel, launch.Model), Effort: launch.Effort, ToolUseID: launch.ToolUseID}
		if err := s.db.SetWorkflowAgentRole(in.AgentID, r); err != nil {
			return fmt.Errorf("move role launch: %w", err)
		}
	} else if in.ResolvedModel != "" {
		if err := s.db.SetWorkflowAgentModel(in.AgentID, in.ResolvedModel); err != nil {
			return fmt.Errorf("store model: %w", err)
		}
	}
	if u := in.Usage; u != nil {
		if err := s.db.SetWorkflowAgentUsage(in.AgentID, u.Input+u.CacheCreation+u.CacheRead, u.Output); err != nil {
			return fmt.Errorf("store usage: %w", err)
		}
	}
	return nil
}

// recordAgentUsage stores token totals from the agent's own transcript. Best-effort: a
// missing or unreadable transcript just leaves the totals at zero.
func (s *Server) recordAgentUsage(workflowID string, in agentEventInput) {
	path := in.AgentTranscriptPath
	if path == "" {
		if a, err := s.db.GetWorkflowAgent(workflowID, in.AgentID); err == nil {
			path = subagentTranscriptPath(a.TranscriptPath, in.AgentID)
		}
	}
	if path == "" {
		return
	}
	if _, usage, err := readAgentTranscript(path, 0); err == nil {
		_ = s.db.SetWorkflowAgentUsage(in.AgentID, usage.InputTokens+usage.CacheReadTokens+usage.CacheCreationTokens, usage.OutputTokens)
	}
}

// handleAgentTranscript returns the recent steps and token usage of one agent.
func (s *Server) handleAgentTranscript(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.GetWorkflowAgent(r.PathValue("id"), r.PathValue("agent"))
	if err != nil {
		jsonErr(w, http.StatusNotFound, "agent not found")
		return
	}
	path := subagentTranscriptPath(a.TranscriptPath, a.ID)
	if path == "" {
		jsonErr(w, http.StatusNotFound, "no transcript recorded for this agent")
		return
	}
	steps, usage, err := readAgentTranscript(path, 40)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "transcript not readable")
		return
	}
	json200(w, map[string]any{"steps": steps, "usage": usage})
}

// handleSkipTask marks a task skipped so it stops blocking the next phase.
func (s *Server) handleSkipTask(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid task index")
		return
	}
	state, err := s.coordinator.SkipTask(r.PathValue("id"), index)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	json200(w, state)
}

// handleListAllAgents lists agents of active workflows (mission control), optionally
// filtered by ?status=running|idle|done|failed, ?type=<agent type> and ?session_id=<id>.
// A session sees the agents of its active workflow or running flow (a coordinator session
// is joined to its flow, so its agents come with it); a session with neither sees the
// agents recorded for it.
func (s *Server) handleListAllAgents(w http.ResponseWriter, r *http.Request) {
	active, err := s.coordinator.ListActive()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "list workflows failed")
		return
	}
	owners := make([]agentOwner, 0, len(active))
	for _, wf := range active {
		owners = append(owners, agentOwner{ID: wf.ID, Title: wf.Title})
	}
	if s.flows != nil {
		running, err := s.flows.List("running", 200)
		if err != nil {
			log.Printf("flows: list running flows for agents: %v", err)
		}
		for _, f := range running {
			owners = append(owners, agentOwner{ID: f.ID, Title: f.Title})
		}
	}
	status, agentType := queryStr(r, "status"), queryStr(r, "type")
	sessionID, recordedOnly := queryStr(r, "session_id"), false
	if sessionID != "" {
		if owner := s.agentOwnerForSession(sessionID); owner != nil {
			owners = []agentOwner{*owner}
		} else {
			recordedOnly = true
		}
	}
	type row struct {
		agentRow
		WorkflowTitle string `json:"workflow_title"`
		Idle          bool   `json:"idle"`
	}
	linked := s.agentRoles()
	rows := []row{}
	for _, wf := range owners {
		agents, err := s.db.ListWorkflowAgents(wf.ID)
		if err != nil {
			continue
		}
		for _, a := range agents {
			idle := false
			if a.Status == "running" {
				if t, err := time.Parse("2006-01-02T15:04:05.000Z", a.LastActivity); err == nil && time.Since(t) > staleAgentAfter {
					idle = true
				}
			}
			switch {
			case recordedOnly && a.SessionID != sessionID:
				continue
			case agentType != "" && a.AgentType != agentType:
				continue
			case status == "idle" && !idle:
				continue
			case status == "running" && (a.Status != "running" || idle):
				continue
			case (status == "done" || status == "failed") && a.Status != status:
				continue
			}
			rows = append(rows, row{agentRow: newAgentRow(a, linked[a.ID]), WorkflowTitle: wf.Title, Idle: idle})
		}
	}
	json200(w, map[string]any{"agents": rows})
}

// handleResetTask reopens a task so the coordinator can retry it.
func (s *Server) handleResetTask(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid task index")
		return
	}
	state, err := s.coordinator.ResetTask(r.PathValue("id"), index)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_updated", state)
	json200(w, state)
}

func (s *Server) handleListWorkflowAgents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	agents, err := s.db.ListWorkflowAgents(id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "list agents failed")
		return
	}
	linked := s.agentRoles()
	rows := make([]agentRow, len(agents))
	for i, a := range agents {
		rows[i] = newAgentRow(a, linked[a.ID])
	}
	json200(w, map[string]any{"agents": rows, "conflicts": fileConflicts(agents)})
}

// agentRow is an agent as the agent lists show it: its row with the role's label, and what
// only the role launch linked to it knows (its plan tasks, the final review, why its level
// was raised). A row stored without role fields, such as one from before they existed,
// takes role, level, model and effort from the launch too. Agents that are not role agents
// have no role fields.
type agentRow struct {
	db.WorkflowAgent
	RoleLabel string `json:"role_label,omitempty"`
	Tasks     []int  `json:"tasks,omitempty"`
	Final     bool   `json:"final,omitempty"`
	Raised    string `json:"raised,omitempty"`
}

func newAgentRow(a db.WorkflowAgent, l *RoleLaunch) agentRow {
	row := agentRow{WorkflowAgent: a}
	if l != nil {
		if row.Role == "" {
			row.Role, row.Difficulty, row.Effort = string(l.Role), string(l.Difficulty), l.Effort
			row.Model = cmp.Or(row.Model, l.Model)
		}
		row.Tasks, row.Final, row.Raised = l.Tasks, l.Final, l.Raised
	}
	row.RoleLabel = roles.Role(row.Role).Label()
	return row
}

func (s *Server) handleListWorkflowLogs(w http.ResponseWriter, r *http.Request) {
	logs, err := s.db.GetWorkflowLogs(r.PathValue("id"), 200)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "list logs failed")
		return
	}
	if logs == nil {
		logs = []db.WorkflowLog{}
	}
	json200(w, logs)
}

// handleSetWorkflowAgentStatus lets the dashboard close an agent that is stuck.
func (s *Server) handleSetWorkflowAgentStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeBody(r, &body); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if body.Status != "done" && body.Status != "failed" {
		jsonErr(w, http.StatusBadRequest, "status must be one of: done, failed")
		return
	}
	id := r.PathValue("id")
	agent, found, err := s.db.FindWorkflowAgent(id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "update agent failed")
		return
	}
	if err := s.db.StopWorkflowAgent(id, body.Status, db.ReviewVerdict{}); err != nil {
		jsonErr(w, http.StatusInternalServerError, "update agent failed")
		return
	}
	payload := map[string]any{"agent_id": id, "status": body.Status}
	if found {
		payload["workflow_id"] = agent.WorkflowID
		payload["agent_type"] = agent.AgentType
	}
	s.hub.BroadcastJSON("agent_status", payload)
	json200(w, map[string]any{"id": id, "status": body.Status})
}

// fileConflicts returns files touched by more than one agent of the same workflow.
func fileConflicts(agents []db.WorkflowAgent) []string {
	owners := map[string]map[string]bool{}
	for _, a := range agents {
		for _, f := range a.Files {
			if owners[f] == nil {
				owners[f] = map[string]bool{}
			}
			owners[f][a.ID] = true
		}
	}
	out := []string{}
	for f, o := range owners {
		if len(o) > 1 {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

var (
	verdictRe    = regexp.MustCompile(`(?i)verdict:\s*(PASS|FAIL)`)
	mustFixRe    = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*)?\[must_fix\]`)
	shouldFixRe  = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*)?\[should_fix\]`)
	suggestionRe = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*)?\[suggestion\]`)
	findingRe    = regexp.MustCompile(`(?m)^\s*(?:[-*]\s*)?(\[(?:must_fix|should_fix)\].*)$`)
)

const (
	maxFindings      = 20
	maxFindingLength = 300
)

// parseReviewVerdict extracts the PASS/FAIL verdict and issue counts that
// the review agent reports (the format is defined in agents/kontrola.md).
func parseReviewVerdict(msg string) db.ReviewVerdict {
	var v db.ReviewVerdict
	if m := verdictRe.FindAllStringSubmatch(msg, -1); len(m) > 0 {
		v.Verdict = strings.ToUpper(m[len(m)-1][1])
	}
	v.MustFix = len(mustFixRe.FindAllString(msg, -1))
	v.ShouldFix = len(shouldFixRe.FindAllString(msg, -1))
	v.Suggestion = len(suggestionRe.FindAllString(msg, -1))
	for _, m := range findingRe.FindAllStringSubmatch(msg, maxFindings) {
		v.Findings = append(v.Findings, truncateRunes(strings.TrimSpace(m[1]), maxFindingLength))
	}
	return v
}
