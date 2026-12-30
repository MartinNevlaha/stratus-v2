package api

import (
	"cmp"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
)

const (
	sessionEventBodyLimit = 64 << 10
	sessionIDMaxBytes     = 200
	sessionListWindow     = 24 * time.Hour
	// sessionUsageInterval is how often a stop may read the session transcript for its usage.
	sessionUsageInterval = time.Minute

	// Bounds of what the status line may report for a session's meter.
	sessionMeterBodyLimit  = 4 << 10
	sessionMeterMaxTokens  = 10_000_000
	sessionMeterMaxCostUSD = 100_000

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
	// Model is the model id the session reports (session_start, model_switch). Overrides are
	// the NAME=value pairs of the variables that override its model or effort.
	Model     string   `json:"model"`
	Overrides []string `json:"overrides"`
	// Effort is the effort level Claude Code reports for the main thread (effort.level).
	Effort string `json:"effort"`
	// Source is why a session_start happened: startup, resume, clear, compact or fork.
	Source string `json:"source"`
	// Automatic marks a prompt that is not the user writing: one Claude Code wrote itself,
	// or the one of a headless `claude -p`.
	Automatic bool `json:"automatic"`
	// TranscriptPath is the session's transcript, read for its usage on stop and session_end.
	TranscriptPath string `json:"transcript_path"`
}

// sessionMeterInput is posted by the status line: the session's context size and cost.
type sessionMeterInput struct {
	SessionID     string  `json:"session_id"`
	ContextTokens int     `json:"context_tokens"`
	ContextSize   int     `json:"context_size"`
	CostUSD       float64 `json:"cost_usd"`
}

// handleSessionMeter stores the context size and cost the status line reports for a known
// session and broadcasts the session when a figure changed.
func (s *Server) handleSessionMeter(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, sessionMeterBodyLimit)
	var in sessionMeterInput
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	switch {
	case in.SessionID == "":
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	case len(in.SessionID) > sessionIDMaxBytes:
		jsonErr(w, http.StatusBadRequest, "session_id is too long")
		return
	case in.ContextTokens < 0 || in.ContextTokens > sessionMeterMaxTokens:
		jsonErr(w, http.StatusBadRequest, "context_tokens must be from 0 to 10000000")
		return
	case in.ContextSize < 0 || in.ContextSize > sessionMeterMaxTokens:
		jsonErr(w, http.StatusBadRequest, "context_size must be from 0 to 10000000")
		return
	case in.CostUSD < 0 || in.CostUSD > sessionMeterMaxCostUSD:
		jsonErr(w, http.StatusBadRequest, "cost_usd must be from 0 to 100000")
		return
	}
	session, changed, err := s.db.SetSessionMeter(db.SessionMeter{
		SessionID: in.SessionID, ContextTokens: in.ContextTokens, ContextSize: in.ContextSize, CostUSD: in.CostUSD,
	}, time.Now())
	if err != nil {
		log.Printf("sessions: %v", err)
		jsonErr(w, http.StatusInternalServerError, "record session meter failed")
		return
	}
	if changed {
		s.hub.BroadcastJSON("session_state", session)
	}
	json200(w, map[string]any{"changed": changed})
}

// effortLevelRe is what a reported effort level looks like (low, medium, high, xhigh, max).
var effortLevelRe = regexp.MustCompile(`^[A-Za-z]{1,16}$`)

// effortLevel returns a reported effort level, or "" when the value is not a level word, so
// an odd value is left out instead of failing the event it came with.
func effortLevel(v string) string {
	if !effortLevelRe.MatchString(v) {
		return ""
	}
	return v
}

