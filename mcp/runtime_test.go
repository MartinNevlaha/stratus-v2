package mcp

import (
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"testing"
)

func runtimeServer(t *testing.T, h http.HandlerFunc) *Server {
	t.Helper()
	api := httptest.NewServer(h)
	t.Cleanup(api.Close)
	s := &Server{tools: map[string]Tool{}}
	RegisterToolsForRuntime(s, api.URL, api.Client(), RuntimeOptions{})
	return s
}

// A Codex session only sends and receives messages: no workflow, memory or wiki tool.
func TestCodexRuntime_RegistersOnlyCommsTools(t *testing.T) {
	s := &Server{tools: map[string]Tool{}}
	RegisterToolsForRuntime(s, "http://127.0.0.1:1", http.DefaultClient, RuntimeOptions{Runtime: "codex"})
	// shared_task_* leaves with Task 6 of the stage 1 plan.
	allowed := map[string]bool{
		"peers_list": true, "peer_rename": true, "message_send": true, "message_inbox": true, "message_wait": true,
		"shared_task_create": true, "shared_task_list": true, "shared_task_update": true,
	}
	for name := range s.tools {
		if !allowed[name] {
			t.Errorf("codex runtime registers %q, which is not a messaging tool", name)
		}
	}
	if _, ok := s.tools["message_send"]; !ok {
		t.Error("codex runtime lacks message_send")
	}
	if s.instructions != commsInstructions {
		t.Errorf("instructions = %q, want commsInstructions", s.instructions)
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
