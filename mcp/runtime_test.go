package mcp

import (
	"maps"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"slices"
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
	allowed := map[string]bool{
		"peers_list": true, "peer_rename": true, "message_send": true, "message_inbox": true, "message_wait": true,
	}
	for name := range s.tools {
		if !allowed[name] {
			t.Errorf("codex runtime registers %q, which is not a messaging tool", name)
		}
	}
	if _, ok := s.tools["message_send"]; !ok {
		t.Error("codex runtime lacks message_send")
	}
	if got := s.instructionsText(); got != commsInstructions {
		t.Errorf("instructions = %q, want commsInstructions", got)
	}
}

// An OpenCode session only sends and receives messages, under its own peer key.
func TestRegisterToolsForRuntime_OpenCode(t *testing.T) {
	var calls []recordedCall
	s := commsServer(t, "opencode", `{}`, &calls)
	want := []string{"message_inbox", "message_send", "message_wait", "peer_rename", "peers_list"}
	if got := slices.Sorted(maps.Keys(s.tools)); !slices.Equal(got, want) {
		t.Errorf("tools = %v, want %v", got, want)
	}
	if got := s.instructionsText(); got != commsInstructions {
		t.Errorf("instructions = %q, want commsInstructions", got)
	}
	callTool(t, s, "message_inbox", map[string]any{"session_id": "ses_a"})
	if calls[0].Path != "/api/peers/opencode:ses_a/inbox/claim" {
		t.Errorf("path = %s", calls[0].Path)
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
