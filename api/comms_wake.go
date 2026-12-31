package api

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/hooks"
)

// Waking waits: a background process of a session holds the inbox long poll with wake=1,
// and a message that arrives wakes the session. While the session itself waits for a message
// (the same long poll without wake=1), that wait gets it and the waking one claims nothing.

const (
	// autoWakeLimit is how many automatic deliveries may follow one another without the
	// user before waking pauses, so agents cannot keep each other working.
	autoWakeLimit = 5

	// waitGap is how long after an answered waking wait its client still counts as listening:
	// it puts the messages into the session and asks again.
	waitGap = 2 * time.Second

	pausedNote = "automatic delivery is paused after 5 messages without the user; the message waits until the user writes in a session"
)

// wakeControl keeps the waking waits, one per session, the count of the plain waits of each
// and the server-wide count of deliveries without the user. Its zero value is ready to use.
type wakeControl struct {
	// claim makes checking the limit, claiming and counting one step across waits. It is
	// taken before mu and is held over database calls.
	claim sync.Mutex
	// mu guards the fields below. It is never held over a database call or a sleep.
	mu       sync.Mutex
	waiters  map[string]chan struct{} // by session key; closed to stop the wait
	answered map[string]time.Time     // when a waking wait last got messages or timed out, by session key
	plain    map[string]int           // waits without wake=1 held, by session key
	used     int
}

// enterPlain notes a wait without wake=1, as message_wait does, until the returned function is
// called. Several of one session may overlap.
func (c *wakeControl) enterPlain(key string) (leave func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.plain == nil {
		c.plain = map[string]int{}
	}
	c.plain[key]++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.plain[key]--; c.plain[key] == 0 {
			delete(c.plain, key)
		}
	}
}

// enter holds a new wait for the session and stops the one held before.
func (c *wakeControl) enter(key string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.waiters[key]; ok {
		close(old)
	}
	if c.waiters == nil {
		c.waiters = map[string]chan struct{}{}
	}
	stop := make(chan struct{})
	c.waiters[key] = stop
	return stop
}

// leave forgets a wait that is over, unless a newer one has taken its place.
func (c *wakeControl) leave(key string, stop chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiters[key] == stop {
		delete(c.waiters, key)
	}
}

// answer notes that a waking wait returns to a client that will ask again.
func (c *wakeControl) answer(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.answered == nil {
		c.answered = map[string]time.Time{}
	}
	maps.DeleteFunc(c.answered, func(_ string, at time.Time) bool { return time.Since(at) >= waitGap })
	c.answered[key] = time.Now()
}

// abandon notes that the client of a waking wait went away, so it will not ask again.
func (c *wakeControl) abandon(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.answered, key)
}

// listening says whether a message reaches the session now: a client holds a wait of it, or is
// between two waking ones.
func (c *wakeControl) listening(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waiters[key] != nil || c.plain[key] > 0 || time.Since(c.answered[key]) < waitGap
}

// cancel stops the session's wait, if it has one.
func (c *wakeControl) cancel(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if stop, ok := c.waiters[key]; ok {
		close(stop)
		delete(c.waiters, key)
	}
}

func (c *wakeControl) plainHeld(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plain[key] > 0
}

func (c *wakeControl) paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used >= autoWakeLimit
}

// noteUserPrompt starts the count of automatic deliveries again: the user wrote, in a
// session or from the dashboard.
func (s *Server) noteUserPrompt() {
	s.wake.mu.Lock()
	defer s.wake.mu.Unlock()
	if s.wake.used >= autoWakeLimit {
		s.broadcastPaused(false)
	}
	s.wake.used = 0
}

// countWake counts one delivery of a waking wait; one that carries a message of the user
// starts the count again instead.
func (s *Server) countWake(msgs []db.Message) {
	if slices.ContainsFunc(msgs, func(m db.Message) bool { return m.FromKey == db.UserKey }) {
		s.noteUserPrompt()
		return
	}
	s.wake.mu.Lock()
	defer s.wake.mu.Unlock()
	s.wake.used++
	if s.wake.used == autoWakeLimit {
		s.broadcastPaused(true)
	}
}

// broadcastPaused is called with wake.mu held, so the dashboard sees the changes in order;
// a broadcast never blocks.
func (s *Server) broadcastPaused(paused bool) {
	s.hub.BroadcastJSON("comms_paused", map[string]bool{"paused": paused})
}

