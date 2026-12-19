package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"

	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// sessionUUIDPattern is the id of a Claude Code session. Anything else (a test id, a value that
// starts with "-") is never handed to `claude --resume`.
var sessionUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func validSessionUUID(id string) bool { return sessionUUIDPattern.MatchString(id) }

// outsideSessionMsg is the refusal for a Vedenie session that has no terminal of ours.
const outsideSessionMsg = "Relácia Vedenia mohla bežať mimo Stratusu. Ak ešte beží, najprv ju zavri."

// handleResumeFlow opens a lead terminal that resumes the Vedenie session of a running flow
// (`claude --resume`), for a Vedenie whose terminal or window has died. Claude Code keeps the
// session id on resume, so the flow stays attached to it.
func (s *Server) handleResumeFlow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFlowBody)
	if err := decodeBody(r, &body); err != nil && !errors.Is(err, io.EOF) {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	f, err := s.flows.Get(r.PathValue("id"))
	if err != nil {
		flowError(w, "resume flow", err)
		return
	}
	switch {
	case s.terminals == nil:
		jsonErr(w, http.StatusConflict, errNoTerminals.Error())
		return
	case f.Status != "running":
		jsonErr(w, http.StatusConflict, errFlowEnded.Error())
		return
	case !validSessionUUID(f.LeadSession):
		jsonErr(w, http.StatusConflict, "flow nemá reláciu Vedenia, ktorá sa dá obnoviť")
		return
	}
	claude, err := s.lookClaude()
	if err != nil {
		log.Printf("resume flow %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, claudeNotFoundMsg)
		return
	}

	// One create at a time: the live check and the create must not interleave, or a double click
	// would open two Vedenia before the first one registers its session.
	s.terminalsMu.Lock()
	defer s.terminalsMu.Unlock()
	live := s.terminals.List()
	for _, t := range live {
		if t.Kind == terminal.KindLead && t.FlowID == f.ID {
			jsonErr(w, http.StatusConflict, runningLeadMsg(t.Label))
			return
		}
	}
	se, found, err := s.db.GetClaudeSession(f.LeadSession)
	if err != nil {
		log.Printf("resume flow %s: lead session: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "resume flow failed")
		return
	}
	if found && se.TerminalID != "" {
		for _, t := range live {
			if t.ID == se.TerminalID {
				jsonErr(w, http.StatusConflict, runningLeadMsg(t.Label))
				return
			}
		}
	}
	if found && se.TerminalID == "" && !body.Force {
		jsonErrCode(w, http.StatusConflict, "outside", outsideSessionMsg, nil)
		return
	}

	opts, warnings := s.leadOptions(claude, "", live)
	opts.Command = append(opts.Command, "--resume", f.LeadSession)
	opts.FlowID = f.ID
	id := newTerminalID(opts.Kind)
	if _, err := s.terminals.CreateWith(id, opts); err != nil {
		log.Printf("resume flow %s: %v", f.ID, err)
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

// runningLeadMsg is the refusal for a Vedenie that already runs in the tab.
func runningLeadMsg(label string) string {
	return "Vedenie už beží v záložke „" + label + "“"
}
