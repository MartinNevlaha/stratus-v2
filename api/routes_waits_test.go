package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/vexor"
	"github.com/MartinNevlaha/stratus-v2/waits"
)

const oneQuestion = `{"session_id":"s1","terminal_id":"t1","questions":[{"question":"Which?","header":"H","options":[{"label":"A","description":"a"}],"multiSelect":false}]}`

// waitsTestServer builds a server with flows and waits wired and a mux with the waits routes.
func waitsTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	cfg := config.Default()
	s := &Server{
		db:          database,
		coordinator: orchestration.NewCoordinator(database),
		hub:         NewHub(),
		vexor:       vexor.New("__nonexistent_vexor_binary__", "", 1, 1),
		cfg:         &cfg,
		projectRoot: t.TempDir(),
	}
	s.initFlows()
	s.initWaits()
	mux := http.NewServeMux()
	s.registerWaitsRoutes(mux)
	return s, mux
}

func doWait(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

type openedQuestion struct {
	ID          string `json:"id"`
	Hold        bool   `json:"hold"`
	WaitSeconds int    `json:"wait_seconds"`
}

func openQuestion(t *testing.T, h http.Handler, body string) openedQuestion {
	t.Helper()
	w := doWait(h, "POST", "/api/waits/questions", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("open question = %d %s", w.Code, w.Body.String())
	}
	var out openedQuestion
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	if out.ID == "" {
		t.Fatalf("no id in %s", w.Body.String())
	}
	return out
}

func TestHandleOpenQuestion_HoldsWithClient(t *testing.T) {
	s, h := waitsTestServer(t)

	if got := openQuestion(t, h, oneQuestion); got.Hold || got.WaitSeconds != 60 {
		t.Fatalf("without a client: %+v, want hold=false wait_seconds=60", got)
	}
	listenHub(s.hub)
	got := openQuestion(t, h, oneQuestion)
	if !got.Hold || got.WaitSeconds != 60 {
		t.Fatalf("with a client: %+v, want hold=true wait_seconds=60", got)
	}
	var held int
	for _, w := range s.waits.List() {
		if w.State == waits.StateHeld {
			held++
		}
	}
	if held != 1 {
		t.Fatalf("held waits = %d, want 1", held)
	}
}

func TestHandleOpenQuestion_ZeroWaitNeverHolds(t *testing.T) {
	s, h := waitsTestServer(t)
	s.cfg.Questions.WaitSeconds = 0
	listenHub(s.hub)

	got := openQuestion(t, h, oneQuestion)
	if got.Hold || got.WaitSeconds != 0 {
		t.Fatalf("%+v, want hold=false wait_seconds=0", got)
	}
}

func TestHandleOpenQuestion_Invalid(t *testing.T) {
	_, h := waitsTestServer(t)
	for name, body := range map[string]string{
		"empty session": `{"session_id":"","questions":[{"question":"Q"}]}`,
		"no questions":  `{"session_id":"s1","questions":[]}`,
		"blank text":    `{"session_id":"s1","questions":[{"question":" "}]}`,
		"bad json":      `{`,
	} {
		w := doWait(h, "POST", "/api/waits/questions", body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "error") {
			t.Errorf("%s: = %d %s, want 400 with a message", name, w.Code, w.Body.String())
		}
	}
}

func TestHandleOpenQuestion_AnnotatesFlow(t *testing.T) {
	s, h := waitsTestServer(t)
	f, err := s.flows.Start(flow.StartInput{Title: "Add search", Reason: "r", SessionID: "s1", Steps: []string{"plan"}})
	if err != nil {
		t.Fatalf("start flow: %v", err)
	}
	openQuestion(t, h, oneQuestion)
	openQuestion(t, h, strings.Replace(oneQuestion, `"s1"`, `"other"`, 1))

	list := s.waits.List()
	if len(list) != 2 {
		t.Fatalf("waits = %d, want 2", len(list))
	}
	if list[0].FlowID != f.ID || list[0].FlowTitle != "Add search" {
		t.Errorf("flow annotation = %q/%q, want %q/Add search", list[0].FlowID, list[0].FlowTitle, f.ID)
	}
	if list[1].FlowID != "" {
		t.Errorf("wait of a session without a flow got flow %q", list[1].FlowID)
	}
}

func TestHandleAwaitWait_ReturnsAnswer(t *testing.T) {
	s, h := waitsTestServer(t)
	s.clientCount = func() int { return 1 }
	q := openQuestion(t, h, oneQuestion)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- doWait(h, "GET", "/api/waits/"+q.ID+"/await", "") }()

	if w := doWait(h, "POST", "/api/waits/"+q.ID+"/answer", `{"answers":{"Which?":"A"}}`); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"ok":true}` {
		t.Fatalf("answer = %d %s", w.Code, w.Body.String())
	}
	select {
	case w := <-done:
		var res waits.Result
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != http.StatusOK {
			t.Fatalf("await = %d %s", w.Code, w.Body.String())
		}
		if res.Released || res.Answers["Which?"] != "A" {
			t.Fatalf("result = %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("await did not return after the answer")
	}
}

func TestHandleAwaitWait_ReleasesWhenNoClients(t *testing.T) {
	s, h := waitsTestServer(t)
	s.clientCount = func() int { return 1 }
	q := openQuestion(t, h, oneQuestion)
	if !q.Hold || q.WaitSeconds != 60 {
		t.Fatalf("opened %+v", q)
	}
	s.clientCount = func() int { return 0 } // the last dashboard closed
	s.awaitCheck = 10 * time.Millisecond

	start := time.Now()
	w := doWait(h, "GET", "/api/waits/"+q.ID+"/await", "")
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("await took %v, want under 3s", elapsed)
	}
	var res waits.Result
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != http.StatusOK || !res.Released {
		t.Fatalf("await = %d %s, want released", w.Code, w.Body.String())
	}
}

func TestHandleAwaitWait_UnknownIs404(t *testing.T) {
	_, h := waitsTestServer(t)
	if w := doWait(h, "GET", "/api/waits/nope/await", ""); w.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", w.Code)
	}
}

func TestHandleAwaitWait_ClientGoneWritesNothing(t *testing.T) {
	s, h := waitsTestServer(t)
	s.clientCount = func() int { return 1 }
	q := openQuestion(t, h, oneQuestion)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/api/waits/"+q.ID+"/await", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { h.ServeHTTP(w, req); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("await did not return after the hook went away")
	}
	if w.Body.Len() != 0 {
		t.Errorf("wrote %q for a gone client", w.Body.String())
	}
}

func TestHandleAnswerWait_NotHeldConflict(t *testing.T) {
	_, h := waitsTestServer(t)
	q := openQuestion(t, h, oneQuestion) // no client: shown in the terminal
	if q.Hold {
		t.Fatal("wait is held without a client")
	}
	if w := doWait(h, "POST", "/api/waits/"+q.ID+"/answer", `{"answers":{"Which?":"A"}}`); w.Code != http.StatusConflict {
		t.Fatalf("answer = %d %s, want 409", w.Code, w.Body.String())
	}
}

func TestHandleAnswerWait_BadRequestAndUnknown(t *testing.T) {
	s, h := waitsTestServer(t)
	listenHub(s.hub)
	q := openQuestion(t, h, oneQuestion)
	if w := doWait(h, "POST", "/api/waits/"+q.ID+"/answer", `{"answers":{"Which?":""}}`); w.Code != http.StatusBadRequest {
		t.Errorf("invalid answers = %d, want 400", w.Code)
	}
	if w := doWait(h, "POST", "/api/waits/"+q.ID+"/answer", `{`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json = %d, want 400", w.Code)
	}
	if w := doWait(h, "POST", "/api/waits/nope/answer", `{"answers":{"Which?":"A"}}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown = %d, want 404", w.Code)
	}
}

