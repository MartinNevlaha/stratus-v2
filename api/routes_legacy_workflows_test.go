package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/vexor"
)

// newLegacyWorkflowServer returns the routed handler of a server over a database that
// holds one earlier spec workflow with two tasks, plus the coordinator to inspect it.
func newLegacyWorkflowServer(t *testing.T) (http.Handler, *orchestration.Coordinator) {
	h, coord, _ := newLegacyWorkflowServerWithSrv(t)
	return h, coord
}

func newLegacyWorkflowServerWithSrv(t *testing.T) (http.Handler, *orchestration.Coordinator, *Server) {
	t.Helper()
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	coord := orchestration.NewCoordinator(database)
	if _, err := coord.Start("wf1", orchestration.WorkflowSpec, orchestration.ComplexitySimple, "Old spec"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := coord.SetTasks("wf1", []string{"first", "second"}); err != nil {
		t.Fatalf("SetTasks: %v", err)
	}
	if err := coord.SetSessionID("wf1", "sess-1"); err != nil {
		t.Fatalf("SetSessionID: %v", err)
	}
	srv := &Server{db: database, coordinator: coord, hub: NewHub(), vexor: vexor.New("stratus-no-vexor", "", 1, 1)}
	return srv.Handler(), coord, srv
}

func workflowJSON(t *testing.T, coord *orchestration.Coordinator, id string) string {
	t.Helper()
	state, err := coord.Get(id)
	if err != nil {
		t.Fatalf("Get %s: %v", id, err)
	}
	b, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

// The write routes of the earlier spec/bug workflows are gone. Flows replaced them;
// the history stays readable and can be aborted or deleted.
func TestLegacyWorkflowWriteRoutes_AreGone(t *testing.T) {
	routes := []struct{ method, path, body string }{
		{"POST", "/api/workflows", `{"id":"wf2","type":"spec"}`},
		{"PUT", "/api/workflows/wf1/phase", `{"phase":"implement"}`},
		{"PUT", "/api/workflows/wf1/plan", `{"content":"# plan"}`},
		{"PUT", "/api/workflows/wf1/design", `{"content":"# design"}`},
		{"PUT", "/api/workflows/wf1/summary", `{"summary":"x"}`},
		{"POST", "/api/workflows/wf1/delegate", `{"agent_id":"a1"}`},
		{"POST", "/api/workflows/wf1/tasks", `{"tasks":["x"]}`},
		{"POST", "/api/workflows/wf1/tasks/0/start", ``},
		{"POST", "/api/workflows/wf1/tasks/0/complete", ``},
		{"POST", "/api/workflows/wf1/tasks/0/reset", ``},
		{"POST", "/api/workflows/wf1/tasks/0/skip", ``},
		{"PATCH", "/api/workflows/wf1/session", `{"session_id":"s1"}`},
		{"GET", "/api/workflows/wf1/dispatch", ``},
		{"GET", "/api/workflows/wf1/brief", ``},
	}
	h, coord := newLegacyWorkflowServer(t)
	before := workflowJSON(t, coord, "wf1")
	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body)))
			// The mux has no route for these paths, so the unrouted-path 404 answers.
			if rec.Code != http.StatusNotFound {
				t.Errorf("answered %d (%s), want 404", rec.Code, rec.Body.String())
			}
		})
	}
	if after := workflowJSON(t, coord, "wf1"); after != before {
		t.Errorf("workflow changed through a removed route:\nbefore %s\nafter  %s", before, after)
	}
	if _, err := coord.Get("wf2"); err == nil {
		t.Error("POST /api/workflows created a workflow")
	}
}

// What stays: reading the history, aborting and deleting.
func TestLegacyWorkflowReadRoutes_StillAnswer(t *testing.T) {
	h, coord, srv := newLegacyWorkflowServerWithSrv(t)
	// One agent with a readable transcript, recorded the way the hooks do.
	dir := t.TempDir()
	session := filepath.Join(dir, "sess.jsonl")
	sub := filepath.Join(dir, "sess", "subagents")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "agent-a1.jsonl"), []byte(transcriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	postAgentEvent(t, srv, `{"event":"start","session_id":"sess-1","agent_id":"a1","agent_type":"x","transcript_path":"`+session+`"}`)

	for _, path := range []string{
		"/api/workflows",
		"/api/workflows/wf1",
		"/api/workflows/wf1/agents",
		"/api/workflows/wf1/logs",
		"/api/workflows/wf1/summary",
		"/api/workflows/wf1/summary.md",
		"/api/workflows/wf1/denials",
		"/api/workflows/wf1/run-summary",
		"/api/workflows/wf1/comparison",
		"/api/workflow-agents",
		"/api/past",
	} {
		t.Run("GET "+path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
			if rec.Code != http.StatusOK {
				t.Errorf("answered %d (%s), want 200", rec.Code, rec.Body.String())
			}
		})
	}

	// The transcript route answers with the handler's own result, not the mux's not-found.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/workflows/wf1/agents/a1/transcript", nil))
	var tr struct {
		Steps []map[string]any `json:"steps"`
	}
	if rec.Code != http.StatusOK || json.NewDecoder(rec.Body).Decode(&tr) != nil || len(tr.Steps) != 3 {
		t.Errorf("transcript answered %d with %d steps (%s), want 200 with 3 steps", rec.Code, len(tr.Steps), rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/workflows/wf1/agents/nope/transcript", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "agent not found") {
		t.Errorf("unknown agent answered %d (%s), want the handler's 404 \"agent not found\"", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/workflows/wf1/abort", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("abort answered %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if state, err := coord.Get("wf1"); err != nil || !state.Aborted {
		t.Errorf("after abort: state %+v, err %v, want Aborted", state, err)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/api/workflows/wf1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete answered %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if _, err := coord.Get("wf1"); err == nil {
		t.Error("workflow still exists after DELETE")
	}
}
