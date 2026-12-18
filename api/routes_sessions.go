package api

import (
	"net/http"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
)

const (
	sessionEventBodyLimit = 64 << 10
	sessionIDMaxBytes     = 200
	sessionListWindow     = 24 * time.Hour

	// eventSubagentStop is a session event only for the waits: it never reaches the session row.
	eventSubagentStop = "subagent_stop"
)

// sessionEventInput is posted by the Claude Code hooks.
type sessionEventInput struct {
	Event          string `json:"event"`
	SessionID      string `json:"session_id"`
	TerminalID     string `json:"terminal_id"`
	PermissionMode string `json:"permission_mode"`
	WaitingType    string `json:"waiting_type"`
	Message        string `json:"message"`
	Error          string `json:"error"`
	ToolName       string `json:"tool_name"`
	AgentID        string `json:"agent_id"`
	// Role and FlowID come from the session's environment: the role Stratus started it for
	// and, for a coordinator, the flow it carries out.
	Role   string `json:"role"`
	FlowID string `json:"flow_id"`
}

// handleSessionEvent folds a hook event into the session's state and broadcasts the new
// state when something changed.
func (s *Server) handleSessionEvent(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, sessionEventBodyLimit)
	var in sessionEventInput
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.Event != eventSubagentStop && !db.ValidSessionEvent(in.Event) {
		jsonErr(w, http.StatusBadRequest, "unknown event")
		return
	}
	if in.SessionID == "" {
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	if len(in.SessionID) > sessionIDMaxBytes {
		jsonErr(w, http.StatusBadRequest, "session_id is too long")
		return
	}
	if in.Event == eventSubagentStop {
		// A subagent ended: what it still waited for is over. The lead session's state is untouched.
		s.closeWaitsForEvent(in.Event, in.SessionID, in.AgentID, "")
		json200(w, map[string]any{"changed": false})
		return
	}
	session, changed, err := s.db.ApplySessionEvent(db.SessionEvent{
		Event: in.Event, SessionID: in.SessionID, TerminalID: in.TerminalID,
		PermissionMode: in.PermissionMode, WaitingType: in.WaitingType,
		Message: in.Message, Error: in.Error,
	}, time.Now())
	// The event is valid, so what it ended is over whether or not the session row was updated.
	s.closeWaitsForEvent(in.Event, in.SessionID, in.AgentID, in.ToolName)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "record session event failed")
		return
	}
	if changed {
		s.hub.BroadcastJSON("session_state", session)
	}
	if in.Event == db.SessionEventStart {
		s.attachCoordinatorSession(in)
	}
	json200(w, map[string]any{"changed": changed})
}

// handleListClaudeSessions returns the sessions bound to a terminal and recently active unbound ones.
func (s *Server) handleListClaudeSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.db.ListClaudeSessions(time.Now().Add(-sessionListWindow))
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "list sessions failed")
		return
	}
	if sessions == nil {
		sessions = []db.ClaudeSession{}
	}
	if s.terminals != nil {
		labels := map[string]string{}
		for _, in := range s.terminals.List() {
			labels[in.ID] = in.Label
		}
		for i := range sessions {
			sessions[i].TerminalLabel = labels[sessions[i].TerminalID]
		}
	}
	json200(w, map[string]any{"sessions": sessions})
}
