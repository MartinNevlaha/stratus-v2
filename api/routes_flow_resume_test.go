package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

const resumeLeadSession = "0b6f3c1e-2a4d-4e5f-8a9b-0c1d2e3f4a5b"

// startResumableFlow starts a running flow whose Vedenie session is leadSession.
func startResumableFlow(t *testing.T, h http.Handler, leadSession string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"title": "Add search", "reason": "new feature",
		"session_id": leadSession, "steps": []string{"plan", "implement"}})
	w := doFlow(h, "POST", "/api/flows", string(body))
	if w.Code != http.StatusCreated {
		t.Fatalf("start flow = %d %s", w.Code, w.Body.String())
	}
	return decodeFlow(t, w).ID
}

// storeLeadSession stores the flow's Vedenie session as one that ran in the terminal ("" = outside the app).
func storeLeadSession(t *testing.T, s *Server, terminalID string) {
	t.Helper()
	ev := db.SessionEvent{Event: db.SessionEventStart, SessionID: resumeLeadSession, TerminalID: terminalID}
	if _, _, err := s.db.ApplySessionEvent(ev, time.Now()); err != nil {
		t.Fatalf("store session: %v", err)
	}
}

func resumeError(t *testing.T, body []byte) (code, msg string) {
	t.Helper()
	var out struct{ Code, Error string }
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode error: %v (%s)", err, body)
	}
	return out.Code, out.Error
}

