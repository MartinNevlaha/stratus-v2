package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/terminal"
	"github.com/MartinNevlaha/stratus-v2/waits"
)

const (
	freshBusy     = "Vedenie práve pracuje alebo čaká na tvoju odpoveď. Skús to, keď dokončí ťah."
	freshNoTab    = "Vedenie tohto flowu nebeží v záložke."
	freshInFlight = "Čistý kontext sa už pripravuje."
	freshNotPlan  = "flow nemá schválený plán"
	freshNotSeen  = "Relácia sa po /clear neohlásila; pokračovací prompt som neposlal."
	clearKeys     = "\x15/clear"
	enterKey      = "\r"
)

// freshServer is a server with a flow whose plan is read (and approved when asked), led by
// resumeLeadSession, which runs idle in the lead tab t1. Adoption waits up to a second.
func freshServer(t *testing.T, approved bool) (*Server, *fakeTerminals, http.Handler, *flow.Flow) {
	t.Helper()
	s, fake, h := coordinatorTestServerFileDB(t)
	s.clearEnterDelay = time.Millisecond
	s.clearAdoptTimeout = time.Second
	s.waits = waits.NewStore(time.Now)
	f := planFlow(t, s, h, approved)
	fake.infos = []terminal.Info{{ID: "t1", Kind: terminal.KindLead, Label: "Vedenie"}}
	storeLeadSession(t, s, "t1")
	if _, err := s.flows.NoteLead(f.ID, "t1", ""); err != nil {
		t.Fatal(err)
	}
	return s, fake, h, leadFlow(t, s, f.ID)
}

func postFresh(h http.Handler, id string) *httptest.ResponseRecorder {
	return doFlow(h, "POST", "/api/flows/"+id+"/fresh-context", "")
}

// newSessionAfter reports a session_start of session in t1 with the source clear after delay.
func newSessionAfter(s *Server, session string, delay time.Duration) {
	go func() {
		time.Sleep(delay)
		postSessionEvent(s, sessionEventBody("session_start", session, "t1", "clear", ""))
	}()
}

type freshReply struct {
	TerminalID string `json:"terminal_id"`
	Label      string `json:"label"`
	Continued  bool   `json:"continued"`
}

func decodeFresh(t *testing.T, w *httptest.ResponseRecorder) freshReply {
	t.Helper()
	var out freshReply
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode fresh-context: %v (%s)", err, w.Body.String())
	}
	return out
}

func TestFreshContext_RefusesWhileVedenieWorks(t *testing.T) {
	busy := map[string]func(t *testing.T, s *Server){
		"working": func(t *testing.T, s *Server) {
			mustPostEvent(t, s, sessionEventBody("prompt", resumeLeadSession, "t1", "", ""))
		},
		"waiting for a permission": func(t *testing.T, s *Server) {
			mustPostEvent(t, s, `{"event":"waiting","session_id":"`+resumeLeadSession+`","terminal_id":"t1","waiting_type":"permission_prompt"}`)
		},
		"idle with an open wait": func(t *testing.T, s *Server) {
			s.waits.OpenPermission(resumeLeadSession, "", "t1", "Bash", "ls")
		},
	}
	for name, setUp := range busy {
		t.Run(name, func(t *testing.T) {
			s, fake, h, f := freshServer(t, true)
			setUp(t, s)

			w := postFresh(h, f.ID)
			if w.Code != http.StatusConflict || errorOf(t, w.Body.Bytes()) != freshBusy {
				t.Fatalf("fresh-context = %d %s, want 409 %q", w.Code, w.Body.String(), freshBusy)
			}
			if got := fake.written(); len(got) != 0 {
				t.Errorf("wrote %q into the terminal of a busy session", got)
			}
		})
	}
}

