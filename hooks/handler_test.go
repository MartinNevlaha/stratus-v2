package hooks

import (
	"bytes"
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

// A PreToolUse decision is printed as the hookSpecificOutput object alone: no continue key.
func TestRun_WritesPreToolUseDecision(t *testing.T) {
	if os.Getenv("STRATUS_HOOKS_RUN_CHILD") == "2" {
		Run("ask", map[string]Handler{"ask": func(HookEvent) Decision {
			return Decision{Continue: true, PreToolUse: &PreToolUseOutput{
				PermissionDecision: "allow",
				UpdatedInput: map[string]any{
					"questions": []any{map[string]any{"question": "Q?"}},
					"answers":   map[string]any{"Q?": "A"},
				},
			}}
		}})
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRun_WritesPreToolUseDecision$")
	cmd.Env = append(os.Environ(), "STRATUS_HOOKS_RUN_CHILD=2")
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"AskUserQuestion"}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("hook exited with %v (stderr %q), want exit 0", err, stderr.String())
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow",` +
		`"updatedInput":{"answers":{"Q?":"A"},"questions":[{"question":"Q?"}]}}}`
	if got := strings.TrimSpace(stdout.String()); got != want {
		t.Fatalf("stdout = %s, want %s", got, want)
	}
}