func TestHandleReleaseWait_HandsHeldQuestionToTerminal(t *testing.T) {
	s, h := waitsTestServer(t)
	listenHub(s.hub)
	q := openQuestion(t, h, oneQuestion)
	if w := doWait(h, "POST", "/api/waits/"+q.ID+"/release", ""); w.Code != http.StatusOK {
		t.Fatalf("release = %d %s", w.Code, w.Body.String())
	}
	if got := s.waits.List()[0].State; got != waits.StateTerminal {
		t.Errorf("state after release = %q, want terminal", got)
	}
	if w := doWait(h, "POST", "/api/waits/nope/release", ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown = %d, want 404", w.Code)
	}
}

func TestHandleOpenPermission_RegistersAndValidates(t *testing.T) {
	s, h := waitsTestServer(t)
	w := doWait(h, "POST", "/api/waits/permissions", `{"session_id":"s1","agent_id":"a1","terminal_id":"t1","tool_name":"Bash","detail":"rm -rf x"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("open permission = %d %s", w.Code, w.Body.String())
	}
	var out struct{ ID string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	list := s.waits.List()
	if len(list) != 1 || list[0].ID != out.ID || list[0].Kind != waits.KindPermission || list[0].ToolName != "Bash" || list[0].AgentID != "a1" {
		t.Fatalf("waits = %+v (id %q)", list, out.ID)
	}
	for name, body := range map[string]string{
		"no session": `{"tool_name":"Bash"}`,
		"no tool":    `{"session_id":"s1"}`,
		"bad json":   `{`,
	} {
		if w := doWait(h, "POST", "/api/waits/permissions", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, w.Code)
		}
	}
}

func TestHandleOpenPermission_AnnotatesFlow(t *testing.T) {
	s, h := waitsTestServer(t)
	f, err := s.flows.Start(flow.StartInput{Title: "Add search", Reason: "r", SessionID: "s1", Steps: []string{"plan"}})
	if err != nil {
		t.Fatalf("start flow: %v", err)
	}
	for _, session := range []string{"s1", "other"} {
		body := `{"session_id":"` + session + `","tool_name":"Bash","detail":"ls"}`
		if w := doWait(h, "POST", "/api/waits/permissions", body); w.Code != http.StatusCreated {
			t.Fatalf("open permission = %d %s", w.Code, w.Body.String())
		}
	}
	list := s.waits.List()
	if len(list) != 2 {
		t.Fatalf("waits = %d, want 2", len(list))
	}
	if list[0].FlowID != f.ID || list[0].FlowTitle != "Add search" {
		t.Errorf("flow annotation = %q/%q, want %q/Add search", list[0].FlowID, list[0].FlowTitle, f.ID)
	}
	if list[1].FlowID != "" {
		t.Errorf("permission of a session without a flow got flow %q", list[1].FlowID)
	}
}

func TestHandleListWaits_EmptyThenOpen(t *testing.T) {
	_, h := waitsTestServer(t)
	if got := strings.TrimSpace(doWait(h, "GET", "/api/waits", "").Body.String()); got != `{"waits":[]}` {
		t.Fatalf("empty = %s", got)
	}
	q := openQuestion(t, h, oneQuestion)
	var out struct {
		Waits []waits.Wait `json:"waits"`
	}
	if err := json.Unmarshal(doWait(h, "GET", "/api/waits", "").Body.Bytes(), &out); err != nil || len(out.Waits) != 1 || out.Waits[0].ID != q.ID {
		t.Fatalf("list = %+v, %v", out, err)
	}
}

func TestWaitsChanged_BroadcastsCount(t *testing.T) {
	s, h := waitsTestServer(t)
	ch := listenHub(s.hub)
	openQuestion(t, h, oneQuestion)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case m := <-ch:
			if m.Type != "waits_changed" {
				continue
			}
			raw, _ := json.Marshal(m.Payload)
			if string(raw) != `{"count":1}` {
				t.Fatalf("payload = %s, want {\"count\":1}", raw)
			}
			return
		case <-deadline:
			t.Fatal("no waits_changed broadcast")
		}
	}
}

func TestDashboardState_IncludesWaits(t *testing.T) {
	s, h := waitsTestServer(t)
	state := func() map[string]json.RawMessage {
		w := httptest.NewRecorder()
		s.handleDashboardState(w, httptest.NewRequest("GET", "/api/dashboard/state", nil))
		var m map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return m
	}
	if got := string(state()["waits"]); got != "[]" {
		t.Fatalf("waits = %s, want []", got)
	}
	q := openQuestion(t, h, oneQuestion)
	var list []waits.Wait
	if err := json.Unmarshal(state()["waits"], &list); err != nil || len(list) != 1 || list[0].ID != q.ID {
		t.Fatalf("waits = %s", state()["waits"])
	}
}

// TestHandleOpenPermission_ReleaseCommandIsAPlainPermission: a push waiting for Claude Code's
// permission is an ordinary permission request; nothing marks it as a release command.
func TestHandleOpenPermission_ReleaseCommandIsAPlainPermission(t *testing.T) {
	s, h := waitsTestServer(t)
	body := `{"session_id":"s1","tool_name":"Bash","detail":"git push origin main","command":"git push origin main"}`
	if w := doWait(h, "POST", "/api/waits/permissions", body); w.Code != http.StatusCreated {
		t.Fatalf("open permission = %d %s", w.Code, w.Body.String())
	}
	list := s.waits.List()
	if len(list) != 1 || list[0].Kind != waits.KindPermission {
		t.Fatalf("waits = %+v, want one permission", list)
	}
	raw, err := json.Marshal(list[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"release_kind"`, `"release_kinds"`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("wait %s carries %s", raw, key)
		}
	}
}
