package lifecycle

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

// fakeServers records Ensure and Stop calls; fail names roots whose call
// fails, and barrier, when set, holds every call until all roots have called.
type fakeServers struct {
	mu      sync.Mutex
	ensured []string
	stopped []string
	fail    map[string]error
	barrier *barrier
}

func (f *fakeServers) Ensure(_ context.Context, root string) (int, error) {
	f.mu.Lock()
	f.ensured = append(f.ensured, root)
	f.mu.Unlock()
	if err := f.barrier.wait(); err != nil {
		return 0, err
	}
	return 41777, f.fail[root]
}

func (f *fakeServers) Stop(_ context.Context, root string) error {
	f.mu.Lock()
	f.stopped = append(f.stopped, root)
	f.mu.Unlock()
	if err := f.barrier.wait(); err != nil {
		return err
	}
	return f.fail[root]
}

// barrier lets its callers through once n of them have arrived, or fails
// them after 2 s.
type barrier struct {
	mu      sync.Mutex
	n       int
	arrived int
	all     chan struct{}
}

func newBarrier(n int) *barrier { return &barrier{n: n, all: make(chan struct{})} }

func (b *barrier) wait() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.n {
		close(b.all)
	}
	b.mu.Unlock()
	select {
	case <-b.all:
		return nil
	case <-time.After(2 * time.Second):
		return errors.New("not every root called at once")
	}
}

// fakeMarker records the marks of each root in order.
type fakeMarker struct {
	mu    sync.Mutex
	marks map[string][]string
}

func (m *fakeMarker) add(root, mark string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.marks == nil {
		m.marks = map[string][]string{}
	}
	m.marks[root] = append(m.marks[root], mark)
}

func (m *fakeMarker) SetStarting(root string, on bool) {
	if on {
		m.add(root, "starting")
	} else {
		m.add(root, "started")
	}
}

func (m *fakeMarker) SetError(root, msg string) { m.add(root, "error "+msg) }

func TestStartAll_EnsuresEveryProjectAndMarksIt(t *testing.T) {
	f := &fakeServers{fail: map[string]error{"/p/b": errors.New("boom")}}
	marks := &fakeMarker{}

	StartAll(t.Context(), []string{"/p/a", "/p/b"}, f, marks)

	slices.Sort(f.ensured)
	if want := []string{"/p/a", "/p/b"}; !slices.Equal(f.ensured, want) {
		t.Errorf("ensured %q, want %q", f.ensured, want)
	}
	if got, want := marks.marks["/p/a"], []string{"starting", "started", "error "}; !slices.Equal(got, want) {
		t.Errorf("marks of a = %q, want %q", got, want)
	}
	if got, want := marks.marks["/p/b"], []string{"starting", "started", "error boom"}; !slices.Equal(got, want) {
		t.Errorf("marks of b = %q, want %q", got, want)
	}
}

func TestStartAll_StartsProjectsAtOnce(t *testing.T) {
	f := &fakeServers{barrier: newBarrier(2)}
	marks := &fakeMarker{}

	StartAll(t.Context(), []string{"/p/a", "/p/b"}, f, marks)

	for _, root := range []string{"/p/a", "/p/b"} {
		if got := marks.marks[root]; len(got) != 3 || got[2] != "error " {
			t.Errorf("marks of %s = %q, want a start without error", root, got)
		}
	}
}

func TestQuitQuestion_NamesBusyProjectsWithCounts(t *testing.T) {
	states := []watch.ProjectState{{Name: "A", Working: 1}, {Name: "B", Waiting: 2}, {Name: "C"}}
	text, busy := QuitQuestion(states)
	if want := "Pracujú relácie: A (1), B (2). Ukončiť a vypnúť ich?"; text != want || !busy {
		t.Errorf("QuitQuestion = %q, %v; want %q, true", text, busy, want)
	}

	text, busy = QuitQuestion([]watch.ProjectState{{Name: "A", Working: 1, Waiting: 1}})
	if want := "Pracujú relácie: A (2). Ukončiť a vypnúť ich?"; text != want || !busy {
		t.Errorf("QuitQuestion = %q, %v; want %q, true", text, busy, want)
	}
}

func TestQuitQuestion_NothingBusyAsksNothing(t *testing.T) {
	for _, states := range [][]watch.ProjectState{nil, {{Name: "A"}, {Name: "B", Failed: 1}}} {
		if text, busy := QuitQuestion(states); text != "" || busy {
			t.Errorf("QuitQuestion(%v) = %q, %v; want \"\", false", states, text, busy)
		}
	}
}

func TestStopAll_StopsEveryProjectAndJoinsErrors(t *testing.T) {
	f := &fakeServers{fail: map[string]error{"/p/b": errors.New("b failed")}}
	err := StopAll(t.Context(), []string{"/p/a", "/p/b", "/p/c"}, f)

	slices.Sort(f.stopped)
	if want := []string{"/p/a", "/p/b", "/p/c"}; !slices.Equal(f.stopped, want) {
		t.Errorf("stopped %q, want %q", f.stopped, want)
	}
	if err == nil || !strings.Contains(err.Error(), "b failed") {
		t.Errorf("StopAll = %v, want an error with b failed", err)
	}

	if err := StopAll(t.Context(), []string{"/p/a"}, &fakeServers{}); err != nil {
		t.Errorf("StopAll without failures = %v, want nil", err)
	}
}

func TestStopAll_StopsProjectsAtOnce(t *testing.T) {
	f := &fakeServers{barrier: newBarrier(2)}
	if err := StopAll(t.Context(), []string{"/p/a", "/p/b"}, f); err != nil {
		t.Errorf("StopAll = %v, want nil", err)
	}
}
