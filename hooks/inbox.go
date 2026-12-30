package hooks

// Inbox delivers messages from other agent sessions (Claude Code, Codex, OpenCode) into
// this Claude Code session. It runs on UserPromptSubmit and PostToolUse, so a message
// reaches the model on its next prompt or tool call. Fail-open: any error adds nothing.
func Inbox(event HookEvent) Decision {
	// Messages belong to the main session; a subagent must not consume them.
	if event.SessionID == "" || event.AgentID != "" {
		return Decision{Continue: true}
	}
	msgs, err := defaultCommsClient().ClaimInbox(event.SessionID)
	if err != nil {
		return Decision{Continue: true}
	}
	return Decision{Continue: true, Context: FormatInbox(msgs)}
}

// SessionEnd reports the end to the server (AgentActivity) and marks the session's peer as
// ended so others stop addressing it, both at once. Best-effort.
func SessionEnd(event HookEvent) Decision {
	return combine(parallel(event, AgentActivity, endPeer)...)
}

func endPeer(event HookEvent) Decision {
	if event.SessionID != "" {
		_ = defaultCommsClient().EndPeer(event.SessionID)
	}
	return Decision{Continue: true}
}
