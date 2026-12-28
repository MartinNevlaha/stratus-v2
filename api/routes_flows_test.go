package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/vexor"
)

// flowTestServer builds a server with a wired flow tracker and a mux with the flow routes.
func flowTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	s := &Server{
		db:          database,
		coordinator: orchestration.NewCoordinator(database),
		hub:         NewHub(),
		vexor:       vexor.New("__nonexistent_vexor_binary__", "", 1, 1),
	}
	s.initFlows()
	mux := http.NewServeMux()
	s.registerFlowRoutes(mux)
	return s, mux
}

func doFlow(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func decodeFlow(t *testing.T, w *httptest.ResponseRecorder) flow.Flow {
	t.Helper()
	var f flow.Flow
	if err := json.Unmarshal(w.Body.Bytes(), &f); err != nil {
		t.Fatalf("decode flow: %v (%s)", err, w.Body.String())
	}
	return f
}

func TestFlowRoutes_StartStepsGetClose(t *testing.T) {
	_, h := flowTestServer(t)

	w := doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"new feature","session_id":"s1","steps":["clarify","plan"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	f := decodeFlow(t, w)
	if f.ID == "" || f.Status != "running" || len(f.Steps) != 2 {
		t.Fatalf("unexpected flow: %+v", f)
	}

	w = doFlow(h, "PUT", "/api/flows/"+f.ID+"/steps", `{"steps":["clarify","plan","implement"],"reason":"bigger"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("steps = %d %s", w.Code, w.Body.String())
	}
	if got := decodeFlow(t, w); len(got.Steps) != 3 {
		t.Errorf("steps = %+v", got.Steps)
	}

	w = doFlow(h, "GET", "/api/flows/"+f.ID, "")
	if w.Code != http.StatusOK || decodeFlow(t, w).ID != f.ID {
		t.Fatalf("get = %d %s", w.Code, w.Body.String())
	}

	w = doFlow(h, "POST", "/api/flows/"+f.ID+"/close", "")
	if w.Code != http.StatusOK || decodeFlow(t, w).Status != "done" {
		t.Fatalf("close = %d %s", w.Code, w.Body.String())
	}
	if w = doFlow(h, "POST", "/api/flows/"+f.ID+"/close", ""); w.Code != http.StatusBadRequest {
		t.Errorf("second close = %d, want 400", w.Code)
	}
	if w = doFlow(h, "GET", "/api/flows/nope", ""); w.Code != http.StatusNotFound {
		t.Errorf("get unknown = %d, want 404", w.Code)
	}
	if w = doFlow(h, "POST", "/api/flows/nope/close", ""); w.Code != http.StatusNotFound {
		t.Errorf("close unknown = %d, want 404", w.Code)
	}
	if w = doFlow(h, "PUT", "/api/flows/nope/steps", `{"steps":["plan"],"reason":"x"}`); w.Code != http.StatusNotFound {
		t.Errorf("steps unknown = %d, want 404", w.Code)
	}
}

func TestFlowRoutes_StartRejectsInvalid(t *testing.T) {
	_, h := flowTestServer(t)
	w := doFlow(h, "POST", "/api/flows", `{"title":"","reason":"r","session_id":"s1","steps":["plan"]}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "title") {
		t.Errorf("empty title = %d %s", w.Code, w.Body.String())
	}
	w = doFlow(h, "POST", "/api/flows", `{"title":"t","reason":"r","session_id":"s1","steps":["bogus"]}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "steps") {
		t.Errorf("bad step = %d %s", w.Code, w.Body.String())
	}
	if w = doFlow(h, "POST", "/api/flows", `{not json`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json = %d", w.Code)
	}
}

func TestFlowRoutes_ListValidatesQuery(t *testing.T) {
	_, h := flowTestServer(t)
	doFlow(h, "POST", "/api/flows", `{"title":"A","reason":"r","session_id":"s1","steps":["plan"]}`)

	for _, q := range []string{"status=bogus", "limit=0", "limit=201", "limit=abc"} {
		w := doFlow(h, "GET", "/api/flows?"+q, "")
		name := strings.SplitN(q, "=", 2)[0]
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), name) {
			t.Errorf("%s = %d %s, want 400 naming %s", q, w.Code, w.Body.String(), name)
		}
	}
	for _, q := range []string{"", "status=all", "status=running&limit=200", "limit=1"} {
		w := doFlow(h, "GET", "/api/flows?"+q, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%q = %d %s", q, w.Code, w.Body.String())
		}
		var out struct {
			Flows []flow.Flow `json:"flows"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Flows) != 1 {
			t.Errorf("%q -> %s", q, w.Body.String())
		}
	}
	w := doFlow(h, "GET", "/api/flows?status=done", "")
	if !strings.Contains(w.Body.String(), `"flows":[]`) {
		t.Errorf("done list = %s, want an empty array", w.Body.String())
	}
}

func TestFlowRoutes_ObserveRecordsSkill(t *testing.T) {
	_, h := flowTestServer(t)
	w := doFlow(h, "POST", "/api/flows/observe", `{"session_id":"s1","kind":"skill","skill":"superpowers:writing-plans"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("observe = %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Recorded bool   `json:"recorded"`
		FlowID   string `json:"flow_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.Recorded || out.FlowID == "" {
		t.Fatalf("observe body = %s", w.Body.String())
	}
	w = doFlow(h, "GET", "/api/flows/"+out.FlowID, "")
	f := decodeFlow(t, w)
	if c := f.Current(); c == nil || c.Key != flow.Plan {
		t.Errorf("current step = %+v", c)
	}

	// An event that concerns no flow is not an error.
	w = doFlow(h, "POST", "/api/flows/observe", `{"session_id":"other","kind":"file","paths":["/tmp/x.go"]}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"recorded":false`) {
		t.Errorf("unrelated observe = %d %s", w.Code, w.Body.String())
	}
}

func TestFlowRoutes_ObserveRejectsUnknownKind(t *testing.T) {
	_, h := flowTestServer(t)
	w := doFlow(h, "POST", "/api/flows/observe", `{"session_id":"s1","kind":"voice"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "kind") {
		t.Errorf("unknown kind = %d %s", w.Code, w.Body.String())
	}
}

func TestFlowRoutes_ObserveRejectsMissingSession(t *testing.T) {
	_, h := flowTestServer(t)
	for _, body := range []string{`{"kind":"skill","skill":"superpowers:writing-plans"}`, `{"session_id":"  ","kind":"skill"}`} {
		w := doFlow(h, "POST", "/api/flows/observe", body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "session_id is required") {
			t.Errorf("%s = %d %s", body, w.Code, w.Body.String())
		}
	}
}

func TestFlowRoutes_ObserveRejectsOversizedBody(t *testing.T) {
	_, h := flowTestServer(t)
	big := `{"session_id":"s1","kind":"bash","command":"` + strings.Repeat("a", 1<<20+10) + `"}`
	if w := doFlow(h, "POST", "/api/flows/observe", big); w.Code != http.StatusBadRequest {
		t.Errorf("oversized observe = %d, want 400", w.Code)
	}
}

// seedFlowContents stores spec, plan and ledger texts on the flow.
func seedFlowContents(t *testing.T, s *Server, id string) {
	t.Helper()
	stored, err := s.flows.Get(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	stored.ApplyDesign("/x/spec.md", "docs/superpowers/specs/spec.md", "DESIGN BODY")
	stored.ApplyPlan("/x/plan.md", "docs/superpowers/plans/plan.md", "PLAN BODY")
	stored.ApplyLedger("/x/progress.md", "LEDGER BODY", 1)
	row, _ := s.db.GetFlow(id)
	b, _ := json.Marshal(stored)
	row.StateJSON = string(b)
	if err := s.db.SaveFlow(row); err != nil {
		t.Fatalf("save: %v", err)
	}
}

func TestFlowRoutes_ListBlanksFileContents(t *testing.T) {
	s, h := flowTestServer(t)
	w := doFlow(h, "POST", "/api/flows", `{"title":"A","reason":"r","session_id":"s1","steps":["plan"]}`)
	f := decodeFlow(t, w)
	seedFlowContents(t, s, f.ID)

	list := doFlow(h, "GET", "/api/flows", "")
	for _, body := range []string{"DESIGN BODY", "PLAN BODY", "LEDGER BODY"} {
		if strings.Contains(list.Body.String(), body) {
			t.Errorf("list leaks %q", body)
		}
	}
	if !strings.Contains(list.Body.String(), "docs/superpowers/plans/plan.md") {
		t.Errorf("list lost plan_rel: %s", list.Body.String())
	}
	full := doFlow(h, "GET", "/api/flows/"+f.ID, "")
	for _, body := range []string{"DESIGN BODY", "PLAN BODY", "LEDGER BODY"} {
		if !strings.Contains(full.Body.String(), body) {
			t.Errorf("single flow lacks %q", body)
		}
	}
}

func TestDashboardState_IncludesRunningFlows(t *testing.T) {
	s, h := flowTestServer(t)
	state := func() map[string]json.RawMessage {
		w := httptest.NewRecorder()
		s.handleDashboardState(w, httptest.NewRequest("GET", "/api/dashboard/state", nil))
		var m map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return m
	}
	if got := string(state()["flows"]); got != "[]" {
		t.Fatalf("flows = %s, want []", got)
	}
	w := doFlow(h, "POST", "/api/flows", `{"title":"Live","reason":"r","session_id":"s1","steps":["plan"]}`)
	f := decodeFlow(t, w)
	var flows []flow.Flow
	if err := json.Unmarshal(state()["flows"], &flows); err != nil || len(flows) != 1 || flows[0].ID != f.ID {
		t.Fatalf("flows = %s", state()["flows"])
	}
	doFlow(h, "POST", "/api/flows/"+f.ID+"/close", "")
	if got := string(state()["flows"]); got != "[]" {
		t.Errorf("flows after close = %s, want []", got)
	}
}

func TestFlowRoutes_NotifyBroadcastsBlankedCopy(t *testing.T) {
	s, h := flowTestServer(t)
	w := doFlow(h, "POST", "/api/flows", `{"title":"A","reason":"r","session_id":"s1","steps":["plan"]}`)
	f := decodeFlow(t, w)
	seedFlowContents(t, s, f.ID)

	ch := make(chan Message, 8)
	s.hub.mu.Lock()
	s.hub.clients[&wsClient{send: ch}] = struct{}{}
	s.hub.mu.Unlock()
	// A change of the stored flow, which now holds the three texts, fires the notify.
	if w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/steps", `{"steps":["plan","implement"],"reason":"bigger"}`); w.Code != http.StatusOK {
		t.Fatalf("steps = %d %s", w.Code, w.Body.String())
	}
	var m Message
	select {
	case m = <-ch:
	default:
		t.Fatal("no flow_updated broadcast")
	}
	if m.Type != "flow_updated" {
		t.Fatalf("type = %s", m.Type)
	}
	b, err := json.Marshal(m.Payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	for _, body := range []string{"DESIGN BODY", "PLAN BODY", "LEDGER BODY"} {
		if strings.Contains(string(b), body) {
			t.Errorf("broadcast leaks %q", body)
		}
	}
	if !strings.Contains(string(b), "docs/superpowers/plans/plan.md") {
		t.Errorf("broadcast lost plan_rel: %s", b)
	}
	// The stored flow keeps the texts for the Wiki page.
	if got, _ := s.flows.Get(f.ID); got.PlanContent != "PLAN BODY" {
		t.Errorf("stored plan content = %q", got.PlanContent)
	}
}

const approvalPlanMD = "# Plan\n\n### Task 1: One\n\n**Náročnosť:** bežná\n\nx\n\n### Task 2: Two\n\n**Náročnosť:** bežná\n\ny\n"

// startFlowWithPlan starts a flow for session s1 and lets it read a two-task plan.
func startFlowWithPlan(t *testing.T, h http.Handler) flow.Flow {
	t.Helper()
	w := doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"new feature","session_id":"s1","steps":["plan","implement"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	f := decodeFlow(t, w)
	plan := filepath.Join(t.TempDir(), "docs/superpowers/plans/p.md")
	if err := os.MkdirAll(filepath.Dir(plan), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan, []byte(approvalPlanMD), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"session_id": "s1", "kind": "file", "paths": []string{plan}})
	if w = doFlow(h, "POST", "/api/flows/observe", string(body)); w.Code != http.StatusOK {
		t.Fatalf("observe = %d %s", w.Code, w.Body.String())
	}
	got := decodeFlow(t, doFlow(h, "GET", "/api/flows/"+f.ID, ""))
	if len(got.Tasks) != 2 {
		t.Fatalf("flow has no plan: %+v", got)
	}
	return got
}

func TestHandleApproveFlow_RecordsApproval(t *testing.T) {
	_, h := flowTestServer(t)
	f := startFlowWithPlan(t, h)

	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"Adds search in two tasks"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	got := decodeFlow(t, w)
	if got.Approval == nil || got.Approval.Summary != "Adds search in two tasks" || got.Approval.Tasks != 2 || got.Approval.Stale {
		t.Errorf("approval = %+v", got.Approval)
	}
	if w = doFlow(h, "POST", "/api/flows/nope/approve", `{"summary":"x"}`); w.Code != http.StatusNotFound {
		t.Errorf("approve unknown = %d, want 404", w.Code)
	}
}

func TestHandleApproveFlow_BlankSummaryBadRequest(t *testing.T) {
	_, h := flowTestServer(t)
	f := startFlowWithPlan(t, h)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"  "}`); w.Code != http.StatusBadRequest {
		t.Errorf("blank summary = %d %s, want 400", w.Code, w.Body.String())
	}
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `not json`); w.Code != http.StatusBadRequest {
		t.Errorf("bad body = %d, want 400", w.Code)
	}
}

func TestHandleApproveFlow_TwiceConflict(t *testing.T) {
	_, h := flowTestServer(t)
	f := startFlowWithPlan(t, h)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"ok"}`); w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"again"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("second approve = %d %s, want 409", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "already approved") {
		t.Errorf("body = %s, want the reason", w.Body.String())
	}
}

func TestHandleApproveFlow_NoPlanBadRequest(t *testing.T) {
	_, h := flowTestServer(t)
	w := doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"x","session_id":"s1","steps":["plan"]}`)
	f := decodeFlow(t, w)
	w = doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"ok"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("approve without plan = %d %s, want 400", w.Code, w.Body.String())
	}
}

