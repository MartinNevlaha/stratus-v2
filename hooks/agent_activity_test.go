package hooks

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuildAgentEvent_SubagentStart(t *testing.T) {
	got, ok := buildAgentEvent(HookEvent{
		HookEventName: "SubagentStart", SessionID: "s1", AgentID: "a1", AgentType: "delivery-backend-engineer",
		TranscriptPath: "/tmp/t.jsonl",
	})
	if !ok {
		t.Fatal("expected event")
	}
	if got["event"] != "start" || got["agent_id"] != "a1" || got["session_id"] != "s1" || got["transcript_path"] != "/tmp/t.jsonl" {
		t.Errorf("got %v", got)
	}
}

func TestBuildAgentEvent_SubagentStopCarriesLastMessage(t *testing.T) {
	got, ok := buildAgentEvent(HookEvent{
		HookEventName: "SubagentStop", SessionID: "s1", AgentID: "a1", LastAssistantMessage: "Verdict: PASS",
	})
	if !ok || got["event"] != "stop" || got["last_assistant_message"] != "Verdict: PASS" {
		t.Errorf("got %v ok=%v", got, ok)
	}
}

func TestBuildAgentEvent_PostToolUseExtractsFilesAndSummary(t *testing.T) {
	got, ok := buildAgentEvent(HookEvent{
		HookEventName: "PostToolUse", SessionID: "s1", AgentID: "a1", ToolName: "Edit",
		ToolInput: map[string]any{"file_path": "/repo/a.go"},
	})
	if !ok || got["event"] != "tool" || got["tool_name"] != "Edit" {
		t.Fatalf("got %v ok=%v", got, ok)
	}
	if !reflect.DeepEqual(got["files"], []string{"/repo/a.go"}) || got["summary"] != "/repo/a.go" {
		t.Errorf("files/summary = %v / %v", got["files"], got["summary"])
	}
}

func TestBuildAgentEvent_BashSummaryTruncated(t *testing.T) {
	got, _ := buildAgentEvent(HookEvent{
		HookEventName: "PostToolUse", SessionID: "s1", AgentID: "a1", ToolName: "Bash",
		ToolInput: map[string]any{"command": strings.Repeat("x", 500)},
	})
	if s, _ := got["summary"].(string); len(s) > 160 {
		t.Errorf("summary len = %d, want <= 160", len(s))
	}
}

