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
	ToolUseID     string         `json:"tool_use_id,omitempty"`
	ToolInput     map[string]any `json:"tool_input,omitempty"`
	AgentID       string         `json:"agent_id,omitempty"`
	AgentType     string         `json:"agent_type,omitempty"`
	// TranscriptPath points at the JSONL transcript of the agent the hook fired for.
	TranscriptPath string `json:"transcript_path,omitempty"`
	// LastAssistantMessage is the final message of a subagent. Claude Code does not send it
	// on SubagentStop; AgentTranscriptPath is what carries the report.
	LastAssistantMessage string `json:"last_assistant_message,omitempty"`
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
	AgentTranscriptPath string `json:"agent_transcript_path,omitempty"`
	// Model is the model id of the session (SessionStart; absent when Claude Code does not say).
	Model string `json:"model,omitempty"`
	// FromModel and ToModel are the models of a PostModelSwitch.
	FromModel string `json:"from_model,omitempty"`
	ToModel   string `json:"to_model,omitempty"`
	// Source is why a SessionStart (startup, resume, clear, compact, fork) or a
	// PostModelSwitch (command, picker, sdk, auto, resume) happened.
	Source string `json:"source,omitempty"`
	// ToolResponse is the result of the tool call (PostToolUse); its shape depends on the tool.
	ToolResponse json.RawMessage `json:"tool_response,omitempty"`
	// Effort is the effort level the hook runs at: the session's, or in an agent's context the
	// agent's (PreToolUse, PostToolUse, Stop, SubagentStop and other tool-use events).
	Effort EffortLevel    `json:"effort"`
	Extra  map[string]any `json:"-"`
}

// EffortLevel is the effort object of a hook event; Level is low, medium, high, xhigh or max.
type EffortLevel struct {
	Level string `json:"level"`
}

// Decision is the output written back to Claude Code.
type Decision struct {
	Continue bool   `json:"continue"`
	Reason   string `json:"reason,omitempty"`
	// Context is text added to the agent's context (SessionStart); the event goes on.
	Context string `json:"-"`
	// PreToolUse, when set, answers a PreToolUse event with a permission decision (and
	// optionally rewritten tool input) instead of the plain allow/block output.
	PreToolUse *PreToolUseOutput `json:"-"`
}

// PreToolUseOutput is the hookSpecificOutput of a PreToolUse hook: permissionDecision
// "allow" runs the tool with updatedInput in place of the model's input.
type PreToolUseOutput struct {
	PermissionDecision       string         `json:"permissionDecision"`
	PermissionDecisionReason string         `json:"permissionDecisionReason,omitempty"`
	UpdatedInput             map[string]any `json:"updatedInput,omitempty"`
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

// writeContext emits additionalContext for the event, the documented way for a hook
// to add text the agent reads without blocking anything.
func writeContext(w io.Writer, eventName, context string) {
	data, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]string{"hookEventName": eventName, "additionalContext": context},
	})
	fmt.Fprintln(w, string(data))
}

// writePreToolUse emits a PreToolUse permission decision as the hookSpecificOutput object alone.
func writePreToolUse(w io.Writer, out PreToolUseOutput) {
	data, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": struct {
			HookEventName string `json:"hookEventName"`
			PreToolUseOutput
		}{"PreToolUse", out},
	})
	fmt.Fprintln(w, string(data))
}

func writeDecision(d Decision) {
	data, _ := json.Marshal(d)
	fmt.Println(string(data))
}

// strictHooks enforce a rule. When their input cannot be read they block the call: letting it
// through unchecked would make the rule optional. Every other hook only observes, so it fails open.
var strictHooks = map[string]bool{"phase_guard": true, "agent_guard": true}

// Run is the main hook dispatch function.
// name must match the hook name passed as the first CLI arg (e.g., "phase_guard").
// A panic of a handler ends like any other failure: a rule hook blocks, every other hook allows
// (an uncaught panic would exit 2 with a Go trace, which blocks even a Stop).
func Run(name string, handlers map[string]Handler) {
	defer func() {
		if r := recover(); r != nil {
			if strictHooks[name] {
				Block(fmt.Sprintf("Stratus: hook %s zlyhal (%v), akcia sa preto zablokovala.", name, r))
				return
			}
			Allow()
		}
	}()
	event, err := ReadEvent()
	if err != nil {
		if strictHooks[name] {
			Block(fmt.Sprintf("Stratus: vstup hooku %s sa nedá prečítať, akcia sa preto zablokovala.", name))
			return
		}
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
	case decision.PreToolUse != nil:
		writePreToolUse(os.Stdout, *decision.PreToolUse)
		os.Exit(0)
	case decision.Context != "":
		writeContext(os.Stdout, event.HookEventName, decision.Context)
		os.Exit(0)
	case decision.Continue:
		Allow()
	default:
		Block(decision.Reason)
	}
}
