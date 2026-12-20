package hooks

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/voice"
)

func TestCombine_FirstBlockWinsAndContextsJoin(t *testing.T) {
	allow := Decision{Continue: true}
	a := Decision{Continue: true, Context: "A"}
	b := Decision{Continue: true, Context: "B"}
	blockOne := Decision{Reason: "one"}
	blockTwo := Decision{Reason: "two"}

	if got := combine(); !got.Continue || got.Context != "" || got.Reason != "" {
		t.Errorf("combine() = %+v, want a plain allow", got)
	}
	if got := combine(allow, allow); !got.Continue || got.Context != "" {
		t.Errorf("combine(allow, allow) = %+v, want a plain allow", got)
	}
	if got := combine(a, allow, b); !got.Continue || got.Context != "A\n\nB" {
		t.Errorf("combine(a, allow, b) = %+v, want contexts joined in order", got)
	}
	if got := combine(a, blockOne, blockTwo, b); got.Continue || got.Reason != "one" || got.Context != "" {
		t.Errorf("combine(a, one, two, b) = %+v, want the first block with its reason", got)
	}
}

// compositeAPI is a fake Stratus API for the composite hooks; it records every request in order.
type compositeAPI struct {
	mu       sync.Mutex
	requests []string
	events   []string // body of every claude-sessions event
	nudge    string
	delays   map[string]time.Duration // request path → how long the fake API takes to answer
}

func (f *compositeAPI) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *compositeAPI) sessionEvents() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.events...)
}

func startCompositeAPI(t *testing.T, inbox, nudge string) *compositeAPI {
	t.Helper()
	f := &compositeAPI{nudge: nudge}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/claude-sessions/events" {
			body, _ := io.ReadAll(r.Body)
			f.events = append(f.events, string(body))
		}
		delay := f.delays[r.URL.Path]
		if strings.HasSuffix(r.URL.Path, "/inbox/claim") {
			delay = f.delays["inbox"]
		}
		f.mu.Unlock()
		time.Sleep(delay)
		switch {
		case strings.HasSuffix(r.URL.Path, "/inbox/claim"):
			_, _ = w.Write([]byte(inbox))
		case r.URL.Path == "/api/voice/prompt":
			_, _ = w.Write([]byte(`{"voice":true}`))
		case r.URL.Path == "/api/flows/nudge":
			_, _ = w.Write([]byte(f.nudge))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
	return f
}

func indexOf(list []string, want string) int {
	for i, s := range list {
		if s == want {
			return i
		}
	}
	return -1
}

func TestPostTool_RunsTheWatcherOnlyForWrites(t *testing.T) {
	for _, tc := range []struct {
		tool      string
		input     map[string]any
		wantDirty bool
	}{
		{"Edit", map[string]any{"file_path": "/p/a.go"}, true},
		{"Write", map[string]any{"file_path": "/p/a.go"}, true},
		{"NotebookEdit", map[string]any{"notebook_path": "/p/a.ipynb"}, true},
		{"Bash", map[string]any{"command": "ls"}, false},
	} {
		api := startCompositeAPI(t, `{"messages":[]}`, `{}`)
		d := PostTool(HookEvent{HookEventName: "PostToolUse", SessionID: "s1", ToolName: tc.tool, ToolInput: tc.input})
		if !d.Continue {
			t.Errorf("%s: decision = %+v, want allow", tc.tool, d)
		}
		seen := api.seen()
		if got := indexOf(seen, "POST /api/retrieve/dirty") >= 0; got != tc.wantDirty {
			t.Errorf("%s: dirty reported = %v, want %v (requests %v)", tc.tool, got, tc.wantDirty, seen)
		}
		if indexOf(seen, "POST /api/claude-sessions/events") < 0 {
			t.Errorf("%s: no session event reported (requests %v)", tc.tool, seen)
		}
		if indexOf(seen, "POST /api/peers/s1/inbox/claim") < 0 {
			t.Errorf("%s: inbox not claimed (requests %v)", tc.tool, seen)
		}
	}
}

