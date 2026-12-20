package hooks

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// fakeAPI serves the running flows and records every POST.
type fakeAPI struct {
	mu    sync.Mutex
	posts []string // "<path> <body>"
}

func (f *fakeAPI) posted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.posts...)
}

func startFakeAPI(t *testing.T, flows []map[string]any) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.posts = append(f.posts, r.URL.Path+" "+string(bytes.TrimSpace(body)))
			f.mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if r.URL.Path == "/api/flows" {
			_ = json.NewEncoder(w).Encode(map[string]any{"flows": flows})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
	return f
}

func TestSessionStart_TellsRunningFlowAndRegistersSession(t *testing.T) {
	api := startFakeAPI(t, runningFlows)

	decision := SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "s1", Cwd: "/home/u/projects/shop"})

	if !decision.Continue {
		t.Fatalf("SessionStart must never block, got %+v", decision)
	}
	if want := "Your running flow: Dark mode (flow-dark-mode)."; !strings.Contains(decision.Context, want) {
		t.Errorf("context lacks %q: %q", want, decision.Context)
	}
	want := []string{
		`/api/sessions {"content_session_id":"s1","project":"shop"}`,
		`/api/peers {"project":"shop","project_root":"/home/u/projects/shop","runtime":"claude-code","session_key":"s1"}`,
	}
	got := api.posted()
	if len(got) < 3 || !strings.HasPrefix(got[0], "/api/claude-sessions/events ") || got[1] != want[0] || got[2] != want[1] {
		t.Fatalf("posts = %v, want the session event, then %v", got, want)
	}
}

func TestSessionStart_ReportsTheSessionBeforeReadingTheFlow(t *testing.T) {
	var mu sync.Mutex
	var order []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		order = append(order, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/api/flows" {
			_ = json.NewEncoder(w).Encode(map[string]any{"flows": runningFlows})
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)

	SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "s1", Source: "clear", Cwd: "/home/u/projects/shop"})

	mu.Lock()
	defer mu.Unlock()
	report, read := -1, -1
	for i, call := range order {
		if call == "POST /api/claude-sessions/events" && report < 0 {
			report = i
		}
		if call == "GET /api/flows" && read < 0 {
			read = i
		}
	}
	if report < 0 || read < 0 || report > read {
		t.Fatalf("calls = %v, want POST /api/claude-sessions/events before GET /api/flows", order)
	}
}

func TestSessionStart_NoWorkflowRegistrationLine(t *testing.T) {
	// A server that still reports an old active workflow must not bring the line back.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/flows":
			_ = json.NewEncoder(w).Encode(map[string]any{"flows": runningFlows})
		case "/api/dashboard/state":
			_ = json.NewEncoder(w).Encode(map[string]any{"workflows": []map[string]any{
				{"id": "spec-x", "session_id": "s1", "type": "spec", "phase": "implement", "title": "Old"},
			}})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)

	decision := SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "s1", Cwd: t.TempDir()})

	for _, gone := range []string{"Register a workflow", "register_workflow", "transition_phase", "/resume", "Active Stratus workflows"} {
		if strings.Contains(decision.Context, gone) {
			t.Errorf("context still mentions %q: %q", gone, decision.Context)
		}
	}
}

func TestSessionStart_WithMCP_CarriesOnlyState(t *testing.T) {
	startFakeAPI(t, runningFlows)

	decision := SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "s1", Cwd: t.TempDir()})

	if !strings.Contains(decision.Context, "Your running flow:") {
		t.Errorf("context lacks the running flow: %q", decision.Context)
	}
	for _, gone := range []string{"Agenti rolí Stratusu", "flow_start", "flow_approve", "Tabuľka (rola", "Schválený plán realizuješ sám"} {
		if strings.Contains(decision.Context, gone) {
			t.Errorf("context carries the static guidance %q: %q", gone, decision.Context)
		}
	}
}

func TestSessionStart_NoFlowNoComms_IsEmpty(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1")
	for _, role := range []string{"", "lead"} {
		t.Setenv("STRATUS_ROLE", role)
		decision := SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "s9", Cwd: t.TempDir()})
		if !decision.Continue || decision.Context != "" {
			t.Errorf("STRATUS_ROLE=%q: got %+v, want allow with an empty context", role, decision)
		}
	}
}

func TestSessionStart_MCPDisabled_AddsRolesExceptOnResumeAndFork(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, "settings.json", `{"disabledMcpjsonServers":["stratus"]}`)
	t.Setenv("STRATUS_PORT", "1")
	for source, want := range map[string]bool{"startup": true, "clear": true, "compact": true, "resume": false, "fork": false} {
		decision := SessionStart(HookEvent{HookEventName: "SessionStart", Source: source, SessionID: "s1", Cwd: dir})
		if !strings.Contains(decision.Context, "is disabled for this project") {
			t.Errorf("source %s: context lacks the disabled notice: %q", source, decision.Context)
		}
		if got := strings.Contains(decision.Context, "Agenti rolí Stratusu"); got != want {
			t.Errorf("source %s: context has the roles = %v, want %v", source, got, want)
		}
	}
}

func TestSessionStart_MCPDisabled_RolesUseTheEffectiveTable(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, "settings.json", `{"disabledMcpjsonServers":["stratus"]}`)
	table := roles.Default()
	table.Agents[roles.Review][flow.Normal] = roles.Setting{Model: "opus", Effort: "xhigh"}
	startRolesAPI(t, table)

	decision := SessionStart(HookEvent{HookEventName: "SessionStart", Source: "compact", SessionID: "s1", Cwd: dir})

	if want := "Kontrola: opus/low | opus/xhigh | opus/high"; !strings.Contains(decision.Context, want) {
		t.Errorf("context lacks %q: %q", want, decision.Context)
	}
}

// A Koordinátor session gets the flow it carries out, not Vedenie's instruction to start and
// approve flows; it does not depend on having joined the flow yet.
func TestSessionStart_CoordinatorGetsItsFlowNotTheFlowInstruction(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "coordinator")
	t.Setenv("STRATUS_FLOW_ID", "flow-dark-mode")
	startFlowAPI(t, runningFlows[1])

	decision := SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "c1", Cwd: t.TempDir()})

	if !decision.Continue || !strings.Contains(decision.Context, "Stratus flow: realizuješ schválený plán flow „Dark mode“ (flow-dark-mode)") {
		t.Fatalf("context lacks the coordinator's flow line: %q", decision.Context)
	}
	for _, gone := range []string{"flow_start", "flow_approve", "Your running flow"} {
		if strings.Contains(decision.Context, gone) {
			t.Errorf("a Koordinátor session gets %q: %q", gone, decision.Context)
		}
	}
}

func TestWriteContext_UsesHookSpecificOutput(t *testing.T) {
	var out bytes.Buffer
	writeContext(&out, "SessionStart", "Active Stratus workflows: spec-x")

	var got struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v (%q)", err, out.String())
	}
	if got.HookSpecificOutput.HookEventName != "SessionStart" || got.HookSpecificOutput.AdditionalContext != "Active Stratus workflows: spec-x" {
		t.Fatalf("got %+v", got.HookSpecificOutput)
	}
	if strings.Contains(out.String(), `"continue"`) {
		t.Fatalf("context output must not carry continue: %q", out.String())
	}
}
