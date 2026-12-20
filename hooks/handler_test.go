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

// A rule hook that cannot read its input must block: allowing would let the call through
// unchecked. Other hooks only observe, so they keep allowing.
func TestRun_StrictHookBlocksUnreadableInput(t *testing.T) {
	if name := os.Getenv("STRATUS_HOOKS_RUN_NAME"); name != "" {
		Run(name, map[string]Handler{"phase_guard": PhaseGuard, "watcher": Watcher})
		return
	}

	run := func(name string) (code int, stdout, stderr string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRun_StrictHookBlocksUnreadableInput$")
		cmd.Env = append(os.Environ(), "STRATUS_HOOKS_RUN_NAME="+name, "STRATUS_PORT=1")
		cmd.Stdin = strings.NewReader("{ not json")
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else if err != nil {
			t.Fatalf("run %s: %v", name, err)
		}
		return code, strings.TrimSpace(out.String()), strings.TrimSpace(errb.String())
	}

	for _, name := range []string{"phase_guard", "agent_guard"} {
		code, _, stderr := run(name)
		want := "Stratus: vstup hooku " + name + " sa nedá prečítať, akcia sa preto zablokovala."
		if code != 2 || stderr != want {
			t.Errorf("%s: exit %d, stderr %q; want exit 2, stderr %q", name, code, stderr, want)
		}
	}
	// release_guard is gone; a session started before the update still calls it and must go on.
	for _, name := range []string{"watcher", "inbox", "release_guard"} {
		code, stdout, stderr := run(name)
		if code != 0 || stdout != `{"continue":true}` {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 0 and {\"continue\":true}", name, code, stdout, stderr)
		}
	}
}

func TestWritePreToolUse_PermissionDecisionReason(t *testing.T) {
	var buf bytes.Buffer
	writePreToolUse(&buf, PreToolUseOutput{PermissionDecision: "deny", PermissionDecisionReason: "nie"})
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"nie"}}`
	if got := strings.TrimSpace(buf.String()); got != want {
		t.Errorf("with reason: %s, want %s", got, want)
	}
	buf.Reset()
	writePreToolUse(&buf, PreToolUseOutput{PermissionDecision: "allow"})
	if got := buf.String(); strings.Contains(got, "permissionDecisionReason") {
		t.Errorf("empty reason must be omitted: %s", got)
	}
}

// A panic in a handler must not end the hook as a Go trace with exit 2 (which blocks a Stop):
// a rule hook blocks with a reason, every other hook allows.
func TestRun_PanickingHandler(t *testing.T) {
	if name := os.Getenv("STRATUS_HOOKS_RUN_PANIC"); name != "" {
		boom := func(HookEvent) Decision { panic("boom") }
		Run(name, map[string]Handler{"phase_guard": boom, "stop_check": boom})
		return
	}
	run := func(name string) (code int, stdout, stderr string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRun_PanickingHandler$")
		cmd.Env = append(os.Environ(), "STRATUS_HOOKS_RUN_PANIC="+name)
		cmd.Stdin = strings.NewReader(`{"hook_event_name":"Stop","session_id":"s1"}`)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else if err != nil {
			t.Fatalf("run %s: %v", name, err)
		}
		return code, strings.TrimSpace(out.String()), strings.TrimSpace(errb.String())
	}

	code, stdout, stderr := run("stop_check")
	if code != 0 || stdout != `{"continue":true}` {
		t.Errorf("stop_check: exit %d, stdout %q, stderr %q; want an allow", code, stdout, stderr)
	}
	code, _, stderr = run("phase_guard")
	if code != 2 || !strings.Contains(stderr, "phase_guard") || strings.Contains(stderr, "goroutine") {
		t.Errorf("phase_guard: exit %d, stderr %q; want a block that names the hook and has no trace", code, stderr)
	}
}
