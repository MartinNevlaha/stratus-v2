package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// leadServer is a server with a running flow led by session s1 and two live tabs: t1, a lead,
// and sh, a shell. home holds the transcripts the server may read.
func leadServer(t *testing.T) (s *Server, flowID, home string) {
	t.Helper()
	return newLeadServer(t, false)
}

// leadServerFileDB is leadServer on a file-backed database, for tests that send concurrent requests.
func leadServerFileDB(t *testing.T) (s *Server, flowID, home string) {
	t.Helper()
	return newLeadServer(t, true)
}

func newLeadServer(t *testing.T, fileDB bool) (s *Server, flowID, home string) {
	t.Helper()
	s, fake := newTerminalsServer(t, t.TempDir())
	if fileDB {
		s.db = setupFileTestDB(t)
	}
	s.initFlows()
	s.userHome = t.TempDir()
	fake.infos = []terminal.Info{{ID: "t1", Kind: terminal.KindLead, Label: "Vedenie"}, {ID: "sh", Kind: terminal.KindShell, Label: "Terminál"}}
	f, err := s.flows.Start(flow.StartInput{Title: "Vedenie v záložke", Reason: "test", SessionID: "s1", Steps: []string{"plan", "implement"}})
	if err != nil {
		t.Fatal(err)
	}
	return s, f.ID, s.userHome
}

