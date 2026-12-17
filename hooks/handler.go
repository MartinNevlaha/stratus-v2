// Package hooks implements Claude Code lifecycle hook handlers.
// Hooks receive JSON on stdin and write JSON to stdout.
// Exit code 0 = allow, exit code 2 = block with message.
package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// HookEvent is the input received from Claude Code.
type HookEvent struct {
	HookEventName string         `json:"hook_event_name"`
	SessionID     string         `json:"session_id"`
	Cwd           string         `json:"cwd,omitempty"`
	ToolName      string         `json:"tool_name,omitempty"`
	ToolInput     map[string]any `json:"tool_input,omitempty"`
	AgentID       string         `json:"agent_id,omitempty"`
	AgentType     string         `json:"agent_type,omitempty"`
	// TranscriptPath points at the JSONL transcript of the agent the hook fired for.
	TranscriptPath string `json:"transcript_path,omitempty"`
	// LastAssistantMessage is the final message of a subagent. Claude Code does not send it
	// on SubagentStop; AgentTranscriptPath is what carries the report.
	LastAssistantMessage string `json:"last_assistant_message,omitempty"`
	// StopHookActive is true when the agent is already continuing because an earlier
	// Stop hook told it to (Stop events).
	StopHookActive bool `json:"stop_hook_active,omitempty"`
	// Message and NotificationType come with Notification events (permission or idle prompts).
	Message          string `json:"message,omitempty"`
	NotificationType string `json:"notification_type,omitempty"`
	// Prompt is the text the user submitted (UserPromptSubmit).
	Prompt string `json:"prompt,omitempty"`
	// PermissionMode is the session's current permission mode, sent with every event.
	PermissionMode string `json:"permission_mode,omitempty"`
	// Error is the failure kind of a StopFailure event (for example "rate_limit") or the
	// free-text error of a PostToolUseFailure event.
	Error string `json:"error,omitempty"`
	// AgentTranscriptPath is the subagent's own JSONL transcript (SubagentStop).
	AgentTranscriptPath string         `json:"agent_transcript_path,omitempty"`
	Extra               map[string]any `json:"-"`
}

// Decision is the output written back to Claude Code.
type Decision struct {
	Continue bool   `json:"continue"`
	Reason   string `json:"reason,omitempty"`
	// Nudge redirects the agent instead of stopping it: Claude Code injects Reason
	// into the agent's conversation and lets it keep working. Only meaningful for
	// stop-like events (Stop); PreToolUse guards deny with Continue=false,
	// which Block turns into exit 2 with the reason on stderr.
	Nudge bool `json:"-"`
	// Context is text added to the agent's context (SessionStart); the event goes on.
	Context string `json:"-"`
}

// Handler is a function that processes a hook event.
type Handler func(event HookEvent) Decision

// ReadEvent reads and parses the hook event from stdin.
func ReadEvent() (HookEvent, error) {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return HookEvent{}, fmt.Errorf("read stdin: %w", err)
	}
	var event HookEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return HookEvent{}, fmt.Errorf("parse event: %w", err)
	}
	return event, nil
}

// Allow writes an allow response and exits 0.
func Allow() {
	writeDecision(Decision{Continue: true})
	os.Exit(0)
}

// Block writes a block response with reason and exits 2.
func Block(reason string) {
	writeBlock(os.Stdout, os.Stderr, reason)
	os.Exit(2)
}

// writeBlock emits a denial as the reason on stderr and nothing on stdout. Claude Code
// shows stderr to the agent when a hook exits 2, so it can adapt and keep working. It
// also reads stdout JSON on exit 2, where {"continue": false} would stop the agent
// outright instead of blocking the one tool call.
func writeBlock(stdout, stderr io.Writer, reason string) {
	if reason != "" {
		fmt.Fprintln(stderr, reason)
	}
}

// Nudge writes a stop-hook "block" decision and exits 0: Claude Code feeds reason
// back into the agent's conversation as a message and the agent keeps working.
//
// This deliberately does not reuse Block. Claude Code reads `{"continue": false}`
// as preventContinuation — it would stop the agent dead, which is the opposite of
// redirecting it — and exit 2 is the plain blocking-error path.
func Nudge(reason string) {
	fmt.Println(string(nudgePayload(reason)))
	os.Exit(0)
}

func nudgePayload(reason string) []byte {
	data, _ := json.Marshal(map[string]string{"decision": "block", "reason": reason})
	return data
}

// writeContext emits additionalContext for the event, the documented way for a hook
// to add text the agent reads without blocking anything.
func writeContext(w io.Writer, eventName, context string) {
	data, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]string{"hookEventName": eventName, "additionalContext": context},
	})
	fmt.Fprintln(w, string(data))
}

func writeDecision(d Decision) {
	data, _ := json.Marshal(d)
	fmt.Println(string(data))
}

// Run is the main hook dispatch function.
// name must match the hook name passed as the first CLI arg (e.g., "phase_guard").
func Run(name string, handlers map[string]Handler) {
	event, err := ReadEvent()
	if err != nil {
		// Best-effort: never block on error
		Allow()
		return
	}

	h, ok := handlers[name]
	if !ok {
		Allow()
		return
	}

	decision := h(event)
	switch {
	case decision.Nudge:
		Nudge(decision.Reason)
	case decision.Context != "":
		writeContext(os.Stdout, event.HookEventName, decision.Context)
		os.Exit(0)
	case decision.Continue:
		Allow()
	default:
		Block(decision.Reason)
	}
}
