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

// newServerPeers is the peer list of a server that ends older waits and limits waking;
// answering it is how such a server is told from an older one.
const newServerPeers = `{"peers":[],"auto_paused":false}`

// answerCheck answers the question about the server, so that a handler sees the polls only.
func answerCheck(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || r.URL.Path != "/api/peers" {
		return false
	}
	_, _ = io.WriteString(w, newServerPeers)
	return true
}

// waitServer answers the waking wait with the replies in order, the last one again and again,
// and records the polls it got and, apart from them, the checks of the server.
type waitServer struct {
	*httptest.Server
	mu       sync.Mutex
	peers    string // answer to the check
	checks   []string
	requests []string
}

func newWaitServer(t *testing.T, replies ...func(http.ResponseWriter)) *waitServer {
	t.Helper()
	s := &waitServer{peers: newServerPeers}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		if r.Method == http.MethodGet {
			s.checks = append(s.checks, r.Method+" "+r.URL.Path)
			peers := s.peers
			s.mu.Unlock()
			_, _ = io.WriteString(w, peers)
			return
		}
		n := len(s.requests)
		s.requests = append(s.requests, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		s.mu.Unlock()
		replies[min(n, len(replies)-1)](w)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *waitServer) checked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checks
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

// fakeClock is the time the wait sees: a pause moves it instead of sleeping.
type fakeClock struct{ passed time.Duration }

func (c *fakeClock) now() time.Time       { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(c.passed) }
func (c *fakeClock) pass(d time.Duration) { c.passed += d }

// interactive is the environment of an interactive session whose processes above the hook stay.
// The watcher compares them every millisecond, so that it runs beside the polls of every test.
func interactive(clock *fakeClock) waitEnv {
	return waitEnv{
		entrypoint: "cli",
		pause:      func() { clock.pass(waitRetryPause) },
		now:        clock.now,
		lineage:    func() [2]int { return [2]int{100, 50} },
		watchEvery: time.Millisecond,
		limit:      time.Hour,
	}
}

// runWait runs the wait and counts its pauses. It fails the test when the wait does not end.
func runWait(t *testing.T, client *CommsClient, event HookEvent, env waitEnv) (Decision, int) {
	t.Helper()
	pauses, pause := 0, env.pause
	env.pause = func() {
		pauses++
		pause()
	}
	done := make(chan Decision, 1)
	go func() { done <- waitMessage(event, client, env) }()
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
		env := interactive(&fakeClock{})
		env.entrypoint = entrypoint
		d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, env)
		if !d.Continue || len(s.got()) != 0 {
			t.Errorf("entrypoint %q: decision %+v, requests %v, want allow and no request", entrypoint, d, s.got())
		}
	}
}

func TestWaitMessage_SubagentReturnsAtOnce(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	event := stopEvent
	event.AgentID = "a1"
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), event, interactive(&fakeClock{}))
	if !d.Continue || len(s.got()) != 0 {
		t.Errorf("decision %+v, requests %v, want allow and no request", d, s.got())
	}
}

func TestWaitMessage_NoSessionReturnsAtOnce(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), HookEvent{HookEventName: "Stop"}, interactive(&fakeClock{}))
	if !d.Continue || len(s.got()) != 0 {
		t.Errorf("decision %+v, requests %v, want allow and no request", d, s.got())
	}
}

func TestWaitMessage_MessageWakes(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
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
	d, pauses := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
	if d.Continue || d.Reason != wakeText {
		t.Errorf("decision %+v, want the message after the second poll", d)
	}
	if len(s.got()) != 2 || pauses != 0 {
		t.Errorf("%d requests and %d pauses, want 2 and 0", len(s.got()), pauses)
	}
}