func TestPostTool_DeliversInboxContext(t *testing.T) {
	startCompositeAPI(t, oneMessage, `{}`)
	d := PostTool(HookEvent{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Bash"})
	if !d.Continue || !strings.Contains(d.Context, "ping from codex") {
		t.Errorf("decision = %+v, want the inbox message as context", d)
	}
}

func TestPrompt_JoinsTheInboxAndVoiceContext(t *testing.T) {
	api := startCompositeAPI(t, oneMessage, `{}`)
	d := Prompt(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1", Prompt: "Čo robia agenti?"})
	if !d.Continue {
		t.Fatalf("decision = %+v, want allow", d)
	}
	inbox := strings.Index(d.Context, "ping from codex")
	voiceAt := strings.Index(d.Context, voice.BriefInstruction)
	if inbox < 0 || voiceAt < 0 || inbox > voiceAt {
		t.Errorf("context = %q, want the inbox text before the voice instruction", d.Context)
	}
	if !strings.Contains(d.Context, "\n\n"+voice.BriefInstruction) {
		t.Errorf("context = %q, want the parts joined by a blank line", d.Context)
	}
	if indexOf(api.seen(), "POST /api/claude-sessions/events") < 0 {
		t.Errorf("no session event reported (requests %v)", api.seen())
	}
}

func TestStop_ReportsTheStopBeforeItChecks(t *testing.T) {
	api := startCompositeAPI(t, `{}`, `{"block":false}`)
	d := Stop(HookEvent{HookEventName: "Stop", SessionID: "s1"})
	if !d.Continue {
		t.Errorf("decision = %+v, want allow", d)
	}
	seen := api.seen()
	ev, nudge := indexOf(seen, "POST /api/claude-sessions/events"), indexOf(seen, "POST /api/flows/nudge")
	if ev < 0 || nudge < 0 || ev > nudge {
		t.Errorf("requests = %v, want the session event before the nudge", seen)
	}
}

func TestStop_BlockOfTheCheckSurvives(t *testing.T) {
	api := startCompositeAPI(t, `{}`, `{"block":true,"reason":"Realizácia ešte nie je hotová: chýbajú úlohy 3."}`)
	d := Stop(HookEvent{HookEventName: "Stop", SessionID: "s1"})
	if d.Continue || d.Reason != "Realizácia ešte nie je hotová: chýbajú úlohy 3." {
		t.Errorf("decision = %+v, want the block with its reason", d)
	}
	if indexOf(api.seen(), "POST /api/claude-sessions/events") < 0 {
		t.Errorf("the stop was not reported before the block (requests %v)", api.seen())
	}
}

func TestSessionEnd_ReportsTheEnd(t *testing.T) {
	api := startCompositeAPI(t, `{}`, `{}`)
	d := SessionEnd(HookEvent{HookEventName: "SessionEnd", SessionID: "s1"})
	if !d.Continue {
		t.Errorf("decision = %+v, want allow", d)
	}
	events := api.sessionEvents()
	if len(events) != 1 || !strings.Contains(events[0], `"session_end"`) {
		t.Errorf("session events = %v, want one session_end", events)
	}
	if indexOf(api.seen(), "POST /api/peers/s1/end") < 0 {
		t.Errorf("the peer was not ended (requests %v)", api.seen())
	}
}

// Claude Code ran the replaced entries in parallel, so the composites do too: with every call
// taking just under its client timeout, the prompt hook takes as long as the slowest call, not
// the sum (which would be about 4.3 s, past the hook's 5 s limit once the process starts).
func TestPrompt_RunsTheHandlersConcurrently(t *testing.T) {
	api := startCompositeAPI(t, oneMessage, `{}`)
	api.delays = map[string]time.Duration{
		"inbox":                       600 * time.Millisecond,  // client timeout 700 ms
		"/api/claude-sessions/events": 900 * time.Millisecond,  // 1 s
		"/api/flows/observe":          900 * time.Millisecond,  // 1 s
		"/api/voice/prompt":           1900 * time.Millisecond, // 2 s
	}
	start := time.Now()
	d := Prompt(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1", Cwd: "/p", Prompt: "/superpowers:brainstorming shop"})
	elapsed := time.Since(start)
	if elapsed > 2200*time.Millisecond {
		t.Errorf("Prompt took %v, want about the slowest call (1.9 s), not the sum", elapsed)
	}
	if !d.Continue || !strings.Contains(d.Context, "ping from codex") || !strings.Contains(d.Context, voice.BriefInstruction) {
		t.Errorf("decision = %+v, want the inbox text and the voice instruction", d)
	}
	if strings.Index(d.Context, "ping from codex") > strings.Index(d.Context, voice.BriefInstruction) {
		t.Errorf("context = %q, want the inbox text first", d.Context)
	}
}

func TestParallel_APanickingHandlerDoesNotStopTheOthers(t *testing.T) {
	boom := func(HookEvent) Decision { panic("boom") }
	ctx := func(text string) Handler {
		return func(HookEvent) Decision { return Decision{Continue: true, Context: text} }
	}
	got := combine(parallel(HookEvent{}, ctx("A"), boom, ctx("B"))...)
	if !got.Continue || got.Context != "A\n\nB" {
		t.Errorf("decision = %+v, want allow with the contexts of the handlers that did not panic", got)
	}
	if got := combine(parallel(HookEvent{}, boom)...); !got.Continue || got.Context != "" || got.Reason != "" {
		t.Errorf("decision of a lone panic = %+v, want a plain allow", got)
	}
}