// claimWake claims what may wake the session now: nothing while a plain wait of the session
// is held, and only messages of the user while paused. stopped means the wait is over: it was
// superseded or cancelled, or the peer ended. An OpenCode session that goes away does not
// always end its peer, so there a peer older than db.PeerActiveWindow counts as ended.
// Looking leaves last_seen_at alone; a delivery is activity and refreshes it.
func (s *Server) claimWake(ctx context.Context, key string, f db.InboxFilter, stop <-chan struct{}) (msgs []db.Message, stopped bool, err error) {
	s.wake.claim.Lock()
	defer s.wake.claim.Unlock()
	select {
	case <-stop:
		return nil, true, nil
	default:
	}
	p, err := s.db.GetPeerBySession(key)
	if err != nil {
		return nil, false, err
	}
	if p.EndedAt != nil || (p.Runtime == "opencode" && !p.Active) {
		return nil, true, nil
	}
	// Looked at under the claim lock, right before the claim: a plain wait that started
	// before this claim began wins, however long the claim waited for the lock.
	if s.wake.plainHeld(key) {
		return nil, false, nil
	}
	if s.wake.paused() {
		f.From = db.UserKey
	}
	msgs, err = s.db.ClaimPending(ctx, key, f, 50)
	// A client that gave up is not woken, so it is not counted.
	if err == nil && ctx.Err() == nil && len(msgs) > 0 {
		s.countWake(msgs)
		// The messages are claimed already, so they are returned whatever happens here.
		if err := s.db.TouchPeer(key); err != nil {
			log.Printf("comms wake wait: %v", err)
		}
	}
	return msgs, false, err
}

// wakeIntro is the comms intro of the session a waking wait is about to wake.
func (s *Server) wakeIntro(key string) (string, error) {
	p, err := s.db.GetPeerBySession(key)
	if err != nil {
		return "", fmt.Errorf("find peer: %w", err)
	}
	return s.commsIntro(p)
}

// wakeWait is the inbox long poll with wake=1. A newer one for the same session, or a claim
// by one of its hooks, stops it. An answer with messages also introduces the session: the
// OpenCode plugin may have been loaded again since the user last wrote there, and the session
// would not know its own id.
func (s *Server) wakeWait(w http.ResponseWriter, r *http.Request, f db.InboxFilter, timeout time.Duration) {
	key := r.PathValue("key")
	stop := s.wake.enter(key)
	defer s.wake.leave(key, stop)

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(s.pollEvery())
	defer tick.Stop()

	reply := func(msgs []db.Message, timedOut, stopped bool) {
		if !stopped {
			s.wake.answer(key)
		}
		if msgs == nil {
			msgs = []db.Message{}
		}
		body := map[string]any{"messages": msgs, "timed_out": timedOut, "stopped": stopped,
			"text": hooks.FormatInbox(inboxMessages(msgs))}
		if len(msgs) > 0 {
			// The messages are claimed already: they are returned with or without it.
			if intro, err := s.wakeIntro(key); err != nil {
				log.Printf("comms wake wait: intro: %v", err)
			} else {
				body["intro"] = intro
			}
		}
		json200(w, body)
	}
	for {
		msgs, stopped, err := s.claimWake(r.Context(), key, f, stop)
		if r.Context().Err() != nil {
			s.wake.abandon(key)
			return
		}
		if err != nil {
			s.commsError(w, "wake wait", err)
			return
		}
		if stopped || len(msgs) > 0 {
			reply(msgs, false, stopped)
			return
		}
		select {
		case <-r.Context().Done():
			s.wake.abandon(key)
			return
		case <-stop:
			reply(nil, false, true)
			return
		case <-deadline.C:
			reply(nil, true, false)
			return
		case <-tick.C:
		}
	}
}

// inboxMessages converts stored messages to the form the hooks format.
func inboxMessages(msgs []db.Message) []hooks.InboxMessage {
	out := make([]hooks.InboxMessage, len(msgs))
	for i, m := range msgs {
		out[i] = hooks.InboxMessage{ID: m.ID, FromKey: m.FromKey, FromHandle: m.FromHandle,
			FromRuntime: m.FromRuntime, Kind: m.Kind, Body: m.Body, CreatedAt: m.CreatedAt}
	}
	return out
}