func TestBuildAgentEvent_MainAgentToolCallIgnored(t *testing.T) {
	if _, ok := buildAgentEvent(HookEvent{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Edit"}); ok {
		t.Error("tool call without agent_id must be ignored")
	}
}

func TestBuildAgentEvent_AgentResultCarriesModelAndUsage(t *testing.T) {
	var event HookEvent
	raw := `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Agent","tool_use_id":"tu1",
		"tool_input":{"subagent_type":"implementacia","model":"sonnet","prompt":"p","description":"d"},
		"tool_response":{"status":"completed","agentId":"ag1","content":[{"type":"text","text":"done"}],
			"resolvedModel":"claude-sonnet-4-6","totalTokens":99,"totalDurationMs":1200,"totalToolUseCount":3,
			"usage":{"input_tokens":10,"output_tokens":5,"cache_creation_input_tokens":20,"cache_read_input_tokens":100}}}`
	if err := json.Unmarshal([]byte(raw), &event); err != nil {
		t.Fatal(err)
	}
	got, ok := buildAgentEvent(event)
	if !ok {
		t.Fatal("the main thread's Agent result must be reported")
	}
	want := map[string]any{"event": "result", "session_id": "s1", "tool_use_id": "tu1", "agent_id": "ag1",
		"resolved_model": "claude-sonnet-4-6",
		"usage":          map[string]int{"input": 10, "output": 5, "cache_creation": 20, "cache_read": 100}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestBuildAgentEvent_BackgroundAgentResultHasNoUsage(t *testing.T) {
	var event HookEvent
	raw := `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Task","tool_use_id":"tu2",
		"tool_response":{"status":"async_launched","agentId":"ag2","description":"d","prompt":"p","outputFile":"/tmp/o","resolvedModel":"claude-haiku-4-5"}}`
	if err := json.Unmarshal([]byte(raw), &event); err != nil {
		t.Fatal(err)
	}
	got, ok := buildAgentEvent(event)
	if !ok || got["event"] != "result" || got["agent_id"] != "ag2" || got["resolved_model"] != "claude-haiku-4-5" || got["tool_use_id"] != "tu2" {
		t.Fatalf("got %v ok=%v", got, ok)
	}
	if _, has := got["usage"]; has {
		t.Errorf("usage = %v, want none for a background launch", got["usage"])
	}
}

func TestBuildAgentEvent_AgentResultWithoutAgentIDIgnored(t *testing.T) {
	for _, resp := range []string{`"an error text"`, `{"status":"completed"}`, ``} {
		event := HookEvent{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Agent", ToolUseID: "tu1"}
		if resp != "" {
			event.ToolResponse = json.RawMessage(resp)
		}
		if got, ok := buildAgentEvent(event); ok {
			t.Errorf("tool_response %s gave %v, want nothing to record", resp, got)
		}
	}
}

func TestBuildAgentEvent_UnknownEventIgnored(t *testing.T) {
	if _, ok := buildAgentEvent(HookEvent{HookEventName: "Stop", SessionID: "s1", AgentID: "a1"}); ok {
		t.Error("unexpected event accepted")
	}
}

func writeAgentJSONL(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFinalAgentMessage_PrefersSubagentHandback(t *testing.T) {
	p := writeAgentJSONL(t,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"working"}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"SubagentHandback","input":{"message":"## Review Verdict: FAIL\n[must_fix] x — a.go:1"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}`,
	)
	got := finalAgentMessage(p)
	if !strings.Contains(got, "Verdict: FAIL") {
		t.Errorf("got %q", got)
	}
}

func TestFinalAgentMessage_FallsBackToLastAssistantText(t *testing.T) {
	p := writeAgentJSONL(t,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"first"}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Verdict: PASS"}]}}`,
	)
	if got := finalAgentMessage(p); got != "Verdict: PASS" {
		t.Errorf("got %q", got)
	}
}

func TestFinalAgentMessage_MissingFileIsEmpty(t *testing.T) {
	if got := finalAgentMessage("/nonexistent/agent.jsonl"); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestBuildAgentEvent_SubagentStopReadsTranscriptWhenNoMessage(t *testing.T) {
	p := writeAgentJSONL(t,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Verdict: PASS"}]}}`,
	)
	got, ok := buildAgentEvent(HookEvent{HookEventName: "SubagentStop", SessionID: "s1", AgentID: "a1", AgentTranscriptPath: p})
	if !ok || got["last_assistant_message"] != "Verdict: PASS" {
		t.Errorf("got %v ok=%v", got, ok)
	}
}

func TestBuildAgentEvent_HandbackPseudoToolIgnored(t *testing.T) {
	if _, ok := buildAgentEvent(HookEvent{HookEventName: "PostToolUse", SessionID: "s1", AgentID: "a1", ToolName: "SubagentHandback"}); ok {
		t.Error("SubagentHandback must not count as a tool call")
	}
}

func TestBashWrittenPaths(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		want []string
	}{
		{"redirect", `echo three > e.txt`, []string{"e.txt"}},
		{"append", `echo four >> c.txt`, []string{"c.txt"}},
		{"quoted target", `printf 'x' > "dir/my file.txt"`, nil},
		{"tee", `echo hi | tee -a log.txt`, []string{"log.txt"}},
		{"dev null ignored", `grep x f 2>/dev/null`, nil},
		{"fd dup ignored", `go test ./... 2>&1`, nil},
		{"two targets", `echo a > a.txt && echo b >> b.txt`, []string{"a.txt", "b.txt"}},
		{"read only", `cat note.txt`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := bashWrittenPaths(c.cmd)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("bashWrittenPaths(%q) = %v, want %v", c.cmd, got, c.want)
			}
		})
	}
}

func TestBuildAgentEvent_BashRedirectCountsAsFile(t *testing.T) {
	got, ok := buildAgentEvent(HookEvent{
		HookEventName: "PostToolUse", SessionID: "s1", AgentID: "a1", ToolName: "Bash",
		ToolInput: map[string]any{"command": "echo four >> c.txt"},
	})
	if !ok || !reflect.DeepEqual(got["files"], []string{"c.txt"}) {
		t.Errorf("got %v ok=%v", got["files"], ok)
	}
}

func TestBuildAgentEvent_NotificationBecomesWaiting(t *testing.T) {
	got, ok := buildAgentEvent(HookEvent{
		HookEventName: "Notification", SessionID: "s1",
		Message: "Claude needs your permission to use Bash", NotificationType: "permission_prompt",
	})
	if !ok || got["event"] != "waiting" || got["message"] != "Claude needs your permission to use Bash" || got["notification_type"] != "permission_prompt" {
		t.Fatalf("got %v ok=%v", got, ok)
	}
	if _, has := got["agent_id"]; has && got["agent_id"] != "" {
		t.Errorf("waiting from the main agent must not carry an agent id: %v", got)
	}
}

func TestBuildAgentEvent_AskUserQuestionBecomesWaiting(t *testing.T) {
	got, ok := buildAgentEvent(HookEvent{
		HookEventName: "PreToolUse", SessionID: "s1", ToolName: "AskUserQuestion",
		ToolInput: map[string]any{"questions": []any{map[string]any{"question": "Approve the plan?"}}},
	})
	if !ok || got["event"] != "waiting" || got["message"] != "Approve the plan?" {
		t.Fatalf("got %v ok=%v", got, ok)
	}
}

func TestBuildAgentEvent_OtherPreToolUseIgnored(t *testing.T) {
	if _, ok := buildAgentEvent(HookEvent{HookEventName: "PreToolUse", SessionID: "s1", ToolName: "Bash"}); ok {
		t.Error("PreToolUse for other tools must be ignored")
	}
}

func TestBuildAgentEvent_WaitingNeedsSession(t *testing.T) {
	if _, ok := buildAgentEvent(HookEvent{HookEventName: "Notification", Message: "x"}); ok {
		t.Error("no session id must be ignored")
	}
}

func TestBuildAgentEvent_NotificationTypesThatAreNotWaitingIgnored(t *testing.T) {
	for _, typ := range []string{"agent_completed", "auth_success", "quota_auto_resume_fired", "elicitation_complete"} {
		if _, ok := buildAgentEvent(HookEvent{HookEventName: "Notification", SessionID: "s1", Message: "x", NotificationType: typ}); ok {
			t.Errorf("notification_type %q must not raise a waiting event", typ)
		}
	}
	for _, typ := range []string{"", "permission_prompt", "idle_prompt", "elicitation_dialog", "agent_needs_input"} {
		if _, ok := buildAgentEvent(HookEvent{HookEventName: "Notification", SessionID: "s1", Message: "x", NotificationType: typ}); !ok {
			t.Errorf("notification_type %q should raise a waiting event", typ)
		}
	}
}

func TestSessionEvent_MapsHookEvents(t *testing.T) {
	tests := []struct {
		name     string
		event    HookEvent
		want     string
		wantType string
		wantMsg  string
		wantOK   bool
	}{
		{"session start", HookEvent{HookEventName: "SessionStart"}, "session_start", "", "", true},
		{"prompt", HookEvent{HookEventName: "UserPromptSubmit"}, "prompt", "", "", true},
		{"ask user question", HookEvent{HookEventName: "PreToolUse", ToolName: "AskUserQuestion",
			ToolInput: map[string]any{"questions": []any{map[string]any{"question": "Approve the plan?"}}}},
			"waiting", "ask_user_question", "Approve the plan?", true},
		{"other pre tool use", HookEvent{HookEventName: "PreToolUse", ToolName: "Bash"}, "", "", "", false},
		{"post tool use", HookEvent{HookEventName: "PostToolUse", ToolName: "Bash"}, "tool", "", "", true},
		{"failed tool use", HookEvent{HookEventName: "PostToolUseFailure", ToolName: "Bash", Error: "exit status 1"}, "tool", "", "", true},
		{"permission prompt", HookEvent{HookEventName: "Notification", NotificationType: "permission_prompt", Message: "needs Bash"},
			"waiting", "permission_prompt", "needs Bash", true},
		{"idle prompt", HookEvent{HookEventName: "Notification", NotificationType: "idle_prompt", Message: "waiting for input"},
			"waiting", "idle_prompt", "waiting for input", true},
		{"untyped notification", HookEvent{HookEventName: "Notification", Message: "hello"},
			"waiting", "notification", "hello", true},
		{"auth success notification", HookEvent{HookEventName: "Notification", NotificationType: "auth_success", Message: "x"}, "", "", "", false},
		{"stop", HookEvent{HookEventName: "Stop"}, "stop", "", "", true},
		{"stop failure", HookEvent{HookEventName: "StopFailure"}, "stop_failure", "", "", true},
		{"session end", HookEvent{HookEventName: "SessionEnd"}, "session_end", "", "", true},
		{"subagent start", HookEvent{HookEventName: "SubagentStart", AgentID: "a1"}, "subagent_start", "", "", true},
		{"subagent stop", HookEvent{HookEventName: "SubagentStop", AgentID: "a1"}, "subagent_stop", "", "", true},
		{"unrelated event", HookEvent{HookEventName: "PreCompact"}, "", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.event.SessionID = "s1"
			got, ok := sessionEvent(tt.event, "")
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v (payload %v)", ok, tt.wantOK, got)
			}
			if !ok {
				return
			}
			if got["event"] != tt.want || got["session_id"] != "s1" {
				t.Errorf("payload = %v, want event %q for session s1", got, tt.want)
			}
			if _, has := got["error"]; has && tt.want != "stop_failure" {
				t.Errorf("payload = %v, only stop_failure carries an error", got)
			}
			if tt.wantType != "" && got["waiting_type"] != tt.wantType {
				t.Errorf("waiting_type = %v, want %q", got["waiting_type"], tt.wantType)
			}
			if tt.wantMsg != "" && got["message"] != tt.wantMsg {
				t.Errorf("message = %v, want %q", got["message"], tt.wantMsg)
			}
		})
	}
}

