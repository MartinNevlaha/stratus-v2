package hooks

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

// runningFlows is a GET /api/flows?status=running payload: a flow of another session and
// one the session s1 joined.
var runningFlows = []map[string]any{
	{"id": "flow-other", "title": "Other", "status": "running", "sessions": []string{"s2"},
		"steps": []map[string]any{{"key": "diagnose", "status": "running"}}},
	{"id": "flow-dark-mode", "title": "Dark mode", "status": "running", "sessions": []string{"s0", "s1"},
		"steps": []map[string]any{
			{"key": "clarify", "status": "done"},
			{"key": "diagnose", "status": "skipped"},
			{"key": "plan", "status": "running"},
			{"key": "implement", "status": "pending"},
		},
		"plan_rel": "docs/superpowers/plans/2026-12-17-dark-mode.md",
		"tasks": []map[string]any{
			{"index": 1, "title": "", "status": "done"},
			{"index": 2, "title": "", "status": "pending"},
			{"index": 3, "title": "", "status": "pending"},
		}},
}

// startFlowsAPI serves GET /api/flows with the given flows and records the status filter.
func startFlowsAPI(t *testing.T, flows []map[string]any) *string {
	t.Helper()
	var status string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/flows" {
			http.NotFound(w, r)
			return
		}
		status = r.URL.Query().Get("status")
		_ = json.NewEncoder(w).Encode(map[string]any{"flows": flows})
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
	return &status
}

func TestFlowContext_OnlyTheRunningFlowLine(t *testing.T) {
	status := startFlowsAPI(t, runningFlows)

	got := flowContext(HookEvent{HookEventName: "SessionStart", SessionID: "s1"})

	want := "Your running flow: Dark mode (flow-dark-mode). Steps: Ujasnenie ✓, Príčina (preskočený), Plán (beží), Realizácia. " +
		"Plan: docs/superpowers/plans/2026-12-17-dark-mode.md, 1/3 tasks done. Plan not approved yet."
	if got != want {
		t.Fatalf("flowContext =\n%s\nwant\n%s", got, want)
	}
	if *status != "running" {
		t.Errorf("status filter = %q, want running", *status)
	}

	if got := flowContext(HookEvent{HookEventName: "SessionStart", SessionID: "s9"}); got != "" {
		t.Errorf("a session in no flow gets %q, want nothing", got)
	}

	startFlowsAPI(t, []map[string]any{{"id": "flow-bare", "title": "Bare", "status": "running", "sessions": []string{"s1"}}})
	if got := flowContext(HookEvent{SessionID: "s1"}); got != "Your running flow: Bare (flow-bare)." {
		t.Errorf("a flow without steps or plan: got %q", got)
	}
}

func TestFlowContext_NoAPI(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1")
	if got := flowContext(HookEvent{SessionID: "s1"}); got != "" {
		t.Errorf("API down: got %q, want nothing", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
	if got := flowContext(HookEvent{SessionID: "s1"}); got != "" {
		t.Errorf("API error: got %q, want nothing", got)
	}
}

func TestFlowContext_NoSessionID(t *testing.T) {
	if got := flowContext(HookEvent{}); got != "" {
		t.Errorf("no session id: got %q, want nothing", got)
	}
}

func TestFlowContext_IsCalm(t *testing.T) {
	startFlowsAPI(t, runningFlows)
	got := flowContext(HookEvent{SessionID: "s1"})
	for _, loud := range []string{"MUST", "NEVER", "FORBIDDEN", "REQUIRED"} {
		if strings.Contains(got, loud) {
			t.Errorf("flow context contains %q: %q", loud, got)
		}
	}
}

func TestRunningFlowLine_ApprovalState(t *testing.T) {
	withPlan := func(a *flow.Approval) *flow.Flow {
		return &flow.Flow{ID: "f1", Title: "T", PlanRel: "docs/superpowers/plans/p.md", Approval: a}
	}
	for _, tc := range []struct {
		name string
		f    *flow.Flow
		want string
	}{
		{"approved", withPlan(&flow.Approval{}), " Plan approved."},
		{"not approved", withPlan(nil), " Plan not approved yet."},
		{"stale approval", withPlan(&flow.Approval{Stale: true}), " Plan not approved yet."},
	} {
		if got := runningFlowLine(tc.f); !strings.HasSuffix(got, tc.want) {
			t.Errorf("%s: %q does not end with %q", tc.name, got, tc.want)
		}
	}
	if got := runningFlowLine(&flow.Flow{ID: "f1", Title: "T"}); strings.Contains(got, "approved") {
		t.Errorf("a flow without a plan mentions approval: %q", got)
	}
}

// startFlowAPI serves GET /api/flows/{id} for one flow.
func startFlowAPI(t *testing.T, f map[string]any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/flows/"+f["id"].(string) {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(f)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
}

func TestCoordinatorFlowContext(t *testing.T) {
	const tail = " Postup Stratus číta zo záznamu SDD."
	t.Setenv("STRATUS_FLOW_ID", "flow-dark-mode")
	startFlowAPI(t, runningFlows[1])
	want := "Stratus flow: realizuješ schválený plán flow „Dark mode“ (flow-dark-mode): " +
		"docs/superpowers/plans/2026-12-17-dark-mode.md, hotové úlohy 1/3." + tail
	if got := coordinatorFlowContext(); got != want {
		t.Errorf("coordinatorFlowContext =\n%s\nwant\n%s", got, want)
	}

	startFlowAPI(t, map[string]any{"id": "flow-dark-mode", "title": "Bare", "status": "running"})
	if got, want := coordinatorFlowContext(), "Stratus flow: realizuješ schválený plán flow „Bare“ (flow-dark-mode)."+tail; got != want {
		t.Errorf("a flow without plan or tasks: got %q, want %q", got, want)
	}

	t.Setenv("STRATUS_PORT", "1")
	if got, want := coordinatorFlowContext(), "Stratus flow: realizuješ schválený plán flow flow-dark-mode."+tail; got != want {
		t.Errorf("API down: got %q, want %q", got, want)
	}
	t.Setenv("STRATUS_FLOW_ID", "")
	if got, want := coordinatorFlowContext(), "Stratus flow: realizuješ schválený plán."+tail; got != want {
		t.Errorf("no flow id: got %q, want %q", got, want)
	}
}
