package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// sessionCheckView is one session of GET /api/sessions/check.
type sessionCheckView struct {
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

type sessionCheckResponse struct {
	Sessions        []sessionCheckView `json:"sessions"`
	FastModeUser    bool               `json:"fast_mode_user"`
	UsageUnreadable int                `json:"usage_unreadable"`
}

func getSessionCheck(t *testing.T, s *Server) sessionCheckResponse {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleSessionCheck(w, httptest.NewRequest(http.MethodGet, "/api/sessions/check", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	var out sessionCheckResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	return out
}

func TestSessionCheck_MismatchAndOutsideApp(t *testing.T) {
	root := t.TempDir()
	s, fake := newTerminalsServer(t, root)
	s.userHome = t.TempDir()
	// The lead runs Opus at high effort; the coordinator keeps the default (opus, medium).
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"),
		roles.Table{Lead: &roles.Setting{Model: "Opus", Effort: "high"}}); err != nil {
		t.Fatal(err)
	}
	fake.infos = []terminal.Info{
		{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie", Model: "opus", Effort: "high"},
		{ID: "lead-2", Kind: terminal.KindLead, Label: "Vedenie 2", Model: "opus", Effort: "low"},
		{ID: "coordinator-1", Kind: terminal.KindCoordinator, Label: "Koordinátor", Model: "opus", Effort: "medium"},
		{ID: "shell-1", Kind: terminal.KindShell, Label: "Terminál"},
	}
	now := time.Now()
	for _, ev := range []db.SessionEvent{
		{Event: db.SessionEventStart, SessionID: "lead", TerminalID: "lead-1", Role: "lead", Model: "claude-sonnet-5",
			Overrides: []string{"CLAUDE_CODE_EFFORT_LEVEL=low", "ANTHROPIC_MODEL=claude-sonnet-5"}},
		{Event: db.SessionEventStart, SessionID: "lead-no-model", TerminalID: "lead-2", Role: "lead"},
		{Event: db.SessionEventStart, SessionID: "coordinator", TerminalID: "coordinator-1", Role: "coordinator",
			Model: "claude-opus-5-5", Usage: &db.SessionUsage{TokensIn: 900, TokensOut: 40}},
		{Event: db.SessionEventStart, SessionID: "in-shell", TerminalID: "shell-1", Model: "claude-haiku-4-5"},
		{Event: db.SessionEventStart, SessionID: "outside", Role: "lead", Model: "claude-haiku-4-5",
			Overrides: []string{"ANTHROPIC_MODEL=claude-haiku-4-5"}},
	} {
		if _, _, err := s.db.ApplySessionEvent(ev, now); err != nil {
			t.Fatal(err)
		}
	}

	got := map[string]sessionCheckView{}
	for _, v := range getSessionCheck(t, s).Sessions {
		got[v.SessionID] = v
	}
	if len(got) != 5 {
		t.Fatalf("sessions = %+v, want the 5 the session list shows", got)
	}

	lead := got["lead"]
	want := sessionCheckView{SessionID: "lead", TerminalLabel: "Vedenie", Role: "lead", Model: "claude-sonnet-5",
		ExpectedModel: "Opus", ExpectedEffort: "high", LaunchedEffort: "high",
		Overrides: []string{"CLAUDE_CODE_EFFORT_LEVEL=low", "ANTHROPIC_MODEL=claude-sonnet-5"},
		Mismatch: []string{
			"Model nesedí s tabuľkou: čakal sa Opus, relácia hlási claude-sonnet-5.",
			"Prepísané premennou CLAUDE_CODE_EFFORT_LEVEL=low.",
			"Prepísané premennou ANTHROPIC_MODEL=claude-sonnet-5.",
		}}
	if !reflect.DeepEqual(lead, want) {
		t.Errorf("lead =\n%+v\nwant\n%+v", lead, want)
	}

	// No reported model, no mismatch line about it; the launched effort is the terminal's own.
	if v := got["lead-no-model"]; len(v.Mismatch) != 0 || v.LaunchedEffort != "low" || v.OutsideApp {
		t.Errorf("lead-no-model = %+v, want no mismatch and launched effort low", v)
	}

	// claude-opus-5-5 contains the alias opus: no mismatch.
	coord := got["coordinator"]
	if coord.ExpectedModel != "opus" || coord.ExpectedEffort != "medium" || coord.LaunchedEffort != "medium" ||
		len(coord.Mismatch) != 0 || coord.TokensIn != 900 || coord.TokensOut != 40 || coord.OutsideApp {
		t.Errorf("coordinator = %+v, want opus/medium, no mismatch, 900/40 tokens", coord)
	}

	// A session without a role, or without a terminal, runs outside the app: nothing is expected of it.
	for _, id := range []string{"in-shell", "outside"} {
		v := got[id]
		if !v.OutsideApp || v.ExpectedModel != "" || v.ExpectedEffort != "" || len(v.Mismatch) != 0 {
			t.Errorf("%s = %+v, want outside_app with no expectation and no mismatch", id, v)
		}
		if v.Mismatch == nil || v.Overrides == nil {
			t.Errorf("%s = %+v, want mismatch and overrides as arrays, not null", id, v)
		}
	}
	if v := got["outside"]; len(v.Overrides) != 1 {
		t.Errorf("outside overrides = %v, want them listed even outside the app", v.Overrides)
	}
}

// The effort Claude Code reports is shown and compared with the table, like the model.
func TestSessionCheck_ReportedEffort(t *testing.T) {
	root := t.TempDir()
	s, fake := newTerminalsServer(t, root)
	s.userHome = t.TempDir()
	if err := roles.SaveProject(filepath.Join(root, ".stratus.json"),
		roles.Table{Lead: &roles.Setting{Model: "Opus", Effort: "high"}}); err != nil {
		t.Fatal(err)
	}
	fake.infos = []terminal.Info{
		{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie", Model: "opus", Effort: "high"},
		{ID: "lead-2", Kind: terminal.KindLead, Label: "Vedenie 2", Model: "opus", Effort: "high"},
		{ID: "shell-1", Kind: terminal.KindShell, Label: "Terminál"},
	}
	now := time.Now()
	for _, ev := range []db.SessionEvent{
		{Event: db.SessionEventStart, SessionID: "lead-max", TerminalID: "lead-1", Role: "lead", Model: "claude-opus-5-5"},
		{Event: db.SessionEventTool, SessionID: "lead-max", Effort: "max"},
		{Event: db.SessionEventStart, SessionID: "lead-high", TerminalID: "lead-2", Role: "lead", Model: "claude-opus-5-5"},
		{Event: db.SessionEventTool, SessionID: "lead-high", Effort: "High"},
		{Event: db.SessionEventStart, SessionID: "in-shell", TerminalID: "shell-1"},
		{Event: db.SessionEventTool, SessionID: "in-shell", Effort: "low"},
	} {
		if _, _, err := s.db.ApplySessionEvent(ev, now); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]sessionCheckView{}
	for _, v := range getSessionCheck(t, s).Sessions {
		got[v.SessionID] = v
	}
	if v := got["lead-max"]; v.ReportedEffort != "max" || v.LaunchedEffort != "high" ||
		!reflect.DeepEqual(v.Mismatch, []string{"Effort nesedí s tabuľkou: čakal sa high, relácia hlási max."}) {
		t.Errorf("lead-max = %+v, want reported max and one effort mismatch line", v)
	}
	if v := got["lead-high"]; v.ReportedEffort != "High" || len(v.Mismatch) != 0 {
		t.Errorf("lead-high = %+v, want reported High and no mismatch (case is ignored)", v)
	}
	if v := got["in-shell"]; v.ReportedEffort != "low" || !v.OutsideApp || len(v.Mismatch) != 0 {
		t.Errorf("in-shell = %+v, want reported low shown outside the app, with no mismatch", v)
	}
}

func TestSessionCheck_FastModeFromUserSettings(t *testing.T) {
	s, _ := newTerminalsServer(t, t.TempDir())
	s.userHome = t.TempDir()
	settings := filepath.Join(s.userHome, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}

	if getSessionCheck(t, s).FastModeUser {
		t.Error("fast_mode_user = true without a settings file, want false")
	}
	for _, c := range []struct {
		content string
		want    bool
	}{
		{`{"fastMode": true, "model": "opus"}`, true},
		{`{"fastMode": false}`, false},
		{`{"model": "opus"}`, false},
		{`{"fastMode": tru`, false},
	} {
		if err := os.WriteFile(settings, []byte(c.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := getSessionCheck(t, s).FastModeUser; got != c.want {
			t.Errorf("settings %s: fast_mode_user = %v, want %v", c.content, got, c.want)
		}
	}
}

func TestSessionCheck_EmptyIsArray(t *testing.T) {
	s, _ := newTerminalsServer(t, t.TempDir())
	w := httptest.NewRecorder()
	s.handleSessionCheck(w, httptest.NewRequest(http.MethodGet, "/api/sessions/check", nil))
	if got := w.Body.String(); got != "{\"fast_mode_user\":false,\"sessions\":[],\"usage_unreadable\":0}\n" {
		t.Fatalf("body = %s", got)
	}
}

func TestModelMatchesAlias(t *testing.T) {
	for _, c := range []struct {
		model, alias string
		want         bool
	}{
		{"claude-opus-5-5", "opus", true},
		{"claude-opus-5-5", "Opus", true},
		{"Claude-Sonnet-5", "sonnet", true},
		{"claude-sonnet-5", "opus", false},
		{"claude-opus-5-5", "claude-opus-5-5", true},
	} {
		if got := modelMatches(c.model, c.alias); got != c.want {
			t.Errorf("modelMatches(%q, %q) = %v, want %v", c.model, c.alias, got, c.want)
		}
	}
}

// A session whose transcript has assistant lines but yields no tokens is counted, as long as
// the session is one the check lists.
func TestSessionsCheck_ReportsUnreadableUsage(t *testing.T) {
	s, _ := newTerminalsServer(t, t.TempDir())
	s.userHome = t.TempDir()
	if n := getSessionCheck(t, s).UsageUnreadable; n != 0 {
		t.Fatalf("usage_unreadable = %d without sessions, want 0", n)
	}
	postSessionEvent(s, `{"event":"session_start","session_id":"s1"}`)
	s.markUsageUnreadable("s1", true)
	s.markUsageUnreadable("gone", true) // not in the session list: not counted
	if n := getSessionCheck(t, s).UsageUnreadable; n != 1 {
		t.Errorf("usage_unreadable = %d, want 1 (only the listed session)", n)
	}
	s.markUsageUnreadable("s1", false)
	if n := getSessionCheck(t, s).UsageUnreadable; n != 0 {
		t.Errorf("usage_unreadable = %d after clearing, want 0", n)
	}
}
