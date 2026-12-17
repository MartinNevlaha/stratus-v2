package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/waits"
)

func newSessionsServer(t *testing.T) *Server {
	t.Helper()
	return &Server{db: setupTestDB(t), hub: NewHub()}
}

func postSessionEvent(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/claude-sessions/events", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleSessionEvent(w, req)
	return w
}

func TestHandleSessionEvent_RejectsUnknownEvent(t *testing.T) {
	s := newSessionsServer(t)
	if w := postSessionEvent(s, `{"event":"bogus","session_id":"s1"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_RequiresSessionID(t *testing.T) {
	s := newSessionsServer(t)
	if w := postSessionEvent(s, `{"event":"prompt"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_RejectsLongSessionID(t *testing.T) {
	s := newSessionsServer(t)
	body := `{"event":"prompt","session_id":"` + strings.Repeat("x", 201) + `"}`
	if w := postSessionEvent(s, body); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_RejectsOversizedBody(t *testing.T) {
	s := newSessionsServer(t)
	body := `{"event":"prompt","session_id":"s1","message":"` + strings.Repeat("x", 70<<10) + `"}`
	if w := postSessionEvent(s, body); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_BroadcastsOnlyOnChange(t *testing.T) {
	s := newSessionsServer(t)
	ch := listenHub(s.hub)
	const body = `{"event":"waiting","session_id":"s1","waiting_type":"permission_prompt","message":"m"}`

	first := postSessionEvent(s, body)
	second := postSessionEvent(s, body)
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("codes = %d, %d", first.Code, second.Code)
	}
	if got := strings.TrimSpace(second.Body.String()); got != `{"changed":false}` {
		t.Errorf("second body = %s", got)
	}

	var msgs []Message
	for done := false; !done; {
		select {
		case m := <-ch:
			msgs = append(msgs, m)
		default:
			done = true
		}
	}
	if len(msgs) != 1 || msgs[0].Type != "session_state" {
		t.Fatalf("messages = %+v, want exactly one session_state", msgs)
	}
	raw, _ := json.Marshal(msgs[0].Payload)
	var data struct {
		SessionID string `json:"session_id"`
		State     string `json:"state"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.SessionID != "s1" || data.State != "waiting" {
		t.Errorf("data = %+v", data)
	}
}

func TestHandleListClaudeSessions_ReturnsStoredSessions(t *testing.T) {
	s := newSessionsServer(t)
	postSessionEvent(s, `{"event":"prompt","session_id":"s1"}`)

	w := httptest.NewRecorder()
	s.handleListClaudeSessions(w, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	var out struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			State     string `json:"state"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 1 || out.Sessions[0].State != "working" {
		t.Fatalf("sessions = %+v", out.Sessions)
	}
}

func TestHandleListClaudeSessions_EmptyIsArray(t *testing.T) {
	s := newSessionsServer(t)
	w := httptest.NewRecorder()
	s.handleListClaudeSessions(w, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	if got := strings.TrimSpace(w.Body.String()); got != `{"sessions":[]}` {
		t.Fatalf("body = %s", got)
	}
}

// waitsSessionsServer is a sessions server with a waits store.
func waitsSessionsServer(t *testing.T) *Server {
	t.Helper()
	s := newSessionsServer(t)
	s.waits = waits.NewStore(time.Now)
	return s
}

const askQuestion = `[{"question":"Q?","header":"H","options":[{"label":"A","description":"a"}],"multiSelect":false}]`

func openWaitQuestion(t *testing.T, s *Server, session, agent string) {
	t.Helper()
	var qs []waits.Question
	if err := json.Unmarshal([]byte(askQuestion), &qs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.waits.OpenQuestion(session, agent, "t1", qs, true); err != nil {
		t.Fatalf("open question: %v", err)
	}
}

func TestHandleSessionEvent_ToolClosesQuestion(t *testing.T) {
	s := waitsSessionsServer(t)
	openWaitQuestion(t, s, "s1", "")
	s.waits.OpenPermission("s1", "", "t1", "Bash", "ls")
	openWaitQuestion(t, s, "s2", "")

	if w := postSessionEvent(s, `{"event":"tool","session_id":"s1","tool_name":"AskUserQuestion"}`); w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	list := s.waits.List()
	if len(list) != 1 || list[0].SessionID != "s2" {
		t.Fatalf("waits after the tool event = %+v, want only the other session's", list)
	}
}

func TestHandleSessionEvent_SubagentToolKeepsQuestion(t *testing.T) {
	s := waitsSessionsServer(t)
	openWaitQuestion(t, s, "s1", "")

	if w := postSessionEvent(s, `{"event":"tool","session_id":"s1","agent_id":"a1","tool_name":"AskUserQuestion"}`); w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	if n := len(s.waits.List()); n != 1 {
		t.Fatalf("waits = %d, want the main agent's question kept", n)
	}
}

func TestHandleSessionEvent_OtherToolKeepsQuestion(t *testing.T) {
	s := waitsSessionsServer(t)
	openWaitQuestion(t, s, "s1", "")

	if w := postSessionEvent(s, `{"event":"tool","session_id":"s1","tool_name":"Read"}`); w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	if n := len(s.waits.List()); n != 1 {
		t.Fatalf("waits = %d, want the question kept after another tool", n)
	}
}

func TestHandleSessionEvent_StopClosesTurn(t *testing.T) {
	for _, event := range []string{"stop", "prompt", "stop_failure"} {
		t.Run(event, func(t *testing.T) {
			s := waitsSessionsServer(t)
			openWaitQuestion(t, s, "s1", "")
			openWaitQuestion(t, s, "s1", "a1")

			if w := postSessionEvent(s, `{"event":"`+event+`","session_id":"s1"}`); w.Code != http.StatusOK {
				t.Fatalf("code = %d %s", w.Code, w.Body.String())
			}
			list := s.waits.List()
			if len(list) != 1 || list[0].AgentID != "a1" {
				t.Fatalf("waits after %s = %+v, want only the subagent's", event, list)
			}
		})
	}
}

func TestHandleSessionEvent_SessionEndClosesAll(t *testing.T) {
	s := waitsSessionsServer(t)
	openWaitQuestion(t, s, "s1", "")
	openWaitQuestion(t, s, "s1", "a1")

	if w := postSessionEvent(s, `{"event":"session_end","session_id":"s1"}`); w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	if n := len(s.waits.List()); n != 0 {
		t.Fatalf("waits after session_end = %d, want 0", n)
	}
}

func TestHandleSessionEvent_UnknownEventClosesNothing(t *testing.T) {
	s := waitsSessionsServer(t)
	openWaitQuestion(t, s, "s1", "")

	if w := postSessionEvent(s, `{"event":"bogus","session_id":"s1"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
	if w := postSessionEvent(s, `{"event":"waiting","session_id":"s1","waiting_type":"idle_prompt"}`); w.Code != http.StatusOK {
		t.Fatalf("waiting code = %d %s", w.Code, w.Body.String())
	}
	if n := len(s.waits.List()); n != 1 {
		t.Fatalf("waits = %d, want 1 kept", n)
	}
}

func TestHandleSessionEvent_SubagentStopClosesThatAgentsWaits(t *testing.T) {
	s := waitsSessionsServer(t)
	openWaitQuestion(t, s, "s1", "")
	s.waits.OpenPermission("s1", "a1", "t1", "Bash", "ls")
	keepAgent := s.waits.OpenPermission("s1", "a2", "t1", "Bash", "pwd")
	openWaitQuestion(t, s, "s2", "a1")

	if w := postSessionEvent(s, `{"event":"subagent_stop","session_id":"s1","agent_id":"a1"}`); w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	var got []string
	for _, w := range s.waits.List() {
		got = append(got, w.SessionID+"/"+w.AgentID)
	}
	if len(got) != 3 {
		t.Fatalf("waits after subagent_stop = %v, want the main agent's, a2's and the other session's", got)
	}
	for _, w := range s.waits.List() {
		if w.SessionID == "s1" && w.AgentID == "a1" {
			t.Errorf("a1's wait left: %+v", w)
		}
		if w.ID == keepAgent.ID {
			return
		}
	}
	t.Error("a2's permission was closed")
}

func TestHandleSessionEvent_SubagentStopKeepsLeadSessionState(t *testing.T) {
	s := waitsSessionsServer(t)
	ch := listenHub(s.hub)
	const waiting = `{"event":"waiting","session_id":"s1","terminal_id":"t1","waiting_type":"permission_prompt","message":"m"}`
	if w := postSessionEvent(s, waiting); w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	drainHub(ch)
	before, err := s.db.ListClaudeSessions(time.Now().Add(-time.Hour))
	if err != nil || len(before) != 1 {
		t.Fatalf("sessions = %+v, %v", before, err)
	}

	w := postSessionEvent(s, `{"event":"subagent_stop","session_id":"s1","agent_id":"a1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"changed":false}` {
		t.Errorf("body = %s, want changed false", got)
	}
	after, err := s.db.ListClaudeSessions(time.Now().Add(-time.Hour))
	if err != nil || len(after) != 1 {
		t.Fatalf("sessions = %+v, %v", after, err)
	}
	if after[0] != before[0] {
		t.Errorf("session changed by subagent_stop:\nbefore %+v\nafter  %+v", before[0], after[0])
	}
	if msgs := drainHub(ch); len(msgs) != 0 {
		t.Errorf("broadcast %+v, want none", msgs)
	}
}

func TestHandleSessionEvent_SubagentStopWithoutAgentClosesNothing(t *testing.T) {
	s := waitsSessionsServer(t)
	openWaitQuestion(t, s, "s1", "")
	if w := postSessionEvent(s, `{"event":"subagent_stop","session_id":"s1"}`); w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	if n := len(s.waits.List()); n != 1 {
		t.Fatalf("waits = %d, want the main agent's question kept", n)
	}
}

func TestHandleSessionEvent_SubagentStopRequiresSessionID(t *testing.T) {
	s := waitsSessionsServer(t)
	if w := postSessionEvent(s, `{"event":"subagent_stop","agent_id":"a1"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}
