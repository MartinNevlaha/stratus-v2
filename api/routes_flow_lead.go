package api

import (
	"log"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// handsOverFlow reports whether a session_start with this source is a new session in the
// tab (a clear, a fork, a fresh start) and not the same conversation going on (resume,
// compact), which keeps its session id.
func handsOverFlow(source string) bool {
	return source == "startup" || source == "clear" || source == "fork"
}

// followLead keeps a flow with the lead session running in its tab. It reads the main
// thread's session_start and stop events of a session in a terminal:
//  1. a session_start that opens a new session (startup, clear, fork) in a lead tab takes over
//     the running flow whose lead ran in that tab;
//  2. the lead session of its running flow gives the flow its tab and transcript.
//
// The events of a session and of its predecessor may arrive in any order, and a repeated
// event changes nothing. Best-effort: a failure is logged and the event is already recorded.
func (s *Server) followLead(in sessionEventInput) {
	if s.flows == nil || in.AgentID != "" || in.TerminalID == "" ||
		(in.Event != db.SessionEventStart && in.Event != db.SessionEventStop) {
		return
	}
	transcript := ""
	if in.TranscriptPath != "" && s.sessionTranscriptAllowed(in.TranscriptPath) {
		transcript = in.TranscriptPath
	}

	s.leadMu.Lock()
	defer s.leadMu.Unlock()
	if in.Event == db.SessionEventStart && handsOverFlow(in.Source) && s.isLeadTerminal(in.TerminalID) {
		f, err := s.flows.RunningLedFrom(in.TerminalID)
		switch {
		case err != nil:
			log.Printf("flow lead: flow led from tab %s: %v", in.TerminalID, err)
		case f != nil && f.LeadSession != in.SessionID:
			if _, err := s.flows.HandOverLead(f.ID, in.SessionID, transcript); err != nil {
				log.Printf("flow lead: hand over flow %s to session %s: %v", f.ID, in.SessionID, err)
			}
		}
	}
	f, err := s.flows.RunningForSession(in.SessionID)
	if err != nil {
		log.Printf("flow lead: flow of session %s: %v", in.SessionID, err)
		return
	}
	if f == nil || f.LeadSession != in.SessionID {
		return
	}
	if _, err := s.flows.NoteLead(f.ID, in.TerminalID, transcript); err != nil {
		log.Printf("flow lead: note the tab of flow %s: %v", f.ID, err)
	}
}

// isLeadTerminal reports whether a live terminal with this id is a lead's.
func (s *Server) isLeadTerminal(id string) bool {
	if s.terminals == nil {
		return false
	}
	for _, in := range s.terminals.List() {
		if in.ID == id {
			return in.Kind == terminal.KindLead
		}
	}
	return false
}
