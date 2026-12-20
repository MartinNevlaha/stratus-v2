package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// leadRole is the STRATUS_ROLE of a lead (Vedenie) session.
const leadRole = "lead"

// sessionCheck is one session of GET /api/sessions/check: what it runs with, and what the
// roles table expects of it.
type sessionCheck struct {
	SessionID      string   `json:"session_id"`
	TerminalLabel  string   `json:"terminal_label"`
	Role           string   `json:"role"`
	Model          string   `json:"model"`
	ExpectedModel  string   `json:"expected_model"`
	ExpectedEffort string   `json:"expected_effort"`
	LaunchedEffort string   `json:"launched_effort"`
	ReportedEffort string   `json:"reported_effort"`
	Overrides      []string `json:"overrides"`
	Mismatch       []string `json:"mismatch"`
	TokensIn       int      `json:"tokens_in"`
	TokensOut      int      `json:"tokens_out"`
	OutsideApp     bool     `json:"outside_app"`
}

func (s *Server) registerSessionCheckRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sessions/check", s.handleSessionCheck)
}

// handleSessionCheck compares the sessions of the session list with the roles table: the
// model and effort each reports against the lead's or coordinator's, and the variables
// overriding them.
func (s *Server) handleSessionCheck(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.db.ListClaudeSessions(time.Now().Add(-sessionListWindow))
	if err != nil {
		log.Printf("sessions: check: %v", err)
		jsonErr(w, http.StatusInternalServerError, "list sessions failed")
		return
	}
	table, err := s.effectiveRoles()
	if err != nil {
		log.Printf("sessions: check: %v", err)
		rolesLoadFailed(w, err)
		return
	}
	terminals := map[string]terminal.Info{}
	if s.terminals != nil {
		for _, in := range s.terminals.List() {
			terminals[in.ID] = in
		}
	}
	out := make([]sessionCheck, 0, len(sessions))
	for _, se := range sessions {
		out = append(out, checkSession(se, terminals, table))
	}
	json200(w, map[string]any{"sessions": out, "fast_mode_user": s.fastModeUser(),
		"usage_unreadable": s.countUsageUnreadable(sessions)})
}

// checkSession compares one session with the setting of its role. A session without a live
// terminal or without a role runs outside the app: nothing is expected of it.
func checkSession(se db.ClaudeSession, terminals map[string]terminal.Info, table roles.Table) sessionCheck {
	c := sessionCheck{SessionID: se.SessionID, Role: se.Role, Model: se.Model, ReportedEffort: se.Effort,
		Overrides: se.Overrides, Mismatch: []string{}, TokensIn: se.TokensIn, TokensOut: se.TokensOut}
	if c.Overrides == nil {
		c.Overrides = []string{}
	}
	term, bound := terminals[se.TerminalID]
	c.TerminalLabel, c.LaunchedEffort = term.Label, term.Effort
	if !bound || se.Role == "" {
		c.OutsideApp = true
		return c
	}
	var expected *roles.Setting
	switch se.Role {
	case leadRole:
		expected = table.Lead
	case coordinatorRole:
		expected = table.Coordinator
	}
	if expected != nil {
		c.ExpectedModel, c.ExpectedEffort = expected.Model, expected.Effort
		if se.Model != "" && expected.Model != "" && !modelMatches(se.Model, expected.Model) {
			c.Mismatch = append(c.Mismatch,
				fmt.Sprintf("Model nesedí s tabuľkou: čakal sa %s, relácia hlási %s.", expected.Model, se.Model))
		}
		if se.Effort != "" && expected.Effort != "" && !strings.EqualFold(se.Effort, expected.Effort) {
			c.Mismatch = append(c.Mismatch,
				fmt.Sprintf("Effort nesedí s tabuľkou: čakal sa %s, relácia hlási %s.", expected.Effort, se.Effort))
		}
	}
	for _, o := range se.Overrides {
		c.Mismatch = append(c.Mismatch, "Prepísané premennou "+o+".")
	}
	return c
}

// modelMatches reports whether a reported model id is the table's model: the id contains
// the alias (opus, sonnet, ...) or the id itself, ignoring case.
func modelMatches(model, alias string) bool {
	return strings.Contains(strings.ToLower(model), strings.ToLower(alias))
}

// fastModeUser reports whether the user turned fast mode on in ~/.claude/settings.json. A
// missing file or key is off; a file that cannot be read or parsed is off too, with a log line.
func (s *Server) fastModeUser() bool {
	if s.userHome == "" {
		return false
	}
	path := filepath.Join(s.userHome, ".claude", "settings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("sessions: read %s: %v", path, err)
		}
		return false
	}
	var settings struct {
		FastMode bool `json:"fastMode"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		log.Printf("sessions: parse %s: %v", path, err)
		return false
	}
	return settings.FastMode
}
