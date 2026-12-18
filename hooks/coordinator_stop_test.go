package hooks

import (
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

func TestCoordinatorStop_NudgeBlocksWithTheReason(t *testing.T) {
	srv, hits, path := nudgeServer(t, `{"nudge":true,"reason":"Realizácia ešte nie je hotová: chýbajú úlohy 3."}`)
	d := coordinatorStop(HookEvent{HookEventName: "Stop", SessionID: "coord-1"}, srv.URL, "coordinator", "flow-1", &http.Client{})
	if d.Continue || d.Reason != "Realizácia ešte nie je hotová: chýbajú úlohy 3." {
		t.Errorf("decision = %+v, want a block with the reason", d)
	}
	if hits.Load() != 1 || path.Load() != "/api/flows/flow-1/nudge" {
		t.Errorf("hits = %d path = %v", hits.Load(), path.Load())
	}
}

func TestCoordinatorStop_NoNudgeAllows(t *testing.T) {
	for _, answer := range []string{`{"nudge":false,"reason":""}`, `{"nudge":true,"reason":""}`, `not json`} {
		srv, _, _ := nudgeServer(t, answer)
		d := coordinatorStop(HookEvent{SessionID: "coord-1"}, srv.URL, "coordinator", "flow-1", &http.Client{})
		if !d.Continue {
			t.Errorf("answer %s: decision = %+v, want allow", answer, d)
		}
	}
}

func TestCoordinatorStop_LeadSessionNoRequest(t *testing.T) {
	srv, hits, _ := nudgeServer(t, `{"nudge":true,"reason":"x"}`)
	for _, c := range []struct{ name, role, flowID, session, agent string }{
		{"lead", "lead", "flow-1", "s1", ""},
		{"no role", "", "flow-1", "s1", ""},
		{"no flow id", "coordinator", "", "s1", ""},
		{"no session", "coordinator", "flow-1", "", ""},
		{"subagent", "coordinator", "flow-1", "s1", "agent-1"},
	} {
		d := coordinatorStop(HookEvent{SessionID: c.session, AgentID: c.agent}, srv.URL, c.role, c.flowID, &http.Client{})
		if !d.Continue {
			t.Errorf("%s: decision = %+v, want allow", c.name, d)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("server was asked %d times, want 0", hits.Load())
	}
}

func TestCoordinatorStop_ServerDownAllows(t *testing.T) {
	srv, _, _ := nudgeServer(t, `{}`)
	srv.Close()
	if d := coordinatorStop(HookEvent{SessionID: "coord-1"}, srv.URL, "coordinator", "flow-1", &http.Client{}); !d.Continue {
		t.Errorf("decision = %+v, want allow when the server is down", d)
	}
}

func TestCoordinatorStop_ServerErrorAllows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	if d := coordinatorStop(HookEvent{SessionID: "coord-1"}, srv.URL, "coordinator", "flow-1", &http.Client{}); !d.Continue {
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

func TestStrictHooks_LeaveCoordinatorStopOut(t *testing.T) {
	if strictHooks["coordinator_stop"] {
		t.Error("coordinator_stop is strict; an unreadable input must let the stop through")
	}
}
