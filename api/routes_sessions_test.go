package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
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
	if got := strings.TrimSpace(w.Body.String()); got != `{"sessions":[],"alerts":[]}` {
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
	if !reflect.DeepEqual(after[0], before[0]) {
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

// sessionTranscript writes the transcript fixture where Claude Code keeps session
// transcripts under home and returns its path.
func sessionTranscript(t *testing.T, home string) string {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", "-p-shop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "s1.jsonl")
	if err := os.WriteFile(p, []byte(transcriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func storedClaudeSession(t *testing.T, s *Server, id string) db.ClaudeSession {
	t.Helper()
	se, ok, err := s.db.GetClaudeSession(id)
	if err != nil || !ok {
		t.Fatalf("GetClaudeSession(%s) ok=%v err=%v", id, ok, err)
	}
	return se
}

func TestHandleSessionEvent_StoresModelRoleAndOverrides(t *testing.T) {
	s := newSessionsServer(t)
	w := postSessionEvent(s, `{"event":"session_start","session_id":"s1","model":"claude-opus-5-5","role":"lead",
		"overrides":["CLAUDE_CODE_EFFORT_LEVEL=max"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", w.Code, w.Body.String())
	}
	se := storedClaudeSession(t, s, "s1")
	if se.Model != "claude-opus-5-5" || se.Role != "lead" || !slices.Equal(se.Overrides, []string{"CLAUDE_CODE_EFFORT_LEVEL=max"}) {
		t.Fatalf("session = %+v", se)
	}
	if w := postSessionEvent(s, `{"event":"model_switch","session_id":"s1","model":"claude-sonnet-5"}`); w.Code != http.StatusOK {
		t.Fatalf("model_switch code = %d body = %s", w.Code, w.Body.String())
	}
	if se := storedClaudeSession(t, s, "s1"); se.Model != "claude-sonnet-5" {
		t.Errorf("model after the switch = %q, want claude-sonnet-5", se.Model)
	}
}

// The main thread's effort level is stored with the session; a value that is not a level
// word is left out without failing the event.
func TestHandleSessionEvent_StoresReportedEffort(t *testing.T) {
	s := newSessionsServer(t)
	for _, step := range []struct{ body, want string }{
		{`{"event":"tool","session_id":"s1","tool_name":"Read","effort":"xhigh"}`, "xhigh"},
		{`{"event":"stop","session_id":"s1"}`, "xhigh"},
		{`{"event":"stop","session_id":"s1","effort":"` + strings.Repeat("x", 40) + `"}`, "xhigh"},
		{`{"event":"stop","session_id":"s1","effort":"low"}`, "low"},
	} {
		if w := postSessionEvent(s, step.body); w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", step.body, w.Code, w.Body.String())
		}
		if se := storedClaudeSession(t, s, "s1"); se.Effort != step.want {
			t.Fatalf("after %s: effort = %q, want %q", step.body, se.Effort, step.want)
		}
	}
}

func TestSessionUsage_FromTranscript(t *testing.T) {
	s := newSessionsServer(t)
	s.userHome = t.TempDir()
	path := sessionTranscript(t, s.userHome)
	ch := listenHub(s.hub)
	body := func(event string) string {
		return `{"event":"` + event + `","session_id":"s1","transcript_path":"` + path + `"}`
	}

	postSessionEvent(s, body("prompt"))
	if se := storedClaudeSession(t, s, "s1"); se.TokensIn != 0 {
		t.Fatalf("tokens_in = %d after a prompt, want 0: only stop and session_end read the transcript", se.TokensIn)
	}
	postSessionEvent(s, body("stop"))
	// input 17 + cache read 100 + cache creation 20; output 8.
	if se := storedClaudeSession(t, s, "s1"); se.TokensIn != 137 || se.TokensOut != 8 {
		t.Fatalf("tokens = %d/%d, want 137/8", se.TokensIn, se.TokensOut)
	}

	// A second stop within the minute does not read the grown transcript again.
	more := `{"type":"assistant","message":{"role":"assistant","usage":{"input_tokens":1000,"output_tokens":50},"content":[]}}` + "\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(more); err != nil {
		t.Fatal(err)
	}
	f.Close()
	postSessionEvent(s, body("prompt"))
	postSessionEvent(s, body("stop"))
	if se := storedClaudeSession(t, s, "s1"); se.TokensIn != 137 {
		t.Fatalf("tokens_in = %d, want 137 kept: one read a minute", se.TokensIn)
	}

	// The end always reads it; the ended session is broadcast with the final totals.
	drainHub(ch)
	postSessionEvent(s, body("session_end"))
	msgs := drainHub(ch)
	if len(msgs) != 1 || msgs[0].Type != "session_state" {
		t.Fatalf("messages = %+v, want one session_state", msgs)
	}
	ended, _ := msgs[0].Payload.(db.ClaudeSession)
	if ended.State != "ended" || ended.TokensIn != 1137 || ended.TokensOut != 58 {
		t.Fatalf("ended session = %+v, want ended with 1137/58", ended)
	}
}

func TestSessionUsage_ReadsOnlyTranscriptsUnderClaudeProjects(t *testing.T) {
	s := newSessionsServer(t)
	s.userHome = t.TempDir()
	inside := sessionTranscript(t, s.userHome)
	outside := filepath.Join(t.TempDir(), "s1.jsonl")
	if err := os.WriteFile(outside, []byte(transcriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	notJSONL := strings.TrimSuffix(inside, ".jsonl") + ".txt"
	if err := os.WriteFile(notJSONL, []byte(transcriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	// Not cleaned: it starts with the projects folder but leads out of it.
	if err := os.WriteFile(filepath.Join(s.userHome, "s1.jsonl"), []byte(transcriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	escaping := s.userHome + "/.claude/projects/../../s1.jsonl"
	link := filepath.Join(filepath.Dir(inside), "link.jsonl")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for i, path := range []string{outside, notJSONL, escaping, link, "relative/.claude/projects/p/s1.jsonl"} {
		id := "s" + string(rune('a'+i))
		w := postSessionEvent(s, `{"event":"stop","session_id":"`+id+`","transcript_path":"`+path+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: code = %d, want 200: a refused path is ignored silently", path, w.Code)
		}
		if se := storedClaudeSession(t, s, id); se.TokensIn != 0 || se.TokensOut != 0 {
			t.Errorf("%s: tokens = %d/%d, want 0/0: the path is not a session transcript", path, se.TokensIn, se.TokensOut)
		}
	}
}

func TestSessionUsage_KeptAfterSessionEndWithRoleModelAndFlow(t *testing.T) {
	s, _, h := coordinatorTestServer(t)
	s.userHome = t.TempDir()
	path := sessionTranscript(t, s.userHome)
	w := doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"new feature","session_id":"s1","steps":["plan","implement"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("start flow = %d %s", w.Code, w.Body.String())
	}
	f := decodeFlow(t, w)

	postSessionEvent(s, `{"event":"session_start","session_id":"s1","role":"lead","model":"claude-opus-5-5"}`)
	postSessionEvent(s, `{"event":"session_end","session_id":"s1","role":"lead","transcript_path":"`+path+`"}`)

	if _, ok, _ := s.db.GetClaudeSession("s1"); ok {
		t.Fatal("the session row outlived session_end")
	}
	rows, err := s.db.ListSessionUsage(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("usage rows = %+v, want one", rows)
	}
	r := rows[0]
	if r.SessionID != "s1" || r.Role != "lead" || r.Model != "claude-opus-5-5" || r.FlowID != f.ID || r.TokensIn != 137 || r.TokensOut != 8 {
		t.Errorf("usage row = %+v, want s1 lead claude-opus-5-5 in flow %s with 137/8", r, f.ID)
	}
}

func postSessionMeter(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/claude-sessions/meter", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleSessionMeter(w, req)
	return w
}

func TestSessionMeter_StoresAndBroadcasts(t *testing.T) {
	s := newSessionsServer(t)
	postSessionEvent(s, `{"event":"prompt","session_id":"s1"}`)
	ch := listenHub(s.hub)
	const body = `{"session_id":"s1","context_tokens":215000,"context_size":1000000,"cost_usd":12.4}`

	w := postSessionMeter(s, body)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"changed":true}` {
		t.Fatalf("meter = %d %s, want 200 changed true", w.Code, w.Body.String())
	}
	if again := postSessionMeter(s, body); strings.TrimSpace(again.Body.String()) != `{"changed":false}` {
		t.Errorf("the same meter again = %s, want changed false", again.Body.String())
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

	lw := httptest.NewRecorder()
	s.handleListClaudeSessions(lw, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	var out struct {
		Sessions []struct {
			ContextTokens int     `json:"context_tokens"`
			ContextSize   int     `json:"context_size"`
			CostUSD       float64 `json:"cost_usd"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(lw.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 1 || out.Sessions[0].ContextTokens != 215000 || out.Sessions[0].ContextSize != 1000000 || out.Sessions[0].CostUSD != 12.4 {
		t.Errorf("sessions = %+v, want the stored meter", out.Sessions)
	}
}

func TestSessionMeter_UnknownSessionChangesNothing(t *testing.T) {
	s := newSessionsServer(t)
	w := postSessionMeter(s, `{"session_id":"nope","context_tokens":5,"context_size":200000,"cost_usd":1}`)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"changed":false}` {
		t.Errorf("meter of an unknown session = %d %s, want 200 changed false", w.Code, w.Body.String())
	}
}

func TestSessionMeter_RejectsOutOfRange(t *testing.T) {
	s := newSessionsServer(t)
	postSessionEvent(s, `{"event":"prompt","session_id":"s1"}`)
	for name, body := range map[string]string{
		"empty session":    `{"session_id":"","context_tokens":1,"context_size":1,"cost_usd":1}`,
		"negative tokens":  `{"session_id":"s1","context_tokens":-1,"context_size":1,"cost_usd":1}`,
		"too many tokens":  `{"session_id":"s1","context_tokens":10000001,"context_size":1,"cost_usd":1}`,
		"too large window": `{"session_id":"s1","context_tokens":1,"context_size":10000001,"cost_usd":1}`,
		"negative cost":    `{"session_id":"s1","context_tokens":1,"context_size":1,"cost_usd":-0.1}`,
		"too high cost":    `{"session_id":"s1","context_tokens":1,"context_size":1,"cost_usd":100001}`,
		"not json":         `{`,
	} {
		if w := postSessionMeter(s, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: code = %d, want 400 (%s)", name, w.Code, w.Body.String())
		}
	}
	if se := storedClaudeSession(t, s, "s1"); se.ContextTokens != 0 || se.CostUSD != 0 {
		t.Errorf("session = %+v, want nothing stored by refused meters", se)
	}
}

func TestKeepSessionUsage_CopiesCostAndContext(t *testing.T) {
	s := newSessionsServer(t)
	s.userHome = t.TempDir()
	path := sessionTranscript(t, s.userHome)
	postSessionEvent(s, `{"event":"session_start","session_id":"s1","role":"lead"}`)
	postSessionMeter(s, `{"session_id":"s1","context_tokens":215000,"context_size":1000000,"cost_usd":12.4}`)
	postSessionEvent(s, `{"event":"session_end","session_id":"s1","role":"lead","transcript_path":"`+path+`"}`)

	rows, err := s.db.ListSessionUsage(time.Now().Add(-time.Hour))
	if err != nil || len(rows) != 1 {
		t.Fatalf("usage rows = %+v, %v; want one", rows, err)
	}
	if rows[0].CostUSD != 12.4 || rows[0].ContextTokens != 215000 {
		t.Errorf("usage row = %+v, want cost 12.4 and context 215000 copied from the session", rows[0])
	}
	if n, err := s.db.SessionContextTokens("s1"); err != nil || n != 215000 {
		t.Errorf("SessionContextTokens after the end = %d, %v; want 215000", n, err)
	}
}

func TestSessionEvent_CountsStratusToolCalls(t *testing.T) {
	s := newSessionsServer(t)
	for _, body := range []string{
		`{"event":"tool","session_id":"s1","tool_name":"mcp__stratus__search"}`,
		`{"event":"tool","session_id":"s1","agent_id":"a1","tool_name":"mcp__stratus__search"}`,
		`{"event":"tool","session_id":"s1","tool_name":"Bash"}`,
		`{"event":"tool","session_id":"s1","tool_name":"mcp__other__search"}`,
		`{"event":"tool","session_id":"s1","tool_name":"mcp__stratus__../x"}`,
		`{"event":"prompt","session_id":"s1","tool_name":"mcp__stratus__retrieve"}`,
	} {
		if w := postSessionEvent(s, body); w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", body, w.Code, w.Body.String())
		}
	}
	got, err := s.db.ToolCalls(time.Now().Add(-48 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []db.ToolCallCount{{Tool: "search", Calls: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ToolCalls = %+v, want %+v", got, want)
	}
}
