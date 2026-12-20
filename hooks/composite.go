package hooks

import "strings"

// The composites below run the handlers of one Claude Code event inside a single process, so
// the event costs one `stratus hook <name>` start instead of two or three. Each keeps the order
// of the entries it replaces: the side effects (reports to the server) are the same, and a
// handler that blocks does not stop the ones before it from having run.

// combine merges the decisions of handlers run in order: the first blocking decision wins with
// its reason; otherwise the non-empty contexts are joined with a blank line, in order.
func combine(ds ...Decision) Decision {
	var contexts []string
	for _, d := range ds {
		if !d.Continue && d.PreToolUse == nil {
			return Decision{Reason: d.Reason}
		}
		if d.Context != "" {
			contexts = append(contexts, d.Context)
		}
	}
	return Decision{Continue: true, Context: strings.Join(contexts, "\n\n")}
}

// PostTool is the PostToolUse hook: the watcher queues a file a write tool changed, then the
// session's state is reported and the inbox is delivered.
func PostTool(event HookEvent) Decision {
	var ds []Decision
	switch event.ToolName {
	case "Write", "Edit", "NotebookEdit":
		ds = append(ds, Watcher(event))
	}
	return combine(append(ds, AgentActivity(event), Inbox(event))...)
}

// Prompt is the UserPromptSubmit hook: inbox text first, then the session's state is reported,
// then the brief-answer instruction for a spoken prompt.
func Prompt(event HookEvent) Decision {
	return combine(Inbox(event), AgentActivity(event), VoicePrompt(event))
}

// Stop is the Stop hook: the stop is reported before the check, so a block of the check does
// not lose it.
func Stop(event HookEvent) Decision {
	return combine(AgentActivity(event), StopCheck(event))
}