func TestFreshContext_ClearsThenContinuesAfterTheHandover(t *testing.T) {
	s, fake, h, f := freshServer(t, true)
	fake.onWrite = func(n int, _ string) {
		if n == 2 {
			newSessionAfter(s, "s2", 30*time.Millisecond)
		}
	}

	w := postFresh(h, f.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("fresh-context = %d %s", w.Code, w.Body.String())
	}
	if got := decodeFresh(t, w); !got.Continued || got.TerminalID != "t1" || got.Label != "Vedenie" {
		t.Errorf("reply = %+v, want continued in t1 (Vedenie)", got)
	}
	want := []string{clearKeys, enterKey, continuePrompt(leadFlow(t, s, f.ID), s.projectRoot), enterKey}
	if got := fake.written(); !slices.Equal(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
	if got := leadFlow(t, s, f.ID); got.LeadSession != "s2" || got.LeadTerminal != "t1" {
		t.Errorf("lead = %q in %q, want s2 in t1", got.LeadSession, got.LeadTerminal)
	}
}

func TestFreshContext_NoNewSessionSendsNoPrompt(t *testing.T) {
	s, fake, h, f := freshServer(t, true)
	s.clearAdoptTimeout = 200 * time.Millisecond

	w := postFresh(h, f.ID)
	if w.Code != http.StatusConflict {
		t.Fatalf("fresh-context = %d %s, want 409", w.Code, w.Body.String())
	}
	if code, msg := resumeError(t, w.Body.Bytes()); code != "not_adopted" || msg != freshNotSeen {
		t.Errorf("error = %q %q, want not_adopted %q", code, msg, freshNotSeen)
	}
	if got, want := fake.written(), []string{clearKeys, enterKey}; !slices.Equal(got, want) {
		t.Errorf("writes = %q, want only the clear %q", got, want)
	}
}

func TestFreshContext_StopsWaitingWhenTheRequestIsCancelled(t *testing.T) {
	s, fake, h, f := freshServer(t, true)
	s.clearAdoptTimeout = 5 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	fake.onWrite = func(n int, _ string) {
		if n == 2 {
			time.AfterFunc(50*time.Millisecond, cancel)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/flows/"+f.ID+"/fresh-context", nil).WithContext(ctx)
	w := httptest.NewRecorder()

	start := time.Now()
	h.ServeHTTP(w, req)

	if time.Since(start) > 2*time.Second {
		t.Errorf("the handler waited %v after the request was cancelled", time.Since(start))
	}
	if got, want := fake.written(), []string{clearKeys, enterKey}; !slices.Equal(got, want) {
		t.Errorf("writes = %q, want only the clear %q", got, want)
	}
	// The guard is released: a later request is not told one is being prepared.
	s.clearAdoptTimeout = 50 * time.Millisecond
	if w := postFresh(h, f.ID); strings.Contains(w.Body.String(), freshInFlight) {
		t.Errorf("a finished request still holds the flow: %s", w.Body.String())
	}
}

func TestFreshContext_SecondRequestWhileBusyIs409(t *testing.T) {
	s, fake, h, f := freshServer(t, true)
	s.clearAdoptTimeout = 5 * time.Second
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- postFresh(h, f.ID) }()
	deadline := time.Now().Add(2 * time.Second)
	for len(fake.written()) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the first request wrote %q, want the clear", fake.written())
		}
		time.Sleep(5 * time.Millisecond)
	}

	w := postFresh(h, f.ID)
	if w.Code != http.StatusConflict || errorOf(t, w.Body.Bytes()) != freshInFlight {
		t.Fatalf("second request = %d %s, want 409 %q", w.Code, w.Body.String(), freshInFlight)
	}
	if got := fake.written(); len(got) != 2 {
		t.Errorf("writes = %q, the second request must write nothing", got)
	}

	newSessionAfter(s, "s2", 0)
	if w := <-first; w.Code != http.StatusOK || !decodeFresh(t, w).Continued {
		t.Errorf("first request = %d %s, want it to continue", w.Code, w.Body.String())
	}
	if got := fake.written(); len(got) != 4 {
		t.Errorf("writes = %q, want the clear and the prompt once", got)
	}
}

