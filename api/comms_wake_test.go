package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
)

type wakeReply struct {
	Messages []db.Message `json:"messages"`
	TimedOut bool         `json:"timed_out"`
	Stopped  bool         `json:"stopped"`
	Text     string       `json:"text"`
	Intro    *string      `json:"intro"` // nil when the answer has none
}

// wakeCall is a waking wait running in the background; w is read only after done is closed.
type wakeCall struct {
	w      *httptest.ResponseRecorder
	done   chan struct{}
	cancel context.CancelFunc
}

func (c *wakeCall) reply(t *testing.T) wakeReply {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		t.Fatal("waking wait did not return")
	}
	var r wakeReply
	if err := json.Unmarshal(c.w.Body.Bytes(), &r); err != nil || c.w.Code != http.StatusOK {
		t.Fatalf("waking wait: %d %q %v", c.w.Code, c.w.Body, err)
	}
	return r
}

// stillWaiting lets the wait poll a few times and fails if it returned.
func (c *wakeCall) stillWaiting(t *testing.T) {
	t.Helper()
	select {
	case <-c.done:
		t.Fatalf("waking wait returned: %s", c.w.Body)
	case <-time.After(60 * time.Millisecond):
	}
}

func wakeTestServer(t *testing.T) *Server {
	t.Helper()
	s := commsTestServer(t)
	s.inboxPollEvery = 5 * time.Millisecond
	return s
}

func wakerOf(s *Server, key string) chan struct{} {
	s.wake.mu.Lock()
	defer s.wake.mu.Unlock()
	return s.wake.waiters[key]
}

// startWake starts a waking wait and returns once the server holds it (or it has answered).
func startWake(t *testing.T, s *Server, key string, timeoutS int) *wakeCall {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c := &wakeCall{w: httptest.NewRecorder(), done: make(chan struct{}), cancel: cancel}
	target := "/api/peers/" + key + "/inbox/wait?wake=1&timeout_s=" + strconv.Itoa(timeoutS)
	req := httptest.NewRequest("POST", target, nil).WithContext(ctx)
	req.SetPathValue("key", key)
	before := wakerOf(s, key)
	go func() {
		defer close(c.done)
		s.handleWaitInbox(c.w, req)
	}()
	t.Cleanup(func() { cancel(); <-c.done })
	for deadline := time.Now().Add(3 * time.Second); wakerOf(s, key) == before; time.Sleep(time.Millisecond) {
		select {
		case <-c.done:
			return c
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("waking wait did not start")
		}
	}
	return c
}

func plainWaits(s *Server, key string) int {
	s.wake.mu.Lock()
	defer s.wake.mu.Unlock()
	return s.wake.plain[key]
}

func autoUsed(s *Server) int {
	s.wake.mu.Lock()
	defer s.wake.mu.Unlock()
	return s.wake.used
}

// startPlain starts a wait without wake=1, as message_wait does, and returns once the server
// holds it (or it has answered).
func startPlain(t *testing.T, s *Server, key, query string) *wakeCall {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c := &wakeCall{w: httptest.NewRecorder(), done: make(chan struct{}), cancel: cancel}
	req := httptest.NewRequest("POST", "/api/peers/"+key+"/inbox/wait?timeout_s=5"+query, nil).WithContext(ctx)
	req.SetPathValue("key", key)
	before := plainWaits(s, key)
	go func() {
		defer close(c.done)
		s.handleWaitInbox(c.w, req)
	}()
	t.Cleanup(func() { cancel(); <-c.done })
	for deadline := time.Now().Add(3 * time.Second); plainWaits(s, key) == before; time.Sleep(time.Millisecond) {
		select {
		case <-c.done:
			return c
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("plain wait did not start")
		}
	}
	return c
}

