package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

const (
	coordinatorLabel = "Koordinátor"
	// coordinatorAgent is the agent definition the coordinator session runs as.
	coordinatorAgent = "koordinator"
	// coordinatorRole is the STRATUS_ROLE of a coordinator session.
	coordinatorRole = "coordinator"
	// maxCoordinatorName caps the Remote Control and session name of a coordinator, in runes.
	maxCoordinatorName = 60
	// maxReadyError caps the setup error a coordinator terminal reports, in runes.
	maxReadyError = 500
	// coordinatorServerError is the reason shown for a start that failed inside the server.
	coordinatorServerError = "chyba servera, podrobnosti sú v jeho logu"
)

// The reasons a coordinator does not start, worded for the user and for Vedenie.
var (
	errNotApproved    = errors.New("plán nie je schválený alebo sa po schválení zmenil")
	errNoPlan         = errors.New("flow nemá plán")
	errFlowEnded      = errors.New("flow už skončil")
	errClaudeNotFound = errors.New("claude sa nenašiel na PATH ani v ~/.local/bin")
	errNoTerminals    = errors.New("terminály nie sú k dispozícii")
)

// errCoordinatorRunning refuses a second coordinator for a flow; it names the tab of the one
// that runs.
type errCoordinatorRunning struct{ label string }

func (e errCoordinatorRunning) Error() string {
	return "Koordinátor už beží v záložke „" + e.label + "“"
}

// coordinatorReason is the reason a start failed and whether it is one of the known ones
// above; any other error is a server error, logged where it happened.
func coordinatorReason(err error) (string, bool) {
	var running errCoordinatorRunning
	if errors.As(err, &running) {
		return running.Error(), true
	}
	for _, known := range []error{errNotApproved, errNoPlan, errFlowEnded, errClaudeNotFound, errNoTerminals} {
		if errors.Is(err, known) {
			return known.Error(), true
		}
	}
	return coordinatorServerError, false
}

// coordinatorName is the Remote Control and session name of a flow's coordinator.
func coordinatorName(title string) string {
	return strings.TrimSpace(cutRunes(coordinatorLabel+" · "+title, maxCoordinatorName))
}

