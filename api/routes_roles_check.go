package api

import (
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// maxRoleLaunches is how many allowed launches of role agents the server remembers.
const maxRoleLaunches = 500

// RoleLaunch is an allowed launch of a role agent, as the check saw it.
type RoleLaunch struct {
	SessionID  string          `json:"session_id"`
	ToolUseID  string          `json:"tool_use_id"`
	Role       roles.Role      `json:"role"`
	Tasks      []int           `json:"tasks,omitempty"`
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
		jsonErr(w, http.StatusInternalServerError, "load roles failed")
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
		Difficulty: v.Difficulty, Model: req.Model, Effort: req.Effort, Raised: v.Raised, At: time.Now()})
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
