package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// terminalControl is the part of terminal.Manager the terminals API uses.
type terminalControl interface {
	CreateWith(id string, opts terminal.CreateOptions) (*terminal.Session, error)
	List() []terminal.Info
	LiveForFlow(flowID string) (terminal.Info, bool)
	Close(id string) error
	Write(id string, data []byte) error
}

const (
	leadLabel     = "Vedenie"
	shellLabel    = "Terminál"
	openCodeLabel = "OpenCode"

	claudeNotFoundMsg   = "claude not found: install Claude Code or put it on PATH"
	openCodeNotFoundMsg = "opencode not found: install OpenCode or put it on PATH"

	openCodeNoPluginWarning   = "Správy medzi reláciami nebudú fungovať: v projekte chýba plugin pre OpenCode. Spusti stratus refresh."
	openCodeNoRegisterWarning = "Reláciu OpenCode sa nepodarilo prihlásiť do správ."
)

// leadModes are the permission modes a lead terminal may start in.
var leadModes = roles.Modes

// rcBlockers are the environment variables that stop Remote Control from working.
// ANTHROPIC_BASE_URL blocks it too unless it points at api.anthropic.com; see blocksRemoteControl.
var rcBlockers = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_BASE_URL",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC",
	"CLAUDE_CODE_DISABLE_FEATURE_FLAGS",
	"CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_VERTEX",
	"CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDECODE",
}

// nestedSessionVar only marks a nested Claude session. A lead drops it silently: it is not
// a Remote Control blocker, so neither the warnings nor the settings check name it.
const nestedSessionVar = "CLAUDECODE"

// blocksRemoteControl reports whether name set to value stops Remote Control from working.
func blocksRemoteControl(name, value string) bool {
	if !slices.Contains(rcBlockers, name) {
		return false
	}
	if name != "ANTHROPIC_BASE_URL" {
		return true
	}
	u, err := url.Parse(value)
	return err != nil || u.Hostname() != "api.anthropic.com"
}

// bypassNotAllowedMsg is the refusal of a lead request for the bypass mode while the roles table
// does not allow it.
const bypassNotAllowedMsg = "Režim bez povolení treba najprv povoliť v tabuľke rolí (Tím → Vedenie)."

// errBypassNotAllowed is leadOptions' refusal of a requested bypass mode the lead cell does not allow.
var errBypassNotAllowed = errors.New(bypassNotAllowedMsg)

// leadCommand is the command line of a lead terminal. The switch to the bypass mode
// (--allow-dangerously-skip-permissions) is on it only when the cell allows it.
func leadCommand(claudeBin, rcName, mode string, lead roles.Setting) []string {
	cmd := []string{claudeBin, "--model", lead.Model}
	if lead.Effort != "" {
		cmd = append(cmd, "--effort", lead.Effort)
	}
	cmd = append(cmd, "--permission-mode", mode)
	if lead.BypassAllowed() {
		cmd = append(cmd, "--allow-dangerously-skip-permissions")
	}
	return append(cmd, "--remote-control", rcName, "--name", rcName)
}

// leadUnset returns the variables of env that a lead terminal must not get.
func leadUnset(env []string) []string {
	set := map[string]string{}
	for _, kv := range env {
		if name, value, ok := strings.Cut(kv, "="); ok {
			set[name] = value
		}
	}
	var out []string
	for _, name := range rcBlockers {
		if value, ok := set[name]; ok && blocksRemoteControl(name, value) {
			out = append(out, name)
		}
	}
	return out
}

// remoteControlWarnings names what will keep Remote Control from working in a lead terminal:
// the variables of env that leadUnset drops, and blocking env keys in the settings files.
func remoteControlWarnings(env []string, home, root string) []string {
	var out []string
	for _, name := range leadUnset(env) {
		if name != nestedSessionVar {
			out = append(out, fmt.Sprintf("Z prostredia relácie sa vynechá %s, lebo Remote Control s ním nefunguje.", name))
		}
	}
	var files []string
	if home != "" {
		files = append(files, filepath.Join(home, ".claude", "settings.json"))
	}
	files = append(files, filepath.Join(root, ".claude", "settings.json"), filepath.Join(root, ".claude", "settings.local.json"))
	for _, path := range files {
		for _, name := range settingsBlockers(path) {
			out = append(out, fmt.Sprintf("Remote Control nebude fungovať: %s nastavuje %s.", path, name))
		}
	}
	return out
}