func sendTest(t *testing.T, s *Server, from, to, body string) map[string]any {
	t.Helper()
	in, _ := json.Marshal(map[string]string{"from": from, "to": to, "body": body})
	w := commsDo(t, s.handleSendMessage, "POST", "/api/messages", string(in), nil)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatalf("send %s to %s: %d %s", from, to, w.Code, w.Body)
	}
	return out
}

func claimTest(t *testing.T, s *Server, key, query string) []db.Message {
	t.Helper()
	w := commsDo(t, s.handleClaimInbox, "POST", "/api/peers/"+key+"/inbox/claim"+query, ``, map[string]string{"key": key})
	var out struct{ Messages []db.Message }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatalf("claim %s: %d %s", key, w.Code, w.Body)
	}
	return out.Messages
}

func autoPaused(t *testing.T, s *Server) bool {
	t.Helper()
	w := commsDo(t, s.handleListPeers, "GET", "/api/peers", "", nil)
	var out struct {
		AutoPaused *bool `json:"auto_paused"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.AutoPaused == nil {
		t.Fatalf("list peers without auto_paused: %d %s", w.Code, w.Body)
	}
	return *out.AutoPaused
}

// useUpWakes wakes the two sessions in turn until the limit is reached.
func useUpWakes(t *testing.T, s *Server, a, b string) {
	t.Helper()
	for i := range autoWakeLimit {
		from, to := a, b
		if i%2 == 1 {
			from, to = b, a
		}
		sendTest(t, s, from, to, "ping")
		if r := startWake(t, s, to, 5).reply(t); len(r.Messages) != 1 {
			t.Fatalf("delivery %d: %+v", i+1, r)
		}
	}
}

func mustPostSessionEvent(t *testing.T, s *Server, body string) {
	t.Helper()
	if w := postSessionEvent(s, body); w.Code != http.StatusOK {
		t.Fatalf("session event %s: %d %s", body, w.Code, w.Body)
	}
}

func TestWakeWait_DeliversWithText(t *testing.T) {
	s := wakeTestServer(t)
	a := registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "opencode:b", "opencode")

	wait := startWake(t, s, "opencode:b", 5)
	wait.stillWaiting(t)
	sendTest(t, s, "a", "opencode:b", "port 80 is open")

	r := wait.reply(t)
	if r.TimedOut || r.Stopped || len(r.Messages) != 1 || r.Messages[0].Body != "port 80 is open" {
		t.Fatalf("reply = %+v", r)
	}
	if !strings.Contains(r.Text, a.Handle) || !strings.Contains(r.Text, "  | port 80 is open") {
		t.Fatalf("text = %q", r.Text)
	}
	if wakerOf(s, "opencode:b") != nil {
		t.Fatal("the answered wait is still held")
	}
}

func TestWakeWait_NewerWaitSupersedes(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "b", "claude-code")

	older := startWake(t, s, "b", 5)
	newer := startWake(t, s, "b", 5)
	if r := older.reply(t); !r.Stopped || r.TimedOut || r.Messages == nil || len(r.Messages) != 0 || r.Text != "" {
		t.Fatalf("older = %+v", r)
	}
	sendTest(t, s, "a", "b", "once")
	if r := newer.reply(t); r.Stopped || len(r.Messages) != 1 {
		t.Fatalf("newer = %+v", r)
	}
}

func TestWakeWait_HookClaimCancels(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")

	wait := startWake(t, s, "a", 5)
	claimTest(t, s, "a", "") // message_inbox leaves the wait alone
	wait.stillWaiting(t)
	claimTest(t, s, "a", "?register=1")
	if r := wait.reply(t); !r.Stopped || len(r.Messages) != 0 {
		t.Fatalf("reply = %+v", r)
	}
}

func TestWakeWait_EndedPeerStops(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	b := registerTestPeer(t, s, "b", "claude-code")
	if w := commsDo(t, s.handleEndPeer, "POST", "/api/peers/b/end", ``, map[string]string{"key": "b"}); w.Code != http.StatusOK {
		t.Fatalf("end: %d %s", w.Code, w.Body)
	}
	sendTest(t, s, "a", b.Handle, "later")

	if r := startWake(t, s, "b", 5).reply(t); !r.Stopped || len(r.Messages) != 0 {
		t.Fatalf("reply = %+v", r)
	}
	if got := claimTest(t, s, "b", ""); len(got) != 1 || got[0].Body != "later" {
		t.Fatalf("inbox = %+v", got)
	}
}

func TestWakeWait_DisconnectKeepsMessage(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "b", "claude-code")

	wait := startWake(t, s, "b", 5)
	wait.cancel()
	<-wait.done
	sendTest(t, s, "a", "b", "kept")

	// A request that is already cancelled when it finds the message claims and counts nothing.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range autoWakeLimit + 1 {
		req := httptest.NewRequest("POST", "/api/peers/b/inbox/wait?wake=1&timeout_s=5", nil).WithContext(ctx)
		req.SetPathValue("key", "b")
		s.handleWaitInbox(httptest.NewRecorder(), req)
	}
	if autoPaused(t, s) {
		t.Fatal("cancelled waits were counted")
	}
	if got := claimTest(t, s, "b", ""); len(got) != 1 || got[0].Body != "kept" {
		t.Fatalf("inbox = %+v", got)
	}
}

func TestWakeWait_PausesAfterFive(t *testing.T) {
	s := wakeTestServer(t)
	events := &wsClient{send: make(chan Message, 256)}
	s.hub.clients[events] = struct{}{}
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "b", "claude-code")

	// Two messages in one delivery count once.
	sendTest(t, s, "a", "b", "one")
	sendTest(t, s, "a", "b", "two")
	if r := startWake(t, s, "b", 5).reply(t); len(r.Messages) != 2 {
		t.Fatalf("delivery 1: %+v", r)
	}
	for i := 2; i <= autoWakeLimit; i++ {
		from, to := "b", "a"
		if i%2 == 1 {
			from, to = "a", "b"
		}
		if out := sendTest(t, s, from, to, "ping"); out["note"] != nil {
			t.Fatalf("delivery %d: note before the pause: %v", i, out["note"])
		}
		if autoPaused(t, s) {
			t.Fatalf("paused before delivery %d", i)
		}
		if r := startWake(t, s, to, 5).reply(t); len(r.Messages) != 1 {
			t.Fatalf("delivery %d: %+v", i, r)
		}
	}

	if !autoPaused(t, s) {
		t.Fatal("auto_paused = false after five deliveries")
	}
	out := sendTest(t, s, "a", "b", "sixth")
	if out["note"] != "automatic delivery is paused after 5 messages without the user; the message waits until the user writes in a session" {
		t.Fatalf("note = %v", out["note"])
	}
	if out := sendTest(t, s, "a", db.UserKey, "report"); out["note"] != nil {
		t.Fatalf("a message to the user waits for nobody: %v", out["note"])
	}
	if r := startWake(t, s, "b", 1).reply(t); !r.TimedOut || r.Stopped || len(r.Messages) != 0 || r.Text != "" {
		t.Fatalf("sixth wait = %+v", r)
	}
	if got := claimTest(t, s, "b", ""); len(got) != 1 || got[0].Body != "sixth" {
		t.Fatalf("inbox = %+v", got)
	}

	s.noteUserPrompt()
	s.noteUserPrompt()
	var changes []string
	for len(events.send) > 0 {
		if m := <-events.send; m.Type == "comms_paused" {
			b, _ := json.Marshal(m.Payload)
			changes = append(changes, string(b))
		}
	}
	if got := strings.Join(changes, " "); got != `{"paused":true} {"paused":false}` {
		t.Fatalf("comms_paused events = %s", got)
	}
}

func TestWakeWait_ConcurrentWaitsKeepLimit(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "sender", "claude-code")
	const sessions = 8
	var waits []*wakeCall
	for i := range sessions {
		key := "s" + strconv.Itoa(i)
		registerTestPeer(t, s, key, "claude-code")
		waits = append(waits, startWake(t, s, key, 5))
	}
	sendTest(t, s, "sender", "*", "all at once")

	answered := func() (n int) {
		for _, w := range waits {
			select {
			case <-w.done:
				n++
			default:
			}
		}
		return n
	}
	for deadline := time.Now().Add(3 * time.Second); answered() < autoWakeLimit; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("delivered %d", answered())
		}
	}
	time.Sleep(100 * time.Millisecond) // the other three keep polling
	if n := answered(); n != autoWakeLimit {
		t.Fatalf("delivered %d, want %d", n, autoWakeLimit)
	}
	left := 0
	for i, w := range waits {
		w.cancel()
		<-w.done
		left += len(claimTest(t, s, "s"+strconv.Itoa(i), ""))
	}
	if left != sessions-autoWakeLimit {
		t.Fatalf("left in the inboxes: %d", left)
	}
}

func TestWakeWait_UserPromptResets(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "opencode:ses_b", "opencode")
	useUpWakes(t, s, "a", "opencode:ses_b")

	sendTest(t, s, "a", "opencode:ses_b", "waiting")
	wait := startWake(t, s, "opencode:ses_b", 5)
	wait.stillWaiting(t)
	mustPostSessionEvent(t, s, `{"event":"prompt","session_id":"a","automatic":true}`)
	wait.stillWaiting(t)
	mustPostSessionEvent(t, s, `{"event":"prompt","session_id":"a"}`)
	if r := wait.reply(t); len(r.Messages) != 1 || r.Messages[0].Body != "waiting" {
		t.Fatalf("after a prompt: %+v", r)
	}

	// The count started again at zero: that delivery is the first of the next five.
	for i := range autoWakeLimit - 1 {
		sendTest(t, s, "a", "opencode:ses_b", "more")
		if r := startWake(t, s, "opencode:ses_b", 5).reply(t); len(r.Messages) != 1 {
			t.Fatalf("delivery %d after the reset: %+v", i+2, r)
		}
	}
	sendTest(t, s, "a", "opencode:ses_b", "waiting again")
	wait = startWake(t, s, "opencode:ses_b", 5)
	wait.stillWaiting(t)

	body, _ := json.Marshal(map[string]any{"session_key": "opencode:ses_b", "runtime": "opencode",
		"project": "p", "project_root": s.projectRoot, "user_prompt": true})
	w := commsDo(t, s.handleRegisterPeer, "POST", "/api/peers", string(body), nil)
	var out struct {
		db.Peer
		Intro string `json:"intro"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	if out.SessionKey != "opencode:ses_b" || !strings.Contains(out.Intro, `you are "`+out.Handle+`" (opencode)`) ||
		!strings.Contains(out.Intro, `Pass session_id "ses_b"`) || !strings.Contains(out.Intro, "(claude-code)") {
		t.Fatalf("register reply = %s", w.Body)
	}
	if r := wait.reply(t); len(r.Messages) != 1 || r.Messages[0].Body != "waiting again" {
		t.Fatalf("after user_prompt: %+v", r)
	}
}

func TestWakeWait_DashboardMessageAlwaysWakes(t *testing.T) {
	s := wakeTestServer(t)
	for _, key := range []string{"a", "b", "c"} {
		registerTestPeer(t, s, key, "claude-code")
	}

	// Sent while paused: it is delivered and the limit starts again.
	useUpWakes(t, s, "a", "c")
	wait := startWake(t, s, "b", 5)
	wait.stillWaiting(t)
	if out := sendTest(t, s, db.UserKey, "b", "stop that"); out["note"] != nil {
		t.Fatalf("note on the user's message: %v", out["note"])
	}
	if r := wait.reply(t); len(r.Messages) != 1 || r.Messages[0].Body != "stop that" {
		t.Fatalf("reply = %+v", r)
	}
	if autoPaused(t, s) {
		t.Fatal("still paused after the user's message")
	}

	// Still in the inbox when the agents used up the limit again: it wakes, alone.
	sendTest(t, s, db.UserKey, "b", "from the dashboard")
	useUpWakes(t, s, "a", "c")
	sendTest(t, s, "a", "b", "from an agent")
	r := startWake(t, s, "b", 5).reply(t)
	if len(r.Messages) != 1 || r.Messages[0].Body != "from the dashboard" {
		t.Fatalf("reply while paused = %+v", r)
	}
	if autoPaused(t, s) {
		t.Fatal("delivering the user's message did not reset the limit")
	}
}

// ageLastSeen moves the peer's last_seen_at back and returns the stored value.
func ageLastSeen(t *testing.T, s *Server, key string, age time.Duration) string {
	t.Helper()
	at := time.Now().UTC().Add(-age).Format("2006-01-02T15:04:05.000Z")
	if _, err := s.db.SQL().Exec(`UPDATE peers SET last_seen_at = ? WHERE session_key = ?`, at, key); err != nil {
		t.Fatalf("age %s: %v", key, err)
	}
	return at
}

func lastSeen(t *testing.T, s *Server, key string) string {
	t.Helper()
	p, err := s.db.GetPeerBySession(key)
	if err != nil {
		t.Fatalf("peer %s: %v", key, err)
	}
	return p.LastSeenAt
}

func TestWakeWait_DoesNotRefreshLastSeen(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "b", "claude-code")
	at := ageLastSeen(t, s, "b", 2*time.Minute)

	if r := startWake(t, s, "b", 1).reply(t); !r.TimedOut {
		t.Fatalf("reply = %+v", r)
	}
	if got := lastSeen(t, s, "b"); got != at {
		t.Fatalf("a waking wait moved last_seen_at from %s to %s", at, got)
	}
	claimTest(t, s, "b", "") // message_inbox is the session at work
	if got := lastSeen(t, s, "b"); got == at {
		t.Fatal("a claim did not refresh last_seen_at")
	}
}

