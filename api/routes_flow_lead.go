package api

import (
	"encoding/json"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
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

// noPlanToContinueMsg is the refusal to start a fresh Vedenie for a flow without a plan.
const noPlanToContinueMsg = "flow nemá plán, s ktorým sa dá pokračovať"

// handleGetFlowLead reports the flow's Vedenie: its session, the tab it runs in, whether its
// transcript is still there, which decides whether the flow can be resumed, and the context size
// the session last reported.
func (s *Server) handleGetFlowLead(w http.ResponseWriter, r *http.Request) {
	f, err := s.flows.Get(r.PathValue("id"))
	if err != nil {
		flowError(w, "get flow lead", err)
		return
	}
	var live []terminal.Info
	if s.terminals != nil {
		live = s.terminals.List()
	}
	tab, running, err := s.runningLeadTab(f, live)
	if err != nil {
		log.Printf("flow lead: %v", err)
		jsonErr(w, http.StatusInternalServerError, "get flow lead failed")
		return
	}
	contextTokens := 0
	if f.LeadSession != "" {
		if contextTokens, err = s.db.SessionContextTokens(f.LeadSession); err != nil {
			log.Printf("flow lead: %v", err)
			jsonErr(w, http.StatusInternalServerError, "get flow lead failed")
			return
		}
	}
	json200(w, map[string]any{"session_id": f.LeadSession, "running": running,
		"terminal_id": tab.ID, "label": tab.Label, "transcript": leadTranscriptState(f),
		"context_tokens": contextTokens})
}

// handleStartFlowLead opens a fresh Vedenie for a running flow, told which plan to continue.
// Its first session takes the flow over (followLead, source startup).
func (s *Server) handleStartFlowLead(w http.ResponseWriter, r *http.Request) {
	f, err := s.flows.Get(r.PathValue("id"))
	if err != nil {
		flowError(w, "start flow lead", err)
		return
	}
	switch {
	case s.terminals == nil:
		jsonErr(w, http.StatusConflict, errNoTerminals.Error())
		return
	case f.Status != "running":
		jsonErr(w, http.StatusConflict, errFlowEnded.Error())
		return
	case f.PlanRel == "":
		jsonErr(w, http.StatusConflict, noPlanToContinueMsg)
		return
	}
	claude, err := s.lookClaude()
	if err != nil {
		log.Printf("start flow lead %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, claudeNotFoundMsg)
		return
	}

	s.terminalsMu.Lock()
	defer s.terminalsMu.Unlock()
	live := s.terminals.List()
	tab, running, err := s.runningLeadTab(f, live)
	if err != nil {
		log.Printf("start flow lead %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "start flow lead failed")
		return
	}
	if running {
		jsonErr(w, http.StatusConflict, runningLeadMsg(tab.Label))
		return
	}

	opts, warnings, err := s.leadOptions(claude, "", live)
	if err != nil {
		log.Printf("start flow lead %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "start flow lead failed")
		return
	}
	opts.Command = append(opts.Command, continuePrompt(f, s.projectRoot))
	opts.FlowID = f.ID
	id, err := s.createLeadTab(f, opts)
	if err != nil {
		log.Printf("start flow lead %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "create terminal failed")
		return
	}
	s.hub.BroadcastJSON("terminals_changed", map[string]string{"id": id})
	if warnings == nil {
		warnings = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"terminal_id": id, "label": opts.Label, "warnings": warnings})
}

// continuePrompt is the one-line task of a fresh Vedenie: continue the flow's plan, from its SDD
// ledger when there is one.
func continuePrompt(f *flow.Flow, root string) string {
	// A control character of the title (ESC, Ctrl-C) would act as a key in the terminal.
	oneLine := func(text string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, text)
	}
	var b strings.Builder
	b.WriteString("Pokračuj vo flowe „" + oneLine(f.Title) + "“ (id " + f.ID + "). Plán: " + f.PlanRel + ".")
	if f.LedgerPath != "" {
		ledger := f.LedgerPath
		if rel, err := filepath.Rel(root, ledger); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			ledger = rel
		}
		b.WriteString(" Záznam SDD: " + ledger + ".")
	}
	if f.Approval != nil && !f.Approval.Stale {
		b.WriteString(" Použi superpowers:subagent-driven-development a pokračuj prvou nedokončenou úlohou.")
	} else {
		b.WriteString(" Plán ešte nie je schválený: dokonči ho a požiadaj o schválenie cez flow_approve.")
	}
	return b.String()
}
