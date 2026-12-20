package hooks

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

// The composites below run the handlers of one Claude Code event inside a single process, so
// the event costs one `stratus hook <name>` start instead of two or three. Claude Code ran the
// separate entries in parallel, so PostTool, Prompt and SessionEnd run their handlers
// concurrently and combine the decisions in the order the handlers are listed. Stop is the
// exception: it reports the stop first and only then checks, so a block of the check does not
// lose the report.

// combine merges the decisions of handlers: the first blocking decision (in argument order)
// wins with its reason; otherwise the non-empty contexts are joined with a blank line, in order.
// It is for the observing events; a PreToolUse permission decision is not merged here.
func combine(ds ...Decision) Decision {
	var contexts []string
	for _, d := range ds {
		if !d.Continue {
			return Decision{Reason: d.Reason}
		}
		if d.Context != "" {
			contexts = append(contexts, d.Context)
		}
	}
	return Decision{Continue: true, Context: strings.Join(contexts, "\n\n")}
}

// parallel runs the handlers on the event at the same time and returns their decisions in the
// order of the handlers. A handler that panics yields an allow and a one-line note on stderr,
// so one failing handler does not take the others (or the hook) down.
func parallel(event HookEvent, handlers ...Handler) []Decision {
	out := make([]Decision, len(handlers))
	var wg sync.WaitGroup
	for i, h := range handlers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "stratus hook: handler %d panicked: %v\n", i, r)
					out[i] = Decision{Continue: true}
				}
			}()
			out[i] = h(event)
		}()
	}
	wg.Wait()
	return out
}

// PostTool is the PostToolUse hook: the watcher queues a file a write tool changed while the
// session's state is reported and the inbox is delivered.
func PostTool(event HookEvent) Decision {
	handlers := []Handler{AgentActivity, Inbox}
	switch event.ToolName {
	case "Write", "Edit", "NotebookEdit":
		handlers = append([]Handler{Watcher}, handlers...)
	}
	return combine(parallel(event, handlers...)...)
}

// Prompt is the UserPromptSubmit hook: the inbox, the report of the session's state and the
// voice check run together; the context is the inbox text first, then the brief-answer
// instruction for a spoken prompt.
func Prompt(event HookEvent) Decision {
	return combine(parallel(event, Inbox, AgentActivity, VoicePrompt)...)
}

// Stop is the Stop hook: the stop is reported before the check, so a block of the check does
// not lose it.
func Stop(event HookEvent) Decision {
	return combine(AgentActivity(event), StopCheck(event))
}