func TestSessionEvent_StartCarriesTheSource(t *testing.T) {
	got, ok := sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1", Source: "clear"}, "lead-1")
	if !ok || got["source"] != "clear" {
		t.Fatalf("SessionStart payload = %v, %v; want source clear", got, ok)
	}
	got, _ = sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "lead-1")
	if _, has := got["source"]; has {
		t.Errorf("payload = %v, want no source when the hook has none", got)
	}
	// Only a start has a source.
	got, _ = sessionEvent(HookEvent{HookEventName: "Stop", SessionID: "s1", Source: "clear"}, "lead-1")
	if _, has := got["source"]; has {
		t.Errorf("stop payload = %v, want no source", got)
	}
}

func TestSessionEvent_NeedsSessionID(t *testing.T) {
	if _, ok := sessionEvent(HookEvent{HookEventName: "Stop"}, "lead-1"); ok {
		t.Error("an event without a session id must be ignored")
	}
}

func TestSessionEvent_CarriesModeTerminalAndError(t *testing.T) {
	got, ok := sessionEvent(HookEvent{
		HookEventName: "StopFailure", SessionID: "s1", PermissionMode: "auto", Error: "rate_limit",
	}, "lead-1")
	if !ok {
		t.Fatal("StopFailure must produce a session event")
	}
	if got["error"] != "rate_limit" || got["permission_mode"] != "auto" || got["terminal_id"] != "lead-1" {
		t.Errorf("payload = %v, want error rate_limit, permission_mode auto, terminal_id lead-1", got)
	}
}