// coordinatorPrompt is the first prompt of a coordinator session. leadName is the Remote
// Control name of the lead session, "" when it is not known.
func coordinatorPrompt(planPath, flowID, leadName string) string {
	p := "Zrealizuj schválený plán " + planPath + " skillom superpowers:subagent-driven-development. Flow: " + flowID + ". "
	if leadName == "" {
		return p + "Keď Realizácia skončí, pošli výsledok relácii Vedenia tohto projektu; nájdeš ju cez ListAgents."
	}
	return p + "Keď Realizácia skončí, pošli výsledok relácii „" + leadName + "“ správou cez SendMessage."
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// coordinatorSetting is the coordinator's model, effort and mode from the roles table. A table
// that cannot be read, an empty model or a mode Claude Code does not know falls back to the
// default, so a hand-edited file never reaches the command line. A bypass mode the cell does not
// allow becomes default, with a warning for the user.
func (s *Server) coordinatorSetting() (roles.Setting, []string) {
	def := *roles.Default().Coordinator
	c := def
	if table, err := s.effectiveRoles(); err != nil {
		log.Printf("coordinator: %v; starting with the default setting", err)
	} else {
		c = *table.Coordinator
	}
	if c.Model == "" {
		log.Printf("coordinator: the roles table names no model; using %s", def.Model)
		c.Model = def.Model
	}
	if !slices.Contains(roles.Modes, c.Mode) {
		log.Printf("coordinator: unknown permission mode %q in the roles table; using %s", c.Mode, def.Mode)
		c.Mode = def.Mode
	}
	var warnings []string
	if c.Mode == roles.BypassMode && !c.BypassAllowed() {
		log.Printf("coordinator: the roles table sets the bypass mode without allow_bypass; using default")
		c.Mode = "default"
		warnings = append(warnings, "Režim bez povolení nie je v tabuľke rolí povolený, Koordinátor beží v režime default.")
	}
	return c, warnings
}

// startedCoordinator is a coordinator terminal that has started and the warnings to show the user.
type startedCoordinator struct {
	terminal.Info
	Warnings []string
}

// leadSessionName is the Remote Control name of the flow's lead session: the name its lead
// terminal was launched with. A terminal of an older server has none stored; its name is then the
// label and the project folder. It is "" when the session or its terminal is not known.
func (s *Server) leadSessionName(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	se, ok, err := s.db.GetClaudeSession(sessionID)
	if err != nil {
		log.Printf("coordinator: lead session: %v", err)
		return ""
	}
	if !ok || se.TerminalID == "" {
		return ""
	}
	for _, in := range s.terminals.List() {
		if in.ID == se.TerminalID && in.Kind == terminal.KindLead {
			if in.SessionName != "" {
				return in.SessionName
			}
			return in.Label + " · " + filepath.Base(s.projectRoot)
		}
	}
	return ""
}

// startCoordinator opens the coordinator terminal of the approved flow f. The terminal runs
// `stratus coordinator-run`, which prepares the flow's worktree and then starts claude as the
// koordinator agent with the plan. One coordinator runs per flow.
func (s *Server) startCoordinator(f *flow.Flow) (startedCoordinator, error) {
	if s.terminals == nil {
		return startedCoordinator{}, errNoTerminals
	}
	// One start at a time: the live check and the create must not interleave (two approvals
	// would start two coordinators), and labels stay unique across lead and coordinator starts.
	s.terminalsMu.Lock()
	defer s.terminalsMu.Unlock()
	if live, ok := s.terminals.LiveForFlow(f.ID); ok {
		return startedCoordinator{}, errCoordinatorRunning{label: live.Label}
	}
	if f.Status != "running" {
		return startedCoordinator{}, errFlowEnded
	}
	if f.Approval == nil || f.Approval.Stale {
		return startedCoordinator{}, errNotApproved
	}
	plan := f.PlanPath
	if plan == "" && f.PlanRel != "" {
		plan = filepath.Join(s.projectRoot, f.PlanRel)
	}
	if plan == "" {
		return startedCoordinator{}, errNoPlan
	}
	claude, err := s.lookClaude()
	if err != nil {
		return startedCoordinator{}, fmt.Errorf("start coordinator: %w: %v", errClaudeNotFound, err)
	}
	exe, err := s.executable()
	if err != nil {
		return startedCoordinator{}, fmt.Errorf("start coordinator: find the stratus binary: %w", err)
	}

	c, warnings := s.coordinatorSetting()
	label := nextLabel(coordinatorLabel, liveOfKind(s.terminals.List(), terminal.KindCoordinator))
	name := coordinatorName(f.Title)
	// The lead's command line with the agent after the binary and the prompt at the end.
	lead := leadCommand(claude, name, c.Mode, c)
	command := append([]string{exe, "coordinator-run", "--flow", f.ID, "--", claude, "--agent", coordinatorAgent}, lead[1:]...)
	command = append(command, coordinatorPrompt(plan, f.ID, s.leadSessionName(f.LeadSession)))
	env := append(s.sessionEnv("coordinator"), "STRATUS_FLOW_ID="+f.ID,
		"CLAUDE_CODE_DISABLE_WORKFLOWS=1", "CLAUDE_CODE_DISABLE_FAST_MODE=1")
	opts := terminal.CreateOptions{Kind: terminal.KindCoordinator, Label: label, PermissionMode: c.Mode,
		Command: command, Unset: leadUnset(os.Environ()), Env: env, FlowID: f.ID, Model: c.Model, Effort: c.Effort,
		NoBypass: !c.BypassAllowed()}
	id := newTerminalID(opts.Kind)
	if _, err := s.terminals.CreateWith(id, opts); err != nil {
		return startedCoordinator{}, fmt.Errorf("start coordinator: %w", err)
	}
	s.hub.BroadcastJSON("terminals_changed", map[string]string{"id": id})
	info := terminal.Info{ID: id, Kind: opts.Kind, Label: label, PermissionMode: c.Mode, FlowID: f.ID, Model: c.Model, Effort: c.Effort,
		NoBypass: opts.NoBypass}
	return startedCoordinator{Info: info, Warnings: warnings}, nil
}

// launchCoordinator starts the coordinator of f and records on the flow the start or why it
// failed. A refusal (one runs already, the plan is not approved, the flow ended) records
// nothing. It returns the flow as stored afterwards, the terminal and the start's error.
func (s *Server) launchCoordinator(f *flow.Flow) (*flow.Flow, startedCoordinator, error) {
	info, err := s.startCoordinator(f)
	var rec flow.CoordinatorInfo
	var running errCoordinatorRunning
	switch {
	case err == nil:
		rec = flow.CoordinatorInfo{TerminalID: info.ID, Label: info.Label}
	case errors.As(err, &running), errors.Is(err, errNotApproved), errors.Is(err, errFlowEnded):
		return f, info, err
	default:
		log.Printf("coordinator: flow %s: %v", f.ID, err)
		reason, _ := coordinatorReason(err)
		rec = flow.CoordinatorInfo{Error: reason}
	}
	stored, recErr := s.flows.SetCoordinator(f.ID, rec)
	if recErr != nil {
		log.Printf("coordinator: record on flow %s: %v", f.ID, recErr)
		return f, info, err
	}
	return stored, info, err
}

// handleStartCoordinator starts the coordinator of an approved flow on the user's request.
func (s *Server) handleStartCoordinator(w http.ResponseWriter, r *http.Request) {
	f, err := s.flows.Get(r.PathValue("id"))
	if err != nil {
		flowError(w, "start coordinator", err)
		return
	}
	_, info, err := s.launchCoordinator(f)
	if err != nil {
		reason, known := coordinatorReason(err)
		if !known {
			jsonErr(w, http.StatusInternalServerError, "start coordinator failed")
			return
		}
		jsonErr(w, http.StatusConflict, reason)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	warnings := info.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"terminal_id": info.ID, "label": info.Label, "warnings": warnings})
}

