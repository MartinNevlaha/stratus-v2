package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/projects"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/servers"
)

const deadline = 5 * time.Second

func session(id, state string) Session {
	return Session{SessionID: id, TerminalID: "t-" + id, State: state}
}

func stateWith(root string, sessions ...Session) ProjectState {
	st := ProjectState{Root: root, Name: "shop", Sessions: sessions}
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

// readState is a project that runs and whose sessions were read.
func readState(root string, sessions ...Session) ProjectState {
	st := stateWith(root, sessions...)
	st.Running = true
	st.sessionsRead = true
	return st
}

func TestDiff_FirstPollNeverNotifies(t *testing.T) {
	next := stateWith("/p/shop", session("a", "waiting"), session("b", "failed"))
	if got := Diff(ProjectState{}, next, true); len(got) != 0 {
		t.Errorf("Diff on the first poll = %v, want none", got)
	}
}

func TestDiff_NotifiesOnceWhenSessionStartsWaiting(t *testing.T) {
	idle := stateWith("/p/shop", session("a", "idle"))
	waiting := session("a", "waiting")
	waiting.WaitingType = "permission_prompt"
	waiting.TerminalLabel = "Vedenie"
	waiting.Message = "Claude needs your permission to use Bash"
	next := stateWith("/p/shop", waiting)

	got := Diff(idle, next, false)
	want := []Notification{{
		ID:         "/p/shop|a|waiting",
		Root:       "/p/shop",
		TerminalID: "t-a",
		Title:      "Stratus · shop",
		Body:       "Vedenie: žiadosť o povolenie — Claude needs your permission to use Bash",
	}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("Diff idle→waiting = %+v, want %+v", got, want)
	}

	again := waiting
	again.Message = "a different message"
	if got := Diff(next, stateWith("/p/shop", again), false); len(got) != 0 {
		t.Errorf("Diff waiting→waiting with a new message = %v, want none", got)
	}
}

func TestDiff_AbsentSessionCountsAsDifferent(t *testing.T) {
	got := Diff(stateWith("/p/shop"), stateWith("/p/shop", session("a", "waiting")), false)
	if len(got) != 1 || got[0].Body != "Relácia: čaká na teba" {
		t.Errorf("Diff for a new waiting session = %+v, want one notification with the default label and text", got)
	}
}

func TestDiff_StopFailureRateLimit(t *testing.T) {
	failed := session("a", "failed")
	failed.TerminalLabel = "Vedenie"
	failed.Error = "rate_limit"

	got := Diff(stateWith("/p/shop", session("a", "working")), stateWith("/p/shop", failed), false)
	if len(got) != 1 {
		t.Fatalf("Diff working→failed = %v, want one notification", got)
	}
	if want := "Vedenie: Minul sa limit používania alebo rýchlosti (rate_limit)."; got[0].Body != want {
		t.Errorf("Body = %q, want %q", got[0].Body, want)
	}
	if want := "/p/shop|a|failed"; got[0].ID != want {
		t.Errorf("ID = %q, want %q", got[0].ID, want)
	}
}

func TestDiff_FollowsSessionOrderOfNext(t *testing.T) {
	next := stateWith("/p/shop", session("b", "waiting"), session("a", "waiting"))
	got := Diff(stateWith("/p/shop"), next, false)
	if len(got) != 2 || got[0].TerminalID != "t-b" || got[1].TerminalID != "t-a" {
		t.Errorf("Diff order = %+v, want b then a", got)
	}
}

func TestWaitingText_PermissionPromptAddsMessage(t *testing.T) {
	s := Session{WaitingType: "permission_prompt", Message: "Claude needs your permission to use Bash"}
	want := "žiadosť o povolenie — Claude needs your permission to use Bash"
	if got := WaitingText(s); got != want {
		t.Errorf("WaitingText = %q, want %q", got, want)
	}
}

func TestWaitingText_IdlePromptOmitsMessage(t *testing.T) {
	s := Session{WaitingType: "idle_prompt", Message: "Claude is waiting for your input"}
	if got, want := WaitingText(s), "čaká na tvoju odpoveď"; got != want {
		t.Errorf("WaitingText = %q, want %q", got, want)
	}
}

func TestWaitingText_TypesAndFallback(t *testing.T) {
	for typ, want := range map[string]string{
		"elicitation_dialog":     "otázka z nástroja MCP",
		"elicitation_url_dialog": "otázka z nástroja MCP",
		"agent_needs_input":      "agent potrebuje odpoveď",
		"ask_user_question":      "otázka",
		"something_new":          "čaká na teba",
		"":                       "čaká na teba",
	} {
		if got := WaitingText(Session{WaitingType: typ}); got != want {
			t.Errorf("WaitingText(%q) = %q, want %q", typ, got, want)
		}
	}
}

func TestFailureText_KnownCodes(t *testing.T) {
	for code, want := range map[string]string{
		"rate_limit":            "Minul sa limit používania alebo rýchlosti (rate_limit).",
		"billing_error":         "Problém s platbou alebo kreditom (billing_error).",
		"authentication_failed": "Prihlásenie do Claude zlyhalo (authentication_failed).",
		"server_error":          "Chyba na strane Anthropic (server_error).",
	} {
		if got := FailureText(code); got != want {
			t.Errorf("FailureText(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestFailureText_UnknownAndEmpty(t *testing.T) {
	if got, want := FailureText("max_output_tokens"), "Relácia skončila chybou (max_output_tokens)."; got != want {
		t.Errorf("FailureText(unknown) = %q, want %q", got, want)
	}
	if got, want := FailureText(""), "Relácia skončila chybou."; got != want {
		t.Errorf("FailureText(empty) = %q, want %q", got, want)
	}
}

// newWatcher returns a Watcher over one project whose Fetch answers with
// *state, and records what it notifies. Tests drive it with round.
func newWatcher(state *ProjectState) (*Watcher, *[]Notification) {
	var notes []Notification
	w := &Watcher{
		Fetch:    func(context.Context, projects.Project) ProjectState { return *state },
		Projects: func() []projects.Project { return []projects.Project{{Root: "/p/shop", Name: "shop"}} },
		OnNotify: func(n Notification) { notes = append(notes, n) },
	}
	return w, &notes
}

func TestWatcher_PublishesChangesAndNotifications(t *testing.T) {
	var calls atomic.Int64
	enough := make(chan struct{})
	w := &Watcher{
		Fetch: func(context.Context, projects.Project) ProjectState {
			switch n := calls.Add(1); {
			case n == 1:
				return readState("/p/shop", session("a", "idle"))
			case n == 6:
				close(enough)
				fallthrough
			default:
				return readState("/p/shop", session("a", "waiting"))
			}
		},
		Projects: func() []projects.Project { return []projects.Project{{Root: "/p/shop", Name: "shop"}} },
		Interval: 10 * time.Millisecond,
	}
	changes := make(chan []ProjectState, 100)
	notes := make(chan Notification, 100)
	w.OnChange = func(s []ProjectState) { changes <- s }
	w.OnNotify = func(n Notification) { notes <- n }

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()

	first := <-orDeadline(t, changes)
	if len(first) != 1 || first[0].Waiting != 0 || first[0].Running != true {
		t.Errorf("first change = %+v, want the idle project", first)
	}
	for snap := first; snap[0].Waiting != 1; {
		snap = <-orDeadline(t, changes)
	}
	select {
	case <-enough:
	case <-time.After(deadline):
		t.Fatal("watcher did not keep polling")
	}
	cancel()
	<-done

	close(notes)
	var got []Notification
	for n := range notes {
		got = append(got, n)
	}
	if len(got) != 1 || got[0].ID != "/p/shop|a|waiting" {
		t.Errorf("notifications = %+v, want exactly one for session a waiting", got)
	}
}

// orDeadline turns a receive into one that fails the test after deadline.
func orDeadline[T any](t *testing.T, ch <-chan T) <-chan T {
	t.Helper()
	out := make(chan T, 1)
	go func() {
		select {
		case v := <-ch:
			out <- v
		case <-time.After(deadline):
			t.Error("timed out waiting for the watcher")
			var zero T
			out <- zero
		}
	}()
	return out
}

func TestWatcher_ServerRestartDoesNotRenotify(t *testing.T) {
	state := readState("/p/shop", session("a", "waiting"))
	w, notes := newWatcher(&state)
	ctx := context.Background()

	w.round(ctx) // first read: baseline, no notification
	state = ProjectState{Root: "/p/shop", Name: "shop"}
	w.round(ctx) // update restart: the server does not answer
	state = readState("/p/shop", session("a", "waiting"))
	w.round(ctx)

	if len(*notes) != 0 {
		t.Errorf("notifications after a server restart = %+v, want none", *notes)
	}
}

func TestWatcher_UnreadSessionsKeepBaseline(t *testing.T) {
	state := readState("/p/shop", session("a", "waiting"))
	w, notes := newWatcher(&state)
	ctx := context.Background()

	w.round(ctx)
	state = ProjectState{Root: "/p/shop", Name: "shop", Running: true} // answers, sessions unreadable
	w.round(ctx)
	state = readState("/p/shop", session("a", "waiting"))
	w.round(ctx)

	if len(*notes) != 0 {
		t.Errorf("notifications after an unread poll = %+v, want none", *notes)
	}
}

func TestWatcher_ProjectStartedLaterStartsFromItsFirstRead(t *testing.T) {
	state := ProjectState{Root: "/p/shop", Name: "shop"} // not running
	w, notes := newWatcher(&state)
	ctx := context.Background()

	w.round(ctx)
	state = readState("/p/shop", session("a", "waiting")) // first read: waiting already
	w.round(ctx)
	if len(*notes) != 0 {
		t.Fatalf("notifications at the first read = %+v, want none", *notes)
	}
	state = readState("/p/shop", session("a", "waiting"), session("b", "waiting"))
	w.round(ctx)
	if len(*notes) != 1 || (*notes)[0].TerminalID != "t-b" {
		t.Errorf("notifications for a new waiting session = %+v, want one for b", *notes)
	}
}

func TestWatcher_OnNotifyComesAfterOnChange(t *testing.T) {
	state := readState("/p/shop", session("a", "idle"))
	w, _ := newWatcher(&state)
	var order []string
	w.OnChange = func([]ProjectState) { order = append(order, "change") }
	w.OnNotify = func(Notification) { order = append(order, "notify") }
	ctx := context.Background()

	w.round(ctx)
	state = readState("/p/shop", session("a", "waiting"))
	w.round(ctx)

	if got, want := strings.Join(order, ","), "change,change,notify"; got != want {
		t.Errorf("callback order = %s, want %s", got, want)
	}
}

func TestWatcher_OnChangeOnlyWhenSnapshotDiffers(t *testing.T) {
	state := readState("/p/shop", session("a", "idle"))
	w, _ := newWatcher(&state)
	var changes int
	w.OnChange = func([]ProjectState) { changes++ }
	ctx := context.Background()

	w.round(ctx)
	w.round(ctx)
	if changes != 1 {
		t.Errorf("OnChange calls after two equal rounds = %d, want 1", changes)
	}
	state = readState("/p/shop", session("a", "working"))
	w.round(ctx)
	if changes != 2 {
		t.Errorf("OnChange calls after a change = %d, want 2", changes)
	}
}

func TestWatcher_FirstRoundPublishesEvenAfterSetStarting(t *testing.T) {
	state := ProjectState{Root: "/p/shop", Name: "shop"}
	w, _ := newWatcher(&state)
	var changes []ProjectState
	w.OnChange = func(s []ProjectState) { changes = append(changes, s...) }

	w.SetStarting("/p/shop", true)
	if len(changes) != 1 || !changes[0].Starting {
		t.Fatalf("changes after SetStarting = %+v, want one with Starting", changes)
	}
	w.round(context.Background())
	if len(changes) != 2 {
		t.Errorf("changes after the first round = %d, want 2 (the first round always publishes)", len(changes))
	}
}

func TestWatcher_SetStartingPublishesAtOnce(t *testing.T) {
	state := ProjectState{Root: "/p/shop", Name: "shop"}
	w, _ := newWatcher(&state)
	changes := make(chan []ProjectState, 10)
	w.OnChange = func(s []ProjectState) { changes <- s }

	w.SetStarting("/p/shop", true)
	select {
	case s := <-changes:
		if len(s) != 1 || !s[0].Starting || s[0].Root != "/p/shop" {
			t.Errorf("published %+v, want the project with Starting", s)
		}
	default:
		t.Fatal("SetStarting did not publish")
	}
	w.SetStarting("/p/shop", true)
	select {
	case s := <-changes:
		t.Errorf("SetStarting without a change published %+v", s)
	default:
	}
	if !w.Snapshot()[0].Starting {
		t.Error("Snapshot lost Starting")
	}
}

func TestWatcher_SetErrorClearedOnceProjectRuns(t *testing.T) {
	state := ProjectState{Root: "/p/shop", Name: "shop"}
	w, _ := newWatcher(&state)
	ctx := context.Background()

	w.SetError("/p/shop", "boom")
	w.round(ctx)
	if got := w.Snapshot()[0].Error; got != "boom" {
		t.Errorf("Error while not running = %q, want boom", got)
	}
	state = readState("/p/shop")
	w.round(ctx)
	if got := w.Snapshot()[0].Error; got != "" {
		t.Errorf("Error once running = %q, want cleared", got)
	}
}

func TestWatcher_SnapshotFollowsProjects(t *testing.T) {
	var mu sync.Mutex
	list := []projects.Project{{Root: "/p/a", Name: "a"}, {Root: "/p/b", Name: "b"}}
	w := &Watcher{
		Fetch: func(_ context.Context, p projects.Project) ProjectState {
			return readState(p.Root, session("s", "working"))
		},
		Projects: func() []projects.Project {
			mu.Lock()
			defer mu.Unlock()
			return append([]projects.Project(nil), list...)
		},
	}
	ctx := context.Background()

	before := w.Snapshot() // before the first round: only Root and Name
	if len(before) != 2 || before[0].Running || before[0].Name != "a" {
		t.Fatalf("Snapshot before a round = %+v", before)
	}
	w.round(ctx)
	if got := w.Snapshot(); len(got) != 2 || got[1].Root != "/p/b" || got[1].Working != 1 {
		t.Fatalf("Snapshot after a round = %+v", got)
	}

	mu.Lock()
	list = list[:1]
	mu.Unlock()
	if got := w.Snapshot(); len(got) != 1 || got[0].Root != "/p/a" {
		t.Errorf("Snapshot after removing b = %+v, want only a", got)
	}
	w.round(ctx) // drops b's stored state

	mu.Lock()
	list = append(list, projects.Project{Root: "/p/b", Name: "b"})
	mu.Unlock()
	if got := w.Snapshot(); len(got) != 2 || got[1].Running || got[1].Working != 0 {
		t.Errorf("Snapshot of a re-added project = %+v, want no stored state", got[1])
	}
}

func TestWatcher_SnapshotSessionsNeverNil(t *testing.T) {
	w := &Watcher{
		Fetch:    func(context.Context, projects.Project) ProjectState { return ProjectState{} },
		Projects: func() []projects.Project { return []projects.Project{{Root: "/p/shop", Name: "shop"}} },
	}
	check := func(when string) {
		t.Helper()
		data, err := json.Marshal(w.Snapshot())
		if err != nil {
			t.Fatalf("marshal %s: %v", when, err)
		}
		if !strings.Contains(string(data), `"sessions":[]`) {
			t.Errorf("snapshot %s = %s, want sessions []", when, data)
		}
	}
	check("before a round")
	w.round(context.Background())
	check("after a round")
}

func TestWatcher_NilCallbacksAreSkipped(t *testing.T) {
	state := readState("/p/shop", session("a", "idle"))
	w, _ := newWatcher(&state)
	w.OnNotify = nil
	w.round(context.Background())
	state = readState("/p/shop", session("a", "waiting"))
	w.round(context.Background()) // must not panic without OnChange or OnNotify
}

func TestWatcher_RunGivesEachProjectATimeout(t *testing.T) {
	got := make(chan time.Duration, 1)
	w := &Watcher{
		Fetch: func(ctx context.Context, p projects.Project) ProjectState {
			if dl, ok := ctx.Deadline(); ok {
				select {
				case got <- time.Until(dl):
				default:
				}
			}
			return ProjectState{Root: p.Root}
		},
		Projects: func() []projects.Project { return []projects.Project{{Root: "/p/shop", Name: "shop"}} },
	}
	w.round(context.Background())
	select {
	case d := <-got:
		if d <= 0 || d > 1500*time.Millisecond {
			t.Errorf("time left for a fetch = %s, want within (0, 1.5s]", d)
		}
	default:
		t.Error("fetch ran without a deadline")
	}
}

// fakeServer serves /api/health and /api/claude-sessions of one project.
func fakeServer(t *testing.T, sessions http.HandlerFunc) (*servers.Manager, projects.Project) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","version":"0.26.1"}`))
	})
	if sessions != nil {
		mux.HandleFunc("/api/claude-sessions", sessions)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse %s: %v", srv.URL, err)
	}
	m := &servers.Manager{
		Stratus: "/opt/stratus/stratus",
		Run: func(_ context.Context, _ string, args ...string) (string, error) {
			if len(args) != 1 || args[0] != "port" {
				return "", fmt.Errorf("unexpected stratus %q", args)
			}
			return u.Port(), nil
		},
	}
	return m, projects.Project{Root: t.TempDir(), Name: "shop"}
}

func TestFetchFrom_CountsStates(t *testing.T) {
	m, p := fakeServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"sessions":[
			{"session_id":"a","terminal_id":"t1","state":"working"},
			{"session_id":"b","terminal_id":"t2","state":"waiting","waiting_type":"idle_prompt","terminal_label":"Vedenie"},
			{"session_id":"c","terminal_id":"t3","state":"waiting"},
			{"session_id":"d","terminal_id":"t4","state":"failed","error":"rate_limit"},
			{"session_id":"e","terminal_id":"t5","state":"idle"}]}`))
	})
	got := FetchFrom(m, nil)(context.Background(), p)

	if !got.Running || got.Version != "0.26.1" || got.Name != "shop" || got.Root != p.Root {
		t.Errorf("state = %+v, want a running shop at version 0.26.1", got)
	}
	if want, err := m.Port(context.Background(), p.Root); err != nil || got.Port != want {
		t.Errorf("Port = %d, want %d (err %v)", got.Port, want, err)
	}
	if got.Working != 1 || got.Waiting != 2 || got.Failed != 1 {
		t.Errorf("counts = %d/%d/%d, want working 1, waiting 2, failed 1", got.Working, got.Waiting, got.Failed)
	}
	if len(got.Sessions) != 5 || got.Sessions[1].TerminalLabel != "Vedenie" || got.Sessions[3].Error != "rate_limit" {
		t.Errorf("Sessions = %+v, want the five sessions decoded", got.Sessions)
	}
	if !got.sessionsRead {
		t.Error("sessionsRead = false after a 200 answer")
	}
}

func TestFetchFrom_FailedProbeIsNotRunning(t *testing.T) {
	m := &servers.Manager{
		Stratus: "/opt/stratus/stratus",
		Run: func(context.Context, string, ...string) (string, error) {
			return "", fmt.Errorf("no port")
		},
	}
	got := FetchFrom(m, nil)(context.Background(), projects.Project{Root: t.TempDir(), Name: "shop"})
	if got.Running || got.sessionsRead || got.Name != "shop" {
		t.Errorf("state = %+v, want a stopped shop", got)
	}
}

func TestFetchFrom_SessionsNotFoundStillRunning(t *testing.T) {
	m, p := fakeServer(t, nil) // v0.26.0 has no such route
	got := FetchFrom(m, nil)(context.Background(), p)
	if !got.Running || got.Working != 0 || got.Waiting != 0 || got.Failed != 0 || got.sessionsRead {
		t.Errorf("state = %+v, want running with zero counts and unread sessions", got)
	}
}

func TestFetchFrom_UndecodableSessionsAreUnread(t *testing.T) {
	m, p := fakeServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`not json`)) })
	got := FetchFrom(m, nil)(context.Background(), p)
	if !got.Running || got.sessionsRead {
		t.Errorf("state = %+v, want running with unread sessions", got)
	}
}

func withAlerts(st ProjectState, alerts ...Alert) ProjectState {
	st.Alerts = alerts
	return st
}

func TestDiff_NewAlertNotifiesOnce(t *testing.T) {
	prev := stateWith("/p/shop")
	over := Alert{ID: "session_cost:s1", Scope: "project", Text: "Vedenie: cena relácie 12,40 $ prekročila prah 10 $.", TerminalID: "t1"}
	next := withAlerts(stateWith("/p/shop"), over)

	got := Diff(prev, next, false)
	want := Notification{ID: "/p/shop|session_cost:s1", Root: "/p/shop", TerminalID: "t1", Title: "Stratus · shop", Body: over.Text}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("Diff with a new alert = %+v, want %+v", got, want)
	}
	if again := Diff(next, withAlerts(stateWith("/p/shop"), over), false); len(again) != 0 {
		t.Errorf("Diff with the same alert again = %+v, want none", again)
	}
}

func TestDiff_AccountAlertIDHasNoRoot(t *testing.T) {
	five := Alert{ID: "five_hour:1766000000", Scope: "account", Text: "5-hodinové okno predplatného je na 82 % (prah 80 %)."}
	got := Diff(stateWith("/p/shop"), withAlerts(stateWith("/p/shop"), five), false)
	if len(got) != 1 || got[0].ID != "five_hour:1766000000" || got[0].Body != five.Text || got[0].Root != "/p/shop" {
		t.Fatalf("Diff with an account alert = %+v, want one with the ID of the alert alone", got)
	}
}

func TestDiff_FirstReadSendsNoAlert(t *testing.T) {
	next := withAlerts(stateWith("/p/shop"), Alert{ID: "session_cost:s1", Scope: "project", Text: "x"})
	if got := Diff(ProjectState{}, next, true); len(got) != 0 {
		t.Errorf("Diff on the first read = %+v, want none", got)
	}
}

func TestWatcher_AccountAlertNotifiesOnceAcrossProjects(t *testing.T) {
	five := Alert{ID: "five_hour:1766000000", Scope: "account", Text: "5-hodinové okno predplatného je na 82 % (prah 80 %)."}
	states := map[string]ProjectState{
		"/p/shop": readState("/p/shop"),
		"/p/blog": readState("/p/blog"),
	}
	var notes []Notification
	w := &Watcher{
		Fetch: func(_ context.Context, p projects.Project) ProjectState { return states[p.Root] },
		Projects: func() []projects.Project {
			return []projects.Project{{Root: "/p/shop", Name: "shop"}, {Root: "/p/blog", Name: "blog"}}
		},
		OnNotify: func(n Notification) { notes = append(notes, n) },
	}
	ctx := context.Background()
	w.round(ctx) // first read of both

	for root, st := range states {
		states[root] = withAlerts(st, five)
	}
	w.round(ctx)
	if len(notes) != 1 || notes[0].ID != five.ID {
		t.Fatalf("notifications for an alert of the account in two projects = %+v, want one", notes)
	}

	// A project alert with the same text in both projects is per project; and the account alert
	// is not sent again when it comes back after a gap.
	project := Alert{ID: "session_cost:s1", Scope: "project", Text: "x"}
	for root, st := range states {
		states[root] = withAlerts(st, five, project)
	}
	w.round(ctx)
	if len(notes) != 3 {
		t.Fatalf("notifications after a project alert in both projects = %+v, want 3 in all", notes)
	}
	for root, st := range states {
		states[root] = withAlerts(st)
	}
	w.round(ctx)
	for root, st := range states {
		states[root] = withAlerts(st, five)
	}
	w.round(ctx)
	if len(notes) != 3 {
		t.Errorf("notifications after the account alert came back = %+v, want no more", notes)
	}
}

func TestFetchFrom_ReadsAlerts(t *testing.T) {
	m, p := fakeServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"sessions":[],"alerts":[{"id":"session_cost:s1","kind":"session_cost","scope":"project","text":"x","session_id":"s1","terminal_id":"t1"}]}`))
	})
	got := FetchFrom(m, nil)(context.Background(), p)
	if len(got.Alerts) != 1 || got.Alerts[0] != (Alert{ID: "session_cost:s1", Scope: "project", Text: "x", TerminalID: "t1"}) {
		t.Errorf("alerts = %+v, want the one the server reported", got.Alerts)
	}
}