func TestAgentActivity_PostsSessionEventWithTerminalID(t *testing.T) {
	type posted struct {
		path string
		body map[string]any
	}
	var got []posted
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		got = append(got, posted{r.URL.Path, body})
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
	t.Setenv("STRATUS_TERMINAL_ID", "lead-1")

	d := AgentActivity(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1"})

	if !d.Continue {
		t.Error("AgentActivity must always allow")
	}
	if len(got) != 1 || got[0].path != "/api/claude-sessions/events" {
		t.Fatalf("posts = %v, want exactly one to /api/claude-sessions/events", got)
	}
	if got[0].body["event"] != "prompt" || got[0].body["terminal_id"] != "lead-1" {
		t.Errorf("body = %v, want event prompt, terminal_id lead-1", got[0].body)
	}
}

func TestBuildAgentEvent_ToolFailureIgnored(t *testing.T) {
	if _, ok := buildAgentEvent(HookEvent{HookEventName: "PostToolUseFailure", SessionID: "s1", AgentID: "a1", ToolName: "Bash"}); ok {
		t.Error("PostToolUseFailure must not produce a workflow-agent event")
	}
}

func TestAgentActivity_PostsFlowObservation(t *testing.T) {
	type posted struct {
		path string
		body map[string]any
	}
	var got []posted
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		got = append(got, posted{r.URL.Path, body})
		_, _ = w.Write([]byte(`{"recorded":true,"flow_id":"flow-x"}`))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)

	d := AgentActivity(HookEvent{
		HookEventName: "PostToolUse", SessionID: "s1", Cwd: "/repo", ToolName: "Skill",
		ToolInput: map[string]any{"skill": "superpowers:brainstorming", "args": "dark mode"},
	})

	if !d.Continue {
		t.Error("AgentActivity must always allow")
	}
	var observed []map[string]any
	for _, p := range got {
		if p.path == "/api/flows/observe" {
			observed = append(observed, p.body)
		}
	}
	want := map[string]any{"session_id": "s1", "cwd": "/repo", "kind": "skill", "skill": "superpowers:brainstorming", "args": "dark mode"}
	if len(observed) != 1 || !reflect.DeepEqual(observed[0], want) {
		t.Fatalf("observations = %v, want exactly %v", observed, want)
	}

	t.Setenv("STRATUS_PORT", "1") // API down: still allowed
	if d := AgentActivity(HookEvent{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Bash",
		ToolInput: map[string]any{"command": "gh pr create"}}); !d.Continue {
		t.Error("an unreachable API must not block the tool call")
	}
}

