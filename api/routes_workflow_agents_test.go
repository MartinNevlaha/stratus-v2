package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

func agentTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	coord := orchestration.NewCoordinator(database)
	s := &Server{db: database, coordinator: coord, hub: NewHub()}
	const id = "spec-agents"
	if _, err := coord.Start(id, orchestration.WorkflowSpec, orchestration.ComplexitySimple, "Agents"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := coord.SetSessionID(id, "sess-1"); err != nil {
		t.Fatalf("SetSession: %v", err)
	}
	return s, id
}

func postAgentEvent(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/workflow-agents/events", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleWorkflowAgentEvent(w, req)
	return w
}

func TestHandleWorkflowAgentEvent_StartToolStopLifecycle(t *testing.T) {
	s, id := agentTestServer(t)

	for _, body := range []string{
		`{"event":"start","session_id":"sess-1","agent_id":"a1","agent_type":"delivery-backend-engineer","transcript_path":"/tmp/a1.jsonl"}`,
		`{"event":"tool","session_id":"sess-1","agent_id":"a1","tool_name":"Edit","files":["x.go"],"summary":"x.go"}`,
		`{"event":"stop","session_id":"sess-1","agent_id":"a1","last_assistant_message":"done"}`,
	} {
		if w := postAgentEvent(t, s, body); w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", body, w.Code, w.Body.String())
		}
	}

	agents, err := s.db.ListWorkflowAgents(id)
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents = %+v err=%v", agents, err)
	}
	a := agents[0]
	if a.Status != "done" || a.ToolCalls != 1 || a.Phase != "plan" || len(a.Files) != 1 {
		t.Errorf("unexpected agent: %+v", a)
	}
	logs, _ := s.db.GetWorkflowLogs(id, 10)
	if len(logs) != 1 || logs[0].ToolName != "Edit" {
		t.Errorf("logs = %+v", logs)
	}
}

// The effort level an agent reports in its own tool calls and its stop is stored beside the
// effort its launch requested; an event without one, or with one that is not a level word,
// keeps what is stored.
func TestHandleWorkflowAgentEvent_StoresReportedEffort(t *testing.T) {
	s, id := agentTestServer(t)
	for _, step := range []struct{ body, want string }{
		{`{"event":"start","session_id":"sess-1","agent_id":"a1","agent_type":"implementacia"}`, ""},
		{`{"event":"tool","session_id":"sess-1","agent_id":"a1","tool_name":"Edit","effort":"medium"}`, "medium"},
		{`{"event":"tool","session_id":"sess-1","agent_id":"a1","tool_name":"Read"}`, "medium"},
		{`{"event":"tool","session_id":"sess-1","agent_id":"a1","tool_name":"Read","effort":"<b>x</b>"}`, "medium"},
		{`{"event":"stop","session_id":"sess-1","agent_id":"a1","last_assistant_message":"done","effort":"high"}`, "high"},
	} {
		if w := postAgentEvent(t, s, step.body); w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", step.body, w.Code, w.Body.String())
		}
		a, err := s.db.GetWorkflowAgent(id, "a1")
		if err != nil || a.ReportedEffort != step.want {
			t.Fatalf("after %s: reported effort = %q err=%v, want %q", step.body, a.ReportedEffort, err, step.want)
		}
	}
}

