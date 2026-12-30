package hooks

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// waitPollSeconds is how long one poll asks the server to hold, the most it allows;
	// waitHTTPTimeout leaves the answer time to arrive.
	waitPollSeconds = 600
	waitHTTPTimeout = (waitPollSeconds + 20) * time.Second
	// waitRetryPause spaces the polls while the server is down or restarting.
	waitRetryPause = 5 * time.Second
)

// WaitMessage waits for a message to an idle Claude Code session. hooks.json runs it on Stop
// with asyncRewake: it stays in the background, and its block (exit 2) wakes the session with
// the message. It waits only in an interactive session, because `claude -p` does not exit
// before such a hook does.
func WaitMessage(event HookEvent) Decision {
	client := NewCommsClient("http://localhost:"+getPort(), waitHTTPTimeout)
	return waitMessage(event, os.Getenv("CLAUDE_CODE_ENTRYPOINT"), client,
		func() { time.Sleep(waitRetryPause) }, hookLineage)
}

func waitMessage(event HookEvent, entrypoint string, client *CommsClient, pause func(), lineage func() [2]int) Decision {
	allow := Decision{Continue: true}
	// Messages belong to the main session; a subagent must not consume them.
	if entrypoint != "cli" || event.SessionID == "" || event.AgentID != "" {
		return allow
	}
	path := fmt.Sprintf("/api/peers/%s/inbox/wait?wake=1&timeout_s=%d", url.PathEscape(event.SessionID), waitPollSeconds)
	// A new process above the hook means that Claude Code is gone, possibly without a SessionEnd.
	for started := lineage(); lineage() == started; {
		var out struct {
			Messages []InboxMessage `json:"messages"`
			Stopped  bool           `json:"stopped"`
		}
		err := client.post(path, nil, &out)
		switch {
		case errors.Is(err, errNotFound):
			return allow
		case err != nil:
			pause()
		case len(out.Messages) > 0:
			return Decision{Reason: FormatInbox(out.Messages)}
		case out.Stopped:
			return allow
		}
	}
	return allow
}

// hookLineage is the parent of the hook and that one's parent. Claude Code runs a hook through
// `sh -c`, and dash stays between the two, so the end of Claude Code shows one step further up.
func hookLineage() [2]int {
	parent := os.Getppid()
	return [2]int{parent, parentOf(parent)}
}

// parentOf reads the parent of a process from /proc; 0 where that cannot be read.
func parentOf(pid int) int {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	// "pid (name) state ppid …", and the name may hold spaces and parentheses.
	fields := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
	if len(fields) < 2 {
		return 0
	}
	ppid, _ := strconv.Atoi(fields[1])
	return ppid
}