func TestSessionEvent_CarriesToolAndAgent(t *testing.T) {
	got, ok := sessionEvent(HookEvent{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Bash", AgentID: "a1"}, "")
	if !ok || got["tool_name"] != "Bash" || got["agent_id"] != "a1" {
		t.Errorf("payload = %v, ok %v, want tool_name Bash and agent_id a1", got, ok)
	}
	got, ok = sessionEvent(HookEvent{HookEventName: "PostToolUseFailure", SessionID: "s1", ToolName: "Edit"}, "")
	if !ok || got["tool_name"] != "Edit" {
		t.Errorf("payload = %v, ok %v, want tool_name Edit", got, ok)
	}
	if _, has := got["agent_id"]; has {
		t.Errorf("payload = %v, an event without an agent carries no agent_id", got)
	}
	got, ok = sessionEvent(HookEvent{HookEventName: "Stop", SessionID: "s1", AgentID: "a2", ToolName: "x"}, "")
	if !ok || got["agent_id"] != "a2" {
		t.Errorf("payload = %v, want agent_id a2", got)
	}
	if _, has := got["tool_name"]; has {
		t.Errorf("payload = %v, only tool events carry tool_name", got)
	}
	got, ok = sessionEvent(HookEvent{HookEventName: "SubagentStop", SessionID: "s1", AgentID: "a3"}, "")
	if !ok || got["event"] != "subagent_stop" || got["agent_id"] != "a3" {
		t.Errorf("payload = %v, ok %v, want subagent_stop with agent_id a3", got, ok)
	}
	if _, ok := sessionEvent(HookEvent{HookEventName: "PermissionRequest", SessionID: "s1", ToolName: "Bash"}, ""); ok {
		t.Error("PermissionRequest is not a session event")
	}
}

func TestAgentActivity_PermissionRequestOpensWait(t *testing.T) {
	type posted struct {
		path string
		body map[string]any
	}
	var got []posted
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		got = append(got, posted{r.URL.Path, body})
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)
	t.Setenv("STRATUS_TERMINAL_ID", "lead-1")

	d := AgentActivity(HookEvent{
		HookEventName: "PermissionRequest", SessionID: "s1", AgentID: "a1", ToolName: "Bash",
		Cwd: "/p/shop/.stratus/worktrees/f1", ToolInput: map[string]any{"command": "rm -rf build"},
	})

	if !d.Continue || d.PreToolUse != nil {
		t.Errorf("decision = %+v, want a plain allow", d)
	}
	if len(got) != 1 || got[0].path != "/api/waits/permissions" {
		t.Fatalf("posts = %+v, want one to /api/waits/permissions", got)
	}
	b := got[0].body
	if b["session_id"] != "s1" || b["agent_id"] != "a1" || b["terminal_id"] != "lead-1" ||
		b["tool_name"] != "Bash" || b["detail"] != "rm -rf build" {
		t.Errorf("body = %v", b)
	}
	// The card shows the detail; nothing on the server reads the whole command or where it runs.
	for _, key := range []string{"command", "cwd"} {
		if _, ok := b[key]; ok {
			t.Errorf("body carries %q: %v", key, b)
		}
	}
}

func TestToolSummary_UsesSummaryInputWhenNothingMoreSpecific(t *testing.T) {
	got := toolSummary(HookEvent{ToolName: "mcp__stratus__flow_approve",
		ToolInput: map[string]any{"flow_id": "f1", "summary": "Add a retry to the uploader"}})
	if got != "Add a retry to the uploader" {
		t.Errorf("toolSummary = %q, want the summary input", got)
	}
	got = toolSummary(HookEvent{ToolName: "Bash",
		ToolInput: map[string]any{"command": "ls", "summary": "ignored"}})
	if got != "ls" {
		t.Errorf("toolSummary = %q, want the more specific command", got)
	}
	long := strings.Repeat("x", maxToolSummary+40)
	got = toolSummary(HookEvent{ToolInput: map[string]any{"summary": long}})
	if len(got) != maxToolSummary {
		t.Errorf("summary length = %d, want it cut to %d", len(got), maxToolSummary)
	}
}

func TestAgentActivity_PermissionRequestForAskUserQuestionOpensNoWait(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	t.Setenv("STRATUS_PORT", port)

	d := AgentActivity(HookEvent{
		HookEventName: "PermissionRequest", SessionID: "s1", ToolName: "AskUserQuestion",
		ToolInput: map[string]any{"questions": []any{}},
	})
	if !d.Continue {
		t.Errorf("decision = %+v, want allow", d)
	}
	if len(paths) != 0 {
		t.Errorf("posts = %v, want none: the question has its own wait", paths)
	}
}

// overridingVarsInOrder are the variables whose values the session events report, in the
// order of the Global Constraints list.
var overridingVarsInOrder = []string{
	"CLAUDE_CODE_SUBAGENT_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL_FORCE", "CLAUDE_CODE_EFFORT_LEVEL",
	"CLAUDE_CODE_SUBAGENT_EFFORT", "ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL",
}

func TestSessionEvent_ModelRoleOverrides(t *testing.T) {
	for _, name := range overridingVarsInOrder {
		t.Setenv(name, "") // the test runs inside whatever environment; only two are set below
	}
	t.Setenv("ANTHROPIC_MODEL", "claude-sonnet-5")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "max")
	t.Setenv("STRATUS_ROLE", "lead")

	var event HookEvent
	raw := `{"hook_event_name":"SessionStart","session_id":"s1","source":"startup","model":"claude-opus-5-5",
		"transcript_path":"/home/u/.claude/projects/p/s1.jsonl"}`
	if err := json.Unmarshal([]byte(raw), &event); err != nil {
		t.Fatal(err)
	}
	if event.Source != "startup" {
		t.Errorf("Source = %q, want startup", event.Source)
	}
	got, ok := sessionEvent(event, "lead-1")
	if !ok || got["event"] != "session_start" {
		t.Fatalf("payload = %v, ok %v, want session_start", got, ok)
	}
	if got["model"] != "claude-opus-5-5" || got["role"] != "lead" || got["transcript_path"] != "/home/u/.claude/projects/p/s1.jsonl" {
		t.Errorf("payload = %v, want model claude-opus-5-5, role lead and the transcript path", got)
	}
	// List order, not the order they were set in.
	want := []string{"CLAUDE_CODE_EFFORT_LEVEL=max", "ANTHROPIC_MODEL=claude-sonnet-5"}
	if !reflect.DeepEqual(got["overrides"], want) {
		t.Errorf("overrides = %#v, want %#v", got["overrides"], want)
	}

	// A SessionStart without a model sends none.
	got, _ = sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "")
	if _, has := got["model"]; has {
		t.Errorf("payload = %v, want no model when Claude Code reports none", got)
	}

	// Without any overriding variable set, the payload has no overrides.
	t.Setenv("ANTHROPIC_MODEL", "")
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")
	got, _ = sessionEvent(HookEvent{HookEventName: "Stop", SessionID: "s1"}, "")
	if _, has := got["overrides"]; has {
		t.Errorf("payload = %v, want no overrides when none is set", got)
	}
}