func TestWakeWait_StaleOpenCodePeerStops(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "opencode:b", "opencode")
	registerTestPeer(t, s, "c", "claude-code")
	sendTest(t, s, "a", "opencode:b", "for opencode")
	sendTest(t, s, "a", "c", "for claude")
	ageLastSeen(t, s, "opencode:b", db.PeerActiveWindow+time.Minute)
	ageLastSeen(t, s, "c", db.PeerActiveWindow+time.Minute)

	if r := startWake(t, s, "opencode:b", 5).reply(t); !r.Stopped || len(r.Messages) != 0 {
		t.Fatalf("opencode = %+v", r)
	}
	if got := claimTest(t, s, "opencode:b", ""); len(got) != 1 || got[0].Body != "for opencode" {
		t.Fatalf("inbox = %+v", got)
	}
	// A Claude Code session ends its peer when it ends, so an old one is only idle.
	if r := startWake(t, s, "c", 5).reply(t); r.Stopped || len(r.Messages) != 1 {
		t.Fatalf("claude-code = %+v", r)
	}
}

func TestWakeWait_DeliveryRefreshesLastSeen(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "opencode:b", "opencode")
	sendTest(t, s, "a", "opencode:b", "still there?")
	at := ageLastSeen(t, s, "opencode:b", db.PeerActiveWindow-time.Minute)

	if r := startWake(t, s, "opencode:b", 5).reply(t); len(r.Messages) != 1 {
		t.Fatalf("reply = %+v", r)
	}
	if got := lastSeen(t, s, "opencode:b"); got <= at {
		t.Fatalf("last_seen_at stayed %s after a delivery", got)
	}
}