func TestFreshContext_EndedFlowOnlyClears(t *testing.T) {
	s, fake, h, f := freshServer(t, true)
	if _, err := s.flows.Close(f.ID); err != nil {
		t.Fatal(err)
	}

	w := postFresh(h, f.ID)
	if w.Code != http.StatusOK || decodeFresh(t, w).Continued {
		t.Fatalf("fresh-context = %d %s, want 200 without continuing", w.Code, w.Body.String())
	}
	if got, want := fake.written(), []string{clearKeys, enterKey}; !slices.Equal(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

func TestFreshContext_IdlePromptNotificationCountsAsIdle(t *testing.T) {
	s, fake, h, f := freshServer(t, true)
	if _, err := s.flows.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	mustPostEvent(t, s, `{"event":"waiting","session_id":"`+resumeLeadSession+`","terminal_id":"t1","waiting_type":"idle_prompt"}`)

	if w := postFresh(h, f.ID); w.Code != http.StatusOK {
		t.Fatalf("fresh-context = %d %s, want 200", w.Code, w.Body.String())
	}
	if got := fake.written(); len(got) != 2 {
		t.Errorf("writes = %q, want the clear", got)
	}
}

func TestFreshContext_EndedFlowWithAnotherSessionInTheTabIs409(t *testing.T) {
	s, fake, h, f := freshServer(t, true)
	if _, err := s.flows.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	mustPostEvent(t, s, sessionEventBody("session_start", "s2", "t1", "clear", ""))

	w := postFresh(h, f.ID)
	if w.Code != http.StatusConflict || errorOf(t, w.Body.Bytes()) != freshNoTab {
		t.Fatalf("fresh-context = %d %s, want 409 %q", w.Code, w.Body.String(), freshNoTab)
	}
	if got := fake.written(); len(got) != 0 {
		t.Errorf("wrote %q into a tab of another session", got)
	}
}

func TestFreshContext_UnapprovedOrStalePlanIs409(t *testing.T) {
	t.Run("unapproved", func(t *testing.T) {
		_, fake, h, f := freshServer(t, false)
		w := postFresh(h, f.ID)
		if w.Code != http.StatusConflict || errorOf(t, w.Body.Bytes()) != freshNotPlan {
			t.Fatalf("fresh-context = %d %s, want 409 %q", w.Code, w.Body.String(), freshNotPlan)
		}
		if got := fake.written(); len(got) != 0 {
			t.Errorf("wrote %q", got)
		}
	})
	t.Run("changed after the approval", func(t *testing.T) {
		s, fake, h, f := freshServer(t, true)
		changePlan(t, s, h, f)
		w := postFresh(h, f.ID)
		if w.Code != http.StatusConflict || errorOf(t, w.Body.Bytes()) != freshNotPlan {
			t.Fatalf("fresh-context = %d %s, want 409 %q", w.Code, w.Body.String(), freshNotPlan)
		}
		if got := fake.written(); len(got) != 0 {
			t.Errorf("wrote %q", got)
		}
	})
}

// changePlan edits the flow's plan file and lets the flow see it, which makes the approval stale.
func changePlan(t *testing.T, s *Server, h http.Handler, f *flow.Flow) {
	t.Helper()
	plan := s.projectRoot + "/docs/superpowers/plans/p.md"
	if err := os.WriteFile(plan, []byte(approvalPlanMD+"\n### Task 3: Three\n\nz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"session_id": resumeLeadSession, "kind": "file", "paths": []string{plan}})
	if w := doFlow(h, "POST", "/api/flows/observe", string(body)); w.Code != http.StatusOK {
		t.Fatalf("observe = %d %s", w.Code, w.Body.String())
	}
	if got := leadFlow(t, s, f.ID); got.Approval == nil || !got.Approval.Stale {
		t.Fatalf("approval = %+v, want it stale", got.Approval)
	}
}

func TestFreshContext_DeadTabIs409(t *testing.T) {
	_, fake, h, f := freshServer(t, true)
	fake.infos = nil

	w := postFresh(h, f.ID)
	if w.Code != http.StatusConflict || errorOf(t, w.Body.Bytes()) != freshNoTab {
		t.Fatalf("fresh-context = %d %s, want 409 %q", w.Code, w.Body.String(), freshNoTab)
	}
	if got := fake.written(); len(got) != 0 {
		t.Errorf("wrote %q", got)
	}
}

func TestFreshContext_UnknownFlowIs404(t *testing.T) {
	_, _, h, _ := freshServer(t, true)
	if w := postFresh(h, "nope"); w.Code != http.StatusNotFound {
		t.Fatalf("fresh-context = %d %s, want 404", w.Code, w.Body.String())
	}
}

func TestFlowLead_ReportsTheLastContext(t *testing.T) {
	s, _, h, f := freshServer(t, true)
	if got := getLead(t, h, f.ID).ContextTokens; got != 0 {
		t.Errorf("context_tokens = %d for a session without a meter, want 0", got)
	}
	if _, _, err := s.db.SetSessionMeter(db.SessionMeter{SessionID: resumeLeadSession, ContextTokens: 90000, ContextSize: 200000}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := getLead(t, h, f.ID).ContextTokens; got != 90000 {
		t.Errorf("live session: context_tokens = %d, want 90000", got)
	}

	// The session ended: its last context is the one session_usage kept.
	if err := s.db.UpsertSessionUsage(db.SessionUsageRow{SessionID: resumeLeadSession, ContextTokens: 412000}, time.Now()); err != nil {
		t.Fatal(err)
	}
	mustPostEvent(t, s, sessionEventBody("session_end", resumeLeadSession, "t1", "", ""))
	if got := getLead(t, h, f.ID).ContextTokens; got != 412000 {
		t.Errorf("ended session: context_tokens = %d, want 412000", got)
	}
}