func TestHandleApproveFlow_ReadsThePlanPath(t *testing.T) {
	_, h := flowTestServer(t)
	f := decodeFlow(t, doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"x","session_id":"s1","steps":["plan"]}`))
	plan := filepath.Join(t.TempDir(), "docs/superpowers/plans/x.md")
	if err := os.MkdirAll(filepath.Dir(plan), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan, []byte("### Task 1: One\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"ok","plan_path":"`+plan+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	if got := decodeFlow(t, w); got.Approval == nil || got.Approval.Tasks != 1 {
		t.Errorf("approval = %+v", got.Approval)
	}
}

func TestHandleSetTaskDifficulty_Updates(t *testing.T) {
	_, h := flowTestServer(t)
	f := startFlowWithPlan(t, h)

	w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/tasks/2/difficulty", `{"difficulty":"hard"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("difficulty = %d %s", w.Code, w.Body.String())
	}
	got := decodeFlow(t, w)
	if got.Tasks[1].Difficulty != flow.Hard || got.Tasks[0].Difficulty != flow.Normal {
		t.Errorf("tasks = %+v", got.Tasks)
	}
	if w = doFlow(h, "PUT", "/api/flows/nope/tasks/1/difficulty", `{"difficulty":"hard"}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown flow = %d, want 404", w.Code)
	}
}

func TestHandleSetTaskDifficulty_ApprovedConflict(t *testing.T) {
	_, h := flowTestServer(t)
	f := startFlowWithPlan(t, h)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"ok"}`); w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	w := doFlow(h, "PUT", "/api/flows/"+f.ID+"/tasks/1/difficulty", `{"difficulty":"hard"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("difficulty after approval = %d %s, want 409", w.Code, w.Body.String())
	}
}

func TestHandleSetTaskDifficulty_BadIndexBadRequest(t *testing.T) {
	_, h := flowTestServer(t)
	f := startFlowWithPlan(t, h)
	for _, tc := range []struct{ path, body string }{
		{"/tasks/abc/difficulty", `{"difficulty":"hard"}`},
		{"/tasks/9/difficulty", `{"difficulty":"hard"}`},
		{"/tasks/1/difficulty", `{"difficulty":"extreme"}`},
		{"/tasks/1/difficulty", `not json`},
	} {
		if w := doFlow(h, "PUT", "/api/flows/"+f.ID+tc.path, tc.body); w.Code != http.StatusBadRequest {
			t.Errorf("PUT %s %s = %d %s, want 400", tc.path, tc.body, w.Code, w.Body.String())
		}
	}
}