// giveUpThenSend holds a wait over a real connection with the body "{}", as mcp/comms.go
// posts it, cancels it, sends the session a message and returns what its inbox then holds.
func giveUpThenSend(t *testing.T, s *Server, query string) []db.Message {
	t.Helper()
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "b", "claude-code")
	entered, done := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/peers/{key}/inbox/wait", func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		close(entered)
		s.handleWaitInbox(w, r)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/peers/b/inbox/wait?timeout_s=3"+query, strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if resp, err := server.Client().Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	time.Sleep(50 * time.Millisecond) // past the first look into the inbox
	cancel()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond): // the server did not notice the client leave
	}
	sendTest(t, s, "a", "b", "kept")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not end")
	}
	return claimTest(t, s, "b", "")
}

func TestWakeWait_ClientWithBodyGivesUp(t *testing.T) {
	if got := giveUpThenSend(t, wakeTestServer(t), "&wake=1"); len(got) != 1 || got[0].Body != "kept" {
		t.Fatalf("inbox = %+v", got)
	}
}

func TestHandleWaitInbox_ClientWithBodyGivesUp(t *testing.T) {
	if got := giveUpThenSend(t, commsTestServer(t), ""); len(got) != 1 || got[0].Body != "kept" {
		t.Fatalf("inbox = %+v", got)
	}
}

