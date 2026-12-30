package hooks

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// waitServer answers the waking wait with the replies in order, the last one again and again,
// and records the requests it got.
type waitServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
}

func newWaitServer(t *testing.T, replies ...func(http.ResponseWriter)) *waitServer {
	t.Helper()
	s := &waitServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		n := len(s.requests)
		s.requests = append(s.requests, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		s.mu.Unlock()
		replies[min(n, len(replies)-1)](w)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *waitServer) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

func jsonReply(body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { _, _ = io.WriteString(w, body) }
}

var (
	replyTimedOut = jsonReply(`{"messages":[],"timed_out":true,"stopped":false,"text":""}`)
	replyStopped  = jsonReply(`{"messages":[],"timed_out":false,"stopped":true,"text":""}`)
	replyMessage  = jsonReply(`{"messages":[{"id":1,"from_key":"k","from_handle":"shop","from_runtime":"opencode","kind":"question","body":"ready?\nyes"}],"timed_out":false,"stopped":false,"text":"x"}`)

	wakeText = FormatInbox([]InboxMessage{{ID: 1, FromKey: "k", FromHandle: "shop", FromRuntime: "opencode",
		Kind: "question", Body: "ready?\nyes"}})
)

var stopEvent = HookEvent{HookEventName: "Stop", SessionID: "s1"}

// runWait runs the wait of an interactive session, counting the pauses instead of sleeping; a
// nil lineage keeps the same processes above the hook. The watcher compares them every
// millisecond, so that it runs beside the polls of every test. It fails the test when the wait
// does not end.
func runWait(t *testing.T, client *CommsClient, event HookEvent, entrypoint string, lineage func() [2]int) (Decision, int) {
	t.Helper()
	return runWaitEvery(t, time.Millisecond, client, event, entrypoint, lineage)
}

func runWaitEvery(t *testing.T, every time.Duration, client *CommsClient, event HookEvent, entrypoint string, lineage func() [2]int) (Decision, int) {
	t.Helper()
	if lineage == nil {
		lineage = func() [2]int { return [2]int{100, 50} }
	}
	pauses := 0
	done := make(chan Decision, 1)
	go func() {
		done <- waitMessage(event, entrypoint, client, func() { pauses++ }, lineage, every)
	}()
	select {
	case d := <-done:
		return d, pauses
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end")
		return Decision{}, 0
	}
}

func TestWaitMessage_HeadlessReturnsAtOnce(t *testing.T) {
	for _, entrypoint := range []string{"sdk-cli", ""} {
		s := newWaitServer(t, replyMessage)
		d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, entrypoint, nil)
		if !d.Continue || len(s.got()) != 0 {
			t.Errorf("entrypoint %q: decision %+v, requests %v, want allow and no request", entrypoint, d, s.got())
		}
	}
}

func TestWaitMessage_SubagentReturnsAtOnce(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	event := stopEvent
	event.AgentID = "a1"
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), event, "cli", nil)
	if !d.Continue || len(s.got()) != 0 {
		t.Errorf("decision %+v, requests %v, want allow and no request", d, s.got())
	}
}

func TestWaitMessage_NoSessionReturnsAtOnce(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), HookEvent{HookEventName: "Stop"}, "cli", nil)
	if !d.Continue || len(s.got()) != 0 {
		t.Errorf("decision %+v, requests %v, want allow and no request", d, s.got())
	}
}

func TestWaitMessage_MessageWakes(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, "cli", nil)
	if d.Continue || d.Reason != wakeText {
		t.Errorf("decision %+v, want a block with %q", d, wakeText)
	}
	want := []string{"POST /api/peers/s1/inbox/wait?wake=1&timeout_s=600"}
	if got := s.got(); len(got) != 1 || got[0] != want[0] {
		t.Errorf("requests %v, want %v", got, want)
	}
}

func TestWaitMessage_PollsAgainAfterTimeout(t *testing.T) {
	s := newWaitServer(t, replyTimedOut, replyMessage)
	d, pauses := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, "cli", nil)
	if d.Continue || d.Reason != wakeText {
		t.Errorf("decision %+v, want the message after the second poll", d)
	}
	if len(s.got()) != 2 || pauses != 0 {
		t.Errorf("%d requests and %d pauses, want 2 and 0", len(s.got()), pauses)
	}
}

func TestWaitMessage_StoppedEnds(t *testing.T) {
	s := newWaitServer(t, replyStopped, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, "cli", nil)
	if !d.Continue || len(s.got()) != 1 {
		t.Errorf("decision %+v after %d requests, want allow after 1", d, len(s.got()))
	}
}

// refuseFirst fails the first n requests as a server that is not listening does.
type refuseFirst struct{ n int }

func (r *refuseFirst) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.n > 0 {
		r.n--
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	return http.DefaultTransport.RoundTrip(req)
}

