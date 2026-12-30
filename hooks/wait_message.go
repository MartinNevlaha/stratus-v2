package hooks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// waitPollSeconds is how long one poll asks the server to hold, the most it allows;
	// waitHTTPTimeout leaves the answer time to arrive.
	waitPollSeconds = 600
	waitHTTPTimeout = (waitPollSeconds + 20) * time.Second
	// waitRetryPause spaces the polls while the server is down or restarting.
	waitRetryPause = 5 * time.Second
	// waitWatchEvery is how often the processes above the hook are compared.
	waitWatchEvery = 2 * time.Second
	// waitGiveUpAfter is how long the requests may fail one after another before the wait
	// ends; a restart of the server takes seconds.
	waitGiveUpAfter = 2 * time.Minute
	// waitLimit ends the whole wait, also of an orphan whose processes cannot be read; it is
	// the hook's timeout in hooks.json, which only a living Claude Code enforces.
	waitLimit = 24 * time.Hour
)

// WaitMessage waits for a message to an idle Claude Code session. hooks.json runs it on Stop
// with asyncRewake: it stays in the background, and its block (exit 2) wakes the session with
// the message. It waits only in an interactive session, because `claude -p` does not exit
// before such a hook does. It gives up when the server stays down: only the server ends an older
// wait, so without one every Stop would leave another process behind. For the same reason it does
// not wait on a server from before the waking wait.
func WaitMessage(event HookEvent) Decision {
	client := NewCommsClient("http://localhost:"+getPort(), waitHTTPTimeout)
	return waitMessage(event, client, waitEnv{
		entrypoint: os.Getenv("CLAUDE_CODE_ENTRYPOINT"),
		pause:      func() { time.Sleep(waitRetryPause) },
		now:        time.Now,
		lineage:    hookLineage,
		watchEvery: waitWatchEvery,
		limit:      waitLimit,
	})
}

// waitEnv is what the wait takes from its surroundings, so that a test can set it.
type waitEnv struct {
	entrypoint string
	pause      func() // between a failed request and the next one
	now        func() time.Time
	lineage    func() [2]int
	watchEvery time.Duration
	limit      time.Duration
}

func waitMessage(event HookEvent, client *CommsClient, env waitEnv) Decision {
	allow := Decision{Continue: true}
	// Messages belong to the main session; a subagent must not consume them.
	if env.entrypoint != "cli" || event.SessionID == "" || event.AgentID != "" {
		return allow
	}
	path := fmt.Sprintf("/api/peers/%s/inbox/wait?wake=1&timeout_s=%d", url.PathEscape(event.SessionID), waitPollSeconds)
	// A new process above the hook means that Claude Code is gone, possibly without a SessionEnd.
	// The watcher sees that during a held poll and cancels it, so the server notices the
	// disconnect and a later message stays in the inbox.
	started := env.lineage()
	ctx, cancel := context.WithTimeout(context.Background(), env.limit)
	var watcher sync.WaitGroup
	defer watcher.Wait()
	defer cancel()
	watcher.Add(1)
	go func() {
		defer watcher.Done()
		tick := time.NewTicker(env.watchEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if env.lineage() != started {
					cancel()
					return
				}
			}
		}
	}()
	var failingSince time.Time // zero while the server answers
	// Whether the server is known to know waking waits. An older one ignores wake=1: it ends no
	// older wait and counts no delivery, so two sessions could wake each other without end.
	wakes := false
	for ctx.Err() == nil && env.lineage() == started {
		var out struct {
			Messages []InboxMessage `json:"messages"`
			Stopped  bool           `json:"stopped"`
			TimedOut bool           `json:"timed_out"`
		}
		asked := env.now()
		var err error
		if wakes {
			err = client.postContext(ctx, path, nil, &out)
		} else {
			var peers struct {
				AutoPaused *bool `json:"auto_paused"` // nil from an older server
			}
			if err = client.do(ctx, http.MethodGet, "/api/peers?active=1", nil, &peers); err == nil {
				if peers.AutoPaused == nil {
					return allow
				}
				wakes, failingSince = true, time.Time{}
				continue
			}
		}
		var netErr net.Error
		switch {
		case errors.Is(err, errNotFound), err != nil && ctx.Err() != nil:
			return allow
		case errors.As(err, &netErr) && netErr.Timeout():
			// A server answers a poll after waitPollSeconds, before the client's limit. One
			// that lets the limit pass does not respond, and ends no older wait either.
			return allow
		case err == nil && len(out.Messages) > 0:
			return Decision{Reason: FormatInbox(out.Messages)}
		case err == nil && out.Stopped:
			return allow
		case err == nil && out.TimedOut:
			failingSince = time.Time{}
		default:
			// No answer, or one that says nothing and would be asked for again at once. A
			// connection that broke after it had been held reached a server, so the time
			// starts again with it.
			if now := env.now(); failingSince.IsZero() || now.Sub(asked) > waitRetryPause {
				failingSince = now
			} else if now.Sub(failingSince) >= waitGiveUpAfter {
				return allow
			}
			env.pause()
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
