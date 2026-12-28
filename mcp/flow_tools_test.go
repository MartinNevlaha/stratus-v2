package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/roles"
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

func TestFlowApprove_AsksForTheCoordinatorOnlyWhenTrue(t *testing.T) {
	for _, c := range []struct {
		name  string
		value any
		want  map[string]any
	}{
		{"true", true, map[string]any{"summary": "S", "coordinator": true}},
		{"false", false, map[string]any{"summary": "S"}},
		{"a string", "true", map[string]any{"summary": "S"}},
		{"missing", nil, map[string]any{"summary": "S"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, rec := flowAPI(t)
			args := map[string]any{"flow_id": "flow-1", "summary": "S"}
			if c.value != nil {
				args["coordinator"] = c.value
			}
			if _, err := s.tools["flow_approve"].Handler(args); err != nil {
				t.Fatalf("flow_approve: %v", err)
			}
			if !reflect.DeepEqual(rec.body, c.want) {
				t.Errorf("body = %v, want %v", rec.body, c.want)
			}
		})
	}
}

func TestFlowApprove_PassesThePlanPath(t *testing.T) {
	s, rec := flowAPI(t)
	if _, err := s.tools["flow_approve"].Handler(map[string]any{"flow_id": "flow-1", "summary": "S", "plan_path": "/p/docs/superpowers/plans/x.md"}); err != nil {
		t.Fatalf("flow_approve: %v", err)
	}
	if want := map[string]any{"summary": "S", "plan_path": "/p/docs/superpowers/plans/x.md"}; !reflect.DeepEqual(rec.body, want) {
		t.Errorf("body = %v, want %v", rec.body, want)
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

// approveAPI serves GET /api/flows?status=running with the given flows and records the other requests.
func approveAPI(t *testing.T, flowsJSON string) (*Server, *[]recordedRequest) {
	t.Helper()
	var got []recordedRequest
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/flows" {
			if r.URL.Query().Get("status") != "running" {
				t.Errorf("flows listed with status %q, want running", r.URL.Query().Get("status"))
			}
			_, _ = w.Write([]byte(flowsJSON))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		rec := recordedRequest{method: r.Method, path: r.URL.Path}
		_ = json.Unmarshal(raw, &rec.body)
		got = append(got, rec)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(ts.Close)
	s := &Server{tools: make(map[string]Tool)}
	RegisterTools(s, ts.URL, ts.Client())
	return s, &got
}

func TestFlowApprove_ResolvesFlowBySessionID(t *testing.T) {
	s, got := approveAPI(t, `{"flows":[
		{"id":"flow-other","sessions":["sess-x"]},
		{"id":"flow-mine","sessions":["sess-y","sess-1"]}]}`)
	if _, err := s.tools["flow_approve"].Handler(map[string]any{"session_id": "sess-1", "summary": "Adds search in 3 tasks"}); err != nil {
		t.Fatalf("flow_approve: %v", err)
	}
	if len(*got) != 1 || (*got)[0].method != http.MethodPost || (*got)[0].path != "/api/flows/flow-mine/approve" {
		t.Fatalf("requests = %+v, want one POST /api/flows/flow-mine/approve", *got)
	}
	if want := map[string]any{"summary": "Adds search in 3 tasks"}; !reflect.DeepEqual((*got)[0].body, want) {
		t.Errorf("body = %v, want %v", (*got)[0].body, want)
	}
}

func TestFlowApprove_FlowIDWinsOverSessionID(t *testing.T) {
	s, got := approveAPI(t, `{"flows":[{"id":"flow-mine","sessions":["sess-1"]}]}`)
	if _, err := s.tools["flow_approve"].Handler(map[string]any{"flow_id": "flow-given", "session_id": "sess-1", "summary": "x"}); err != nil {
		t.Fatalf("flow_approve: %v", err)
	}
	if len(*got) != 1 || (*got)[0].path != "/api/flows/flow-given/approve" {
		t.Fatalf("requests = %+v, want POST /api/flows/flow-given/approve", *got)
	}
}

func TestFlowApprove_NoRunningFlowForSessionErrors(t *testing.T) {
	s, got := approveAPI(t, `{"flows":[{"id":"flow-other","sessions":["sess-x"]}]}`)
	_, err := s.tools["flow_approve"].Handler(map[string]any{"session_id": "sess-1", "summary": "x"})
	if err == nil || !strings.Contains(err.Error(), "no running flow for this session") {
		t.Fatalf("err = %v, want \"no running flow for this session\"", err)
	}
	if len(*got) != 0 {
		t.Errorf("approve was posted: %+v", *got)
	}
}

func TestFlowApprove_NeitherIDErrors(t *testing.T) {
	s, got := approveAPI(t, `{"flows":[]}`)
	_, err := s.tools["flow_approve"].Handler(map[string]any{"summary": "x"})
	if err == nil || !strings.Contains(err.Error(), "flow_id or session_id") {
		t.Fatalf("err = %v, want a message naming flow_id or session_id", err)
	}
	if len(*got) != 0 {
		t.Errorf("approve was posted: %+v", *got)
	}
}

func TestFlowApprove_SchemaRequiresOnlySummary(t *testing.T) {
	s, _ := approveAPI(t, `{"flows":[]}`)
	tool := s.tools["flow_approve"]
	props, _ := tool.InputSchema["properties"].(map[string]any)
	for _, name := range []string{"flow_id", "session_id", "summary"} {
		if _, ok := props[name]; !ok {
			t.Errorf("schema lacks %s", name)
		}
	}
	required, _ := tool.InputSchema["required"].([]string)
	if !reflect.DeepEqual(required, []string{"summary"}) {
		t.Errorf("required = %v, want [summary]", required)
	}
	if !strings.Contains(tool.Description, "otherwise pass session_id") {
		t.Errorf("description does not explain session_id: %q", tool.Description)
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
	instructions := Instructions("lead", roles.Default())
	if !strings.Contains(instructions, "flow_approve") {
		t.Error("instructions do not mention flow_approve")
	}
	if !strings.Contains(instructions, "with the flow id (or your session_id)") {
		t.Error("instructions do not say the session_id can stand in for the flow id")
	}
}

// approveReplying serves POST /api/flows/{id}/approve with the given body.
func approveReplying(t *testing.T, body string) *Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	s := &Server{tools: make(map[string]Tool)}
	RegisterTools(s, ts.URL, ts.Client())
	return s
}

func TestFlowApproveTool_Texts(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"started", `{"id":"flow-1","coordinator":{"started":true,"label":"Koordinátor 2","reason":""}}`,
			"Plán je schválený. Realizáciu robí Koordinátor v záložke „Koordinátor 2“. Výsledok ti pošle správou; plán zatiaľ nerealizuj."},
		{"started with a warning", `{"id":"flow-1","coordinator":{"started":true,"label":"Koordinátor","warning":"Režim bez povolení nie je v tabuľke rolí povolený, Koordinátor beží v režime default."}}`,
			"Plán je schválený. Realizáciu robí Koordinátor v záložke „Koordinátor“. Výsledok ti pošle správou; plán zatiaľ nerealizuj. " +
				"Upozornenie pre používateľa: Režim bez povolení nie je v tabuľke rolí povolený, Koordinátor beží v režime default. Povedz mu to."},
		{"not requested", `{"id":"flow-1","coordinator":{"requested":false,"started":false,"label":"","reason":""}}`,
			"Plán je schválený. Realizuj ho sám skillom superpowers:subagent-driven-development."},
		{"not requested, one runs", `{"id":"flow-1","coordinator":{"requested":false,"started":true,"label":"Koordinátor","reason":""}}`,
			"Plán je schválený. Realizáciu robí Koordinátor v záložke „Koordinátor“. Výsledok ti pošle správou; plán zatiaľ nerealizuj."},
		{"not started", `{"id":"flow-1","coordinator":{"started":false,"label":"","reason":"claude sa nenašiel na PATH ani v ~/.local/bin"}}`,
			"Plán je schválený, ale Koordinátor sa nespustil: claude sa nenašiel na PATH ani v ~/.local/bin. Realizuj plán sám skillom superpowers:subagent-driven-development."},
	}
	for _, c := range cases {
		s := approveReplying(t, c.body)
		got, err := s.tools["flow_approve"].Handler(map[string]any{"flow_id": "flow-1", "summary": "x"})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s: text =\n%v\nwant\n%s", c.name, got, c.want)
		}
		for _, loud := range []string{"MUSÍŠ", "NIKDY", "MUST", "NEVER"} {
			if text, _ := got.(string); strings.Contains(text, loud) {
				t.Errorf("%s: text contains %q", c.name, loud)
			}
		}
	}
}

func TestFlowApproveTool_ResultIsPlainText(t *testing.T) {
	s := approveReplying(t, `{"id":"flow-1","coordinator":{"started":true,"label":"Koordinátor"}}`)
	resp := call(t, s, 1, "tools/call", `{"name":"flow_approve","arguments":{"flow_id":"flow-1","summary":"x"}}`)
	content, _ := result(t, resp)["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content = %v", content)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(text, "Plán je schválený.") {
		t.Errorf("text = %q, want the plain sentence without JSON quotes", text)
	}
}
