package api

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

const (
	// ptyClear is what the lead's input gets: Ctrl-U drops whatever is typed, then the command.
	ptyClear = "\x15/clear"
	ptyEnter = "\r"

	defaultClearEnterDelay   = 150 * time.Millisecond
	defaultClearAdoptTimeout = 10 * time.Second
	clearAdoptStep           = 100 * time.Millisecond

	freshNoPlanMsg   = "flow nemá schválený plán"
	freshNoTabMsg    = "Vedenie tohto flowu nebeží v záložke."
	freshBusyMsg     = "Vedenie práve pracuje alebo čaká na tvoju odpoveď. Skús to, keď dokončí ťah."
	freshInFlightMsg = "Čistý kontext sa už pripravuje."
	freshNotSeenMsg  = "Relácia sa po /clear neohlásila; pokračovací prompt som neposlal."
)

// handleFreshContext types /clear into the flow's Vedenie while its session is idle. A running flow
// then waits until the new session takes it over (followLead) and gets the prompt to continue the
// plan; an ended flow only has its context cleared.
func (s *Server) handleFreshContext(w http.ResponseWriter, r *http.Request) {
	f, err := s.flows.Get(r.PathValue("id"))
	if err != nil {
		flowError(w, "fresh context", err)
		return
	}
	if s.terminals == nil {
		jsonErr(w, http.StatusConflict, errNoTerminals.Error())
		return
	}
	// Never leadMu: followLead takes it for the hand-over this request waits for.
	if !s.beginFresh(f.ID) {
		jsonErr(w, http.StatusConflict, freshInFlightMsg)
		return
	}
	defer s.endFresh(f.ID)

	running := f.Status == "running"
	if running && (f.Approval == nil || f.Approval.Stale) {
		jsonErr(w, http.StatusConflict, freshNoPlanMsg)
		return
	}
	// The check and the write follow each other at once, so that a turn does not start in between.
	tab, refusal, err := s.idleLeadTab(f)
	if err != nil {
		log.Printf("fresh context %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "fresh context failed")
		return
	}
	if refusal != "" {
		jsonErr(w, http.StatusConflict, refusal)
		return
	}
	if err := s.terminals.Write(tab.ID, []byte(ptyClear)); err != nil {
		s.freshWriteError(w, f.ID, err)
		return
	}
	// The pause lets the TUI take the text as a command before Enter.
	time.Sleep(cmp.Or(s.clearEnterDelay, defaultClearEnterDelay))
	if err := s.terminals.Write(tab.ID, []byte(ptyEnter)); err != nil {
		s.freshWriteError(w, f.ID, err)
		return
	}
	reply := map[string]any{"terminal_id": tab.ID, "label": tab.Label, "continued": false}
	if !running {
		json200(w, reply)
		return
	}

	next, err := s.awaitHandOver(r, f)
	switch {
	case errors.Is(err, errFlowEnded):
		jsonErr(w, http.StatusConflict, errFlowEnded.Error())
		return
	case err != nil:
		log.Printf("fresh context %s: %v", f.ID, err)
		jsonErrCode(w, http.StatusConflict, "not_adopted", freshNotSeenMsg, nil)
		return
	}
	if err := s.terminals.Write(tab.ID, []byte(continuePrompt(next, s.projectRoot))); err != nil {
		s.freshWriteError(w, f.ID, err)
		return
	}
	time.Sleep(cmp.Or(s.clearEnterDelay, defaultClearEnterDelay))
	if err := s.terminals.Write(tab.ID, []byte(ptyEnter)); err != nil {
		s.freshWriteError(w, f.ID, err)
		return
	}
	reply["continued"] = true
	json200(w, reply)
}

// beginFresh marks the flow as being cleared; false when it already is.
func (s *Server) beginFresh(flowID string) bool {
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	if s.freshing[flowID] {
		return false
	}
	if s.freshing == nil {
		s.freshing = map[string]bool{}
	}
	s.freshing[flowID] = true
	return true
}

func (s *Server) endFresh(flowID string) {
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	delete(s.freshing, flowID)
}

// freshWriteError answers a failed write into the terminal.
func (s *Server) freshWriteError(w http.ResponseWriter, flowID string, err error) {
	if errors.Is(err, terminal.ErrNotFound) {
		jsonErr(w, http.StatusConflict, freshNoTabMsg)
		return
	}
	log.Printf("fresh context %s: %v", flowID, err)
	jsonErr(w, http.StatusInternalServerError, "write to terminal failed")
}

// idleLeadTab returns the live tab that runs the flow's lead session when that session is idle.
// Otherwise it returns the refusal to show. The session is idle when its turn is over (idle, or
// waiting only for the next prompt) and no question or permission of it is open.
func (s *Server) idleLeadTab(f *flow.Flow) (tab terminal.Info, refusal string, err error) {
	if f.LeadTerminal == "" || f.LeadSession == "" {
		return terminal.Info{}, freshNoTabMsg, nil
	}
	found := false
	for _, in := range s.terminals.List() {
		if in.ID == f.LeadTerminal && in.Kind == terminal.KindLead {
			tab, found = in, true
			break
		}
	}
	if !found {
		return terminal.Info{}, freshNoTabMsg, nil
	}
	latest, err := s.latestSessionOf(tab.ID)
	if err != nil {
		return terminal.Info{}, "", err
	}
	if latest == nil || latest.SessionID != f.LeadSession {
		return terminal.Info{}, freshNoTabMsg, nil
	}
	idle := latest.State == "idle" || (latest.State == "waiting" && latest.WaitingType == "idle_prompt")
	if !idle {
		return terminal.Info{}, freshBusyMsg, nil
	}
	for _, wt := range s.openWaits() {
		if wt.SessionID == latest.SessionID || wt.TerminalID == tab.ID {
			return terminal.Info{}, freshBusyMsg, nil
		}
	}
	return tab, "", nil
}

// latestSessionOf returns the most recently updated session of the terminal, nil when it has none.
func (s *Server) latestSessionOf(terminalID string) (*db.ClaudeSession, error) {
	sessions, err := s.db.ListClaudeSessions(time.Now().Add(-sessionListWindow))
	if err != nil {
		return nil, fmt.Errorf("sessions of terminal %s: %w", terminalID, err)
	}
	var latest *db.ClaudeSession
	var at time.Time
	for i := range sessions {
		se := &sessions[i]
		if se.TerminalID != terminalID {
			continue
		}
		updated, _ := time.Parse(time.RFC3339Nano, se.UpdatedAt)
		if latest == nil || updated.After(at) {
			latest, at = se, updated
		}
	}
	return latest, nil
}

// awaitHandOver waits until the flow's lead session is another one (the new session reported
// itself) and returns the flow then. It gives up at clearAdoptTimeout, when the request is
// cancelled, and with errFlowEnded when the flow ends meanwhile.
func (s *Server) awaitHandOver(r *http.Request, f *flow.Flow) (*flow.Flow, error) {
	timeout := time.NewTimer(cmp.Or(s.clearAdoptTimeout, defaultClearAdoptTimeout))
	defer timeout.Stop()
	tick := time.NewTicker(clearAdoptStep)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil, fmt.Errorf("wait for the new session of flow %s: %w", f.ID, r.Context().Err())
		case <-timeout.C:
			return nil, fmt.Errorf("wait for the new session of flow %s: timed out", f.ID)
		case <-tick.C:
			cur, err := s.flows.Get(f.ID)
			if err != nil {
				return nil, fmt.Errorf("wait for the new session: %w", err)
			}
			if cur.Status != "running" {
				return nil, errFlowEnded
			}
			if cur.LeadSession != f.LeadSession {
				return cur, nil
			}
		}
	}
}