func TestWakeWait_PlainWaitTakesTheMessage(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "opencode:ses_b", "opencode")

	// The plain wait looks less often than the waking one, which would otherwise be first.
	s.inboxPollEvery = 100 * time.Millisecond
	plain := startPlain(t, s, "opencode:ses_b", "")
	s.inboxPollEvery = 5 * time.Millisecond
	waking := startWake(t, s, "opencode:ses_b", 5)
	sendTest(t, s, "a", "opencode:ses_b", "for the tool")

	if r := plain.reply(t); len(r.Messages) != 1 || r.Messages[0].Body != "for the tool" {
		t.Fatalf("plain wait = %+v", r)
	}
	waking.stillWaiting(t)
	if used := autoUsed(s); used != 0 {
		t.Fatalf("automatic deliveries = %d after a plain wait took the message", used)
	}

	sendTest(t, s, "a", "opencode:ses_b", "for the waker")
	if r := waking.reply(t); len(r.Messages) != 1 || r.Messages[0].Body != "for the waker" {
		t.Fatalf("waking wait = %+v", r)
	}
	if used := autoUsed(s); used != 1 {
		t.Fatalf("automatic deliveries = %d, want 1", used)
	}
}

func TestWakeWait_HeldBackUntilEveryPlainWaitEnds(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "b", "claude-code")

	// The plain waits ask for another kind, so neither takes the message.
	first := startPlain(t, s, "b", "&kind=done")
	second := startPlain(t, s, "b", "&kind=done")
	waking := startWake(t, s, "b", 5)
	sendTest(t, s, "a", "b", "later")
	waking.stillWaiting(t)

	first.cancel()
	<-first.done
	waking.stillWaiting(t)

	second.cancel()
	<-second.done
	if r := waking.reply(t); len(r.Messages) != 1 || r.Messages[0].Body != "later" {
		t.Fatalf("waking wait = %+v", r)
	}
}

