package servers

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestVersionPoller_RepublishesOnlyOnChange(t *testing.T) {
	var next string
	republishes := 0
	p := &VersionPoller{
		Read:      func(context.Context) (string, error) { return next, nil },
		Republish: func() { republishes++ },
	}
	for i, step := range []struct {
		read        string
		republishes int
	}{
		{"0.27.0", 1}, // the first version read is a change from unknown
		{"0.27.0", 1},
		{"0.28.0", 2},
	} {
		next = step.read
		p.poll(context.Background())
		if republishes != step.republishes || p.Get() != step.read {
			t.Errorf("after read %d (%s): republishes = %d, Get = %q; want %d, %q",
				i+1, step.read, republishes, p.Get(), step.republishes, step.read)
		}
	}
}

func TestVersionPoller_KeepsLastVersionOnError(t *testing.T) {
	results := []struct {
		v   string
		err error
	}{{"0.27.0", nil}, {"", errors.New("read the installed stratus version: exec: no command")}}
	republishes := 0
	p := &VersionPoller{
		Read: func(context.Context) (string, error) {
			r := results[0]
			results = results[1:]
			return r.v, r.err
		},
		Republish: func() { republishes++ },
	}
	p.poll(context.Background())
	p.poll(context.Background())
	if got := p.Get(); got != "0.27.0" {
		t.Errorf("Get after a failed read = %q, want the last version %q", got, "0.27.0")
	}
	if republishes != 1 {
		t.Errorf("republishes = %d, want 1 (none for the failed read)", republishes)
	}
}

// The shell calls Get while it republishes, so Republish must run after the
// lock that Get takes is released; held, this test would deadlock.
func TestVersionPoller_RepublishCanCallGet(t *testing.T) {
	got := make(chan string, 1)
	p := &VersionPoller{Read: func(context.Context) (string, error) { return "0.27.0", nil }}
	p.Republish = func() { got <- p.Get() }
	done := make(chan struct{})
	go func() { p.poll(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("poll did not return: Republish ran with the version lock held")
	}
	select {
	case v := <-got:
		if v != "0.27.0" {
			t.Errorf("Get inside Republish = %q, want %q", v, "0.27.0")
		}
	default:
		t.Error("Republish was not called")
	}
}

func TestVersionPoller_ReadHasATimeout(t *testing.T) {
	var left time.Duration
	p := &VersionPoller{
		Read: func(ctx context.Context) (string, error) {
			if d, ok := ctx.Deadline(); ok {
				left = time.Until(d)
			}
			return "0.27.0", nil
		},
		Republish: func() {},
	}
	p.poll(context.Background())
	if left <= 9*time.Second || left > 10*time.Second {
		t.Errorf("read deadline in %v, want 10 s", left)
	}
}

// waitRead fails the test unless Read is called within 5 s.
func waitRead(t *testing.T, reads <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-reads:
	case <-time.After(5 * time.Second):
		t.Fatalf("no read %s", what)
	}
}

func TestVersionPoller_RunReadsAtOnceAndStopsWithItsContext(t *testing.T) {
	reads := make(chan struct{}, 10)
	p := &VersionPoller{
		Read:      func(context.Context) (string, error) { reads <- struct{}{}; return "0.27.0", nil },
		Republish: func() {},
		Interval:  time.Hour, // no tick during the test
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // also when a wait below fails the test
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	waitRead(t, reads, "at once")
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

func TestVersionPoller_RunReadsEveryInterval(t *testing.T) {
	reads := make(chan struct{}, 100)
	p := &VersionPoller{
		Read:      func(context.Context) (string, error) { reads <- struct{}{}; return "0.27.0", nil },
		Republish: func() {},
		Interval:  5 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // also when a wait below fails the test
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	for i := 1; i <= 3; i++ {
		waitRead(t, reads, fmt.Sprintf("number %d", i))
	}
	cancel()
	<-done
}
