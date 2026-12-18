package api

import (
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// maxRoleLaunches is how many allowed launches of role agents the server remembers.
const maxRoleLaunches = 500

// RoleLaunch is an allowed launch of a role agent, as the check saw it. AgentID is the
// agent whose start event it was linked to, empty until then.
type RoleLaunch struct {
	SessionID  string          `json:"session_id"`
	ToolUseID  string          `json:"tool_use_id"`
	AgentID    string          `json:"agent_id,omitempty"`
	Role       roles.Role      `json:"role"`
	Tasks      []int           `json:"tasks,omitempty"`
	Final      bool            `json:"final,omitempty"`
	Difficulty flow.Difficulty `json:"difficulty"`
	Model      string          `json:"model"`
	Effort     string          `json:"effort"`
	Raised     string          `json:"raised,omitempty"`
	At         time.Time       `json:"at"`
}

func (s *Server) registerRolesCheckRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/roles/check", s.handleRolesCheck)
}

// handleRolesCheck answers whether a launch of a role agent may go ahead: the hook of
// the Agent tool calls it with the call's arguments.
func (s *Server) handleRolesCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID    string `json:"session_id"`
		ToolUseID    string `json:"tool_use_id"`
		SubagentType string `json:"subagent_type"`
		Model        string `json:"model"`
		Effort       string `json:"effort"`
		Prompt       string `json:"prompt"`
	}
	if !decodeFlowBody(w, r, &req) {
		return
	}
	role, ok := roles.RoleForAgent(req.SubagentType)
	if !ok {
		jsonErr(w, http.StatusBadRequest, fmt.Sprintf("subagent_type %q is not a role agent", req.SubagentType))
		return
	}
	table, err := s.effectiveRoles()
	if err != nil {
		log.Printf("roles: check: %v", err)
		rolesLoadFailed(w, err)
		return
	}
	var f *flow.Flow
	if s.flows != nil && req.SessionID != "" {
		if f, err = s.flows.RunningForSession(req.SessionID); err != nil {
			log.Printf("roles: check: %v", err)
			jsonErr(w, http.StatusInternalServerError, "load flow failed")
			return
		}
	}
	v := roles.Check(table, roles.Launch{Role: role, Model: req.Model, Effort: req.Effort, Prompt: req.Prompt}, roles.ViewOf(f))
	if !v.Allow {
		json200(w, map[string]any{"allow": false, "reason": v.Reason})
		return
	}
	if v.Raised != "" {
		change := fmt.Sprintf("Zvýšený stupeň pre %s: %s → %s", role.Label(), v.From.Label(), v.Difficulty.Label())
		if err := s.flows.RecordRaise(req.SessionID, change, v.Raised); err != nil {
			log.Printf("roles: check: %v", err)
		}
	}
	s.recordRoleLaunch(RoleLaunch{SessionID: req.SessionID, ToolUseID: req.ToolUseID, Role: role, Tasks: v.Tasks,
		Final: v.Final, Difficulty: v.Difficulty, Model: req.Model, Effort: req.Effort, Raised: v.Raised, At: time.Now()})
	json200(w, map[string]any{"allow": true, "reason": ""})
}

// recordRoleLaunch keeps the newest maxRoleLaunches launches.
func (s *Server) recordRoleLaunch(l RoleLaunch) {
	s.roleLaunchesMu.Lock()
	defer s.roleLaunchesMu.Unlock()
	s.roleLaunches = append(s.roleLaunches, l)
	if n := len(s.roleLaunches) - maxRoleLaunches; n > 0 {
		s.roleLaunches = append([]RoleLaunch(nil), s.roleLaunches[n:]...)
	}
}

// linkRoleLaunch links the agent that started to its role launch and returns that launch:
// the launch the agent's result already linked it to, else the oldest unlinked launch of the
// session's role. ok is false for agents that are not role agents and when no launch is left.
func (s *Server) linkRoleLaunch(sessionID, agentType, agentID string) (RoleLaunch, bool) {
	role, ok := roles.RoleForAgent(agentType)
	if !ok {
		return RoleLaunch{}, false
	}
	s.roleLaunchesMu.Lock()
	defer s.roleLaunchesMu.Unlock()
	// A background agent's result can arrive before its start.
	for _, l := range s.roleLaunches {
		if l.AgentID == agentID {
			return l, true
		}
	}
	for i := range s.roleLaunches {
		if l := &s.roleLaunches[i]; l.AgentID == "" && l.SessionID == sessionID && l.Role == role {
			l.AgentID = agentID
			return *l, true
		}
	}
	return RoleLaunch{}, false
}

// relinkRoleLaunch links the launch of the session's Agent call toolUseID to agentID, the
// agent the call's result names; the start-time link only guessed it. A launch the guess gave
// agentID before is unlinked. It returns the launch and, when the launch was linked to
// another agent, that agent; ok is false when no launch has that tool_use_id.
func (s *Server) relinkRoleLaunch(sessionID, toolUseID, agentID string) (launch RoleLaunch, previous string, ok bool) {
	if toolUseID == "" {
		return RoleLaunch{}, "", false
	}
	s.roleLaunchesMu.Lock()
	defer s.roleLaunchesMu.Unlock()
	at := slices.IndexFunc(s.roleLaunches, func(l RoleLaunch) bool { return l.SessionID == sessionID && l.ToolUseID == toolUseID })
	if at < 0 {
		return RoleLaunch{}, "", false
	}
	for i := range s.roleLaunches {
		if i != at && s.roleLaunches[i].AgentID == agentID {
			s.roleLaunches[i].AgentID = ""
		}
	}
	l := &s.roleLaunches[at]
	if l.AgentID != agentID {
		previous, l.AgentID = l.AgentID, agentID
	}
	return *l, previous, true
}

// agentRoles returns the role launch linked to every agent, by agent id.
func (s *Server) agentRoles() map[string]*RoleLaunch {
	s.roleLaunchesMu.Lock()
	defer s.roleLaunchesMu.Unlock()
	out := map[string]*RoleLaunch{}
	for _, l := range s.roleLaunches {
		if l.AgentID != "" {
			out[l.AgentID] = &l
		}
	}
	return out
}
