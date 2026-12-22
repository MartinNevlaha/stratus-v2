package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

// liveCall is a transcript line with one tool call, liveResult the line that answers it.
func liveCall(id, name, key, value string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":%q,"name":%q,"input":{%q:%q}}]}}`, id, name, key, value) + "\n"
}

func liveResult(id string) string {
	return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":"ok"}]}}`, id) + "\n"
}

// readLive writes content as a transcript last written age ago and reads it with root /p.
func readLive(t *testing.T, content string, age time.Duration) AgentLive {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.jsonl")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
		t.Fatal(err)
	}
	live, err := readAgentLive(p, "/p", now)
	if err != nil {
		t.Fatalf("readAgentLive: %v", err)
	}
	return live
}

func TestReadAgentLive_CallWithoutResultIsCurrent(t *testing.T) {
	live := readLive(t, liveCall("t1", "Read", "file_path", "/p/a.go")+liveResult("t1")+liveCall("t2", "Bash", "command", "go test ./..."), 0)
	if live.Current == nil || live.Current.Name != "Bash" || live.Current.Summary != "go test ./..." {
		t.Errorf("current = %+v, want the running Bash call", live.Current)
	}
	if len(live.Steps) != 2 {
		t.Errorf("steps = %+v, want 2", live.Steps)
	}
}

func TestReadAgentLive_AllCallsAnsweredIsThinking(t *testing.T) {
	live := readLive(t, liveCall("t1", "Read", "file_path", "/p/a.go")+liveResult("t1"), 0)
	if live.Current != nil {
		t.Errorf("current = %+v, want none", live.Current)
	}
}

func TestReadAgentLive_ParallelCallsPickTheRunningOne(t *testing.T) {
	live := readLive(t, liveCall("t1", "Bash", "command", "make")+liveCall("t2", "Read", "file_path", "/p/a.go")+liveResult("t2"), 0)
	if live.Current == nil || live.Current.Name != "Bash" {
		t.Errorf("current = %+v, want the call t1", live.Current)
	}
}

func TestReadAgentLive_IgnoresAHalfWrittenLastLine(t *testing.T) {
	live := readLive(t, liveCall("t1", "Read", "file_path", "/p/a.go")+`{"type":"assis`, 0)
	if len(live.Steps) != 1 {
		t.Errorf("steps = %+v, want 1", live.Steps)
	}
}

func TestReadAgentLive_TailStartsMidLine(t *testing.T) {
	long := liveCall("t0", "Write", "content", strings.Repeat("x", liveTailBytes+1))
	if live := readLive(t, long+liveCall("t1", "Read", "file_path", "/p/a.go"), 0); len(live.Steps) != 1 || live.Steps[0].Name != "Read" {
		t.Errorf("steps = %+v, want only the Read", live.Steps)
	}
	if live := readLive(t, long, 0); live.Steps == nil || len(live.Steps) != 0 {
		t.Errorf("steps = %#v, want an empty list", live.Steps)
	}
}

func TestReadAgentLive_KeepsTheLastEightSteps(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 12; i++ {
		b.WriteString(liveCall(fmt.Sprint("t", i), "Bash", "command", fmt.Sprint("run ", i)))
	}
	live := readLive(t, b.String(), 0)
	if len(live.Steps) != 8 || live.Steps[7].Summary != "run 12" {
		t.Errorf("steps = %+v, want the last 8", live.Steps)
	}
}

func TestReadAgentLive_TrimsTheProjectRoot(t *testing.T) {
	live := readLive(t, liveCall("t1", "Read", "file_path", "/p/shop/a.go"), 0)
	if live.Steps[0].Summary != "shop/a.go" || live.Current.Summary != "shop/a.go" {
		t.Errorf("summary = %q, current = %+v, want shop/a.go", live.Steps[0].Summary, live.Current)
	}
}

func TestReadAgentLive_Quiet(t *testing.T) {
	running := liveCall("t1", "Bash", "command", "make")
	for _, tc := range []struct {
		name, content string
		age           time.Duration
		want          bool
	}{
		{"thinking 2 min", running + liveResult("t1"), 2 * time.Minute, false},
		{"thinking 4 min", running + liveResult("t1"), 4 * time.Minute, true},
		{"running step 4 min", running, 4 * time.Minute, false},
		{"running step 61 min", running, 61 * time.Minute, true},
	} {
		if live := readLive(t, tc.content, tc.age); live.Quiet != tc.want {
			t.Errorf("%s: quiet = %v, want %v", tc.name, live.Quiet, tc.want)
		}
	}
}