func TestWaitMessage_StoppedEnds(t *testing.T) {
	s := newWaitServer(t, replyStopped, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
	if !d.Continue || len(s.got()) != 1 {
		t.Errorf("decision %+v after %d requests, want allow after 1", d, len(s.got()))
	}
}

// flaky fails the requests that down picks, counted from 1, as a server that is not listening
// does; down may move the clock to say how long such a request was held.
type flaky struct {
	n    int
	down func(n int) bool
}

func (f *flaky) RoundTrip(req *http.Request) (*http.Response, error) {
	f.n++
	if f.down(f.n) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	return http.DefaultTransport.RoundTrip(req)
}

func flakyClient(base string, down func(n int) bool) *CommsClient {
	client := NewCommsClient(base, time.Second)
	client.HTTP.Transport = &flaky{down: down}
	return client
}

func TestWaitMessage_RetriesUntilServerIsBack(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	client := flakyClient(s.URL, func(n int) bool { return n <= 2 })
	d, pauses := runWait(t, client, stopEvent, interactive(&fakeClock{}))
	if d.Continue || d.Reason != wakeText {
		t.Errorf("decision %+v, want the message once the server answers", d)
	}
	if pauses != 2 {
		t.Errorf("%d pauses, want one after each failed request", pauses)
	}
}

func TestWaitMessage_ServerErrorPausesAndRetries(t *testing.T) {
	s := newWaitServer(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, replyMessage)
	d, pauses := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
	if d.Continue || pauses != 1 {
		t.Errorf("decision %+v after %d pauses, want the message after 1", d, pauses)
	}
}

func TestWaitMessage_UnknownPeerEnds(t *testing.T) {
	s := newWaitServer(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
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
			env := interactive(&fakeClock{})
			env.watchEvery, env.lineage = time.Hour, lineageUntil(&gone, after)
			d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, env)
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
				if answerCheck(w, r) {
					return
				}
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
			env := interactive(&fakeClock{})
			env.lineage = lineageUntil(&gone, after)
			d, pauses := runWait(t, NewCommsClient(server.URL, 10*time.Second), stopEvent, env)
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
	env := interactive(&fakeClock{})
	env.lineage = lineage
	d, pauses := runWait(t, NewCommsClient(s.URL, 10*time.Second), stopEvent, env)
	if d.Continue || d.Reason != wakeText || pauses != 0 || len(s.got()) != 1 {
		t.Errorf("decision %+v after %d pauses and %d requests, want the message of the one held poll", d, pauses, len(s.got()))
	}
}

// giveUpPauses is how many pauses fit into the time the requests may fail.
const giveUpPauses = int(waitGiveUpAfter / waitRetryPause)

// Without a server nothing supersedes an older wait, so each ends by itself.
func TestWaitMessage_GivesUpWhenServerStaysDown(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	client := flakyClient(s.URL, func(int) bool { return true })
	d, pauses := runWait(t, client, stopEvent, interactive(&fakeClock{}))
	if !d.Continue || pauses != giveUpPauses {
		t.Errorf("decision %+v after %d pauses, want allow after %d", d, pauses, giveUpPauses)
	}
}

func TestWaitMessage_AnswerStartsGiveUpTimeAgain(t *testing.T) {
	s := newWaitServer(t, replyTimedOut, replyMessage)
	failures := giveUpPauses - 4
	// Down, the check and one answer, down again: longer than the limit together, shorter each time.
	client := flakyClient(s.URL, func(n int) bool { return n != failures+1 && n != failures+2 && n != 2*failures+3 })
	d, pauses := runWait(t, client, stopEvent, interactive(&fakeClock{}))
	if d.Continue || pauses != 2*failures {
		t.Errorf("decision %+v after %d pauses, want the message after %d", d, pauses, 2*failures)
	}
}

// A poll that the server held until it went away says that the server was there, also when it
// brought no answer: a second restart must not end the wait at once.
func TestWaitMessage_BrokenHeldPollStartsGiveUpTimeAgain(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	clock := &fakeClock{}
	// The first request is the check of the server.
	client := flakyClient(s.URL, func(n int) bool {
		if n == 3 {
			clock.pass(8 * time.Minute)
		}
		return n == 2 || n == 3
	})
	d, pauses := runWait(t, client, stopEvent, interactive(clock))
	if d.Continue || pauses != 2 {
		t.Errorf("decision %+v after %d pauses, want the message after 2", d, pauses)
	}
}

// An answer that says nothing would be polled again at once, so it counts as a failure.
func TestWaitMessage_EmptyAnswerPausesAndGivesUp(t *testing.T) {
	s := newWaitServer(t, jsonReply(`{}`))
	d, pauses := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
	if !d.Continue || pauses != giveUpPauses || len(s.got()) != giveUpPauses+1 {
		t.Errorf("decision %+v after %d pauses and %d requests, want allow after %d and %d",
			d, pauses, len(s.got()), giveUpPauses, giveUpPauses+1)
	}
}

// A healthy server answers a poll before the client's limit: one that lets the limit pass does
// not respond, and would not end an older wait either.
func TestWaitMessage_ClientTimeoutEndsWait(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answerCheck(w, r) {
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		requests.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	t.Cleanup(server.Close)
	d, pauses := runWait(t, NewCommsClient(server.URL, 100*time.Millisecond), stopEvent, interactive(&fakeClock{}))
	if !d.Continue || pauses != 0 || requests.Load() != 1 {
		t.Errorf("decision %+v after %d pauses and %d requests, want allow after 0 and 1", d, pauses, requests.Load())
	}
}

// The wait ends at its limit also while a poll is held.
func TestWaitMessage_EndsAtItsLimit(t *testing.T) {
	cancelled := make(chan bool, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answerCheck(w, r) {
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
			cancelled <- true
		case <-time.After(3 * time.Second):
			cancelled <- false
			replyStopped(w)
		}
	}))
	t.Cleanup(server.Close)
	env := interactive(&fakeClock{})
	env.limit = 50 * time.Millisecond
	d, pauses := runWait(t, NewCommsClient(server.URL, 10*time.Second), stopEvent, env)
	if !d.Continue || pauses != 0 {
		t.Errorf("decision %+v after %d pauses, want allow and no pause", d, pauses)
	}
	select {
	case ok := <-cancelled:
		if !ok {
			t.Error("the request was held to its end, want it cancelled")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server saw no request end")
	}
}

// A server from before the waking wait ignores wake=1: it ends no older wait and counts
// nothing, so two sessions could wake each other without end. Nothing waits on it.
func TestWaitMessage_OldServerEndsWithoutPoll(t *testing.T) {
	s := newWaitServer(t, replyMessage)
	s.peers = `{"peers":[]}`
	d, pauses := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
	if !d.Continue || pauses != 0 || len(s.checked()) != 1 || len(s.got()) != 0 {
		t.Errorf("decision %+v after %d pauses, checks %v, polls %v; want allow after one check and no poll",
			d, pauses, s.checked(), s.got())
	}
}

func TestWaitMessage_ChecksTheServerOnce(t *testing.T) {
	s := newWaitServer(t, replyTimedOut, replyMessage)
	d, _ := runWait(t, NewCommsClient(s.URL, time.Second), stopEvent, interactive(&fakeClock{}))
	if d.Continue || d.Reason != wakeText {
		t.Errorf("decision %+v, want the message", d)
	}
	if len(s.checked()) != 1 || len(s.got()) != 2 {
		t.Errorf("checks %v and polls %v, want 1 and 2", s.checked(), s.got())
	}
}

// The check follows the retry rule of the polls, and only a check that was answered ends it.
func TestWaitMessage_ChecksAgainUntilTheServerAnswers(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch n := requests.Add(1); {
		case n <= 2 && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusInternalServerError)
		case n == 3 && answerCheck(w, r):
		case n == 4 && r.Method == http.MethodPost:
			replyMessage(w)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	d, pauses := runWait(t, NewCommsClient(server.URL, time.Second), stopEvent, interactive(&fakeClock{}))
	if d.Continue || d.Reason != wakeText || pauses != 2 {
		t.Errorf("decision %+v after %d pauses and %d requests, want the message after 2 failed checks", d, pauses, requests.Load())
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