func TestResumeFlow_OpensLeadTerminalWithResume(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)

	w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 1 {
		t.Fatalf("created %d terminals, want 1", len(fake.created))
	}
	opts := fake.created[0]
	if opts.Kind != terminal.KindLead || opts.FlowID != id {
		t.Errorf("terminal = kind %q flow %q, want lead of %s", opts.Kind, opts.FlowID, id)
	}
	n := len(opts.Command)
	if n < 2 || opts.Command[n-2] != "--resume" || opts.Command[n-1] != resumeLeadSession {
		t.Errorf("command = %v, want it to end with --resume %s", opts.Command, resumeLeadSession)
	}
	for _, flag := range []string{"--model", "--remote-control"} {
		if !slices.Contains(opts.Command, flag) {
			t.Errorf("command = %v, want %s", opts.Command, flag)
		}
	}
	var out struct {
		TerminalID string   `json:"terminal_id"`
		Label      string   `json:"label"`
		Warnings   []string `json:"warnings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.TerminalID != fake.createdID[0] || out.Label != "Vedenie" || out.Warnings == nil {
		t.Errorf("body = %+v, want terminal %s labelled Vedenie with warnings", out, fake.createdID[0])
	}
}

func TestResumeFlow_RefusesWhileLeadRunsInATab(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)
	storeLeadSession(t, s, "lead-1")
	fake.infos = []terminal.Info{{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie"}}

	w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("resume = %d %s, want 409", w.Code, w.Body.String())
	}
	if _, msg := resumeError(t, w.Body.Bytes()); msg != "Vedenie už beží v záložke „Vedenie“" {
		t.Errorf("error = %q", msg)
	}
	if len(fake.created) != 0 {
		t.Errorf("created %d terminals, want none", len(fake.created))
	}
}

func TestResumeFlow_SecondRequestBeforeSessionRegistersIsRefused(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)

	if w := doFlow(h, "POST", "/api/flows/"+id+"/resume", ""); w.Code != http.StatusCreated {
		t.Fatalf("first resume = %d %s", w.Code, w.Body.String())
	}
	w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("second resume = %d %s, want 409", w.Code, w.Body.String())
	}
	if _, msg := resumeError(t, w.Body.Bytes()); msg != "Vedenie už beží v záložke „Vedenie“" {
		t.Errorf("error = %q", msg)
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want 1", len(fake.created))
	}
}

func TestResumeFlow_OutsideSessionNeedsForce(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)
	storeLeadSession(t, s, "")

	w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("resume = %d %s, want 409", w.Code, w.Body.String())
	}
	code, msg := resumeError(t, w.Body.Bytes())
	if code != "outside" || msg != "Relácia Vedenia mohla bežať mimo Stratusu. Ak ešte beží, najprv ju zavri." {
		t.Errorf("code %q error %q", code, msg)
	}
	if len(fake.created) != 0 {
		t.Fatalf("created %d terminals, want none", len(fake.created))
	}

	if w = doFlow(h, "POST", "/api/flows/"+id+"/resume", `{"force":true}`); w.Code != http.StatusCreated {
		t.Fatalf("forced resume = %d %s", w.Code, w.Body.String())
	}
}

func TestResumeFlow_GoneTerminalSessionResumesWithoutForce(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)
	storeLeadSession(t, s, "lead-9")

	if w := doFlow(h, "POST", "/api/flows/"+id+"/resume", ""); w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want 1", len(fake.created))
	}
}

func TestResumeFlow_RefusesEndedFlowAndInvalidSession(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)

	ended := startResumableFlow(t, h, resumeLeadSession)
	if w := doFlow(h, "POST", "/api/flows/"+ended+"/close", ""); w.Code != http.StatusOK {
		t.Fatalf("close = %d %s", w.Code, w.Body.String())
	}
	w := doFlow(h, "POST", "/api/flows/"+ended+"/resume", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("resume ended = %d %s, want 409", w.Code, w.Body.String())
	}
	if _, msg := resumeError(t, w.Body.Bytes()); msg != "flow už skončil" {
		t.Errorf("error = %q", msg)
	}

	for _, session := range []string{"s1", "--version"} {
		id := startResumableFlow(t, h, session)
		w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
		if w.Code != http.StatusConflict {
			t.Fatalf("resume with session %q = %d %s, want 409", session, w.Code, w.Body.String())
		}
		if _, msg := resumeError(t, w.Body.Bytes()); msg != "flow nemá reláciu Vedenia, ktorá sa dá obnoviť" {
			t.Errorf("session %q: error = %q", session, msg)
		}
	}
	if len(fake.created) != 0 {
		t.Errorf("created %d terminals, want none", len(fake.created))
	}
}

func TestResumeFlow_UnknownFlowIs404(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	if w := doFlow(h, "POST", "/api/flows/nope/resume", ""); w.Code != http.StatusNotFound {
		t.Fatalf("resume = %d %s, want 404", w.Code, w.Body.String())
	}
}

func TestResumeFlow_InvalidBodyIs400(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)
	w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "{nope")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid body") {
		t.Fatalf("resume = %d %s, want 400 invalid body", w.Code, w.Body.String())
	}
}

// noteTranscript records the transcript of the flow's lead session.
func noteTranscript(t *testing.T, s *Server, flowID, path string) {
	t.Helper()
	if _, err := s.flows.NoteLead(flowID, "", path); err != nil {
		t.Fatalf("note transcript: %v", err)
	}
}

func TestResumeFlow_MissingTranscriptIs409NoTranscript(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)
	noteTranscript(t, s, id, filepath.Join(t.TempDir(), "gone.jsonl"))

	w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("resume = %d %s, want 409", w.Code, w.Body.String())
	}
	code, msg := resumeError(t, w.Body.Bytes())
	want := "Prepis relácie Vedenia už neexistuje (Claude Code ho po čase maže). Začni nové Vedenie s plánom."
	if code != "no_transcript" || msg != want {
		t.Errorf("code %q error %q, want no_transcript and %q", code, msg, want)
	}
	if len(fake.created) != 0 {
		t.Errorf("created %d terminals, want none", len(fake.created))
	}
}

func TestResumeFlow_UnknownTranscriptStillResumes(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)

	if w := doFlow(h, "POST", "/api/flows/"+id+"/resume", ""); w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want 1", len(fake.created))
	}
}

func TestResumeFlow_ExistingTranscriptResumes(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)
	noteTranscript(t, s, id, leadTranscript(t, t.TempDir(), resumeLeadSession))

	if w := doFlow(h, "POST", "/api/flows/"+id+"/resume", ""); w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 1 {
		t.Errorf("created %d terminals, want 1", len(fake.created))
	}
}

func TestResumeFlow_ForceForksTheSession(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)

	if w := doFlow(h, "POST", "/api/flows/"+id+"/resume", `{"force":true}`); w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	cmd := fake.created[0].Command
	n := len(cmd)
	if n < 3 || cmd[n-3] != "--resume" || cmd[n-2] != resumeLeadSession || cmd[n-1] != "--fork-session" {
		t.Errorf("command = %v, want it to end with --resume %s --fork-session", cmd, resumeLeadSession)
	}
}

func TestResumeFlow_WithoutForceDoesNotFork(t *testing.T) {
	_, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)

	if w := doFlow(h, "POST", "/api/flows/"+id+"/resume", ""); w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	if cmd := fake.created[0].Command; slices.Contains(cmd, "--fork-session") {
		t.Errorf("command = %v, want no --fork-session", cmd)
	}
}

func TestResumeFlow_KeepsTheStoredPermissionMode(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mode        string
		allowBypass *bool
		wantFlag    bool   // the command carries --allow-dangerously-skip-permissions
		wantMode    string // "" when the command carries no --permission-mode
		wantWarning bool
	}{
		{"auto", "auto", nil, true, "", false},
		{"auto without bypass", "auto", boolPtr(false), false, "", false},
		{"bypass by default", "bypassPermissions", nil, true, "bypassPermissions", false},
		{"bypass allowed", "bypassPermissions", boolPtr(true), true, "bypassPermissions", false},
		{"bypass not allowed", "bypassPermissions", boolPtr(false), false, "", true},
	} {
		s, fake, h := coordinatorTestServer(t)
		table := roles.Table{Lead: &roles.Setting{Model: "opus", Effort: "high", Mode: tc.mode, AllowBypass: tc.allowBypass}}
		if err := roles.SaveProject(filepath.Join(s.projectRoot, ".stratus.json"), table); err != nil {
			t.Fatal(err)
		}
		id := startResumableFlow(t, h, resumeLeadSession)

		w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
		if w.Code != http.StatusCreated {
			t.Fatalf("%s: resume = %d %s", tc.name, w.Code, w.Body.String())
		}
		cmd := fake.created[0].Command
		i := slices.Index(cmd, "--permission-mode")
		switch {
		case tc.wantMode != "" && (i < 0 || cmd[i+1] != tc.wantMode):
			t.Errorf("%s: command = %v, want --permission-mode %s", tc.name, cmd, tc.wantMode)
		case tc.wantMode == "" && i >= 0:
			t.Errorf("%s: command = %v, want no --permission-mode", tc.name, cmd)
		}
		if got := slices.Contains(cmd, "--allow-dangerously-skip-permissions"); got != tc.wantFlag {
			t.Errorf("%s: command has --allow-dangerously-skip-permissions = %v, want %v: %v", tc.name, got, tc.wantFlag, cmd)
		}
		if got := fake.created[0].NoBypass; got == tc.wantFlag {
			t.Errorf("%s: NoBypass = %v, want %v", tc.name, got, !tc.wantFlag)
		}
		warned := strings.Contains(w.Body.String(), "Vedenie beží v režime default.")
		if warned != tc.wantWarning {
			t.Errorf("%s: warning shown = %v, want %v (%s)", tc.name, warned, tc.wantWarning, w.Body.String())
		}
	}
}

func TestResumeFlow_PointsTheFlowAtTheNewTab(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)

	w := doFlow(h, "POST", "/api/flows/"+id+"/resume", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	var out struct {
		TerminalID string `json:"terminal_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := leadFlow(t, s, id).LeadTerminal; got != out.TerminalID || got != fake.createdID[0] {
		t.Errorf("lead_terminal = %q, want the new tab %q", got, out.TerminalID)
	}
}