// usageReadState is when a session's transcript was last read for its usage, and whether a
// transcript path of the session was refused and logged.
type usageReadState struct {
	readAt time.Time
	warned bool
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
	if in.Event == db.SessionEventPrompt && !in.Automatic {
		s.noteUserPrompt()
	}
	s.followVoiceSession(in)
	usage := s.readSessionUsage(in)
	session, changed, err := s.db.ApplySessionEvent(db.SessionEvent{
		Event: in.Event, SessionID: in.SessionID, TerminalID: in.TerminalID,
		PermissionMode: in.PermissionMode, WaitingType: in.WaitingType,
		Message: in.Message, Error: in.Error,
		Model: in.Model, Role: in.Role, Effort: effortLevel(in.Effort), Overrides: in.Overrides, Usage: usage,
	}, time.Now())
	// The event is valid, so what it ended is over whether or not the session row was updated.
	s.closeWaitsForEvent(in.Event, in.SessionID, in.AgentID, in.ToolName)
	s.countStratusToolCall(in)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "record session event failed")
		return
	}
	if usage != nil {
		s.keepSessionUsage(session, in.Role, *usage)
	}
	if changed {
		s.hub.BroadcastJSON("session_state", session)
	}
	switch {
	case in.Event == db.SessionEventTool && in.AgentID == "", in.Event == db.SessionEventEnd:
		s.clearReminded(in.SessionID) // work went on, or the session is gone: it may be reminded again
	case in.Event == db.SessionEventStart:
		s.attachCoordinatorSession(in)
	}
	s.followLead(in)
	json200(w, map[string]any{"changed": changed})
}

// stratusToolRe matches the name Claude Code gives a tool of the Stratus MCP server.
var stratusToolRe = regexp.MustCompile(`^mcp__stratus__([a-z_]{1,60})$`)

// countStratusToolCall counts a tool event of a Stratus MCP tool, from the main thread or an
// agent. A failure is only logged: the event itself is handled all the same.
func (s *Server) countStratusToolCall(in sessionEventInput) {
	if in.Event != db.SessionEventTool {
		return
	}
	m := stratusToolRe.FindStringSubmatch(in.ToolName)
	if m == nil {
		return
	}
	if err := s.db.CountToolCall(m[1], time.Now()); err != nil {
		log.Printf("session event: %v", err)
	}
}

// followVoiceSession tells the voice store what reading answers to spoken sentences needs:
// the session's transcript, the end of its turn and the end of the session. Only events of
// the session itself count: an agent's event may carry the agent's own transcript.
func (s *Server) followVoiceSession(in sessionEventInput) {
	if s.voice == nil || in.AgentID != "" {
		return
	}
	if in.Event == db.SessionEventEnd {
		s.voice.EndSession(in.SessionID)
		return
	}
	if in.TranscriptPath != "" && s.sessionTranscriptAllowed(in.TranscriptPath) {
		s.voice.SetTranscript(in.SessionID, in.TranscriptPath)
	}
	if in.Event == db.SessionEventStop || in.Event == db.SessionEventStopFailure {
		s.voice.EndTurn(in.SessionID)
	}
}

// readSessionUsage reads the token totals of the session's transcript on stop, at most once
// per sessionUsageInterval per session, and always on session_end. It returns nil when it
// read nothing: another event, a read too soon, a refused path or an unreadable transcript.
func (s *Server) readSessionUsage(in sessionEventInput) *db.SessionUsage {
	end := in.Event == db.SessionEventEnd
	if in.TranscriptPath == "" || (!end && in.Event != db.SessionEventStop) {
		return nil
	}
	allowed := s.sessionTranscriptAllowed(in.TranscriptPath)

	s.usageReadsMu.Lock()
	st := s.usageReads[in.SessionID]
	due := allowed && (end || time.Since(st.readAt) >= sessionUsageInterval)
	warn := !allowed && !st.warned
	if end {
		delete(s.usageReads, in.SessionID)
	} else {
		if due {
			st.readAt = time.Now()
		}
		st.warned = st.warned || warn
		if s.usageReads == nil {
			s.usageReads = map[string]usageReadState{}
		}
		s.usageReads[in.SessionID] = st
	}
	s.usageReadsMu.Unlock()

	if warn {
		log.Printf("sessions: session %s: not reading %q for usage: only .jsonl files under %s are read",
			in.SessionID, in.TranscriptPath, s.claudeProjectsDir())
	}
	if !due {
		return nil
	}
	_, u, assistantLines, err := readTranscript(in.TranscriptPath, 0)
	if err != nil {
		log.Printf("sessions: usage of session %s: %v", in.SessionID, err)
		return nil
	}
	usage := &db.SessionUsage{TokensIn: u.InputTokens + u.CacheReadTokens + u.CacheCreationTokens, TokensOut: u.OutputTokens}
	// A transcript with assistant lines but no tokens means the format may have changed.
	unreadable := assistantLines > 0 && usage.TokensIn == 0 && usage.TokensOut == 0
	if s.markUsageUnreadable(in.SessionID, unreadable) {
		log.Printf("sessions: usage of session %s: %d assistant lines in the transcript but no tokens; "+
			"the transcript format may have changed (make check-transcript)", in.SessionID, assistantLines)
	}
	if end {
		s.markUsageUnreadable(in.SessionID, false) // the session row goes with the end
	}
	return usage
}

