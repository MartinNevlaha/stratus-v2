package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
)

func runtimeServer(t *testing.T, h http.HandlerFunc) *Server {
	t.Helper()
	api := httptest.NewServer(h)
	t.Cleanup(api.Close)
	s := &Server{tools: map[string]Tool{}}
	RegisterToolsForRuntime(s, api.URL, api.Client(), RuntimeOptions{Runtime: "codex"})
	return s
}
func TestRuntimeMCP_RegisterOwnership(t *testing.T) {
	var body map[string]any
	s := runtimeServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{}`))
	})
	_, e := s.tools["register_workflow"].Handler(map[string]any{"id": "spec-a", "type": "spec", "title": "x", "session_id": "s1"})
	if e != nil || body["session_id"] != "codex:s1" || body["runtime_session_id"] != "s1" || body["runtime"] != "codex" {
		t.Fatal(body, e)
	}
	if _, e = s.tools["register_workflow"].Handler(map[string]any{"id": "missing"}); e == nil {
		t.Fatal("missing session accepted")
	}
}
func TestRuntimeMCP_MutationsCheckOwnership(t *testing.T) {
	writes := 0
	s := runtimeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes++
		}
		w.Write([]byte(`{"id":"spec-legacy","runtime":"","session_id":"s1"}`))
	})
	_, e := s.tools["transition_phase"].Handler(map[string]any{"workflow_id": "spec-legacy", "phase": "implement", "tasks": []any{"should not save"}, "plan_content": "should not save"})
	if e == nil || writes != 0 {
		t.Fatal(e, writes)
	}
}
func TestRuntimeMCP_BindAndDispatch(t *testing.T) {
	var body map[string]any
	s := runtimeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			json.NewDecoder(r.Body).Decode(&body)
			w.Write([]byte(`{}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "workflows") {
			w.Write([]byte(`{"workflows":[{"id":"spec-codex","runtime":"codex","session_id":"codex:s1"},{"id":"spec-legacy","session_id":"s1"}]}`))
			return
		}
		w.Write([]byte(`{"id":"spec-codex","runtime":"codex"}`))
	})
	if _, e := s.tools["bind_workflow_session"].Handler(map[string]any{"workflow_id": "spec-codex", "session_id": "s2"}); e != nil || body["session_id"] != "codex:s2" {
		t.Fatal(body, e)
	}
	if _, e := s.tools["delivery_dispatch"].Handler(map[string]any{"session_id": "s1"}); e != nil {
		t.Fatal(e)
	}
}
func TestLegacyResolution_ExcludesCodex(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"workflows":[{"id":"spec-codex","runtime":"codex","phase":"plan"}]}`))
	}))
	defer api.Close()
	c := &apiClient{base: api.URL, http: api.Client()}
	id, e := resolveDispatchWorkflowID(c, map[string]any{})
	if e != nil || id != "" {
		t.Fatal(id, e)
	}
}

func TestReview_CodexWikiQueryRemainsUsable(t *testing.T) {
	calls := 0
	s := runtimeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/wiki/query" {
			calls++
		}
		w.Write([]byte(`{"answer":"ok"}`))
	})
	_, err := s.tools["wiki_query"].Handler(map[string]any{"query": "What does this project do?", "persist": false})
	if err != nil || calls != 1 {
		t.Fatalf("wiki query rejected: calls=%d err=%v", calls, err)
	}
}

func TestReview_DispatchDoesNotUseDashboardLimit(t *testing.T) {
	s := runtimeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/integrations/codex/workflows" {
			w.Write([]byte(`{"workflows":[{"id":"spec-old","runtime":"codex","session_id":"codex:s1"},{"id":"spec-new","runtime":"codex","session_id":"codex:s1"}]}`))
			return
		}
		w.Write([]byte(`{"workflows":[{"id":"spec-new","runtime":"codex","session_id":"codex:s1"}]}`))
	})
	if _, err := s.tools["delivery_dispatch"].Handler(map[string]any{"session_id": "s1"}); err == nil {
		t.Fatal("dispatch ignored an older owned workflow")
	}
}

func TestRuntimeMCP_BindNativeAgentRole(t *testing.T) {
	var body map[string]any
	s := runtimeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Write([]byte(`{"runtime":"codex"}`))
			return
		}
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{}`))
	})
	tool, ok := s.tools["bind_agent_role"]
	if !ok {
		t.Fatal("native role binding tool missing")
	}
	_, err := tool.Handler(map[string]any{"workflow_id": "spec-codex", "session_id": "s1", "agent_id": "native-worker", "delivery_role": "delivery-code-reviewer"})
	if err != nil || body["session_id"] != "s1" || body["event"] != "agent_role" || body["agent_id"] != "native-worker" {
		t.Fatal(body, err)
	}
}

func TestSearchTool_RequestsCompactResults(t *testing.T) {
	var got string
	s := runtimeServer(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		w.Write([]byte(`{"results":[],"count":0}`))
	})
	if _, err := s.tools["search"].Handler(map[string]any{"query": "needle", "limit": float64(5)}); err != nil {
		t.Fatal(err)
	}
	q, _ := neturl.ParseQuery(got)
	if q.Get("compact") != "true" || q.Get("q") != "needle" || q.Get("limit") != "5" {
		t.Errorf("query = %q", got)
	}
}