// flowAgents gets the flow's agents through its route.
func flowAgents(t *testing.T, h http.Handler, id string) []map[string]any {
	t.Helper()
	w := doFlow(h, "GET", "/api/flows/"+id+"/agents", "")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Agents []map[string]any `json:"agents"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Agents == nil {
		t.Fatalf("agents is null, want a list: %s", w.Body.String())
	}
	return resp.Agents
}

// startFlowAgent starts a flow led by s-flow with the running agent a1, whose transcript is
// content; without content the agent has no transcript file.
func startFlowAgent(t *testing.T, content string) (*Server, http.Handler, string) {
	t.Helper()
	s, h := flowTestServer(t)
	f, err := s.flows.Observe(flow.Observation{SessionID: "s-flow", Kind: "skill", Skill: "superpowers:writing-plans"})
	if err != nil || f == nil {
		t.Fatalf("observe: %v %v", f, err)
	}
	dir := t.TempDir()
	if content != "" {
		sub := filepath.Join(dir, "sess", "subagents")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "agent-a1.jsonl"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	postAgentEvents(t, s, fmt.Sprintf(`{"event":"start","session_id":"s-flow","agent_id":"a1","agent_type":"x","transcript_path":%q}`, filepath.Join(dir, "sess.jsonl")))
	return s, h, f.ID
}

func TestHandleFlowAgents_RunningAgentHasItsCurrentStep(t *testing.T) {
	_, h, id := startFlowAgent(t, liveCall("t1", "Bash", "command", "go test ./..."))
	agents := flowAgents(t, h, id)
	if len(agents) != 1 || agents[0]["id"] != "a1" {
		t.Fatalf("agents = %v", agents)
	}
	live, _ := agents[0]["live"].(map[string]any)
	current, _ := live["current"].(map[string]any)
	if current["name"] != "Bash" {
		t.Errorf("live = %v, want the running Bash call", live)
	}
}

func TestHandleFlowAgents_MissingTranscriptLeavesLiveOut(t *testing.T) {
	_, h, id := startFlowAgent(t, "")
	agents := flowAgents(t, h, id)
	if _, ok := agents[0]["live"]; ok || len(agents) != 1 {
		t.Errorf("agents = %v, want one row without live", agents)
	}
}

func TestHandleFlowAgents_DoneAgentHasNoLive(t *testing.T) {
	s, h, id := startFlowAgent(t, liveCall("t1", "Bash", "command", "make"))
	postAgentEvents(t, s, `{"event":"stop","session_id":"s-flow","agent_id":"a1","last_assistant_message":"done"}`)
	agents := flowAgents(t, h, id)
	if _, ok := agents[0]["live"]; ok || agents[0]["status"] != "done" {
		t.Errorf("agent = %v, want done without live", agents[0])
	}
}

func TestHandleFlowAgents_NoAgentsIsAnEmptyList(t *testing.T) {
	s, h := flowTestServer(t)
	f, err := s.flows.Observe(flow.Observation{SessionID: "s-flow", Kind: "skill", Skill: "superpowers:writing-plans"})
	if err != nil {
		t.Fatal(err)
	}
	if agents := flowAgents(t, h, f.ID); len(agents) != 0 {
		t.Errorf("agents = %v, want none", agents)
	}
}

func TestHandleFlowAgents_UnknownFlowIs404(t *testing.T) {
	_, h := flowTestServer(t)
	if w := doFlow(h, "GET", "/api/flows/nope/agents", ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "error") {
		t.Errorf("code = %d %s, want a JSON 404", w.Code, w.Body.String())
	}
}

func TestHandleFlowAgents_ResumedAgentRunsAgain(t *testing.T) {
	s, h, id := startFlowAgent(t, liveCall("t1", "Bash", "command", "make"))
	stop := `{"event":"stop","session_id":"s-flow","agent_id":"a1","last_assistant_message":"Verdict: FAIL"}`
	postAgentEvents(t, s, stop)
	if a := flowAgents(t, h, id)[0]; a["status"] != "done" || a["verdict"] != "FAIL" {
		t.Fatalf("agent = %v, want done with FAIL", a)
	}
	postAgentEvents(t, s, `{"event":"start","session_id":"s-flow","agent_id":"a1","agent_type":"x"}`)
	agents := flowAgents(t, h, id)
	a := agents[0]
	if len(agents) != 1 || a["status"] != "running" || a["live"] == nil {
		t.Errorf("agents = %v, want a1 running with live", agents)
	}
	if v, _ := a["verdict"].(string); v != "" || a["ended_at"] != nil {
		t.Errorf("agent = %v, want no verdict and no end while it runs", a)
	}
	postAgentEvents(t, s, stop)
	if a := flowAgents(t, h, id)[0]; a["status"] != "done" || a["verdict"] != "FAIL" {
		t.Errorf("agent = %v, want done again", a)
	}
}

func TestReadAgentLive_SeesStepsBeforeALargeLine(t *testing.T) {
	blob := `{"type":"attachment","data":"` + strings.Repeat("x", 600<<10) + `"}` + "\n"
	live := readLive(t, liveCall("t1", "Bash", "command", "make")+blob, 0)
	if live.Current == nil || live.Current.Name != "Bash" {
		t.Errorf("live = %+v, want the Bash call before the large line", live)
	}
}
