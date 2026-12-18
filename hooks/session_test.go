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
	for _, want := range []string{wantFlowInstruction, "Your running flow: Dark mode (flow-dark-mode)."} {
		if !strings.Contains(decision.Context, want) {
			t.Errorf("context lacks %q: %q", want, decision.Context)
		}
	}
	want := []string{
		`/api/sessions {"content_session_id":"s1","project":"shop"}`,
		`/api/peers {"project":"shop","project_root":"/home/u/projects/shop","runtime":"claude-code","session_key":"s1"}`,
	}
	if got := api.posted(); len(got) < len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("posts = %v, want them to start with %v", got, want)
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

func TestSessionStart_AllowsWhenAPIIsDown(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1")
	t.Setenv("STRATUS_ROLE", "lead")

	decision := SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "s9", Cwd: t.TempDir()})

	if want := wantFlowInstruction + "\n\n" + roles.Instruction(roles.Default()) + "\n" + roles.LeadNote; !decision.Continue || decision.Context != want {
		t.Fatalf("got %+v, want allow with the flow instruction, the default roles table and the lead note only", decision)
	}
}

func TestSessionStart_LeadNoteOnlyOutsideCoordinator(t *testing.T) {
	t.Setenv("STRATUS_PORT", "1")
	const note = "Schválený plán realizuješ sám. Koordinátor v novej záložke beží, len keď si ho používateľ vypýta; vtedy plán realizuje on a výsledok ti pošle správou."
	for _, c := range []struct {
		role string
		want bool
	}{{"", true}, {"lead", true}, {"coordinator", false}} {
		t.Setenv("STRATUS_ROLE", c.role)
		decision := SessionStart(HookEvent{HookEventName: "SessionStart", SessionID: "s9", Cwd: t.TempDir()})
		if got := strings.Contains(decision.Context, note); got != c.want {
			t.Errorf("STRATUS_ROLE=%q: context has the lead note = %v, want %v", c.role, got, c.want)
		}
		if !strings.Contains(decision.Context, roles.Instruction(roles.Default())) {
			t.Errorf("STRATUS_ROLE=%q: context lacks the roles instruction", c.role)
		}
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
	for _, gone := range []string{wantFlowInstruction, "flow_start", "flow_approve", "Your running flow"} {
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