// handleCoordinatorReady records how `stratus coordinator-run` prepared the flow's worktree:
// the worktree and its branch, or the error that stopped the coordinator.
func (s *Server) handleCoordinatorReady(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Worktree string `json:"worktree"`
		Branch   string `json:"branch"`
		Error    string `json:"error"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	var f *flow.Flow
	var err error
	if reason := strings.TrimSpace(in.Error); reason != "" {
		f, err = s.flows.SetCoordinator(r.PathValue("id"), flow.CoordinatorInfo{Error: cutRunes(reason, maxReadyError)})
	} else {
		f, err = s.flows.SetWorktree(r.PathValue("id"), in.Worktree, in.Branch)
	}
	if err != nil {
		flowError(w, "record coordinator worktree", err)
		return
	}
	json200(w, withoutContents(f))
}

// attachCoordinatorSession joins a session that starts as a flow's coordinator to the flow and
// records it as the coordinator's session, so the agents it runs find the flow. Any other
// session, and a flow that is unknown or ended, are ignored: the session starts either way.
func (s *Server) attachCoordinatorSession(in sessionEventInput) {
	if in.Role != coordinatorRole || in.FlowID == "" || s.flows == nil {
		return
	}
	if _, err := s.flows.AttachCoordinatorSession(in.FlowID, in.SessionID); err != nil {
		log.Printf("coordinator: attach session to flow %s: %v", in.FlowID, err)
	}
}

// coordinatorWaitLimit is how long an agent of the coordinator may show no activity and still
// count as running for the nudge. An agent whose stop was never reported (stopped, the server
// restarted) would otherwise hold back reminders for the rest of the session; the limit is
// longer than staleAgentAfter because one long command of an agent reports nothing while it runs.
const coordinatorWaitLimit = time.Hour

// handleNudge answers a stopping session whether its stop is blocked with a reminder of the
// plan tasks left, and why. The flow is the session's running one. Vedenie (the flow's lead
// session) is reminded when the user approved the plan and no Koordinátor runs for it; the
// Koordinátor is reminded when its session is the flow's. No session is reminded while an
// agent it started still runs or it has an open wait (a stop to wait for a result or an
// answer), nor twice without a tool call of its main thread in between: a second stop after a
// reminder means the user wants to stop.
func (s *Server) handleNudge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID string `json:"session_id"`
	}
	if !decodeFlowBody(w, r, &in) {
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
	pass := func() { json200(w, map[string]any{"block": false, "reason": ""}) }
	f, err := s.flows.RunningForSession(in.SessionID)
	if err != nil {
		flowError(w, "remind", err)
		return
	}
	who := reminderAddressee(f, in.SessionID)
	if who == "" {
		pass()
		return
	}
	for _, wt := range s.openWaits() {
		if wt.SessionID == in.SessionID {
			pass()
			return
		}
	}
	agents, err := s.db.ListWorkflowAgents(f.ID)
	if err != nil {
		log.Printf("remind: list agents of flow %s: %v", f.ID, err)
		jsonErr(w, http.StatusInternalServerError, "list agents failed")
		return
	}
	for _, a := range agents {
		last, err := time.Parse("2006-01-02T15:04:05.000Z", a.LastActivity)
		if a.Status == "running" && a.SessionID == in.SessionID && err == nil && time.Since(last) <= coordinatorWaitLimit {
			pass()
			return
		}
	}
	if !s.markReminded(in.SessionID) {
		pass()
		return
	}
	reason, ok, err := s.flows.Remind(f.ID, who)
	if err != nil {
		s.clearReminded(in.SessionID)
		flowError(w, "remind", err)
		return
	}
	answer := map[string]any{"block": ok, "reason": reason}
	if !ok {
		if v := s.verifyOffer(f.ID); v != nil {
			answer["verify"] = v // the session stays marked: no second offer before its next tool call
		} else {
			s.clearReminded(in.SessionID)
		}
	}
	json200(w, answer)
}

// verifyOffer tells the stop hook that a verification is due once all plan tasks are done: only
// the flow's id. The command stays out of the answer, the hook runs the one in the project's own
// .stratus.json. It is nil when no command is set, the reminders of the flow are off, the plan
// has tasks left, or the verification passed or has failed flow.MaxVerifyFailures times in a
// row. The session stays marked as reminded, so a stop right after a failed run passes, as for a
// reminder; the failure count of the flow bounds the reruns.
func (s *Server) verifyOffer(flowID string) map[string]any {
	var cfg config.VerifyConfig
	_ = config.WithWriteLock(func() error { // read while no config save is running
		cfg = s.cfg.Verify
		return nil
	})
	if cfg.Command == "" {
		return nil
	}
	f, err := s.flows.Get(flowID)
	if err != nil {
		log.Printf("verify: read flow %s: %v", flowID, err)
		return nil
	}
	if f.Status != "running" || (f.Reminders != nil && f.Reminders.Off) || !f.VerifyDue() {
		return nil
	}
	return map[string]any{"flow_id": f.ID}
}

// handleRecordVerify stores the result of a verify run the stop hook made for the flow's Vedenie
// or Koordinátor session. Body: {"session_id","ok","exit_code","output_tail"}.
func (s *Server) handleRecordVerify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID  string `json:"session_id"`
		OK         *bool  `json:"ok"`
		ExitCode   int    `json:"exit_code"`
		OutputTail string `json:"output_tail"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	if in.SessionID == "" || len(in.SessionID) > sessionIDMaxBytes {
		jsonErr(w, http.StatusBadRequest, "session_id is required and at most 200 bytes")
		return
	}
	if in.OK == nil {
		jsonErr(w, http.StatusBadRequest, "ok is required (true or false)")
		return
	}
	id := r.PathValue("id")
	f, err := s.flows.Get(id)
	if err != nil {
		flowError(w, "record verify", err)
		return
	}
	if reminderAddressee(f, in.SessionID) == "" {
		jsonErr(w, http.StatusConflict, "session is neither the Vedenie nor the Koordinátor of the flow")
		return
	}
	f, err = s.flows.RecordVerify(id, *in.OK, in.OutputTail)
	if err != nil {
		flowError(w, "record verify", err)
		return
	}
	json200(w, withoutContents(f))
}

// reminderAddressee says whom a reminder to the stopping session is for in the flow's history
// (Koordinátorovi, Vedeniu), or "" when the session gets none.
func reminderAddressee(f *flow.Flow, sessionID string) string {
	switch {
	case f == nil:
		return ""
	case f.Coordinator != nil && f.Coordinator.SessionID == sessionID:
		return "Koordinátorovi"
	case f.LeadSession == sessionID && f.Approval != nil && !f.Approval.Stale &&
		(f.Coordinator == nil || f.Coordinator.TerminalID == ""):
		return "Vedeniu"
	}
	return ""
}

// markReminded notes that the session is about to be reminded; it reports false when it already
// was since its last main-thread tool call.
func (s *Server) markReminded(sessionID string) bool {
	s.remindedMu.Lock()
	defer s.remindedMu.Unlock()
	if s.reminded[sessionID] {
		return false
	}
	if s.reminded == nil {
		s.reminded = map[string]bool{}
	}
	s.reminded[sessionID] = true
	return true
}

// clearReminded forgets that the session was reminded: it called a tool, or no reminder went out.
func (s *Server) clearReminded(sessionID string) {
	s.remindedMu.Lock()
	defer s.remindedMu.Unlock()
	delete(s.reminded, sessionID)
}