// leadTranscript writes an empty transcript of the session under home's projects directory.
func leadTranscript(t *testing.T, home, session string) string {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", "-p-shop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, session+".jsonl")
	if err := os.WriteFile(p, []byte(transcriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func sessionEventBody(event, session, terminal, source, transcript string) string {
	b := `{"event":"` + event + `","session_id":"` + session + `","terminal_id":"` + terminal + `"`
	if source != "" {
		b += `,"source":"` + source + `"`
	}
	if transcript != "" {
		b += `,"transcript_path":"` + transcript + `"`
	}
	return b + `}`
}

func mustPostEvent(t *testing.T, s *Server, body string) {
	t.Helper()
	if w := postSessionEvent(s, body); w.Code != http.StatusOK {
		t.Fatalf("POST %s -> %d %s", body, w.Code, w.Body.String())
	}
}

func leadFlow(t *testing.T, s *Server, id string) *flow.Flow {
	t.Helper()
	f, err := s.flows.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func handOvers(f *flow.Flow) int {
	n := 0
	for _, h := range f.History {
		if h.Change == "Vedenie pokračuje v novej relácii." {
			n++
		}
	}
	return n
}

// stopOfTheLead is the first stop of s1 in t1: it teaches the flow the tab.
func stopOfTheLead(t *testing.T, s *Server, home string) {
	t.Helper()
	mustPostEvent(t, s, sessionEventBody("stop", "s1", "t1", "", leadTranscript(t, home, "s1")))
}

func TestSessionEvent_StopOfTheLeadRecordsTabAndTranscript(t *testing.T) {
	s, id, home := leadServer(t)
	path := leadTranscript(t, home, "s1")

	mustPostEvent(t, s, sessionEventBody("stop", "s1", "t1", "", path))

	f := leadFlow(t, s, id)
	if f.LeadTerminal != "t1" || f.LeadTranscript != path {
		t.Errorf("lead_terminal = %q, lead_transcript = %q; want t1 and %q", f.LeadTerminal, f.LeadTranscript, path)
	}
}

func TestSessionEvent_StopRefusesATranscriptOutsideTheProjectsDirectory(t *testing.T) {
	s, id, home := leadServer(t)
	outside := filepath.Join(home, "s1.jsonl")
	if err := os.WriteFile(outside, []byte(transcriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}

	mustPostEvent(t, s, sessionEventBody("stop", "s1", "t1", "", outside))

	f := leadFlow(t, s, id)
	if f.LeadTerminal != "t1" || f.LeadTranscript != "" {
		t.Errorf("lead_terminal = %q, lead_transcript = %q; want the tab noted and no transcript", f.LeadTerminal, f.LeadTranscript)
	}
}

func TestSessionEvent_ClearInTheLeadTabHandsTheFlowOver(t *testing.T) {
	s, id, home := leadServer(t)
	stopOfTheLead(t, s, home)
	path := leadTranscript(t, home, "s2")

	mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", "clear", path))

	f := leadFlow(t, s, id)
	if f.LeadSession != "s2" || f.LeadTerminal != "t1" || f.LeadTranscript != path {
		t.Errorf("lead = %q in %q with %q; want s2 in t1 with %q", f.LeadSession, f.LeadTerminal, f.LeadTranscript, path)
	}
	if running, err := s.flows.RunningForSession("s2"); err != nil || running == nil || running.ID != id {
		t.Errorf("RunningForSession(s2) = %+v, %v; want the flow", running, err)
	}
}

func TestSessionEvent_HandOverWithoutATranscriptYetKeepsNoStalePath(t *testing.T) {
	s, id, home := leadServer(t)
	stopOfTheLead(t, s, home)
	missing := filepath.Join(home, ".claude", "projects", "-p-shop", "s2.jsonl") // not written yet

	mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", "clear", missing))

	f := leadFlow(t, s, id)
	if f.LeadSession != "s2" || f.LeadTranscript != "" {
		t.Fatalf("lead = %q with transcript %q; want s2 with none (the old session's path must not stay)", f.LeadSession, f.LeadTranscript)
	}
	// The transcript is learnt at the new session's first stop.
	path := leadTranscript(t, home, "s2")
	mustPostEvent(t, s, sessionEventBody("stop", "s2", "t1", "", path))
	if got := leadFlow(t, s, id).LeadTranscript; got != path {
		t.Errorf("lead_transcript = %q, want %q", got, path)
	}
}

func TestSessionEvent_ForkAndStartupHandOverToo(t *testing.T) {
	for _, source := range []string{"fork", "startup"} {
		t.Run(source, func(t *testing.T) {
			s, id, home := leadServer(t)
			stopOfTheLead(t, s, home)

			mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", source, ""))

			if f := leadFlow(t, s, id); f.LeadSession != "s2" {
				t.Errorf("lead_session = %q, want s2 after %s", f.LeadSession, source)
			}
		})
	}
}

func TestSessionEvent_ResumeAndCompactDoNotHandOver(t *testing.T) {
	for _, source := range []string{"resume", "compact", ""} {
		t.Run("source="+source, func(t *testing.T) {
			s, id, home := leadServer(t)
			stopOfTheLead(t, s, home)

			mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", source, ""))

			if f := leadFlow(t, s, id); f.LeadSession != "s1" || handOvers(f) != 0 {
				t.Errorf("lead_session = %q, hand-overs %d; want s1 and none after %q", f.LeadSession, handOvers(f), source)
			}
		})
	}
}

func TestSessionEvent_ShellTabDoesNotHandOver(t *testing.T) {
	s, id, _ := leadServer(t)
	if _, err := s.flows.NoteLead(id, "sh", ""); err != nil {
		t.Fatal(err)
	}

	mustPostEvent(t, s, sessionEventBody("session_start", "s2", "sh", "clear", ""))

	if f := leadFlow(t, s, id); f.LeadSession != "s1" || handOvers(f) != 0 {
		t.Errorf("lead_session = %q, hand-overs %d; want s1 and none for a shell tab", f.LeadSession, handOvers(f))
	}
}

func TestSessionEvent_UnknownOrMissingTabDoesNotHandOver(t *testing.T) {
	s, id, home := leadServer(t)
	stopOfTheLead(t, s, home)
	if _, err := s.flows.NoteLead(id, "gone", ""); err != nil {
		t.Fatal(err)
	}
	for _, tab := range []string{"", "gone", "other"} {
		mustPostEvent(t, s, sessionEventBody("session_start", "s2", tab, "clear", ""))
	}
	if f := leadFlow(t, s, id); f.LeadSession != "s1" {
		t.Errorf("lead_session = %q, want s1: no live lead tab named", f.LeadSession)
	}
}

func TestSessionEvent_DuplicateStartIsIdempotent(t *testing.T) {
	s, id, home := leadServer(t)
	stopOfTheLead(t, s, home)
	body := sessionEventBody("session_start", "s2", "t1", "clear", "")

	mustPostEvent(t, s, body)
	mustPostEvent(t, s, body)

	f := leadFlow(t, s, id)
	if f.LeadSession != "s2" || handOvers(f) != 1 {
		t.Errorf("lead_session = %q, hand-overs %d; want s2 and one entry", f.LeadSession, handOvers(f))
	}
}

// SessionStart of the new session and Stop of the old one may arrive in either order: the lead
// and its tab end the same, and the old session never takes the flow's transcript back.
func TestSessionEvent_StopOfTheOldSessionAfterTheHandOverChangesNothing(t *testing.T) {
	s, id, home := leadServer(t)
	stopOfTheLead(t, s, home)
	newPath := leadTranscript(t, home, "s2")
	mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", "clear", newPath))
	before := leadFlow(t, s, id)

	mustPostEvent(t, s, sessionEventBody("stop", "s1", "t1", "", leadTranscript(t, home, "s1")))

	f := leadFlow(t, s, id)
	if f.LeadSession != "s2" || f.LeadTranscript != newPath || f.UpdatedAt != before.UpdatedAt {
		t.Errorf("flow after the old stop = lead %q, transcript %q; want s2 and %q unchanged", f.LeadSession, f.LeadTranscript, newPath)
	}
}

func TestSessionEvent_StartOfTheNewSessionBeforeAnyStopTeachesNothingWrong(t *testing.T) {
	// The flow never heard of its tab: a clear cannot be followed, and nothing breaks.
	s, id, _ := leadServer(t)

	mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", "clear", ""))

	if f := leadFlow(t, s, id); f.LeadSession != "s1" || f.LeadTerminal != "" {
		t.Errorf("lead = %q in %q; want s1 and no tab", f.LeadSession, f.LeadTerminal)
	}
}

func TestSessionEvent_AnAgentsStopIsNotTheLeads(t *testing.T) {
	s, id, home := leadServer(t)
	path := leadTranscript(t, home, "s1")

	mustPostEvent(t, s, `{"event":"stop","session_id":"s1","terminal_id":"t1","agent_id":"a1","transcript_path":"`+path+`"}`)

	if f := leadFlow(t, s, id); f.LeadTerminal != "" || f.LeadTranscript != "" {
		t.Errorf("lead_terminal = %q, lead_transcript = %q; want nothing from an agent's event", f.LeadTerminal, f.LeadTranscript)
	}
}

func TestSessionEvent_SessionStartOfTheLeadNotesItsTab(t *testing.T) {
	// A resumed lead (same session) in its tab: the tab is learnt without waiting for a stop.
	s, id, _ := leadServer(t)

	mustPostEvent(t, s, sessionEventBody("session_start", "s1", "t1", "resume", ""))

	if f := leadFlow(t, s, id); f.LeadTerminal != "t1" || f.LeadSession != "s1" {
		t.Errorf("lead = %q in %q; want s1 in t1", f.LeadSession, f.LeadTerminal)
	}
}

func TestSessionEvent_AfterHandoverImplementSkillStaysInTheFlow(t *testing.T) {
	s, id, home := leadServer(t)
	stopOfTheLead(t, s, home)
	mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", "clear", ""))

	req := httptest.NewRequest(http.MethodPost, "/api/flows/observe", strings.NewReader(
		`{"session_id":"s2","cwd":"/p/shop","kind":"skill","skill":"superpowers:subagent-driven-development","args":""}`))
	w := httptest.NewRecorder()
	s.handleObserveFlow(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"flow_id":"`+id+`"`) {
		t.Fatalf("observe -> %d %s, want the existing flow %s", w.Code, w.Body.String(), id)
	}

	running, err := s.flows.List("running", 10)
	if err != nil || len(running) != 1 || running[0].ID != id {
		t.Fatalf("running flows = %v, %v; want only %s", running, err, id)
	}
}

// The stop of the old session and the start of the new one race: whichever the server handles
// first, the new session leads with its own transcript and the old one's stop writes nothing.
func TestSessionEvent_StopAndStartRaceEndWithTheNewLead(t *testing.T) {
	for i := 0; i < 20; i++ {
		s, id, home := leadServerFileDB(t)
		mustPostEvent(t, s, sessionEventBody("session_start", "s1", "t1", "resume", ""))
		oldPath, newPath := leadTranscript(t, home, "s1"), leadTranscript(t, home, "s2")

		codes := make(chan int, 2)
		go func() { codes <- postSessionEvent(s, sessionEventBody("stop", "s1", "t1", "", oldPath)).Code }()
		go func() {
			codes <- postSessionEvent(s, sessionEventBody("session_start", "s2", "t1", "clear", newPath)).Code
		}()
		for j := 0; j < 2; j++ {
			if code := <-codes; code != http.StatusOK {
				t.Fatalf("round %d: session event = %d, want 200", i, code)
			}
		}

		f := leadFlow(t, s, id)
		if f.LeadSession != "s2" || f.LeadTerminal != "t1" || f.LeadTranscript != newPath || handOvers(f) != 1 {
			t.Fatalf("round %d: lead %q in %q with %q, hand-overs %d; want s2 in t1 with %q once",
				i, f.LeadSession, f.LeadTerminal, f.LeadTranscript, handOvers(f), newPath)
		}
	}
}

// planFlow starts a flow titled "Košík" led by the resumable session, lets it read a two-task
// plan and an SDD ledger under the server's project root, and approves the plan when asked.
func planFlow(t *testing.T, s *Server, h http.Handler, approved bool) *flow.Flow {
	t.Helper()
	id := startResumableFlowTitled(t, h, "Košík")
	plan := filepath.Join(s.projectRoot, "docs/superpowers/plans/p.md")
	ledger := filepath.Join(s.projectRoot, ".superpowers/sdd/p/progress.md")
	for path, content := range map[string]string{
		plan:   approvalPlanMD,
		ledger: "# SDD ledger — plan: docs/superpowers/plans/p.md\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.flows.Observe(flow.Observation{SessionID: resumeLeadSession, Kind: "file", Paths: []string{plan, ledger}}); err != nil {
		t.Fatal(err)
	}
	if approved {
		if _, err := s.flows.Approve(id, "Adds the cart", ""); err != nil {
			t.Fatal(err)
		}
	}
	return leadFlow(t, s, id)
}

func startResumableFlowTitled(t *testing.T, h http.Handler, title string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"title": title, "reason": "new feature",
		"session_id": resumeLeadSession, "steps": []string{"plan", "implement"}})
	w := doFlow(h, "POST", "/api/flows", string(body))
	if w.Code != http.StatusCreated {
		t.Fatalf("start flow = %d %s", w.Code, w.Body.String())
	}
	return decodeFlow(t, w).ID
}

type leadReport struct {
	ContextTokens int    `json:"context_tokens"`
	SessionID     string `json:"session_id"`
	Running       bool   `json:"running"`
	TerminalID    string `json:"terminal_id"`
	Label         string `json:"label"`
	Transcript    string `json:"transcript"`
}

func getLead(t *testing.T, h http.Handler, id string) leadReport {
	t.Helper()
	w := doFlow(h, "GET", "/api/flows/"+id+"/lead", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET lead = %d %s", w.Code, w.Body.String())
	}
	var out leadReport
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode lead: %v (%s)", err, w.Body.String())
	}
	return out
}

func TestFlowLead_ReportsTranscriptState(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	id := startResumableFlow(t, h, resumeLeadSession)

	if got := getLead(t, h, id); got.Transcript != "unknown" || got.Running || got.SessionID != resumeLeadSession {
		t.Errorf("fresh flow: %+v, want unknown transcript, not running, session %s", got, resumeLeadSession)
	}

	noteTranscript(t, s, id, filepath.Join(t.TempDir(), "gone.jsonl"))
	if got := getLead(t, h, id); got.Transcript != "missing" {
		t.Errorf("transcript = %q, want missing", got.Transcript)
	}

	noteTranscript(t, s, id, leadTranscript(t, t.TempDir(), resumeLeadSession))
	if got := getLead(t, h, id); got.Transcript != "ok" {
		t.Errorf("transcript = %q, want ok", got.Transcript)
	}

	fake.infos = []terminal.Info{{ID: "lead-7", Kind: terminal.KindLead, Label: "Vedenie 2", FlowID: id}}
	if got := getLead(t, h, id); !got.Running || got.TerminalID != "lead-7" || got.Label != "Vedenie 2" {
		t.Errorf("running lead: %+v, want lead-7 labelled Vedenie 2", got)
	}

	if w := doFlow(h, "GET", "/api/flows/nope/lead", ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown flow = %d, want 404", w.Code)
	}
}

func TestStartFlowLead_OpensLeadWithThePlanPrompt(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := planFlow(t, s, h, true)

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/lead", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("start lead = %d %s", w.Code, w.Body.String())
	}
	if len(fake.created) != 1 {
		t.Fatalf("created %d terminals, want 1", len(fake.created))
	}
	opts := fake.created[0]
	if opts.Kind != terminal.KindLead || opts.FlowID != f.ID {
		t.Errorf("terminal = kind %q flow %q, want lead of %s", opts.Kind, opts.FlowID, f.ID)
	}
	want := "Pokračuj vo flowe „Košík“ (id " + f.ID + "). Plán: docs/superpowers/plans/p.md. " +
		"Záznam SDD: .superpowers/sdd/p/progress.md. " +
		"Použi superpowers:subagent-driven-development a pokračuj prvou nedokončenou úlohou."
	if got := opts.Command[len(opts.Command)-1]; got != want {
		t.Errorf("prompt = %q\nwant   %q", got, want)
	}
	if slices.Contains(opts.Command, "--resume") {
		t.Errorf("command = %v, a fresh Vedenie must not resume", opts.Command)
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
	if got := leadFlow(t, s, f.ID).LeadTerminal; got != out.TerminalID {
		t.Errorf("lead_terminal = %q, want %q", got, out.TerminalID)
	}
}

func TestStartFlowLead_UnapprovedPlanSaysSo(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := planFlow(t, s, h, false)

	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/lead", ""); w.Code != http.StatusCreated {
		t.Fatalf("start lead = %d %s", w.Code, w.Body.String())
	}
	got := fake.created[0].Command[len(fake.created[0].Command)-1]
	if !strings.HasSuffix(got, " Plán ešte nie je schválený: dokonči ho a požiadaj o schválenie cez flow_approve.") ||
		strings.Contains(got, "subagent-driven-development") {
		t.Errorf("prompt = %q, want the unapproved-plan ending", got)
	}
}

func TestStartFlowLead_WithoutALedgerLeavesTheSddLineOut(t *testing.T) {
	f := &flow.Flow{ID: "f1", Title: "Košík", PlanRel: "docs/superpowers/plans/p.md"}
	got := continuePrompt(f, "/p")
	want := "Pokračuj vo flowe „Košík“ (id f1). Plán: docs/superpowers/plans/p.md. " +
		"Plán ešte nie je schválený: dokonči ho a požiadaj o schválenie cez flow_approve."
	if got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
}

func TestStartFlowLead_Refusals(t *testing.T) {
	t.Run("no terminals", func(t *testing.T) {
		s, _, h := coordinatorTestServer(t)
		f := planFlow(t, s, h, true)
		s.terminals = nil
		expectLeadRefusal(t, h, f.ID, "terminály nie sú k dispozícii")
	})
	t.Run("flow ended", func(t *testing.T) {
		s, fake, h := coordinatorTestServer(t)
		f := planFlow(t, s, h, true)
		if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/close", ""); w.Code != http.StatusOK {
			t.Fatalf("close = %d %s", w.Code, w.Body.String())
		}
		expectLeadRefusal(t, h, f.ID, "flow už skončil")
		assertNoneCreated(t, fake)
	})
	t.Run("lead runs", func(t *testing.T) {
		s, fake, h := coordinatorTestServer(t)
		f := planFlow(t, s, h, true)
		fake.infos = []terminal.Info{{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie", FlowID: f.ID}}
		expectLeadRefusal(t, h, f.ID, "Vedenie už beží v záložke „Vedenie“")
		assertNoneCreated(t, fake)
	})
	t.Run("lead runs in the recorded tab", func(t *testing.T) {
		s, fake, h := coordinatorTestServer(t)
		f := planFlow(t, s, h, true)
		fake.infos = []terminal.Info{{ID: "lead-1", Kind: terminal.KindLead, Label: "Vedenie 3"}}
		if _, err := s.flows.NoteLead(f.ID, "lead-1", ""); err != nil {
			t.Fatal(err)
		}
		expectLeadRefusal(t, h, f.ID, "Vedenie už beží v záložke „Vedenie 3“")
		assertNoneCreated(t, fake)
	})
	t.Run("no plan", func(t *testing.T) {
		_, fake, h := coordinatorTestServer(t)
		id := startResumableFlow(t, h, resumeLeadSession)
		expectLeadRefusal(t, h, id, "flow nemá plán, s ktorým sa dá pokračovať")
		assertNoneCreated(t, fake)
	})
}

func expectLeadRefusal(t *testing.T, h http.Handler, id, msg string) {
	t.Helper()
	w := doFlow(h, "POST", "/api/flows/"+id+"/lead", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("start lead = %d %s, want 409", w.Code, w.Body.String())
	}
	if _, got := resumeError(t, w.Body.Bytes()); got != msg {
		t.Errorf("error = %q, want %q", got, msg)
	}
}

func assertNoneCreated(t *testing.T, fake *fakeTerminals) {
	t.Helper()
	if len(fake.created) != 0 {
		t.Errorf("created %d terminals, want none", len(fake.created))
	}
}

func TestStartFlowLead_UnknownFlowIs404(t *testing.T) {
	_, _, h := coordinatorTestServer(t)
	if w := doFlow(h, "POST", "/api/flows/nope/lead", ""); w.Code != http.StatusNotFound {
		t.Fatalf("start lead = %d %s, want 404", w.Code, w.Body.String())
	}
}

func TestStartFlowLead_NewSessionBecomesTheLead(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	f := planFlow(t, s, h, true)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/lead", ""); w.Code != http.StatusCreated {
		t.Fatalf("start lead = %d %s", w.Code, w.Body.String())
	}

	mustPostEvent(t, s, sessionEventBody("session_start", "s9", fake.createdID[0], "startup", ""))

	if got := leadFlow(t, s, f.ID); got.LeadSession != "s9" || got.LeadTerminal != fake.createdID[0] {
		t.Errorf("lead = %q in %q, want s9 in %s", got.LeadSession, got.LeadTerminal, fake.createdID[0])
	}
}

func TestStartFlowLead_SessionStartingAtOnceTakesTheFlowOver(t *testing.T) {
	s, fake, h := coordinatorTestServerFileDB(t)
	f := planFlow(t, s, h, true)
	hook := &sessionOnCreate{fakeTerminals: fake, s: s, session: "s9", source: "startup", code: make(chan int, 1)}
	s.terminals = hook

	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/lead", ""); w.Code != http.StatusCreated {
		t.Fatalf("start lead = %d %s", w.Code, w.Body.String())
	}
	if code := <-hook.code; code != http.StatusOK {
		t.Fatalf("session_start = %d", code)
	}
	if got := leadFlow(t, s, f.ID).LeadSession; got != "s9" {
		t.Errorf("lead_session = %q, want the new session s9", got)
	}
}

func TestStartFlowLead_StoredBypassWithoutAllowStartsInDefault(t *testing.T) {
	s, fake, h := coordinatorTestServer(t)
	saveLeadCell(t, s.projectRoot, roles.Setting{Model: "opus", Effort: "high", Mode: "bypassPermissions", AllowBypass: boolPtr(false)})
	f := planFlow(t, s, h, true)

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/lead", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("start lead = %d %s", w.Code, w.Body.String())
	}
	cmd := fake.created[0].Command
	if i := slices.Index(cmd, "--permission-mode"); i < 0 || cmd[i+1] != "default" || slices.Contains(cmd, "--allow-dangerously-skip-permissions") {
		t.Errorf("command = %v, want --permission-mode default without the allow flag", cmd)
	}
	if !strings.Contains(w.Body.String(), "Vedenie beží v režime default.") {
		t.Errorf("body = %s, want the fallback warning", w.Body.String())
	}
}

func TestContinuePrompt_ControlCharactersOfTheTitleBecomeSpaces(t *testing.T) {
	f := &flow.Flow{ID: "f1", Title: "Ko\x1b[31mšík\x03\x15 a\u0085b\r\nc", PlanRel: "p.md"}
	got := continuePrompt(f, "/p")
	for _, r := range got {
		if unicode.IsControl(r) {
			t.Fatalf("prompt %q holds the control character %U, which the terminal would take as a key", got, r)
		}
	}
	if !strings.Contains(got, "Ko [31mšík   a b  c") {
		t.Errorf("prompt = %q, want the title with each control character as one space", got)
	}
}
