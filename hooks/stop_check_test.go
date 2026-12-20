package hooks

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// nudgeServer answers every request with answer and counts the requests and the last path.
func nudgeServer(t *testing.T, answer string) (*httptest.Server, *atomic.Int32, *atomic.Value) {
	t.Helper()
	var hits atomic.Int32
	var path atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		path.Store(r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits, &path
}

func TestStopCheck_BlocksWithTheServerReason(t *testing.T) {
	srv, hits, path := nudgeServer(t, `{"block":true,"reason":"Realizácia ešte nie je hotová: chýbajú úlohy 3."}`)
	d := stopCheck(HookEvent{HookEventName: "Stop", SessionID: "coord-1"}, srv.URL, &http.Client{})
	if d.Continue || d.Reason != "Realizácia ešte nie je hotová: chýbajú úlohy 3." {
		t.Errorf("decision = %+v, want a block with the reason", d)
	}
	if hits.Load() != 1 || path.Load() != "/api/flows/nudge" {
		t.Errorf("hits = %d path = %v", hits.Load(), path.Load())
	}
}

func TestStopCheck_NoBlockAllows(t *testing.T) {
	for _, answer := range []string{`{"block":false,"reason":""}`, `{"block":true,"reason":""}`, `{"block":false,"reason":"x"}`, `not json`} {
		srv, _, _ := nudgeServer(t, answer)
		d := stopCheck(HookEvent{SessionID: "coord-1"}, srv.URL, &http.Client{})
		if !d.Continue {
			t.Errorf("answer %s: decision = %+v, want allow", answer, d)
		}
	}
}

func TestStopCheck_AsksForASessionWithoutARole(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "")
	t.Setenv("STRATUS_FLOW_ID", "")
	var body atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body.Store(string(b))
		_, _ = w.Write([]byte(`{"block":true,"reason":"keep going"}`))
	}))
	t.Cleanup(srv.Close)
	d := stopCheck(HookEvent{HookEventName: "Stop", SessionID: "s1"}, srv.URL, &http.Client{})
	if d.Continue || d.Reason != "keep going" {
		t.Errorf("decision = %+v, want the server's block", d)
	}
	if body.Load() != `{"session_id":"s1"}` {
		t.Errorf("request body = %v, want the session id", body.Load())
	}
}

func TestStopCheck_NoSessionOrSubagentNoRequest(t *testing.T) {
	srv, hits, _ := nudgeServer(t, `{"block":true,"reason":"x"}`)
	for _, c := range []struct{ name, session, agent string }{
		{"no session", "", ""},
		{"subagent", "s1", "agent-1"},
	} {
		if d := stopCheck(HookEvent{SessionID: c.session, AgentID: c.agent}, srv.URL, &http.Client{}); !d.Continue {
			t.Errorf("%s: decision = %+v, want allow", c.name, d)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("server was asked %d times, want 0", hits.Load())
	}
}

func TestStopCheck_APIDownAllows(t *testing.T) {
	srv, _, _ := nudgeServer(t, `{}`)
	srv.Close()
	if d := stopCheck(HookEvent{SessionID: "coord-1"}, srv.URL, &http.Client{}); !d.Continue {
		t.Errorf("decision = %+v, want allow when the server is down", d)
	}
}

func TestStopCheck_ServerErrorAllows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	if d := stopCheck(HookEvent{SessionID: "coord-1"}, srv.URL, &http.Client{}); !d.Continue {
		t.Errorf("decision = %+v, want allow on a server error", d)
	}
}

func TestSessionEvent_CarriesRoleAndFlowFromTheEnvironment(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "coordinator")
	t.Setenv("STRATUS_FLOW_ID", "flow-1")
	got, ok := sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "")
	if !ok || got["role"] != "coordinator" || got["flow_id"] != "flow-1" {
		t.Errorf("payload = %v, want role coordinator and flow_id flow-1", got)
	}

	t.Setenv("STRATUS_ROLE", "lead")
	t.Setenv("STRATUS_FLOW_ID", "")
	got, _ = sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "")
	if got["role"] != "lead" {
		t.Errorf("payload = %v, want role lead", got)
	}
	if _, has := got["flow_id"]; has {
		t.Errorf("payload = %v, want no flow_id without STRATUS_FLOW_ID", got)
	}

	t.Setenv("STRATUS_ROLE", "")
	got, _ = sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "")
	if _, has := got["role"]; has {
		t.Errorf("payload = %v, want no role without STRATUS_ROLE", got)
	}
}

func TestStrictHooks_LeaveStopCheckOut(t *testing.T) {
	if strictHooks["coordinator_stop"] {
		t.Error("coordinator_stop is strict; an unreadable input must let the stop through")
	}
}