func TestWaitMessage_RetriesUntilServerIsBack(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	client := NewCommsClient(s.URL, time.Second)
	client.HTTP.Transport = &refuseFirst{n: 2}
	d, pauses := runWait(t, client, stopEvent, "cli", nil)
	if d.Continue || d.Reason != wakeText {
		t.Errorf("decision %+v, want the message once the server answers", d)
	}
	if pauses != 2 {
		t.Errorf("%d pauses, want one after each failed request", pauses)
	}
}

func TestWaitMessage_ServerErrorPausesAndRetries(t *testing.T) {
	s := newWaitServer(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, replyMessage)
	d, pauses := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, "cli", nil)
	if d.Continue || pauses != 1 {
		t.Errorf("decision %+v after %d pauses, want the message after 1", d, pauses)
	}
}

func TestWaitMessage_UnknownPeerEnds(t *testing.T) {
	s := newWaitServer(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, "cli", nil)
	if !d.Continue || len(s.got()) != 1 {
		t.Errorf("decision %+v after %d requests, want allow after 1", d, len(s.got()))
	}
}

// Claude Code is the hook's parent, or its grandparent when the shell that runs the hook stays
// between them; either one getting a new parent means that it is gone.
var goneLineages = map[string][2]int{"parent is new": {1, 50}, "shell has a new parent": {100, 1}}

// lineageUntil keeps the same processes above the hook until gone is set.
func lineageUntil(gone *atomic.Bool, after [2]int) func() [2]int {
	return func() [2]int {
		if gone.Load() {
			return after
		}
		return [2]int{100, 50}
	}
}

func TestWaitMessage_ParentGoneEnds(t *testing.T) {
	for name, after := range goneLineages {
		t.Run(name, func(t *testing.T) {
			var gone atomic.Bool
			// Claude Code goes while the first poll is answered.
			s := newWaitServer(t, func(w http.ResponseWriter) {
				gone.Store(true)
				replyTimedOut(w)
			})
			// The watcher never ticks: the check before each poll has to see it.
			d, _ := runWaitEvery(t, time.Hour, NewCommsClient(s.URL, time.Second), stopEvent, "cli", lineageUntil(&gone, after))
			if !d.Continue || len(s.got()) != 1 {
				t.Errorf("decision %+v after %d requests, want allow after 1", d, len(s.got()))
			}
		})
	}
}

// A poll that is held when Claude Code goes is cancelled, so the server notices and keeps a
// later message in the inbox.
func TestWaitMessage_ParentGoneDuringPollCancels(t *testing.T) {
	for name, after := range goneLineages {
		t.Run(name, func(t *testing.T) {
			var gone atomic.Bool
			ended := make(chan bool, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The server notices a client that left only once the body is read.
				_, _ = io.Copy(io.Discard, r.Body)
				gone.Store(true)
				select {
				case <-r.Context().Done():
					ended <- true
				case <-time.After(3 * time.Second):
					ended <- false
					replyStopped(w)
				}
			}))
			t.Cleanup(server.Close)
			d, pauses := runWait(t, NewCommsClient(server.URL, 10*time.Second), stopEvent, "cli", lineageUntil(&gone, after))
			if !d.Continue || pauses != 0 {
				t.Errorf("decision %+v after %d pauses, want allow and no pause", d, pauses)
			}
			select {
			case cancelled := <-ended:
				if !cancelled {
					t.Error("the request was held to its end, want it cancelled")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the server saw no request end")
			}
		})
	}
}

// The watcher leaves a held poll alone while the processes above the hook stay.
func TestWaitMessage_WatcherKeepsHeldPoll(t *testing.T) {
	var compared atomic.Int32
	enough := make(chan struct{})
	lineage := func() [2]int {
		if compared.Add(1) == 10 {
			close(enough)
		}
		return [2]int{100, 50}
	}
	s := newWaitServer(t, func(w http.ResponseWriter) {
		select {
		case <-enough:
			replyMessage(w)
		case <-time.After(3 * time.Second):
			w.WriteHeader(http.StatusNotFound)
		}
	})
	d, pauses := runWait(t, NewCommsClient(s.URL, 10*time.Second), stopEvent, "cli", lineage)
	if d.Continue || d.Reason != wakeText || pauses != 0 || len(s.got()) != 1 {
		t.Errorf("decision %+v after %d pauses and %d requests, want the message of the one held poll", d, pauses, len(s.got()))
	}
}

func TestParentOf(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	if got := parentOf(os.Getpid()); got != os.Getppid() {
		t.Errorf("parentOf(own pid) = %d, want %d", got, os.Getppid())
	}
	if got := parentOf(-1); got != 0 {
		t.Errorf("parentOf(-1) = %d, want 0 for an unknown process", got)
	}
}

// The registered hook takes the entrypoint from Claude Code's environment and the port from
// the project's.
func TestWaitMessage_ReadsEnvironment(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STRATUS_PORT", u.Port())

	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-cli")
	if d := WaitMessage(stopEvent); !d.Continue || len(s.got()) != 0 {
		t.Fatalf("headless: decision %+v, requests %v, want allow and no request", d, s.got())
	}

	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	if d := WaitMessage(stopEvent); d.Continue || d.Reason != wakeText {
		t.Errorf("interactive: decision %+v, want the message", d)
	}
}
