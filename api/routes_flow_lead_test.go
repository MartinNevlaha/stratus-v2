package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// leadServer is a server with a running flow led by session s1 and two live tabs: t1, a lead,
// and sh, a shell. home holds the transcripts the server may read.
func leadServer(t *testing.T) (s *Server, flowID, home string) {
	t.Helper()
	s, fake := newTerminalsServer(t, t.TempDir())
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
		s, id, home := leadServer(t)
		mustPostEvent(t, s, sessionEventBody("session_start", "s1", "t1", "resume", ""))
		oldPath, newPath := leadTranscript(t, home, "s1"), leadTranscript(t, home, "s2")

		done := make(chan struct{}, 2)
		go func() {
			postSessionEvent(s, sessionEventBody("stop", "s1", "t1", "", oldPath))
			done <- struct{}{}
		}()
		go func() {
			postSessionEvent(s, sessionEventBody("session_start", "s2", "t1", "clear", newPath))
			done <- struct{}{}
		}()
		<-done
		<-done

		f := leadFlow(t, s, id)
		if f.LeadSession != "s2" || f.LeadTerminal != "t1" || f.LeadTranscript != newPath || handOvers(f) != 1 {
			t.Fatalf("round %d: lead %q in %q with %q, hand-overs %d; want s2 in t1 with %q once",
				i, f.LeadSession, f.LeadTerminal, f.LeadTranscript, handOvers(f), newPath)
		}
	}
}
