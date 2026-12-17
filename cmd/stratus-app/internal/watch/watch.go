// Package watch polls every registered project's server, gives the window and
// the tray a snapshot of each project's state, and decides which desktop
// notifications to show: a session that starts waiting for the user, or that
// ends with an error, notifies once.
package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/projects"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/servers"
)

const (
	defaultInterval = 2 * time.Second
	fetchTimeout    = 1500 * time.Millisecond
)

// Session is one Claude Code session as GET /api/claude-sessions reports it.
type Session struct {
	SessionID      string `json:"session_id"`
	TerminalID     string `json:"terminal_id"`
	TerminalLabel  string `json:"terminal_label"`
	State          string `json:"state"` // working | waiting | idle | failed | ended
	WaitingType    string `json:"waiting_type"`
	Message        string `json:"message"`
	Error          string `json:"error"`
	PermissionMode string `json:"permission_mode"`
}

// ProjectState is what the window knows about one project.
type ProjectState struct {
	Root     string    `json:"root"`
	Name     string    `json:"name"`
	Running  bool      `json:"running"`
	Starting bool      `json:"starting"`
	Error    string    `json:"error"` // the message of Watcher.SetError
	Port     int       `json:"port"`
	Version  string    `json:"version"`
	Working  int       `json:"working"`
	Waiting  int       `json:"waiting"`
	Failed   int       `json:"failed"`
	Sessions []Session `json:"sessions"`

	// sessionsRead is set by FetchFrom when /api/claude-sessions answered with
	// readable JSON, so that Sessions (and the counts) are the server's word
	// and not just empty.
	sessionsRead bool
}

// Notification is one desktop notification.
type Notification struct{ ID, Root, TerminalID, Title, Body string }

// Fetch reads one project's state. Only FetchFrom marks the sessions it read,
// which is what lets the Watcher diff them for notifications.
type Fetch func(ctx context.Context, p projects.Project) ProjectState

// FetchFrom returns a Fetch that probes the project's server through m and,
// when the project's own server answers, reads its sessions. A server that
// does not answer yields a stopped project; one whose sessions cannot be read
// (v0.26.0 has no such route) yields a running project with zero counts. A
// nil client means one with a 2 s timeout.
func FetchFrom(m *servers.Manager, client *http.Client) Fetch {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	return func(ctx context.Context, p projects.Project) ProjectState {
		st := ProjectState{Root: p.Root, Name: p.Name}
		health, ok := m.Probe(ctx, p.Root)
		if !ok {
			return st
		}
		port, err := m.Port(ctx, p.Root) // cached by Probe
		if err != nil {
			return st
		}
		st.Running, st.Port, st.Version = true, port, health.Version

		sessions, err := fetchSessions(ctx, client, port)
		if err != nil {
			return st // the project runs; its sessions stay unread
		}
		st.Sessions, st.sessionsRead = sessions, true
		for _, s := range sessions {
			switch s.State {
			case "working":
				st.Working++
			case "waiting":
				st.Waiting++
			case "failed":
				st.Failed++
			}
		}
		return st
	}
}

