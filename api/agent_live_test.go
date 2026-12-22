package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	long := liveCall("t0", "Write", "content", strings.Repeat("x", 300<<10))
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
