package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// sessionUUIDPattern is the id of a Claude Code session. Anything else (a test id, a value that
// starts with "-") is never handed to `claude --resume`.
var sessionUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func validSessionUUID(id string) bool { return sessionUUIDPattern.MatchString(id) }

// outsideSessionMsg is the refusal for a Vedenie session that has no terminal of ours.
const outsideSessionMsg = "Relácia Vedenia mohla bežať mimo Stratusu. Ak ešte beží, najprv ju zavri."

// noTranscriptMsg is the refusal when Claude Code has already deleted the lead's transcript.
const noTranscriptMsg = "Prepis relácie Vedenia už neexistuje (Claude Code ho po čase maže). Začni nové Vedenie s plánom."

// bypassMode is the one permission mode that Claude Code does not restore on resume.
const bypassMode = "bypassPermissions"

// handleResumeFlow opens a lead terminal that resumes the Vedenie session of a running flow
// (`claude --resume`), for a Vedenie whose terminal or window has died. Claude Code keeps the
// session id on resume, so the flow stays attached to it. A forced resume (the session may
// still run outside the app) forks the session instead, so that the two do not share one.
// Resume restores the session's permission mode, so the roles table's mode is passed only
// when it is the bypass mode, which a resume does not restore.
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
	tab, running, err := s.runningLeadTab(f, live)
	if err != nil {
		log.Printf("resume flow %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "resume flow failed")
		return
	}
	if running {
		jsonErr(w, http.StatusConflict, runningLeadMsg(tab.Label))
		return
	}
	if leadTranscriptState(f) == transcriptMissing {
		jsonErrCode(w, http.StatusConflict, "no_transcript", noTranscriptMsg, nil)
		return
	}
	se, found, err := s.db.GetClaudeSession(f.LeadSession)
	if err != nil {
		log.Printf("resume flow %s: lead session: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "resume flow failed")
		return
	}
	if found && se.TerminalID == "" && !body.Force {
		jsonErrCode(w, http.StatusConflict, "outside", outsideSessionMsg, nil)
		return
	}

	opts, warnings, err := s.leadOptions(claude, "", live)
	if err != nil {
		log.Printf("resume flow %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "resume flow failed")
		return
	}
	opts.Command = resumeCommand(opts.Command, opts.PermissionMode, f.LeadSession, body.Force)
	opts.FlowID = f.ID
	id, err := s.createLeadTab(f, opts)
	if err != nil {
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

// resumeCommand turns a lead command into one that resumes the session, forking it when asked.
// `--permission-mode <mode>` stays only for the bypass mode: for any other mode the resumed
// session keeps the mode it had.
func resumeCommand(cmd []string, mode, session string, fork bool) []string {
	out := slices.Clone(cmd)
	if mode != bypassMode {
		if i := slices.Index(out, "--permission-mode"); i >= 0 && i+1 < len(out) {
			out = slices.Delete(out, i, i+2)
		}
	}
	out = append(out, "--resume", session)
	if fork {
		out = append(out, "--fork-session")
	}
	return out
}

// createLeadTab opens a lead terminal for the flow and points the flow at it. It holds leadMu
// from before the terminal exists until the flow names it, so that the SessionStart of the new
// session, which may arrive at once, waits in followLead and then finds the flow led from the
// new tab. The caller holds terminalsMu. The terminal is open once the flow could not be noted;
// that is only logged.
func (s *Server) createLeadTab(f *flow.Flow, opts terminal.CreateOptions) (string, error) {
	id := newTerminalID(opts.Kind)
	s.leadMu.Lock()
	defer s.leadMu.Unlock()
	if _, err := s.terminals.CreateWith(id, opts); err != nil {
		return "", fmt.Errorf("create lead terminal: %w", err)
	}
	if _, err := s.flows.NoteLead(f.ID, id, ""); err != nil {
		log.Printf("flow lead: note the new tab of flow %s: %v", f.ID, err)
	}
	return id, nil
}

// runningLeadTab returns the live tab where the flow's Vedenie runs: a lead terminal opened for
// the flow, the tab its lead session is bound to, or the tab the flow last saw it in.
func (s *Server) runningLeadTab(f *flow.Flow, live []terminal.Info) (terminal.Info, bool, error) {
	for _, t := range live {
		if t.Kind == terminal.KindLead && t.FlowID == f.ID {
			return t, true, nil
		}
	}
	tabs := []string{f.LeadTerminal}
	if f.LeadSession != "" {
		se, found, err := s.db.GetClaudeSession(f.LeadSession)
		if err != nil {
			return terminal.Info{}, false, fmt.Errorf("lead session of flow %s: %w", f.ID, err)
		}
		if found {
			tabs = append(tabs, se.TerminalID)
		}
	}
	for _, id := range tabs {
		if id == "" {
			continue
		}
		for _, t := range live {
			if t.ID == id {
				return t, true, nil
			}
		}
	}
	return terminal.Info{}, false, nil
}

// Transcript states of the flow's lead session.
const (
	transcriptOK      = "ok"
	transcriptMissing = "missing"
	transcriptUnknown = "unknown"
)

// leadTranscriptState says whether the lead session's transcript can still be read: unknown
// when the flow never learnt its path, missing when Claude Code has deleted the file.
func leadTranscriptState(f *flow.Flow) string {
	if f.LeadTranscript == "" {
		return transcriptUnknown
	}
	if _, err := os.Stat(f.LeadTranscript); errors.Is(err, fs.ErrNotExist) {
		return transcriptMissing
	}
	return transcriptOK
}