func fetchSessions(ctx context.Context, client *http.Client, port int) ([]Session, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/claude-sessions", port), nil)
	if err != nil {
		return nil, fmt.Errorf("build the sessions request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get the sessions: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get the sessions: unexpected status %s", resp.Status)
	}
	var body struct {
		Sessions []Session `json:"sessions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode the sessions: %w", err)
	}
	return body.Sessions, nil
}

// Diff returns a notification for each session of next, in its order, that
// became waiting or failed since prev; a session absent from prev counts as
// different. The first read of a project (first) notifies nothing.
func Diff(prev, next ProjectState, first bool) []Notification {
	if first {
		return nil
	}
	before := make(map[string]string, len(prev.Sessions))
	for _, s := range prev.Sessions {
		before[s.SessionID] = s.State
	}
	var out []Notification
	for _, s := range next.Sessions {
		if s.State != "waiting" && s.State != "failed" {
			continue
		}
		if was, ok := before[s.SessionID]; ok && was == s.State {
			continue
		}
		text := WaitingText(s)
		if s.State == "failed" {
			text = FailureText(s.Error)
		}
		label := s.TerminalLabel
		if label == "" {
			label = "Relácia"
		}
		out = append(out, Notification{
			ID:         next.Root + "|" + s.SessionID + "|" + s.State,
			Root:       next.Root,
			TerminalID: s.TerminalID,
			Title:      "Stratus · " + next.Name,
			Body:       label + ": " + text,
		})
	}
	return out
}

// WaitingText says why a waiting session waits, with the message of Claude
// Code appended except for idle_prompt, whose message is generic.
func WaitingText(s Session) string {
	var text string
	switch s.WaitingType {
	case "permission_prompt":
		text = "žiadosť o povolenie"
	case "idle_prompt":
		return "čaká na tvoju odpoveď"
	case "elicitation_dialog", "elicitation_url_dialog":
		text = "otázka z nástroja MCP"
	case "agent_needs_input":
		text = "agent potrebuje odpoveď"
	case "ask_user_question":
		text = "otázka"
	default:
		text = "čaká na teba"
	}
	if s.Message != "" {
		text += " — " + s.Message
	}
	return text
}

// FailureText says why a session ended with an error, given the StopFailure
// error code.
func FailureText(code string) string {
	switch code {
	case "":
		return "Relácia skončila chybou."
	case "rate_limit":
		return "Minul sa limit používania alebo rýchlosti (rate_limit)."
	case "billing_error":
		return "Problém s platbou alebo kreditom (billing_error)."
	case "authentication_failed":
		return "Prihlásenie do Claude zlyhalo (authentication_failed)."
	case "server_error":
		return "Chyba na strane Anthropic (server_error)."
	default:
		return "Relácia skončila chybou (" + code + ")."
	}
}

// Watcher polls the projects and publishes their state.
//
// OnChange and OnNotify run on the goroutine that triggered them, never while
// the Watcher's state lock is held, so they may call Snapshot; they must not
// call SetStarting or SetError. They must not modify the slice OnChange gets.
// Publications are serialized: OnChange never receives an older snapshot after
// a newer one. Nil callbacks are skipped.
type Watcher struct {
	Fetch    Fetch
	Projects func() []projects.Project
	Interval time.Duration // 0: 2 s
	// OnChange gets the full snapshot after the first round and afterwards
	// whenever it differs from the last one published, and at once after a
	// SetStarting or SetError that changed something.
	OnChange func([]ProjectState)
	// OnNotify gets each notification of a round after that round's OnChange.
	OnNotify func(Notification)

	mu       sync.Mutex
	states   map[string]ProjectState // by root: the last fetched state
	baseline map[string]ProjectState // by root: the last state that was running with its sessions read
	starting map[string]bool
	errors   map[string]string

	pubMu     sync.Mutex // serializes publications; guards the fields below
	published []ProjectState
	roundDone bool // a round has published
}

// Run polls at once and then every Interval until ctx ends. Rounds never
// overlap.
func (w *Watcher) Run(ctx context.Context) {
	interval := w.Interval
	if interval <= 0 {
		interval = defaultInterval
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		w.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// round fetches every project in parallel, each with its own timeout, stores
// the results, publishes the snapshot and then the notifications.
func (w *Watcher) round(ctx context.Context) {
	list := w.Projects()
	results := make([]ProjectState, len(list))
	var wg sync.WaitGroup
	for i, p := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
			defer cancel()
			results[i] = w.Fetch(fctx, p)
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return // the results of a cancelled round say nothing about the servers
	}

	var notes []Notification
	w.mu.Lock()
	states := make(map[string]ProjectState, len(list))
	baseline := make(map[string]ProjectState, len(list))
	for i, p := range list {
		st := results[i]
		st.Root, st.Name = p.Root, p.Name
		states[p.Root] = st
		prev, had := w.baseline[p.Root]
		if had {
			baseline[p.Root] = prev
		}
		if st.Running {
			delete(w.errors, p.Root)
		}
		if st.Running && st.sessionsRead {
			notes = append(notes, Diff(prev, st, !had)...)
			baseline[p.Root] = st
		}
	}
	w.states, w.baseline = states, baseline
	w.mu.Unlock()

	w.publish(true)
	if w.OnNotify != nil {
		for _, n := range notes {
			w.OnNotify(n)
		}
	}
}

// Snapshot returns the state of every listed project, in the order of
// Projects: its last fetched state (before its first fetch only Root and Name)
// with Starting and Error merged. Sessions is never nil.
func (w *Watcher) Snapshot() []ProjectState {
	list := w.Projects()
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]ProjectState, 0, len(list))
	for _, p := range list {
		st := w.states[p.Root]
		st.Root, st.Name = p.Root, p.Name
		st.Starting = w.starting[p.Root]
		st.Error = w.errors[p.Root]
		st.Sessions = append([]Session{}, st.Sessions...)
		out = append(out, st)
	}
	return out
}

// SetStarting marks root's server as being started and publishes at once when
// that changes the snapshot.
func (w *Watcher) SetStarting(root string, on bool) {
	w.mu.Lock()
	if w.starting[root] == on {
		w.mu.Unlock()
		return
	}
	if on {
		if w.starting == nil {
			w.starting = make(map[string]bool)
		}
		w.starting[root] = true
	} else {
		delete(w.starting, root)
	}
	w.mu.Unlock()
	w.publish(false)
}

// SetError records why root's server did not start, until a fetch finds the
// project running; an empty msg clears it. It publishes at once when that
// changes the snapshot.
func (w *Watcher) SetError(root, msg string) {
	w.mu.Lock()
	if w.errors[root] == msg {
		w.mu.Unlock()
		return
	}
	if msg == "" {
		delete(w.errors, root)
	} else {
		if w.errors == nil {
			w.errors = make(map[string]string)
		}
		w.errors[root] = msg
	}
	w.mu.Unlock()
	w.publish(false)
}

// publish hands OnChange the current snapshot when it differs from the last
// one published; the first round (fromRound) publishes it in any case. The
// snapshot is taken under pubMu, so a later publication never carries an older
// state.
func (w *Watcher) publish(fromRound bool) {
	w.pubMu.Lock()
	defer w.pubMu.Unlock()
	snap := w.Snapshot()
	first := fromRound && !w.roundDone
	if fromRound {
		w.roundDone = true
	}
	if !first && w.published != nil && reflect.DeepEqual(snap, w.published) {
		return
	}
	w.published = slices.Clone(snap)
	if w.OnChange != nil {
		w.OnChange(snap)
	}
}