func TestWakeWait_PlainWaitStartedBeforeTheClaimWins(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "b", "claude-code")
	waking := startWake(t, s, "b", 5)

	// Holding the lock keeps the waking claim from beginning.
	s.wake.claim.Lock()
	unlock := sync.OnceFunc(s.wake.claim.Unlock)
	defer unlock()
	sendTest(t, s, "a", "b", "for the tool")
	time.Sleep(30 * time.Millisecond) // several polls: the waking wait has come to the lock
	startPlain(t, s, "b", "&kind=done")
	unlock()

	waking.stillWaiting(t)
}

func TestWakeWait_DeliveryIntroducesTheSession(t *testing.T) {
	s := wakeTestServer(t)
	a := registerTestPeer(t, s, "a", "claude-code")
	registerTestPeer(t, s, "opencode:ses_b", "opencode")
	sendTest(t, s, "a", "opencode:ses_b", "hello")

	r := startWake(t, s, "opencode:ses_b", 5).reply(t)

	if r.Intro == nil || !strings.Contains(*r.Intro, `session_id "ses_b"`) || !strings.Contains(*r.Intro, a.Handle) {
		t.Fatalf("intro = %v", r.Intro)
	}

	// An answer without messages introduces nobody.
	older := startWake(t, s, "opencode:ses_b", 5)
	startWake(t, s, "opencode:ses_b", 5)
	if r := older.reply(t); !r.Stopped || r.Intro != nil {
		t.Fatalf("stopped wait = %+v", r)
	}
}