// settingsBlockers returns the Remote Control blockers set in the "env" of the Claude settings
// file at path, in rcBlockers order. A missing or unreadable file has none.
func settingsBlockers(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("terminals: read %s: %v", path, err)
		}
		return nil
	}
	var settings struct {
		Env map[string]any `json:"env"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		log.Printf("terminals: parse %s: %v", path, err)
		return nil
	}
	var out []string
	for _, name := range rcBlockers {
		if value, ok := settings.Env[name]; ok && name != nestedSessionVar && blocksRemoteControl(name, fmt.Sprint(value)) {
			out = append(out, name)
		}
	}
	return out
}

// nextLabel returns base, or "base 2", "base 3"... for the first one no live terminal has.
func nextLabel(base string, live []terminal.Info) string {
	taken := map[string]bool{}
	for _, in := range live {
		taken[in.Label] = true
	}
	label := base
	for n := 2; taken[label]; n++ {
		label = fmt.Sprintf("%s %d", base, n)
	}
	return label
}

// findClaude locates the claude binary: on PATH, else in <home>/.local/bin.
func findClaude(lookPath func(string) (string, error), home string) (string, error) {
	if path, err := lookPath("claude"); err == nil {
		return path, nil
	}
	local := filepath.Join(home, ".local", "bin", "claude")
	if st, err := os.Stat(local); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
		return local, nil
	}
	return "", errors.New("claude is neither on PATH nor in " + filepath.Dir(local))
}

// newTerminalID returns a fresh id for a terminal of the kind: "<kind>-<unix ms>-<4 hex>".
func newTerminalID(kind string) string {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		log.Printf("terminals: random id suffix: %v", err)
	}
	return fmt.Sprintf("%s-%d-%x", kind, time.Now().UnixMilli(), b)
}

// openCodeSessionID is the id of the OpenCode session in the terminal. OpenCode creates a session
// of an id it does not know yet with the first prompt, so the peer can be registered before.
func openCodeSessionID(terminalID string) string {
	return "ses_stratus" + strings.ReplaceAll(strings.TrimPrefix(terminalID, terminal.KindOpenCode+"-"), "-", "")
}

// openCodePeerKey is the session key of the peer of an OpenCode terminal.
func openCodePeerKey(terminalID string) string {
	return db.OpenCodeKeyPrefix + openCodeSessionID(terminalID)
}

// joinComms registers the session of a new OpenCode terminal as a peer, so that messages wait
// for it, and returns the warnings about what keeps them from working.
func (s *Server) joinComms(terminalID string) []string {
	var warnings []string
	if _, err := os.Stat(filepath.Join(s.projectRoot, ".opencode", "plugins", "stratus", "index.ts")); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("terminals: look for the OpenCode plugin: %v", err)
		}
		warnings = append(warnings, openCodeNoPluginWarning)
	}
	p, err := s.db.UpsertPeerInProject(openCodePeerKey(terminalID), "opencode", filepath.Base(s.projectRoot), s.projectRoot)
	if err != nil {
		log.Printf("terminals: register the peer of %s: %v", terminalID, err)
		return append(warnings, openCodeNoRegisterWarning)
	}
	s.hub.BroadcastJSON("peer_updated", p)
	return warnings
}

// leaveComms ends the peer of an OpenCode terminal that has gone; one that never registered is
// no error.
func (s *Server) leaveComms(terminalID string) {
	key := openCodePeerKey(terminalID)
	if err := s.db.EndPeer(key); err != nil {
		if !errors.Is(err, db.ErrPeerNotFound) {
			log.Printf("terminals: end the peer of %s: %v", terminalID, err)
		}
		return
	}
	p, err := s.db.GetPeer(key)
	if err != nil {
		log.Printf("terminals: read the peer of %s: %v", terminalID, err)
		return
	}
	s.hub.BroadcastJSON("peer_updated", p)
}

// defaultLookClaude finds claude on PATH or in the user's ~/.local/bin.
func defaultLookClaude() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return findClaude(exec.LookPath, home)
}

// leadLaunch returns the variables a lead terminal drops and the warnings to show before it starts.
func (s *Server) leadLaunch() (unset, warnings []string) {
	env := os.Environ()
	home, err := os.UserHomeDir()
	if err != nil {
		log.Printf("terminals: home directory: %v", err)
		home = ""
	}
	return leadUnset(env), remoteControlWarnings(env, home, s.projectRoot)
}

// leadName is the Remote Control and session name of a lead started at the time: its label, the
// project folder and the start time, so that no two Vedenie sessions of a project share a name.
func (s *Server) leadName(label string, at time.Time) string {
	return label + " · " + filepath.Base(s.projectRoot) + " · " + at.Format("02.01. 15:04")
}

// clock is the current time; tests replace it through Server.now.
func (s *Server) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// sessionEnv is the environment that tells a lead or coordinator session its role and how to
// reach this server.
func (s *Server) sessionEnv(role string) []string {
	return []string{
		"STRATUS_ROLE=" + role,
		"STRATUS_PORT=" + strconv.Itoa(s.cfg.Port),
		"STRATUS_PROJECT_ROOT=" + s.projectRoot,
	}
}

// liveOfKind returns the live terminals of the kind.
func liveOfKind(live []terminal.Info, kind string) []terminal.Info {
	var out []terminal.Info
	for _, in := range live {
		if in.Kind == kind {
			out = append(out, in)
		}
	}
	return out
}

// terminalView is one terminal of GET /api/terminals with the Claude session in it.
type terminalView struct {
	terminal.Info
	Session *db.ClaudeSession `json:"session"`
}

// handleListTerminals lists the live terminals, each with its most recently updated session.
func (s *Server) handleListTerminals(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.db.ListClaudeSessions(time.Now().Add(-sessionListWindow))
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "list sessions failed")
		return
	}
	latest := map[string]*db.ClaudeSession{}
	updated := map[string]time.Time{}
	for i := range sessions {
		se := &sessions[i]
		if se.TerminalID == "" {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, se.UpdatedAt)
		if cur, ok := updated[se.TerminalID]; !ok || at.After(cur) {
			latest[se.TerminalID], updated[se.TerminalID] = se, at
		}
	}
	views := []terminalView{}
	for _, in := range s.terminals.List() {
		views = append(views, terminalView{Info: in, Session: latest[in.ID]})
	}
	json200(w, map[string]any{"terminals": views})
}

// leadOptions returns the options of a new lead terminal and the warnings to show before it
// starts. An empty mode starts it in the mode of the roles table; a stored bypass mode the cell
// does not allow becomes default, with a warning. A requested bypass mode the cell does not allow
// is errBypassNotAllowed. The caller holds terminalsMu, so that the label stays unique until the
// terminal is created.
func (s *Server) leadOptions(claude, mode string, live []terminal.Info) (terminal.CreateOptions, []string, error) {
	label := nextLabel(leadLabel, liveOfKind(live, terminal.KindLead))
	rcName := s.leadName(label, s.clock())
	unset, warnings := s.leadLaunch()
	lead := *roles.Default().Lead
	if table, err := s.effectiveRoles(); err != nil {
		log.Printf("terminals: %v", err)
		warnings = append(warnings, "Tabuľku rolí sa nepodarilo načítať, Vedenie beží s predvoleným modelom.")
	} else {
		lead = *table.Lead
	}
	switch {
	case mode == roles.BypassMode && !lead.BypassAllowed():
		return terminal.CreateOptions{}, nil, errBypassNotAllowed
	case mode == "":
		mode = lead.Mode
		if mode == roles.BypassMode && !lead.BypassAllowed() {
			mode = "default"
			warnings = append(warnings, "Režim bez povolení nie je v tabuľke rolí povolený, Vedenie beží v režime default.")
		}
	}
	return terminal.CreateOptions{Kind: terminal.KindLead, Label: label, PermissionMode: mode,
		Command: leadCommand(claude, rcName, mode, lead), Unset: unset, Env: s.sessionEnv("lead"),
		Model: lead.Model, Effort: lead.Effort, SessionName: rcName, NoBypass: !lead.BypassAllowed()}, warnings, nil
}

// handleCreateTerminal starts a lead (Vedenie), a shell or an OpenCode terminal.
func (s *Server) handleCreateTerminal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind           string `json:"kind"`
		PermissionMode string `json:"permission_mode"`
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.Kind != terminal.KindLead && in.Kind != terminal.KindShell && in.Kind != terminal.KindOpenCode {
		jsonErr(w, http.StatusBadRequest, "kind must be lead, shell or opencode")
		return
	}
	var opts terminal.CreateOptions
	var warnings []string
	// A lead request without a mode starts in the mode of the roles table; one that names a mode keeps it.
	if in.Kind == terminal.KindLead && in.PermissionMode != "" && !slices.Contains(leadModes, in.PermissionMode) {
		jsonErr(w, http.StatusBadRequest, "permission_mode must be one of "+strings.Join(leadModes, ", "))
		return
	}
	var claude, openCode string
	switch in.Kind {
	case terminal.KindLead:
		var err error
		if claude, err = s.lookClaude(); err != nil {
			log.Printf("terminals: %v", err)
			jsonErr(w, http.StatusInternalServerError, claudeNotFoundMsg)
			return
		}
	case terminal.KindOpenCode:
		var err error
		if openCode, err = s.lookOpenCode(); err != nil {
			log.Printf("terminals: %v", err)
			jsonErr(w, http.StatusInternalServerError, openCodeNotFoundMsg)
			return
		}
	}

	// One create at a time, so that two requests do not pick the same label.
	s.terminalsMu.Lock()
	defer s.terminalsMu.Unlock()
	live := s.terminals.List()
	switch in.Kind {
	case terminal.KindLead:
		var err error
		if opts, warnings, err = s.leadOptions(claude, in.PermissionMode, live); err != nil {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
	case terminal.KindOpenCode:
		opts = terminal.CreateOptions{Kind: terminal.KindOpenCode, Label: nextLabel(openCodeLabel, liveOfKind(live, terminal.KindOpenCode))}
	default:
		opts = terminal.CreateOptions{Kind: terminal.KindShell, Label: nextLabel(shellLabel, liveOfKind(live, terminal.KindShell))}
	}
	id := newTerminalID(opts.Kind)
	if opts.Kind == terminal.KindOpenCode {
		opts.Command = []string{openCode, "--session", openCodeSessionID(id)}
	}
	if _, err := s.terminals.CreateWith(id, opts); err != nil {
		log.Printf("terminals: %v", err)
		jsonErr(w, http.StatusInternalServerError, "create terminal failed")
		return
	}
	if opts.Kind == terminal.KindOpenCode {
		warnings = s.joinComms(id)
		// onTerminalExit runs in its own goroutine: for a tab that died at once it may have
		// run before the peer was there to end.
		if !slices.ContainsFunc(s.terminals.List(), func(in terminal.Info) bool { return in.ID == id }) {
			s.leaveComms(id)
		}
	}
	s.hub.BroadcastJSON("terminals_changed", map[string]string{"id": id})
	if warnings == nil {
		warnings = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "label": opts.Label, "warnings": warnings})
}

// handleDeleteTerminal closes a terminal.
func (s *Server) handleDeleteTerminal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.terminals.Close(id); err != nil {
		if errors.Is(err, terminal.ErrNotFound) {
			jsonErr(w, http.StatusNotFound, "terminal not found")
			return
		}
		log.Printf("terminals: %v", err)
		jsonErr(w, http.StatusInternalServerError, "close terminal failed")
		return
	}
	s.hub.BroadcastJSON("terminals_changed", map[string]string{"id": id})
	w.WriteHeader(http.StatusNoContent)
}

// handleTerminalPreflight tells what the next lead terminal will be called and what will keep
// Remote Control from working in it.
func (s *Server) handleTerminalPreflight(w http.ResponseWriter, r *http.Request) {
	_, warnings := s.leadLaunch()
	if warnings == nil {
		warnings = []string{}
	}
	label := nextLabel(leadLabel, liveOfKind(s.terminals.List(), terminal.KindLead))
	json200(w, map[string]any{"warnings": warnings, "next_lead_name": s.leadName(label, s.clock())})
}

// onTerminalExit ends the sessions of a terminal that has gone and the peer of an OpenCode one,
// forgets it as a flow's coordinator tab and tells the dashboards. It is idempotent: a repeated
// call finds no sessions and no coordinator left, and ends an ended peer again.
func (s *Server) onTerminalExit(id string) {
	ended, err := s.db.EndTerminalSessions(id)
	if err != nil {
		log.Printf("terminals: end sessions of %s: %v", id, err)
	}
	for _, se := range ended {
		s.hub.BroadcastJSON("session_state", se)
		if s.waits != nil {
			s.waits.CloseSession(se.SessionID)
		}
	}
	if s.waits != nil {
		s.waits.CloseTerminal(id) // waits whose session row is already gone
	}
	if strings.HasPrefix(id, terminal.KindOpenCode+"-") {
		s.leaveComms(id)
	}
	if s.flows != nil {
		// A flow whose coordinator ran here forgets the tab, so its card offers a new start.
		if _, err := s.flows.CoordinatorExited(id); err != nil {
			log.Printf("terminals: forget the coordinator of %s: %v", id, err)
		}
	}
	s.hub.BroadcastJSON("terminals_changed", map[string]string{"id": id})
}

// maxRunningFlows bounds how many running flows forgetGoneCoordinators looks through.
const maxRunningFlows = 1000

// forgetGoneCoordinators forgets the coordinator tab of every running flow whose terminal is
// not in live. Such a terminal ended while no server watched (a reboot, a restart for an
// update, an exit before the tab was recorded), so the flow's card offers a new start.
func (s *Server) forgetGoneCoordinators(live []terminal.Info) {
	if s.flows == nil {
		return
	}
	alive := make(map[string]bool, len(live))
	for _, in := range live {
		alive[in.ID] = true
	}
	running, err := s.flows.List("running", maxRunningFlows)
	if err != nil {
		log.Printf("terminals: forget coordinators of gone terminals: %v", err)
		return
	}
	for _, f := range running {
		if f.Coordinator == nil || f.Coordinator.TerminalID == "" || alive[f.Coordinator.TerminalID] {
			continue
		}
		if _, err := s.flows.CoordinatorExited(f.Coordinator.TerminalID); err != nil {
			log.Printf("terminals: forget the coordinator of %s: %v", f.Coordinator.TerminalID, err)
		}
	}
}