// markUsageUnreadable records whether the session's transcript, read for its usage, had
// assistant lines but no tokens. It reports whether the session was newly marked, so the
// caller logs it once.
func (s *Server) markUsageUnreadable(sessionID string, unreadable bool) (added bool) {
	s.usageUnreadableMu.Lock()
	defer s.usageUnreadableMu.Unlock()
	if !unreadable {
		delete(s.usageUnreadable, sessionID)
		return false
	}
	if s.usageUnreadable[sessionID] {
		return false
	}
	if s.usageUnreadable == nil {
		s.usageUnreadable = map[string]bool{}
	}
	s.usageUnreadable[sessionID] = true
	return true
}

// countUsageUnreadable counts the marked sessions among the given ones.
func (s *Server) countUsageUnreadable(sessions []db.ClaudeSession) int {
	s.usageUnreadableMu.Lock()
	defer s.usageUnreadableMu.Unlock()
	n := 0
	for _, se := range sessions {
		if s.usageUnreadable[se.SessionID] {
			n++
		}
	}
	return n
}

// keepSessionUsage stores a usage read where it outlives the session row, with the session's
// role, model and running flow. session is the session as the event left it; role is the
// event's own, used when no row knew the session. Best-effort: a failure is logged.
func (s *Server) keepSessionUsage(session db.ClaudeSession, role string, u db.SessionUsage) {
	var flowID string
	if s.flows != nil {
		f, err := s.flows.RunningForSession(session.SessionID)
		if err != nil {
			log.Printf("sessions: flow of session %s: %v", session.SessionID, err)
		} else if f != nil {
			flowID = f.ID
		}
	}
	row := db.SessionUsageRow{SessionID: session.SessionID, Role: cmp.Or(session.Role, role), Model: session.Model,
		FlowID: flowID, TokensIn: u.TokensIn, TokensOut: u.TokensOut,
		ContextTokens: session.ContextTokens, CostUSD: session.CostUSD}
	if err := s.db.UpsertSessionUsage(row, time.Now()); err != nil {
		log.Printf("sessions: %v", err)
	}
}

// claudeProjectsDir is where Claude Code keeps session transcripts: ~/.claude/projects.
// It is "" when the home directory is unknown.
func (s *Server) claudeProjectsDir() string {
	if s.userHome == "" {
		return ""
	}
	return filepath.Join(s.userHome, ".claude", "projects")
}

// sessionTranscriptAllowed reports whether path may be read as a session transcript: an
// absolute, clean path of a regular .jsonl file under ~/.claude/projects. The path comes
// from a request, so anything else is refused.
func (s *Server) sessionTranscriptAllowed(path string) bool {
	projects := s.claudeProjectsDir()
	if projects == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Ext(path) != ".jsonl" ||
		!strings.HasPrefix(path, projects+string(filepath.Separator)) {
		return false
	}
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

// handleListClaudeSessions returns the sessions bound to a terminal and recently active unbound
// ones, and the cost alerts that apply now.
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
	json200(w, struct {
		Sessions []db.ClaudeSession `json:"sessions"`
		Alerts   []sessionAlert     `json:"alerts"`
	}{sessions, s.costAlerts(sessions)})
}