// A claim without register=1, as SessionStart makes it, is no sign that the session is at work.
func TestWakeWait_PlainClaimKeepsTheWaiter(t *testing.T) {
	s := wakeTestServer(t)
	s.inboxPollEvery = time.Hour // only the claim may see what is in the inbox
	registerTestPeer(t, s, "a", "claude-code")
	wait := startWake(t, s, "a", 30)

	claimTest(t, s, "a", "")

	wait.stillWaiting(t)
}

// The intro is part of the system text of every model call of an OpenCode session. Listed by
// last activity it would change with each prompt elsewhere and drop the prompt cache.
func TestCommsIntro_ListsHandlesInOrder(t *testing.T) {
	s := wakeTestServer(t)
	self := registerTestPeer(t, s, "self", "opencode")
	for i, handle := range []string{"mike", "zulu", "alpha"} {
		registerTestPeer(t, s, handle+"-key", "claude-code")
		if _, err := s.db.RenamePeer(handle+"-key", handle); err != nil {
			t.Fatal(err)
		}
		// alpha is the one seen longest ago.
		ageLastSeen(t, s, handle+"-key", time.Duration(i)*time.Minute)
	}
	const want = "Other active sessions: alpha (claude-code), mike (claude-code), zulu (claude-code)."

	for _, seen := range []string{"mike-key", "alpha-key"} {
		if err := s.db.TouchPeer(seen); err != nil {
			t.Fatal(err)
		}
		intro, err := s.commsIntro(&self)
		if err != nil || !strings.HasSuffix(intro, want) {
			t.Errorf("after %s was seen: intro %q, %v; want it to end with %q", seen, intro, err, want)
		}
	}
}

// openCodeLoads records the sessions the server asks OpenCode to load and runs load for each.
func openCodeLoads(s *Server, load func(id string) error) func() []string {
	var mu sync.Mutex
	var ids []string
	s.loadOpenCode = func(_ context.Context, id string) error {
		mu.Lock()
		ids = append(ids, id)
		mu.Unlock()
		return load(id)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, ids...)
	}
}

func TestSendMessage_LoadsOpenCodeSessionThatDoesNotListen(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "c1", "claude-code")
	oc := registerTestPeer(t, s, "opencode:ses_a", "opencode")
	var wait *wakeCall
	loads := openCodeLoads(s, func(string) error {
		wait = startWake(t, s, "opencode:ses_a", 5) // the plugin is loaded and waits
		return nil
	})

	out := sendTest(t, s, "c1", oc.Handle, "hello")
	if got := loads(); len(got) != 1 || got[0] != "ses_a" {
		t.Fatalf("loaded sessions = %v, want ses_a once", got)
	}
	if out["note"] != nil || out["not_listening"] != nil {
		t.Errorf("answer = %v, want no note: the session listens again", out)
	}
	if r := wait.reply(t); len(r.Messages) != 1 {
		t.Errorf("the loaded session got %d messages, want 1", len(r.Messages))
	}
	// Its client delivers the message and waits again: no reason to load anything.
	sendTest(t, s, "c1", oc.Handle, "right after")
	if got := loads(); len(got) != 1 {
		t.Errorf("loaded sessions = %v, want no load between two waits", got)
	}
}