// sessionOnCreate is a terminal manager whose terminals start a Claude session at once: the
// SessionStart of the new session reaches the server while the terminal is still being created.
type sessionOnCreate struct {
	*fakeTerminals
	s       *Server
	session string
	source  string
	code    chan int
}

func (c *sessionOnCreate) CreateWith(id string, opts terminal.CreateOptions) (*terminal.Session, error) {
	sess, err := c.fakeTerminals.CreateWith(id, opts)
	go func() {
		c.code <- postSessionEvent(c.s, sessionEventBody("session_start", c.session, id, c.source, "")).Code
	}()
	// Long enough for an unguarded session event to be fully handled before the caller goes on.
	time.Sleep(100 * time.Millisecond)
	return sess, err
}

func TestResumeFlow_ForkedSessionStartingAtOnceTakesTheFlowOver(t *testing.T) {
	s, fake, h := coordinatorTestServerFileDB(t)
	hook := &sessionOnCreate{fakeTerminals: fake, s: s, session: "s9", source: "fork", code: make(chan int, 1)}
	s.terminals = hook
	id := startResumableFlow(t, h, resumeLeadSession)

	if w := doFlow(h, "POST", "/api/flows/"+id+"/resume", `{"force":true}`); w.Code != http.StatusCreated {
		t.Fatalf("resume = %d %s", w.Code, w.Body.String())
	}
	if code := <-hook.code; code != http.StatusOK {
		t.Fatalf("session_start = %d", code)
	}
	if got := leadFlow(t, s, id).LeadSession; got != "s9" {
		t.Errorf("lead_session = %q, want the forked session s9", got)
	}
}
