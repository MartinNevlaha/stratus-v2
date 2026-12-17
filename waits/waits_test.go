package waits

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock returns a strictly increasing time so IDs and CreatedAt differ.
func fakeClock() func() time.Time {
	var mu sync.Mutex
	t := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		t = t.Add(time.Millisecond)
		return t
	}
}

func newStore() *Store { return NewStore(fakeClock()) }

func oneQ(text string) []Question {
	return []Question{{
		Question: text,
		Header:   "H",
		Options:  []Option{{Label: "A", Description: "a"}, {Label: "B", Description: "b"}},
	}}
}

func mustOpen(t *testing.T, s *Store, session, agent string, qs []Question) Wait {
	t.Helper()
	w, err := s.OpenQuestion(session, agent, "term-1", qs, true)
	if err != nil {
		t.Fatalf("OpenQuestion: %v", err)
	}
	return w
}

type awaitOut struct {
	res Result
	err error
}

func startAwait(ctx context.Context, s *Store, id string, timeout time.Duration) <-chan awaitOut {
	ch := make(chan awaitOut, 1)
	go func() {
		r, err := s.Await(ctx, id, timeout)
		ch <- awaitOut{r, err}
	}()
	return ch
}

func recv(t *testing.T, ch <-chan awaitOut) awaitOut {
	t.Helper()
	select {
	case o := <-ch:
		return o
	case <-time.After(2 * time.Second):
		t.Fatal("Await did not return")
		return awaitOut{}
	}
}

// waitBlocked gives a started Await goroutine time to block.
func waitBlocked() { time.Sleep(30 * time.Millisecond) }

