package mcp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// agentsAPI serves GET /api/workflow-agents with the given body and records the query.
func agentsAPI(t *testing.T, status int, body string) (*Server, *string) {
	t.Helper()
	query := new(string)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/workflow-agents" {
			t.Errorf("path = %s, want /api/workflow-agents", r.URL.Path)
		}
		*query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	s := &Server{tools: make(map[string]Tool)}
	RegisterTools(s, ts.URL, ts.Client())
	return s, query
}

func TestAgentsStatusTool_Lines(t *testing.T) {
	started := time.Now().Add(-4*time.Minute - 20*time.Second).UTC().Format("2006-01-02T15:04:05.000Z")
	s, query := agentsAPI(t, 200, fmt.Sprintf(`{"agents":[
		{"id":"a1","status":"running","role_label":"Implementácia","tasks":[3],"started_at":%q,"last_tool":"Bash","native_agent_id":"agent-xyz","idle":false},
		{"id":"a2","status":"done","role_label":"Kontrola","final":true,"verdict":"PASS","started_at":%q,"native_agent_id":"agent-old"},
		{"id":"a3","status":"failed","role_label":"Diagnostika","started_at":%q},
		{"id":"a4","status":"running","agent_type":"general-purpose","started_at":%q,"last_activity":%q,"idle":true}
	]}`, started, started, started, started, started))
	got, err := s.tools["agents_status"].Handler(map[string]any{"session_id": "sess-1"})
	if err != nil {
		t.Fatalf("agents_status: %v", err)
	}
	if *query != "session_id=sess-1" {
		t.Errorf("query = %q, want session_id=sess-1", *query)
	}
	want := strings.Join([]string{
		"Implementácia · úloha 3 · beží 4 min · posledný krok: Bash · id: agent-xyz",
		"Kontrola · záverečná kontrola · hotovo · PASS",
		"Diagnostika · zlyhal",
		"Agent · nečinný 4 min",
	}, "\n")
	if got != want {
		t.Errorf("text =\n%v\nwant\n%s", got, want)
	}
}

func TestAgentsStatusTool_DoneReviewLine(t *testing.T) {
	s, _ := agentsAPI(t, 200, `{"agents":[{"id":"a2","status":"done","role_label":"Kontrola","verdict":"PASS","started_at":"2026-12-18T10:00:00.000Z"}]}`)
	got, err := s.tools["agents_status"].Handler(map[string]any{"session_id": "sess-1"})
	if err != nil || got != "Kontrola · hotovo · PASS" {
		t.Errorf("got %v, %v; want %q", got, err, "Kontrola · hotovo · PASS")
	}
}

func TestAgentsStatusTool_DifficultyAndTasks(t *testing.T) {
	started := time.Now().Add(-30 * time.Second).UTC().Format("2006-01-02T15:04:05.000Z")
	s, _ := agentsAPI(t, 200, fmt.Sprintf(`{"agents":[{"id":"a1","status":"running","role_label":"Implementácia","tasks":[2,3],"difficulty":"hard","started_at":%q}]}`, started))
	got, err := s.tools["agents_status"].Handler(map[string]any{"session_id": "sess-1"})
	if want := "Implementácia · úlohy 2, 3 · náročná · beží menej ako minútu"; err != nil || got != want {
		t.Errorf("got %v, %v; want %q", got, err, want)
	}
}

func TestAgentsStatusTool_NoAgents(t *testing.T) {
	s, _ := agentsAPI(t, 200, `{"agents":[]}`)
	got, err := s.tools["agents_status"].Handler(map[string]any{"session_id": "sess-1"})
	if err != nil || got != "Žiadni agenti tejto relácie nebežia." {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestAgentsStatusTool_RequiresSessionID(t *testing.T) {
	s, query := agentsAPI(t, 200, `{"agents":[]}`)
	if _, err := s.tools["agents_status"].Handler(map[string]any{}); err == nil {
		t.Fatal("missing session_id: want an error")
	}
	if *query != "" {
		t.Errorf("API was called with %q despite the missing session_id", *query)
	}
	schema, _ := s.tools["agents_status"].InputSchema["required"].([]string)
	if len(schema) != 1 || schema[0] != "session_id" {
		t.Errorf("required = %v, want [session_id]", schema)
	}
}

func TestAgentsStatusTool_APIErrorIsToolError(t *testing.T) {
	s, _ := agentsAPI(t, 500, `{"error":"list agents failed"}`)
	if _, err := s.tools["agents_status"].Handler(map[string]any{"session_id": "sess-1"}); err == nil {
		t.Fatal("API 500: want a tool error")
	}
}

func TestAgentsStatusTool_RegisteredForDefaultRuntimeOnly(t *testing.T) {
	servers := runtimeServers()
	if tool, ok := servers["default"].tools["agents_status"]; !ok || !tool.ReadOnly {
		t.Errorf("default runtime: agents_status registered=%v, want a read-only tool", ok)
	}
	if _, ok := servers["codex"].tools["agents_status"]; ok {
		t.Error("codex runtime must not carry agents_status")
	}
}

func TestAgentsStatusTool_AgentWithoutRoleIsCalledAgent(t *testing.T) {
	s, _ := agentsAPI(t, 200, `{"agents":[
		{"id":"a1","status":"done","agent_type":"Explore","started_at":"2026-12-18T10:00:00.000Z"},
		{"id":"a2","status":"failed","started_at":"2026-12-18T10:00:00.000Z"}
	]}`)
	got, err := s.tools["agents_status"].Handler(map[string]any{"session_id": "sess-1"})
	if want := "Agent · hotovo\nAgent · zlyhal"; err != nil || got != want {
		t.Errorf("got %v, %v; want %q", got, err, want)
	}
}
