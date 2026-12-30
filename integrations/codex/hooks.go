package codex

import (
	"encoding/json"
	"fmt"
	"io"
)

// Run handles one Codex hook. Only messages between sessions remain: "context" tells a
// session its comms identity, "inbox" and "activity" deliver waiting messages and end
// the peer. Any other kind, such as the "guard" that older installs still register on
// PreToolUse, reads its input, exits 0 and prints nothing.
func Run(kind string, input io.Reader, stdout, stderr io.Writer) int {
	switch kind {
	case "context", "inbox", "activity":
	default:
		// Read the payload: Codex writes it to our stdin and a write into a pipe
		// nobody drains can fail once the payload outgrows the pipe buffer.
		io.Copy(io.Discard, io.LimitReader(input, 2<<20))
		return 0
	}
	emit := func(v any) { json.NewEncoder(stdout).Encode(v) }
	h, e := Decode(input)
	if e != nil {
		fmt.Fprintln(stderr, "Stratus Codex: invalid hook payload:", e)
		emit(map[string]any{})
		return 0
	}
	cfg, e := ResolveProject(h.Cwd)
	if e != nil {
		fmt.Fprintln(stderr, "Stratus Codex:", e)
		emit(map[string]any{})
		return 0
	}
	base := fmt.Sprintf("http://localhost:%d", cfg.Port)
	switch kind {
	case "context":
		if h.SessionID == "" {
			fmt.Fprintln(stderr, "Stratus Codex: session identity unavailable")
			emit(map[string]any{})
			return 0
		}
		notice := commsSessionNotice(newComms(base), h.SessionID, cfg.ProjectRoot)
		if notice == "" {
			// Keep the session id: the message tools need it once the API is back.
			notice = fmt.Sprintf("Stratus comms: the Stratus API did not answer at session start. Pass session_id %q to the message_* and peer_* tools once it is back.", h.SessionID)
		}
		emit(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": notice}})
	case "inbox":
		// Subagents share the parent's session id but must not consume the parent's inbox.
		if h.SessionID == "" || h.AgentID != "" {
			emit(map[string]any{})
			return 0
		}
		c := newComms(base)
		commsPrompt(c, h.SessionID, cfg.ProjectRoot)
		if msgs := commsInbox(c, h.SessionID); msgs != "" {
			emit(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": msgs}})
		} else {
			emit(map[string]any{})
		}
	case "activity":
		// The main agent only, for the same reason as "inbox".
		if h.SessionID == "" || h.AgentID != "" {
			emit(map[string]any{})
			return 0
		}
		switch h.Name {
		case "SessionEnd":
			commsEnd(newComms(base), h.SessionID)
		case "PostToolUse":
			if msgs := commsInbox(newComms(base), h.SessionID); msgs != "" {
				emit(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PostToolUse", "additionalContext": msgs}})
				return 0
			}
		}
		emit(map[string]any{})
	}
	return 0
}