func TestHandleWorkflowAgentEvent_NoWorkflowForSessionIsNoop(t *testing.T) {
	s, id := agentTestServer(t)
	w := postAgentEvent(t, s, `{"event":"start","session_id":"other","agent_id":"a1","agent_type":"x"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if agents, _ := s.db.ListWorkflowAgents(id); len(agents) != 0 {
		t.Errorf("agents recorded for unrelated session: %+v", agents)
	}
}

func TestHandleWorkflowAgentEvent_StopParsesReviewVerdict(t *testing.T) {
	s, id := agentTestServer(t)
	postAgentEvent(t, s, `{"event":"start","session_id":"sess-1","agent_id":"r1","agent_type":"delivery-code-reviewer"}`)
	msg := "## Review Verdict: FAIL\n\n### Issues\n\n[must_fix] Bug — a.go:1\n[must_fix] Leak — b.go:2\n[should_fix] Style — c.go:3\n"
	b, _ := json.Marshal(map[string]string{"event": "stop", "session_id": "sess-1", "agent_id": "r1", "last_assistant_message": msg})
	if w := postAgentEvent(t, s, string(b)); w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	a, _ := s.db.ListWorkflowAgents(id)
	if a[0].Verdict != "FAIL" || a[0].MustFix != 2 || a[0].ShouldFix != 1 {
		t.Errorf("verdict = %+v", a[0])
	}
}

func TestHandleWorkflowAgentEvent_InvalidEventIs400(t *testing.T) {
	s, _ := agentTestServer(t)
	if w := postAgentEvent(t, s, `{"event":"bogus","session_id":"sess-1","agent_id":"a1"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
	if w := postAgentEvent(t, s, `{"event":"start","session_id":"sess-1"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("missing agent_id: code = %d, want 400", w.Code)
	}
}

func TestHandleListWorkflowAgents_ReportsFileConflicts(t *testing.T) {
	s, id := agentTestServer(t)
	for _, a := range []string{"a1", "a2"} {
		postAgentEvent(t, s, `{"event":"start","session_id":"sess-1","agent_id":"`+a+`","agent_type":"x"}`)
		postAgentEvent(t, s, `{"event":"tool","session_id":"sess-1","agent_id":"`+a+`","tool_name":"Edit","files":["shared.go"]}`)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/workflows/"+id+"/agents", nil)
	req.SetPathValue("id", id)
	w := httptest.NewRecorder()
	s.handleListWorkflowAgents(w, req)
	var resp struct {
		Agents    []map[string]any `json:"agents"`
		Conflicts []string         `json:"conflicts"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Agents) != 2 || len(resp.Conflicts) != 1 || resp.Conflicts[0] != "shared.go" {
		t.Errorf("resp = %+v", resp)
	}
}

func TestHandleSetWorkflowAgentStatus_RejectsUnknownStatus(t *testing.T) {
	s, _ := agentTestServer(t)
	req := httptest.NewRequest(http.MethodPut, "/api/workflow-agents/a1/status", strings.NewReader(`{"status":"exploded"}`))
	req.SetPathValue("id", "a1")
	w := httptest.NewRecorder()
	s.handleSetWorkflowAgentStatus(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestParseReviewVerdict_KeepsFindingLines(t *testing.T) {
	msg := "## Review Verdict: FAIL\n\n### Issues\n\n" +
		"[must_fix] Missing context — api/a.go:10\n" +
		"- [must_fix] Unchecked error — api/b.go:20\n" +
		"[should_fix] Rename — api/c.go:30\n" +
		"[suggestion] Optional — api/d.go:40\n\nVerdict: FAIL\n"
	v := parseReviewVerdict(msg)
	want := []string{
		"[must_fix] Missing context — api/a.go:10",
		"[must_fix] Unchecked error — api/b.go:20",
		"[should_fix] Rename — api/c.go:30",
	}
	if !reflect.DeepEqual(v.Findings, want) {
		t.Errorf("Findings = %q, want %q", v.Findings, want)
	}
	if v.MustFix != 2 || v.ShouldFix != 1 || v.Suggestion != 1 {
		t.Errorf("counts = %+v", v)
	}
}

func TestParseReviewVerdict_CapsFindingsAndTheirLength(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 25; i++ {
		b.WriteString("[must_fix] " + strings.Repeat("x", 400) + "\n")
	}
	v := parseReviewVerdict(b.String())
	if len(v.Findings) != 20 {
		t.Fatalf("Findings = %d, want 20", len(v.Findings))
	}
	if n := utf8.RuneCountInString(v.Findings[0]); n != 300 {
		t.Errorf("finding has %d runes, want 300", n)
	}
	if v.MustFix != 25 {
		t.Errorf("MustFix = %d, want the full count 25", v.MustFix)
	}
}

func TestParseReviewVerdict_NoVerdictLeavesEmpty(t *testing.T) {
	v := parseReviewVerdict("all good, nothing structured")
	if v.Verdict != "" || v.MustFix != 0 {
		t.Errorf("v = %+v", v)
	}
}

func TestHandleSetTasks_AcceptsDependsOnAndRejectsForwardRefs(t *testing.T) {
	s, id := agentTestServer(t)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
		req.SetPathValue("id", id)
		w := httptest.NewRecorder()
		s.handleSetTasks(w, req)
		return w
	}
	if w := post(`{"tasks":["a","b"],"depends_on":[[],[0]]}`); w.Code != http.StatusOK {
		t.Fatalf("valid deps: code = %d body=%s", w.Code, w.Body.String())
	}
	st, _ := s.coordinator.Get(id)
	if len(st.Tasks[1].DependsOn) != 1 || st.Tasks[1].DependsOn[0] != 0 {
		t.Errorf("tasks = %+v", st.Tasks)
	}
	if w := post(`{"tasks":["a","b"],"depends_on":[[1],[]]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("forward ref: code = %d, want 400", w.Code)
	}
}

func TestHandleWorkflowAgentEvent_WaitingBroadcastsWithoutAgentID(t *testing.T) {
	s, _ := agentTestServer(t)
	ch := listenHub(s.hub)
	w := postAgentEvent(t, s, `{"event":"waiting","session_id":"sess-1","message":"Claude needs your permission to use Bash","notification_type":"permission_prompt"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d body=%s", w.Code, w.Body.String())
	}
	select {
	case msg := <-ch:
		b, _ := json.Marshal(msg)
		if !strings.Contains(string(b), "workflow_waiting") || !strings.Contains(string(b), "needs your permission") {
			t.Errorf("broadcast = %s", b)
		}
	default:
		t.Fatal("no workflow_waiting broadcast")
	}
}

func TestHandleSetWorkflowAgentStatus_BroadcastsWorkflowAndType(t *testing.T) {
	s, id := agentTestServer(t)
	postAgentEvent(t, s, `{"event":"start","session_id":"sess-1","agent_id":"a1","agent_type":"delivery-backend-engineer"}`)
	ch := listenHub(s.hub)
	req := httptest.NewRequest(http.MethodPut, "/x", strings.NewReader(`{"status":"failed"}`))
	req.SetPathValue("id", "a1")
	w := httptest.NewRecorder()
	s.handleSetWorkflowAgentStatus(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	select {
	case msg := <-ch:
		b, _ := json.Marshal(msg)
		if !strings.Contains(string(b), id) || !strings.Contains(string(b), "delivery-backend-engineer") {
			t.Errorf("broadcast lacks workflow/type: %s", b)
		}
	default:
		t.Fatal("no agent_status broadcast")
	}
}

// listenHub registers an in-memory client so tests can read what the hub broadcasts.
func listenHub(h *Hub) chan Message {
	c := &wsClient{send: make(chan Message, 16)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c.send
}

func TestHandleWorkflowAgentEvent_IdlePromptIsThrottledPerWorkflow(t *testing.T) {
	s, _ := agentTestServer(t)
	ch := listenHub(s.hub)
	count := func() int {
		n := 0
		for {
			select {
			case m := <-ch:
				if m.Type == "workflow_waiting" {
					n++
				}
			default:
				return n
			}
		}
	}
	idle := `{"event":"waiting","session_id":"sess-1","message":"Claude is waiting for your input","notification_type":"idle_prompt"}`
	perm := `{"event":"waiting","session_id":"sess-1","message":"needs permission","notification_type":"permission_prompt"}`

	postAgentEvent(t, s, idle)
	postAgentEvent(t, s, idle)
	postAgentEvent(t, s, idle)
	if n := count(); n != 1 {
		t.Fatalf("3 idle prompts in a row produced %d broadcasts, want 1", n)
	}
	postAgentEvent(t, s, perm)
	postAgentEvent(t, s, perm)
	if n := count(); n != 2 {
		t.Fatalf("permission prompts must never be throttled, got %d broadcasts", n)
	}
}

func TestIdleThrottle_AllowsAgainAfterTheWindow(t *testing.T) {
	th := newWaitingThrottle(50 * time.Millisecond)
	if !th.allow("wf") {
		t.Fatal("first must pass")
	}
	if th.allow("wf") {
		t.Fatal("second within window must be blocked")
	}
	if !th.allow("other") {
		t.Fatal("a different workflow has its own window")
	}
	time.Sleep(70 * time.Millisecond)
	if !th.allow("wf") {
		t.Fatal("must pass again after the window")
	}
}

// flowAgentServer is a server whose session s-flow leads a running flow in its plan step.
func flowAgentServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, _ := flowTestServer(t)
	f, err := s.flows.Observe(flow.Observation{SessionID: "s-flow", Kind: "skill", Skill: "superpowers:writing-plans"})
	if err != nil || f == nil {
		t.Fatalf("observe: %v %v", f, err)
	}
	return s, f.ID
}

func TestHandleWorkflowAgentEvent_RecordsAgentOfFlow(t *testing.T) {
	s, id := flowAgentServer(t)
	for _, body := range []string{
		`{"event":"start","session_id":"s-flow","agent_id":"fa1","agent_type":"general-purpose"}`,
		`{"event":"tool","session_id":"s-flow","agent_id":"fa1","tool_name":"Edit","files":["x.go"],"summary":"x.go"}`,
		`{"event":"stop","session_id":"s-flow","agent_id":"fa1","last_assistant_message":"done"}`,
	} {
		w := postAgentEvent(t, s, body)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"recorded":true`) {
			t.Fatalf("%s -> %d %s", body, w.Code, w.Body.String())
		}
	}
	agents, err := s.db.ListWorkflowAgents(id)
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents = %+v err=%v", agents, err)
	}
	a := agents[0]
	if a.Phase != "plan" || a.TaskIndex != nil || a.Status != "done" || a.ToolCalls != 1 {
		t.Errorf("unexpected agent: %+v", a)
	}
}

func TestHandleWorkflowAgentEvent_FlowOwnerPhaseFallsBackToLastStartedStep(t *testing.T) {
	s, id := flowAgentServer(t)
	// Ending the plan step leaves no running step; the agent still belongs to the last started one.
	f, _ := s.flows.Get(id)
	f.Steps[0].Status = "done"
	row, _ := s.db.GetFlow(id)
	b, _ := json.Marshal(f)
	row.StateJSON = string(b)
	_ = s.db.SaveFlow(row)
	if o := s.agentOwnerForSession("s-flow"); o == nil || o.Phase != "plan" {
		t.Errorf("owner = %+v, want phase plan", o)
	}
}

func TestHandleListAllAgents_IncludesAgentsOfRunningFlows(t *testing.T) {
	s, id := flowAgentServer(t)
	postAgentEvent(t, s, `{"event":"start","session_id":"s-flow","agent_id":"fa1","agent_type":"general-purpose"}`)
	w := httptest.NewRecorder()
	s.handleListAllAgents(w, httptest.NewRequest("GET", "/api/workflow-agents", nil))
	var out struct {
		Agents []struct {
			ID            string `json:"id"`
			WorkflowID    string `json:"workflow_id"`
			WorkflowTitle string `json:"workflow_title"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Agents) != 1 {
		t.Fatalf("agents = %s", w.Body.String())
	}
	f, _ := s.flows.Get(id)
	if a := out.Agents[0]; a.WorkflowID != id || a.WorkflowTitle != f.Title {
		t.Errorf("agent = %+v, want flow %s %q", a, id, f.Title)
	}
}

// listAgentRows reads GET /api/workflow-agents and the flow's own agent list, keyed by agent id.
func listAgentRows(t *testing.T, s *Server, flowID string) (all, own map[string]map[string]any) {
	t.Helper()
	read := func(w *httptest.ResponseRecorder) map[string]map[string]any {
		var out struct {
			Agents []map[string]any `json:"agents"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", w.Body.String(), err)
		}
		rows := map[string]map[string]any{}
		for _, a := range out.Agents {
			rows[a["id"].(string)] = a
		}
		return rows
	}
	w := httptest.NewRecorder()
	s.handleListAllAgents(w, httptest.NewRequest("GET", "/api/workflow-agents", nil))
	all = read(w)
	req := httptest.NewRequest("GET", "/api/workflows/"+flowID+"/agents", nil)
	req.SetPathValue("id", flowID)
	w = httptest.NewRecorder()
	s.handleListWorkflowAgents(w, req)
	return all, read(w)
}

func TestAgentList_ShowsLinkedRole(t *testing.T) {
	s, h, f := rolesCheckServer(t)
	if a := doCheck(t, h, checkBody("implementacia", "sonnet", "high", "Stratus: task 1; raise: BLOCKED twice")); !a.Allow {
		t.Fatalf("answer = %+v", a)
	}
	if w := postAgentEvent(t, s, `{"event":"start","session_id":"s1","agent_id":"ag1","agent_type":"implementacia"}`); w.Code != http.StatusOK {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	all, own := listAgentRows(t, s, f.ID)
	for name, rows := range map[string]map[string]map[string]any{"workflow-agents": all, "flow agents": own} {
		row := rows["ag1"]
		if row == nil {
			t.Fatalf("%s: no row for ag1: %+v", name, rows)
		}
		want := map[string]any{"role": "implement", "role_label": "Implementácia", "difficulty": "hard",
			"model": "sonnet", "effort": "high", "raised": "BLOCKED twice", "tasks": []any{float64(1)}}
		for k, v := range want {
			if !reflect.DeepEqual(row[k], v) {
				t.Errorf("%s: %s = %#v, want %#v", name, k, row[k], v)
			}
		}
		if _, ok := row["final"]; ok {
			t.Errorf("%s: final = %v, want absent", name, row["final"])
		}
	}
	if l := s.roleLaunches[0]; l.AgentID != "ag1" {
		t.Errorf("launch agent = %q, want ag1", l.AgentID)
	}
}

func TestAgentList_LinksOldestUnlinkedLaunchOfSessionAndRole(t *testing.T) {
	s, h, f := rolesCheckServer(t)
	other := strings.Replace(checkBody("kontrola", "opus", "low", "Stratus: difficulty simple"), `"s1"`, `"other"`, 1)
	for _, body := range []string{
		other,
		checkBody("kontrola", "opus", "high", "Stratus: final"),
		checkBody("kontrola", "opus", "medium", "Stratus: task 2"),
		checkBody("implementacia", "sonnet", "medium", "Stratus: task 1"),
	} {
		if a := doCheck(t, h, body); !a.Allow {
			t.Fatalf("answer = %+v for %s", a, body)
		}
	}
	for _, body := range []string{
		`{"event":"start","session_id":"s1","agent_id":"k1","agent_type":"kontrola"}`,
		`{"event":"start","session_id":"s1","agent_id":"i1","agent_type":"implementacia"}`,
		`{"event":"start","session_id":"s1","agent_id":"k2","agent_type":"kontrola"}`,
		`{"event":"start","session_id":"s1","agent_id":"g1","agent_type":"general-purpose"}`,
	} {
		if w := postAgentEvent(t, s, body); w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", body, w.Code, w.Body.String())
		}
	}
	all, _ := listAgentRows(t, s, f.ID)
	if k1 := all["k1"]; k1["final"] != true || k1["difficulty"] != "hard" || k1["effort"] != "high" || k1["tasks"] != nil {
		t.Errorf("k1 = %+v, want the final review", k1)
	}
	if k2 := all["k2"]; !reflect.DeepEqual(k2["tasks"], []any{float64(2)}) || k2["difficulty"] != "normal" || k2["role_label"] != "Kontrola" {
		t.Errorf("k2 = %+v, want the review of task 2", k2)
	}
	if i1 := all["i1"]; i1["role"] != "implement" || !reflect.DeepEqual(i1["tasks"], []any{float64(1)}) {
		t.Errorf("i1 = %+v, want implementation of task 1", i1)
	}
	for _, k := range []string{"role", "role_label", "tasks", "difficulty", "model", "effort", "raised", "final"} {
		if v, ok := all["g1"][k]; ok {
			t.Errorf("g1 has %s = %v; a non-role agent has no launch", k, v)
		}
	}
	if s.roleLaunches[0].AgentID != "" {
		t.Errorf("the launch of session other was linked to %q", s.roleLaunches[0].AgentID)
	}
}

// postAgentEvents posts each body and fails the test on a status other than 200.
func postAgentEvents(t *testing.T, s *Server, bodies ...string) {
	t.Helper()
	for _, body := range bodies {
		if w := postAgentEvent(t, s, body); w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", body, w.Code, w.Body.String())
		}
	}
}

// findAgent reads one agent row from the database.
func findAgent(t *testing.T, s *Server, id string) db.WorkflowAgent {
	t.Helper()
	a, found, err := s.db.FindWorkflowAgent(id)
	if err != nil || !found {
		t.Fatalf("agent %s: found=%v err=%v", id, found, err)
	}
	return a
}

func TestAgentResult_SetsResolvedModelAndUsage(t *testing.T) {
	s, h, _ := rolesCheckServer(t)
	if a := doCheck(t, h, checkBody("implementacia", "sonnet", "medium", "Stratus: task 1")); !a.Allow {
		t.Fatalf("answer = %+v", a)
	}
	postAgentEvents(t, s, `{"event":"start","session_id":"s1","agent_id":"i1","agent_type":"implementacia"}`)
	if a := findAgent(t, s, "i1"); a.Role != "implement" || a.Difficulty != "normal" || a.Model != "sonnet" || a.Effort != "medium" || a.ToolUseID != "tu1" {
		t.Fatalf("started row = %+v, want the launch's role fields and requested model", a)
	}

	w := postAgentEvent(t, s, `{"event":"result","session_id":"s1","tool_use_id":"tu1","agent_id":"i1","resolved_model":"claude-sonnet-4-6",
		"usage":{"input":10,"output":5,"cache_creation":20,"cache_read":100}}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"recorded":true`) {
		t.Fatalf("result = %d %s", w.Code, w.Body.String())
	}
	a := findAgent(t, s, "i1")
	if a.Model != "claude-sonnet-4-6" || a.TokensIn != 130 || a.TokensOut != 5 {
		t.Errorf("row = %+v, want model claude-sonnet-4-6 and 130 in / 5 out", a)
	}
	if a.Role != "implement" || a.Difficulty != "normal" || a.Effort != "medium" || a.ToolUseID != "tu1" {
		t.Errorf("row = %+v, want the role fields kept", a)
	}
}

func TestAgentResult_NonRoleAgentGetsModelAndUsage(t *testing.T) {
	s, _ := flowAgentServer(t)
	postAgentEvents(t, s,
		`{"event":"start","session_id":"s-flow","agent_id":"e1","agent_type":"Explore"}`,
		`{"event":"result","session_id":"s-flow","tool_use_id":"tu9","agent_id":"e1","resolved_model":"claude-haiku-4-5","usage":{"input":1,"output":2,"cache_creation":3,"cache_read":4}}`,
	)
	if a := findAgent(t, s, "e1"); a.Model != "claude-haiku-4-5" || a.TokensIn != 8 || a.TokensOut != 2 || a.Role != "" {
		t.Errorf("row = %+v", a)
	}
}

func TestAgentResult_WithoutRowIsNotRecorded(t *testing.T) {
	s, _ := flowAgentServer(t)
	w := postAgentEvent(t, s, `{"event":"result","session_id":"s-flow","tool_use_id":"tu9","agent_id":"nobody","resolved_model":"claude-haiku-4-5"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"recorded":false`) {
		t.Errorf("result = %d %s, want 200 recorded:false", w.Code, w.Body.String())
	}
}

func TestAgentResult_RelinksByToolUseID(t *testing.T) {
	s, h, f := rolesCheckServer(t)
	for _, body := range []string{
		checkBody("implementacia", "sonnet", "medium", "Stratus: task 1"),
		strings.Replace(checkBody("implementacia", "sonnet", "medium", "Stratus: task 2"), "tu1", "tu2", 1),
	} {
		if a := doCheck(t, h, body); !a.Allow {
			t.Fatalf("answer = %+v for %s", a, body)
		}
	}
	// The agent of the second call starts first, so the start-time link gives it task 1.
	postAgentEvents(t, s,
		`{"event":"start","session_id":"s1","agent_id":"i2","agent_type":"implementacia"}`,
		`{"event":"start","session_id":"s1","agent_id":"i1","agent_type":"implementacia"}`,
	)
	if a := findAgent(t, s, "i2"); a.ToolUseID != "tu1" {
		t.Fatalf("i2 started with %q, want the oldest launch tu1", a.ToolUseID)
	}

	postAgentEvents(t, s, `{"event":"result","session_id":"s1","tool_use_id":"tu2","agent_id":"i2","resolved_model":"claude-sonnet-4-6"}`)
	if a := findAgent(t, s, "i1"); a.Role != "" || a.Difficulty != "" || a.Model != "" || a.Effort != "" || a.ToolUseID != "" {
		t.Errorf("i1 after the result of tu2 = %+v, want its wrong role fields cleared", a)
	}
	postAgentEvents(t, s, `{"event":"result","session_id":"s1","tool_use_id":"tu1","agent_id":"i1","resolved_model":"claude-sonnet-4-6"}`)

	all, _ := listAgentRows(t, s, f.ID)
	for id, want := range map[string]struct {
		tool string
		task float64
	}{"i1": {"tu1", 1}, "i2": {"tu2", 2}} {
		row := all[id]
		if row["tool_use_id"] != want.tool || !reflect.DeepEqual(row["tasks"], []any{want.task}) ||
			row["role"] != "implement" || row["role_label"] != "Implementácia" || row["model"] != "claude-sonnet-4-6" {
			t.Errorf("%s = %+v, want %s with task %v", id, row, want.tool, want.task)
		}
	}
}

func TestAgentResult_BackgroundKeepsTranscriptUsage(t *testing.T) {
	s, h, _ := rolesCheckServer(t)
	if a := doCheck(t, h, checkBody("implementacia", "sonnet", "medium", "Stratus: task 1")); !a.Allow {
		t.Fatalf("answer = %+v", a)
	}
	transcript := filepath.Join(t.TempDir(), "agent-b1.jsonl")
	line := `{"type":"assistant","message":{"id":"m1","role":"assistant","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100,"cache_creation_input_tokens":20},"content":[{"type":"text","text":"done"}]}}`
	if err := os.WriteFile(transcript, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop, _ := json.Marshal(map[string]string{"event": "stop", "session_id": "s1", "agent_id": "b1",
		"agent_type": "implementacia", "agent_transcript_path": transcript, "last_assistant_message": "done"})
	postAgentEvents(t, s,
		`{"event":"start","session_id":"s1","agent_id":"b1","agent_type":"implementacia"}`,
		string(stop),
		// A background launch reports no usage: the transcript's stays.
		`{"event":"result","session_id":"s1","tool_use_id":"tu1","agent_id":"b1","resolved_model":"claude-sonnet-4-6"}`,
	)
	if a := findAgent(t, s, "b1"); a.TokensIn != 130 || a.TokensOut != 5 || a.Model != "claude-sonnet-4-6" {
		t.Errorf("row = %+v, want the transcript's 130 in / 5 out and the resolved model", a)
	}
}

func TestAgentResult_BeforeStartLinksTheLaunch(t *testing.T) {
	s, h, f := rolesCheckServer(t)
	for _, body := range []string{
		checkBody("implementacia", "sonnet", "medium", "Stratus: task 1"),
		strings.Replace(checkBody("implementacia", "sonnet", "medium", "Stratus: task 2"), "tu1", "tu2", 1),
	} {
		if a := doCheck(t, h, body); !a.Allow {
			t.Fatalf("answer = %+v for %s", a, body)
		}
	}
	// The agent of the second call starts first and is given the first launch. The first call
	// was a background launch: its result names its agent before that agent starts.
	postAgentEvents(t, s, `{"event":"start","session_id":"s1","agent_id":"i2","agent_type":"implementacia"}`)
	w := postAgentEvent(t, s, `{"event":"result","session_id":"s1","tool_use_id":"tu1","agent_id":"b1","resolved_model":"claude-sonnet-4-6"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"recorded":false`) {
		t.Fatalf("result = %d %s, want 200 recorded:false before b1 has a row", w.Code, w.Body.String())
	}
	if a := findAgent(t, s, "i2"); a.Role != "" || a.ToolUseID != "" || a.Model != "" {
		t.Errorf("i2 = %+v, want the launch it was guessed for cleared", a)
	}
	postAgentEvents(t, s, `{"event":"start","session_id":"s1","agent_id":"b1","agent_type":"implementacia"}`)
	all, _ := listAgentRows(t, s, f.ID)
	if row := all["b1"]; row["tool_use_id"] != "tu1" || !reflect.DeepEqual(row["tasks"], []any{float64(1)}) {
		t.Errorf("b1 = %+v, want the launch tu1 with task 1", row)
	}
	if row := all["i2"]; row["tasks"] != nil || row["role"] != nil {
		t.Errorf("i2 = %+v, want no role until its own result", row)
	}
}

func agentIDsOf(t *testing.T, s *Server, query string) []string {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleListAllAgents(w, httptest.NewRequest("GET", "/api/workflow-agents"+query, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", query, w.Code, w.Body.String())
	}
	var out struct {
		Agents []struct {
			ID string `json:"id"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	ids := []string{}
	for _, a := range out.Agents {
		ids = append(ids, a.ID)
	}
	sort.Strings(ids)
	return ids
}

func TestListAllAgents_FilterBySessionUsesItsFlow(t *testing.T) {
	s, flowA := flowAgentServer(t)
	fb, err := s.flows.Observe(flow.Observation{SessionID: "s-b", Kind: "skill", Skill: "superpowers:writing-plans"})
	if err != nil || fb == nil || fb.ID == flowA {
		t.Fatalf("second flow: %+v %v", fb, err)
	}
	// The coordinator session joined flow A.
	if err := s.db.AttachFlowSession(flowA, "coord-a"); err != nil {
		t.Fatalf("attach: %v", err)
	}
	for _, body := range []string{
		`{"event":"start","session_id":"s-flow","agent_id":"a-lead","agent_type":"general-purpose"}`,
		`{"event":"start","session_id":"coord-a","agent_id":"a-coord","agent_type":"general-purpose"}`,
		`{"event":"start","session_id":"s-b","agent_id":"b-lead","agent_type":"general-purpose"}`,
	} {
		if w := postAgentEvent(t, s, body); w.Code != http.StatusOK {
			t.Fatalf("%s -> %d %s", body, w.Code, w.Body.String())
		}
	}
	if got, want := agentIDsOf(t, s, "?session_id=coord-a"), []string{"a-coord", "a-lead"}; !reflect.DeepEqual(got, want) {
		t.Errorf("coordinator session agents = %v, want %v", got, want)
	}
	if got, want := agentIDsOf(t, s, "?session_id=s-b"), []string{"b-lead"}; !reflect.DeepEqual(got, want) {
		t.Errorf("session s-b agents = %v, want %v", got, want)
	}
	if got := agentIDsOf(t, s, "?session_id=nobody"); len(got) != 0 {
		t.Errorf("unknown session agents = %v, want none", got)
	}
	if got := agentIDsOf(t, s, ""); len(got) != 3 {
		t.Errorf("unfiltered agents = %v, want all three", got)
	}
	if got, want := agentIDsOf(t, s, "?session_id=coord-a&status=done"), []string{}; !reflect.DeepEqual(got, want) {
		t.Errorf("status filter still applies: %v, want %v", got, want)
	}
}

func TestListAllAgents_FilterBySessionWithoutFlowUsesRecordedSession(t *testing.T) {
	s, flowA := flowAgentServer(t)
	postAgentEvent(t, s, `{"event":"start","session_id":"s-flow","agent_id":"a-lead","agent_type":"general-purpose"}`)
	// An agent recorded for another session of the same flow, which the flow no longer lists.
	if err := s.db.StartWorkflowAgent(db.WorkflowAgent{ID: "a-old", WorkflowID: flowA, SessionID: "old-session", AgentType: "general-purpose", Status: "running"}); err != nil {
		t.Fatalf("start agent: %v", err)
	}
	if got, want := agentIDsOf(t, s, "?session_id=old-session"), []string{"a-old"}; !reflect.DeepEqual(got, want) {
		t.Errorf("agents recorded for session = %v, want %v", got, want)
	}
}