// waitAwaiters blocks until n Awaits have registered with the store, so a test
// can act on a wait knowing its Await is already waiting.
func waitAwaiters(t *testing.T, s *Store, n int32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for s.awaiting.Load() < n {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d awaiters registered", s.awaiting.Load(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func stateOf(t *testing.T, s *Store, id string) string {
	t.Helper()
	for _, w := range s.List() {
		if w.ID == id {
			return w.State
		}
	}
	t.Fatalf("wait %s not in List", id)
	return ""
}

func TestStoreOpenQuestion_Validates(t *testing.T) {
	s := newStore()
	five := []Question{{Question: "1"}, {Question: "2"}, {Question: "3"}, {Question: "4"}, {Question: "5"}}
	cases := map[string][]Question{
		"zero":      nil,
		"five":      five,
		"empty":     {{Question: ""}},
		"blank":     {{Question: "   "}},
		"duplicate": {{Question: "same"}, {Question: "same"}},
	}
	for name, qs := range cases {
		if _, err := s.OpenQuestion("s", "", "t", qs, true); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if got := len(s.List()); got != 0 {
		t.Errorf("invalid opens left %d waits", got)
	}
}

func TestStoreOpenQuestion_StateAndID(t *testing.T) {
	s := newStore()
	held, err := s.OpenQuestion("s", "a", "t", oneQ("q1"), true)
	if err != nil {
		t.Fatal(err)
	}
	term, err := s.OpenQuestion("s", "a", "t", oneQ("q2"), false)
	if err != nil {
		t.Fatal(err)
	}
	if held.State != "held" || term.State != "terminal" {
		t.Errorf("states = %q, %q", held.State, term.State)
	}
	if held.Kind != "question" || held.SessionID != "s" || held.AgentID != "a" || held.TerminalID != "t" {
		t.Errorf("fields wrong: %+v", held)
	}
	re := regexp.MustCompile(`^w-\d+-[0-9a-f]{4}$`)
	if !re.MatchString(held.ID) || !re.MatchString(term.ID) || held.ID == term.ID {
		t.Errorf("ids %q %q", held.ID, term.ID)
	}
	if _, err := time.Parse(time.RFC3339, held.CreatedAt); err != nil || !strings.HasSuffix(held.CreatedAt, "Z") {
		t.Errorf("CreatedAt %q not RFC3339 UTC", held.CreatedAt)
	}
}

func TestStoreOpenPermission_TerminalAndDetailCut(t *testing.T) {
	s := newStore()
	detail := strings.Repeat("ž", 500)
	w := s.OpenPermission("s", "", "t", "Bash", detail)
	if w.Kind != "permission" || w.State != "terminal" || w.ToolName != "Bash" {
		t.Errorf("unexpected: %+v", w)
	}
	if got := len([]rune(w.Detail)); got != 300 {
		t.Errorf("detail runes = %d, want 300", got)
	}
	if l := s.List(); len(l) != 1 || l[0].ID != w.ID {
		t.Errorf("List = %+v", l)
	}
}

func TestStoreAwait_ReturnsAnswers(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Which?"))
	out := startAwait(context.Background(), s, w.ID, 2*time.Second)
	waitBlocked()
	if err := s.Answer(w.ID, map[string]string{"Which?": "A"}); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	o := recv(t, out)
	if o.err != nil || o.res.Released || o.res.Answers["Which?"] != "A" {
		t.Errorf("result = %+v err=%v", o.res, o.err)
	}
	if _, err := s.Await(context.Background(), w.ID, time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Await err = %v, want ErrNotFound (wait is gone)", err)
	}
}

func TestStoreAwait_AnsweredBeforeAwait(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Which?"))
	if err := s.Answer(w.ID, map[string]string{"Which?": "B"}); err != nil {
		t.Fatal(err)
	}
	if got := len(s.List()); got != 0 {
		t.Errorf("answered wait still listed (%d)", got)
	}
	r, err := s.Await(context.Background(), w.ID, time.Second)
	if err != nil || r.Released || r.Answers["Which?"] != "B" {
		t.Errorf("result = %+v err=%v", r, err)
	}
	if _, err := s.Await(context.Background(), w.ID, time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Errorf("Await after read err = %v, want ErrNotFound", err)
	}
}

func TestStoreAnswer_MultiSelectJoined(t *testing.T) {
	s := newStore()
	qs := oneQ("Pick")
	qs[0].MultiSelect = true
	w := mustOpen(t, s, "s", "", qs)
	if err := s.Answer(w.ID, map[string]string{"Pick": "A, B"}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Await(context.Background(), w.ID, time.Second)
	if err != nil || r.Answers["Pick"] != "A, B" {
		t.Errorf("answers = %+v err=%v", r.Answers, err)
	}
}

func TestStoreAnswer_MissingQuestionInvalid(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", []Question{{Question: "Q1"}, {Question: "Q2"}})
	bad := map[string]map[string]string{
		"missing":  {"Q1": "x"},
		"unknown":  {"Q1": "x", "Q2": "y", "Q3": "z"},
		"wrongkey": {"Q1": "x", "other": "y"},
		"empty":    {"Q1": "x", "Q2": ""},
		"blank":    {"Q1": "x", "Q2": "  \t"},
		"toolong":  {"Q1": "x", "Q2": strings.Repeat("a", 2001)},
		"nil":      nil,
	}
	for name, a := range bad {
		if err := s.Answer(w.ID, a); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if st := stateOf(t, s, w.ID); st != "held" {
		t.Errorf("invalid answers changed state to %q", st)
	}
	max := strings.Repeat("ž", 2000)
	if err := s.Answer(w.ID, map[string]string{"Q1": " x ", "Q2": max}); err != nil {
		t.Errorf("2000 runes should be accepted: %v", err)
	}
}

func TestStoreAnswer_UnknownID(t *testing.T) {
	s := newStore()
	if err := s.Answer("nope", map[string]string{"q": "a"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestStoreAnswer_TwiceNotHeld(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	if err := s.Answer(w.ID, map[string]string{"Q": "A"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Answer(w.ID, map[string]string{"Q": "B"}); !errors.Is(err, ErrNotHeld) {
		t.Errorf("err = %v, want ErrNotHeld", err)
	}
}

func TestStoreAwait_TimeoutReleases(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	r, err := s.Await(context.Background(), w.ID, 50*time.Millisecond)
	if err != nil || !r.Released || len(r.Answers) != 0 {
		t.Errorf("result = %+v err=%v", r, err)
	}
	if st := stateOf(t, s, w.ID); st != "terminal" {
		t.Errorf("state = %q, want terminal", st)
	}
}

func TestStoreAwait_ContextDoneGoesTerminal(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	ctx, cancel := context.WithCancel(context.Background())
	out := startAwait(ctx, s, w.ID, 5*time.Second)
	waitBlocked()
	cancel()
	o := recv(t, out)
	if !errors.Is(o.err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", o.err)
	}
	if o.res.Released || o.res.Answers != nil {
		t.Errorf("result should be zero, got %+v", o.res)
	}
	if st := stateOf(t, s, w.ID); st != "terminal" {
		t.Errorf("state = %q, want terminal", st)
	}
}

func TestStoreAwait_AlreadyTerminalReturnsAtOnce(t *testing.T) {
	s := newStore()
	w, err := s.OpenQuestion("s", "", "t", oneQ("Q"), false)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r, err := s.Await(context.Background(), w.ID, 5*time.Second)
	if err != nil || !r.Released {
		t.Errorf("result = %+v err=%v", r, err)
	}
	if time.Since(start) > time.Second {
		t.Error("Await on terminal wait blocked")
	}
}

func TestStoreAwait_UnknownID(t *testing.T) {
	s := newStore()
	if _, err := s.Await(context.Background(), "nope", time.Millisecond); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestStoreRelease_WakesAwait(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	out := startAwait(context.Background(), s, w.ID, 5*time.Second)
	waitBlocked()
	if err := s.Release(w.ID); err != nil {
		t.Fatal(err)
	}
	o := recv(t, out)
	if o.err != nil || !o.res.Released {
		t.Errorf("result = %+v err=%v", o.res, o.err)
	}
	if st := stateOf(t, s, w.ID); st != "terminal" {
		t.Errorf("state = %q", st)
	}
}

func TestStoreRelease_ThenAnswerNotHeld(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	if err := s.Release(w.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Answer(w.ID, map[string]string{"Q": "A"}); !errors.Is(err, ErrNotHeld) {
		t.Errorf("err = %v, want ErrNotHeld", err)
	}
	if err := s.Release(w.ID); err != nil {
		t.Errorf("second Release = %v, want nil", err)
	}
}

func TestStoreRelease_UnknownAndAnswered(t *testing.T) {
	s := newStore()
	if err := s.Release("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	if err := s.Answer(w.ID, map[string]string{"Q": "A"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(w.ID); err != nil {
		t.Errorf("Release on answered = %v, want nil", err)
	}
	r, err := s.Await(context.Background(), w.ID, time.Second)
	if err != nil || r.Released || r.Answers["Q"] != "A" {
		t.Errorf("answers lost after Release: %+v err=%v", r, err)
	}
}

func TestStoreCloseTool_AskUserQuestionClosesQuestion(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "ag", oneQ("Q"))
	s.CloseTool("s", "ag", "AskUserQuestion")
	if len(s.List()) != 0 {
		t.Errorf("question not closed: %+v", s.List())
	}
	if err := s.Release(w.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("closed wait Release err = %v", err)
	}
}

func TestStoreCloseTool_OtherToolKeepsQuestion(t *testing.T) {
	s := newStore()
	mustOpen(t, s, "s", "ag", oneQ("Q"))
	s.CloseTool("s", "ag", "Bash")
	if len(s.List()) != 1 {
		t.Errorf("question closed by unrelated tool")
	}
}

func TestStoreCloseTool_OtherAgentKeepsQuestion(t *testing.T) {
	s := newStore()
	mustOpen(t, s, "s", "ag1", oneQ("Q"))
	s.CloseTool("s", "ag2", "AskUserQuestion")
	s.CloseTool("other", "ag1", "AskUserQuestion")
	if len(s.List()) != 1 {
		t.Errorf("question of another agent/session was closed")
	}
}

func TestStoreCloseTool_PermissionClosesOnAnyTool(t *testing.T) {
	s := newStore()
	s.OpenPermission("s", "ag", "t", "Bash", "ls")
	keep := s.OpenPermission("s", "ag2", "t", "Bash", "ls")
	s.CloseTool("s", "ag", "Edit")
	l := s.List()
	if len(l) != 1 || l[0].ID != keep.ID {
		t.Errorf("List = %+v, want only the other agent's permission", l)
	}
}

func TestStoreCloseTurn_OnlyThatSession(t *testing.T) {
	s := newStore()
	mustOpen(t, s, "s1", "", oneQ("Q1"))
	subagent := mustOpen(t, s, "s1", "ag", oneQ("Q2"))
	other := mustOpen(t, s, "s2", "", oneQ("Q3"))
	s.CloseTurn("s1")
	got := map[string]bool{}
	for _, w := range s.List() {
		got[w.ID] = true
	}
	if len(got) != 2 || !got[subagent.ID] || !got[other.ID] {
		t.Errorf("remaining = %v", got)
	}
}

func TestStoreCloseSession_ClosesAgentsToo(t *testing.T) {
	s := newStore()
	mustOpen(t, s, "s1", "", oneQ("Q1"))
	mustOpen(t, s, "s1", "ag", oneQ("Q2"))
	s.OpenPermission("s1", "ag", "t", "Bash", "x")
	other := mustOpen(t, s, "s2", "", oneQ("Q3"))
	s.CloseSession("s1")
	l := s.List()
	if len(l) != 1 || l[0].ID != other.ID {
		t.Errorf("List = %+v", l)
	}
}

func TestStoreCloseTerminal_ClosesOnlyThatTerminal(t *testing.T) {
	s := newStore()
	var changes atomic.Int32
	s.SetOnChange(func() { changes.Add(1) })
	// mustOpen binds its questions to terminal "term-1".
	mustOpen(t, s, "s1", "", oneQ("Q1"))
	s.OpenPermission("s2", "ag", "term-1", "Bash", "x")
	keepPerm := s.OpenPermission("s3", "", "term-2", "Bash", "y")
	before := changes.Load()
	s.CloseTerminal("term-1")
	l := s.List()
	if len(l) != 1 || l[0].ID != keepPerm.ID {
		t.Errorf("List = %+v, want only the wait of term-2", l)
	}
	if got := changes.Load() - before; got != 1 {
		t.Errorf("onChange calls = %d, want 1", got)
	}
	s.CloseTerminal("term-1") // nothing left: no change callback
	if got := changes.Load() - before; got != 1 {
		t.Errorf("onChange after no-op close = %d, want 1", got)
	}
}

func TestStoreCloseTerminal_EmptyIDClosesNothing(t *testing.T) {
	s := newStore()
	s.OpenPermission("s", "", "", "Bash", "x")
	s.CloseTerminal("")
	if n := len(s.List()); n != 1 {
		t.Errorf("%d waits left, want 1", n)
	}
}

func TestStoreCloseTerminal_WakesHeldAwait(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	out := startAwait(context.Background(), s, w.ID, 5*time.Second)
	waitAwaiters(t, s, 1)
	s.CloseTerminal("term-1")
	if o := recv(t, out); o.err != nil || !o.res.Released {
		t.Errorf("result = %+v err=%v", o.res, o.err)
	}
}

func TestStoreCloseAgent_ClosesOnlyThatAgent(t *testing.T) {
	s := newStore()
	mustOpen(t, s, "s1", "", oneQ("main"))
	s.OpenPermission("s1", "ag1", "t", "Bash", "x")
	mustOpen(t, s, "s1", "ag1", oneQ("Q-ag1"))
	keepAgent := s.OpenPermission("s1", "ag2", "t", "Bash", "y")
	keepSession := s.OpenPermission("s2", "ag1", "t", "Bash", "z")
	s.CloseAgent("s1", "ag1")
	var ids []string
	for _, w := range s.List() {
		ids = append(ids, w.ID)
	}
	if len(ids) != 3 {
		t.Fatalf("List = %+v, want main wait, ag2 and other-session waits", s.List())
	}
	for _, w := range s.List() {
		if w.AgentID == "ag1" && w.SessionID == "s1" {
			t.Errorf("wait of closed agent left: %+v", w)
		}
	}
	found := map[string]bool{}
	for _, id := range ids {
		found[id] = true
	}
	if !found[keepAgent.ID] || !found[keepSession.ID] {
		t.Errorf("wrong waits kept: %v", ids)
	}
}

func TestStoreCloseAgent_EmptyAgentClosesNothing(t *testing.T) {
	s := newStore()
	mustOpen(t, s, "s", "", oneQ("main"))
	s.CloseAgent("s", "")
	if n := len(s.List()); n != 1 {
		t.Errorf("%d waits left, want 1 (main agent is not a subagent)", n)
	}
}

func TestStoreAwait_ClosedWhileAwaitingReleases(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	out := startAwait(context.Background(), s, w.ID, 5*time.Second)
	waitAwaiters(t, s, 1)
	s.CloseSession("s")
	o := recv(t, out)
	if o.err != nil || !o.res.Released {
		t.Errorf("result = %+v err=%v", o.res, o.err)
	}
}

func TestStoreList_OldestFirstAndCopies(t *testing.T) {
	s := newStore()
	a := mustOpen(t, s, "s", "", oneQ("A"))
	b := s.OpenPermission("s", "", "t", "Bash", "x")
	c := mustOpen(t, s, "s", "", oneQ("C"))
	l := s.List()
	if len(l) != 3 || l[0].ID != a.ID || l[1].ID != b.ID || l[2].ID != c.ID {
		t.Fatalf("order wrong: %+v", l)
	}
	l[0].Questions[0].Question = "mutated"
	l[0].Questions[0].Options[0].Label = "mutated"
	again := s.List()
	if again[0].Questions[0].Question != "A" || again[0].Questions[0].Options[0].Label != "A" {
		t.Error("List leaks internal state")
	}
}

func TestStoreAnnotate_SetsFlowFields(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	s.Annotate(w.ID, "f1", "Flow title")
	s.Annotate("nope", "x", "y") // must not panic
	l := s.List()
	if l[0].FlowID != "f1" || l[0].FlowTitle != "Flow title" {
		t.Errorf("flow fields: %+v", l[0])
	}
}

func TestStoreOnChange_CalledOnVisibleChanges(t *testing.T) {
	s := newStore()
	var n atomic.Int32
	s.SetOnChange(func() {
		// List takes the lock: calling it proves the callback runs outside it.
		_ = s.List()
		n.Add(1)
	})
	step := func(name string, want int32, f func()) {
		t.Helper()
		before := n.Load()
		f()
		if got := n.Load() - before; got != want {
			t.Errorf("%s: onChange calls = %d, want %d", name, got, want)
		}
	}
	var q1, q2, q3 Wait
	step("open", 1, func() { q1 = mustOpen(t, s, "s", "", oneQ("Q1")) })
	step("open permission", 1, func() { s.OpenPermission("s", "", "t", "Bash", "x") })
	step("annotate", 1, func() { s.Annotate(q1.ID, "f", "t") })
	step("release", 1, func() { _ = s.Release(q1.ID) })
	step("release again", 0, func() { _ = s.Release(q1.ID) })
	step("open2", 1, func() { q2 = mustOpen(t, s, "s", "", oneQ("Q2")) })
	step("answer", 1, func() { _ = s.Answer(q2.ID, map[string]string{"Q2": "A"}) })
	step("await reads answers", 0, func() { _, _ = s.Await(context.Background(), q2.ID, time.Second) })
	step("invalid answer", 0, func() { _ = s.Answer(q1.ID, map[string]string{}) })
	step("open3", 1, func() { q3 = mustOpen(t, s, "s", "", oneQ("Q3")) })
	step("timeout", 1, func() { _, _ = s.Await(context.Background(), q3.ID, 20*time.Millisecond) })
	step("close", 1, func() { s.CloseSession("s") })
	step("close nothing", 0, func() { s.CloseSession("s") })
}

func TestStore_ConcurrentAnswerAndClose(t *testing.T) {
	s := newStore()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		w := mustOpen(t, s, "s", "", oneQ("Q"))
		wg.Add(3)
		go func() {
			defer wg.Done()
			_ = s.Answer(w.ID, map[string]string{"Q": "A"})
		}()
		go func() {
			defer wg.Done()
			s.CloseSession("s")
		}()
		go func() {
			defer wg.Done()
			r, err := s.Await(context.Background(), w.ID, time.Second)
			if err == nil && !r.Released && r.Answers["Q"] != "A" {
				t.Errorf("bad result %+v", r)
			}
		}()
	}
	wg.Wait()
	if n := len(s.List()); n != 0 {
		t.Errorf("%d waits left", n)
	}
}

func TestStoreAwait_TwoAwaitersDoNotDeadlock(t *testing.T) {
	s := newStore()
	w := mustOpen(t, s, "s", "", oneQ("Q"))
	// The awaiter that does not take the answer returns when its timeout passes.
	first := startAwait(context.Background(), s, w.ID, 300*time.Millisecond)
	second := startAwait(context.Background(), s, w.ID, 300*time.Millisecond)
	waitAwaiters(t, s, 2)
	if err := s.Answer(w.ID, map[string]string{"Q": "A"}); err != nil {
		t.Fatal(err)
	}
	// One awaiter takes the answer; the other must still return, not hang on the store lock.
	a, b := recv(t, first), recv(t, second)
	got := 0
	for _, o := range []awaitOut{a, b} {
		if o.err == nil && o.res.Answers["Q"] == "A" {
			got++
		}
	}
	if got < 1 {
		t.Errorf("no awaiter got the answer: %+v %+v", a, b)
	}
	if n := len(s.List()); n != 0 {
		t.Errorf("%d waits left", n)
	}
}
