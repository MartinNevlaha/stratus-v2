package hooks

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// An installed hooks.json can still name a hook this binary no longer has (the plugin
// is rewritten only on refresh). Run must answer it with an allow, never a block.
func TestRun_UnknownHookAllows(t *testing.T) {
	if os.Getenv("STRATUS_HOOKS_RUN_CHILD") == "1" {
		Run("workflow_existence_guard", map[string]Handler{
			"phase_guard":    PhaseGuard,
			"watcher":        Watcher,
			"session_start":  SessionStart,
			"agent_activity": AgentActivity,
			"inbox":          Inbox,
			"session_end":    SessionEnd,
		})
		return // Run exits the process; reaching this line means it did not
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRun_UnknownHookAllows$")
	cmd.Env = append(os.Environ(), "STRATUS_HOOKS_RUN_CHILD=1", "STRATUS_PORT=1")
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Agent",` +
		`"tool_input":{"subagent_type":"delivery-backend-engineer","prompt":"Implement task 1"}}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("hook exited with %v (stderr %q), want exit 0", err, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != `{"continue":true}` {
		t.Fatalf("stdout = %q, want {\"continue\":true}", got)
	}
}

// Claude Code reads STDERR when a PreToolUse hook exits 2. Writing the reason only to
// stdout made every block arrive as "hook error: No stderr output" -- an error with no
// text, which the agent cannot act on and answers by ending its turn. A silent guard is
// indistinguishable from a crashed one, so the reason MUST reach stderr.
//
// Stdout must stay free of {"continue": false}: Claude Code reads stdout JSON even on
// exit 2, and continue=false stops the agent outright instead of blocking the one tool
// call, so it never sees the reason or gets to adapt.
func TestWriteBlockPutsReasonOnStderrOnly(t *testing.T) {
	var stdout, stderr bytes.Buffer
	reason := "Write tools are not allowed during review phase. Use Read/Grep/Glob only."

	writeBlock(&stdout, &stderr, reason)

	if !strings.Contains(stderr.String(), reason) {
		t.Fatalf("reason missing from stderr; got %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout, got %q", stdout.String())
	}
}

// An empty reason must not emit a blank line that reads as "no explanation given".
func TestWriteBlockWithoutReasonWritesNothingToStderr(t *testing.T) {
	var stdout, stderr bytes.Buffer

	writeBlock(&stdout, &stderr, "")

	if stderr.Len() != 0 {
		t.Fatalf("expected empty stderr for an empty reason, got %q", stderr.String())
	}
}

// A nudge must be delivered as a stop-hook "block" decision. Emitting
// {"continue": false} would make Claude Code stop the agent outright, which is
// the opposite of what this hook is for.
func TestNudgeDecisionSerialisesAsStopHookBlock(t *testing.T) {
	payload := nudgePayload("do the thing")

	var got map[string]any
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("nudge payload is not valid JSON: %v", err)
	}
	if got["decision"] != "block" {
		t.Fatalf("expected decision=block, got %#v", got)
	}
	if got["reason"] != "do the thing" {
		t.Fatalf("expected reason to carry the nudge text, got %#v", got)
	}
	if _, present := got["continue"]; present {
		t.Fatalf("nudge must not emit a `continue` field — it would stop the agent: %#v", got)
	}
}