func TestSessionEvent_PostModelSwitch(t *testing.T) {
	var event HookEvent
	raw := `{"hook_event_name":"PostModelSwitch","session_id":"s1","from_model":"claude-opus-5-5",
		"to_model":"claude-sonnet-5","requested_model":"sonnet","source":"command"}`
	if err := json.Unmarshal([]byte(raw), &event); err != nil {
		t.Fatal(err)
	}
	if event.FromModel != "claude-opus-5-5" || event.Source != "command" {
		t.Errorf("event = %+v, want from_model and source decoded", event)
	}
	got, ok := sessionEvent(event, "")
	if !ok || got["event"] != "model_switch" || got["model"] != "claude-sonnet-5" {
		t.Errorf("payload = %v, ok %v, want model_switch to claude-sonnet-5", got, ok)
	}
	if _, ok := sessionEvent(HookEvent{HookEventName: "PostModelSwitch", SessionID: "s1"}, ""); ok {
		t.Error("a switch without a target model has nothing to record")
	}
}

// Claude Code reports the effort level a hook runs at (effort.level). The main thread's
// goes with the session event, an agent's with its own agent event, never the other way.
func TestEffortLevel_MainThreadToSessionAgentToAgentEvent(t *testing.T) {
	var stop HookEvent
	if err := json.Unmarshal([]byte(`{"hook_event_name":"Stop","session_id":"s1","effort":{"level":"xhigh"}}`), &stop); err != nil {
		t.Fatal(err)
	}
	if stop.Effort.Level != "xhigh" {
		t.Fatalf("Effort.Level = %q, want xhigh decoded", stop.Effort.Level)
	}
	for _, ev := range []HookEvent{
		stop,
		{HookEventName: "PostToolUse", SessionID: "s1", ToolName: "Read", Effort: EffortLevel{Level: "xhigh"}},
	} {
		got, ok := sessionEvent(ev, "")
		if !ok || got["effort"] != "xhigh" {
			t.Errorf("%s of the main thread: session payload = %v, want effort xhigh", ev.HookEventName, got)
		}
	}

	agentTool := HookEvent{HookEventName: "PostToolUse", SessionID: "s1", AgentID: "a1", AgentType: "implementacia",
		ToolName: "Edit", Effort: EffortLevel{Level: "medium"}}
	if got, _ := sessionEvent(agentTool, ""); got["effort"] != nil {
		t.Errorf("an agent's tool call: session payload = %v, want no effort (it is the agent's)", got)
	}
	agentStop := HookEvent{HookEventName: "SubagentStop", SessionID: "s1", AgentID: "a1", AgentType: "implementacia",
		LastAssistantMessage: "done", Effort: EffortLevel{Level: "medium"}}
	for _, ev := range []HookEvent{agentTool, agentStop} {
		if got, ok := buildAgentEvent(ev); !ok || got["effort"] != "medium" {
			t.Errorf("%s of an agent: agent payload = %v, want effort medium", ev.HookEventName, got)
		}
	}

	// Without a reported level nothing is sent.
	if got, _ := sessionEvent(HookEvent{HookEventName: "Stop", SessionID: "s1"}, ""); got["effort"] != nil {
		t.Errorf("no level: session payload = %v, want no effort", got)
	}
	if got, _ := buildAgentEvent(HookEvent{HookEventName: "PostToolUse", SessionID: "s1", AgentID: "a1", ToolName: "Edit"}); got["effort"] != nil {
		t.Errorf("no level: agent payload = %v, want no effort", got)
	}
}