func TestSendMessage_ListeningSessionIsNotLoaded(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "c1", "claude-code")
	registerTestPeer(t, s, "c2", "claude-code")
	oc := registerTestPeer(t, s, "opencode:ses_a", "opencode")
	loads := openCodeLoads(s, func(string) error { return nil })
	startWake(t, s, "opencode:ses_a", 5)

	for _, to := range []string{oc.Handle, "claude-code", "*"} {
		if out := sendTest(t, s, "c1", to, "hello"); out["not_listening"] != nil {
			t.Errorf("to %s: not_listening = %v, want none", to, out["not_listening"])
		}
	}
	if got := loads(); len(got) != 0 {
		t.Errorf("loaded sessions = %v, want none", got)
	}
}

// A session in its own message_wait gets the message there, with or without a waking wait.
func TestSendMessage_SessionInItsOwnWaitListens(t *testing.T) {
	s := wakeTestServer(t)
	registerTestPeer(t, s, "c1", "claude-code")
	oc := registerTestPeer(t, s, "opencode:ses_a", "opencode")
	loads := openCodeLoads(s, func(string) error { return errors.New("stopped") })
	startPlain(t, s, "opencode:ses_a", "")
	if out := sendTest(t, s, "c1", oc.Handle, "hello"); out["not_listening"] != nil || len(loads()) != 0 {
		t.Errorf("answer = %v, loads = %v, want neither", out, loads())
	}
}

func TestSendMessage_TellsWhoDoesNotListen(t *testing.T) {
	for name, tc := range map[string]struct {
		load func(string) error
		last time.Duration // since the last activity
		want int           // loads
	}{
		"cannot be loaded":      {func(string) error { return errors.New("stopped") }, 0, 1},
		"loaded without plugin": {func(string) error { return nil }, 0, 1},
		"no loader":             {nil, 0, 0},
		"idle for too long":     {func(string) error { return nil }, db.PeerActiveWindow + time.Minute, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := wakeTestServer(t)
			s.listenLimit = 50 * time.Millisecond
			registerTestPeer(t, s, "c1", "claude-code")
			oc := registerTestPeer(t, s, "opencode:ses_a", "opencode")
			loads := func() []string { return nil }
			if tc.load != nil {
				loads = openCodeLoads(s, tc.load)
			}
			if tc.last > 0 {
				ageLastSeen(t, s, "opencode:ses_a", tc.last)
			}
			out := sendTest(t, s, "c1", oc.Handle, "hello")
			note, _ := out["note"].(string)
			if !strings.Contains(note, oc.Handle+" is not listening") {
				t.Errorf("note = %q, want it to name %s", note, oc.Handle)
			}
			if got, _ := out["not_listening"].([]any); len(got) != 1 || got[0] != oc.Handle {
				t.Errorf("not_listening = %v, want %s", out["not_listening"], oc.Handle)
			}
			if got := loads(); len(got) != tc.want {
				t.Errorf("loads = %v, want %d", got, tc.want)
			}
		})
	}
}

func TestSendMessage_AbandonedWaitIsNotListening(t *testing.T) {
	s := wakeTestServer(t)
	s.listenLimit = 50 * time.Millisecond
	registerTestPeer(t, s, "c1", "claude-code")
	oc := registerTestPeer(t, s, "opencode:ses_a", "opencode")
	loads := openCodeLoads(s, func(string) error { return nil })
	sendTest(t, s, db.UserKey, oc.Handle, "one")
	if got := loads(); len(got) != 1 {
		t.Fatalf("loads = %v, want one", got)
	}
	startWake(t, s, "opencode:ses_a", 5).reply(t) // it delivers and waits again
	w := startWake(t, s, "opencode:ses_a", 5)
	w.cancel() // OpenCode unloaded the project
	<-w.done
	sendTest(t, s, "c1", oc.Handle, "two")
	if got := loads(); len(got) != 2 {
		t.Errorf("loads = %v, want another one", got)
	}
}
