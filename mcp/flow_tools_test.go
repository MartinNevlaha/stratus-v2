package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type recordedRequest struct {
	method string
	path   string
	body   map[string]any
}

// flowAPI serves a canned 200 and records the one request it receives.
func flowAPI(t *testing.T) (*Server, *recordedRequest) {
	t.Helper()
	rec := &recordedRequest{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		rec.method, rec.path = r.Method, r.URL.Path
		_ = json.Unmarshal(raw, &rec.body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"flow-1"}`))
	}))
	t.Cleanup(ts.Close)
	s := &Server{tools: make(map[string]Tool)}
	RegisterTools(s, ts.URL, ts.Client())
	return s, rec
}

func TestFlowStart_PostsToAPI(t *testing.T) {
	s, rec := flowAPI(t)
	tool, ok := s.tools["flow_start"]
	if !ok {
		t.Fatal("flow_start tool not registered")
	}
	_, err := tool.Handler(map[string]any{
		"title":      "Add dark mode",
		"steps":      []any{"clarify", "plan", "implement"},
		"reason":     "new feature, needs a design first",
		"session_id": "sess-1",
	})
	if err != nil {
		t.Fatalf("flow_start: %v", err)
	}
	if rec.method != http.MethodPost || rec.path != "/api/flows" {
		t.Fatalf("request = %s %s, want POST /api/flows", rec.method, rec.path)
	}
	want := map[string]any{
		"title":      "Add dark mode",
		"steps":      []any{"clarify", "plan", "implement"},
		"reason":     "new feature, needs a design first",
		"session_id": "sess-1",
	}
	if !reflect.DeepEqual(rec.body, want) {
		t.Errorf("body = %v, want %v", rec.body, want)
	}
}

func TestFlowSteps_PutsToAPI(t *testing.T) {
	s, rec := flowAPI(t)
	tool, ok := s.tools["flow_steps"]
	if !ok {
		t.Fatal("flow_steps tool not registered")
	}
	_, err := tool.Handler(map[string]any{
		"flow_id": "flow-1",
		"steps":   []any{"diagnose", "implement"},
		"reason":  "turned out to be a bug",
	})
	if err != nil {
		t.Fatalf("flow_steps: %v", err)
	}
	if rec.method != http.MethodPut || rec.path != "/api/flows/flow-1/steps" {
		t.Fatalf("request = %s %s, want PUT /api/flows/flow-1/steps", rec.method, rec.path)
	}
	want := map[string]any{"steps": []any{"diagnose", "implement"}, "reason": "turned out to be a bug"}
	if !reflect.DeepEqual(rec.body, want) {
		t.Errorf("body = %v, want %v", rec.body, want)
	}
}

func TestFlowSteps_RequiresFlowID(t *testing.T) {
	s, _ := flowAPI(t)
	if _, err := s.tools["flow_steps"].Handler(map[string]any{"steps": []any{"plan"}, "reason": "x"}); err == nil {
		t.Error("expected an error without flow_id")
	}
}

func TestFlowTools_DeclareStepsAsStringArray(t *testing.T) {
	for _, name := range []string{"flow_start", "flow_steps"} {
		tool := newTestServer().tools[name]
		props, _ := tool.InputSchema["properties"].(map[string]any)
		steps, _ := props["steps"].(map[string]any)
		if steps["type"] != "array" {
			t.Errorf("%s: steps type = %v, want array", name, steps["type"])
		}
		if items, _ := steps["items"].(map[string]any); items["type"] != "string" {
			t.Errorf("%s: steps items = %v, want strings", name, items)
		}
	}
}

func TestFlowTools_RegisteredForDefaultRuntimeOnly(t *testing.T) {
	servers := runtimeServers()
	for _, name := range []string{"flow_start", "flow_steps"} {
		if _, ok := servers["default"].tools[name]; !ok {
			t.Errorf("default runtime lacks %s", name)
		}
		if _, ok := servers["codex"].tools[name]; ok {
			t.Errorf("codex runtime must not carry %s (it only gets comms tools)", name)
		}
	}
}

func TestFlowApprove_PostsToAPI(t *testing.T) {
	s, rec := flowAPI(t)
	tool, ok := s.tools["flow_approve"]
	if !ok {
		t.Fatal("flow_approve tool not registered")
	}
	if _, err := tool.Handler(map[string]any{"flow_id": "flow-1", "summary": "Adds search in 3 tasks"}); err != nil {
		t.Fatalf("flow_approve: %v", err)
	}
	if rec.method != http.MethodPost || rec.path != "/api/flows/flow-1/approve" {
		t.Fatalf("request = %s %s, want POST /api/flows/flow-1/approve", rec.method, rec.path)
	}
	if want := map[string]any{"summary": "Adds search in 3 tasks"}; !reflect.DeepEqual(rec.body, want) {
		t.Errorf("body = %v, want %v", rec.body, want)
	}
	if _, err := tool.Handler(map[string]any{"summary": "x"}); err == nil {
		t.Error("expected an error without flow_id")
	}
}

// Claude Code asks the user before running a tool whose _meta says so; the
// approval of a plan is such a tool, and no other tool carries _meta.
func TestToolsList_FlowApproveRequiresUserInteraction(t *testing.T) {
	r := result(t, call(t, newTestServer(), 2, "tools/list", ""))
	tools, _ := r["tools"].([]any)
	found := false
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		name, _ := tool["name"].(string)
		meta, has := tool["_meta"]
		if name != "flow_approve" {
			if has {
				t.Errorf("%s carries _meta %v, only flow_approve should", name, meta)
			}
			continue
		}
		found = true
		m, _ := meta.(map[string]any)
		if v, ok := m["anthropic/requiresUserInteraction"].(bool); !ok || !v {
			t.Errorf("flow_approve _meta = %v, want anthropic/requiresUserInteraction true", meta)
		}
	}
	if !found {
		t.Error("flow_approve is not listed")
	}
}

func TestInitialize_InstructionsMentionApproval(t *testing.T) {
	if !strings.Contains(instructions, "flow_approve") {
		t.Error("instructions do not mention flow_approve")
	}
}