func TestSessionEvent_AutomaticPrompt(t *testing.T) {
	prompt := func(text string) map[string]any {
		got, ok := sessionEvent(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1", Prompt: text}, "")
		if !ok || got["event"] != "prompt" {
			t.Fatalf("got %v ok=%v", got, ok)
		}
		return got
	}
	for _, text := range []string{"<task-notification>\n<status>done</status>", "\n  <task-notification>\n"} {
		if got := prompt(text); got["automatic"] != true {
			t.Errorf("%q: automatic = %v", text, got["automatic"])
		}
	}
	for _, text := range []string{"fix it", "why is there a <task-notification>?"} {
		if got := prompt(text); got["automatic"] != nil {
			t.Errorf("%q: automatic = %v", text, got["automatic"])
		}
	}
}

// An agent may run `claude -p`, so its prompt is not the user writing.
func TestSessionEvent_HeadlessPromptIsAutomatic(t *testing.T) {
	for entrypoint, want := range map[string]any{"sdk-cli": true, "cli": nil, "": nil, "sdk-ts": nil} {
		t.Setenv("CLAUDE_CODE_ENTRYPOINT", entrypoint)
		got, ok := sessionEvent(HookEvent{HookEventName: "UserPromptSubmit", SessionID: "s1", Prompt: "fix it"}, "")
		if !ok || got["automatic"] != want {
			t.Errorf("entrypoint %q: automatic = %v (ok=%v), want %v", entrypoint, got["automatic"], ok, want)
		}
	}
}
