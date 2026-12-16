package api

import (
	"context"
	"log"
	"sync"
	"time"
)

// VexorIndexStatus is what the dashboard shows about the Vexor index.
type VexorIndexStatus struct {
	Indexing       bool       `json:"indexing"`
	Pending        bool       `json:"pending"` // files changed since the last run started
	LastStartedAt  *time.Time `json:"last_started_at,omitempty"`
	LastDurationMs int64      `json:"last_duration_ms,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	NextRunAt      *time.Time `json:"next_run_at,omitempty"` // only while pending
	IntervalMin    int        `json:"interval_min"`
}

// indexScheduler runs the Vexor reindex at most once per interval, and only
// when files have changed since the last run started. A run requested by
// IndexNow starts at once and counts as a start for the interval.
type indexScheduler struct {
	interval time.Duration
	run      func(context.Context) error
	notify   func(VexorIndexStatus)
	wake     chan struct{}

	mu           sync.Mutex
	ctx          context.Context // runs started by IndexNow use it; Run replaces it
	dirty        bool
	indexing     bool
	lastStart    time.Time
	hasRun       bool
	lastDuration time.Duration
	lastErr      string
}

// newIndexScheduler creates a scheduler. The first automatic run comes at
// least one interval after this call, because the last start begins as now.
func newIndexScheduler(interval time.Duration, run func(context.Context) error, notify func(VexorIndexStatus)) *indexScheduler {
	return &indexScheduler{
		interval:  interval,
		run:       run,
		notify:    notify,
		wake:      make(chan struct{}, 1),
		ctx:       context.Background(),
		lastStart: time.Now(),
	}
}

// MarkDirty records that files changed.
func (s *indexScheduler) MarkDirty() {
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
	s.poke()
}

// IndexNow starts a run at once. It returns false when a run is going.
func (s *indexScheduler) IndexNow() bool {
	s.mu.Lock()
	ok := s.startLocked("manual")
	s.mu.Unlock()
	return ok
}

// Status returns a snapshot of the scheduler.
func (s *indexScheduler) Status() VexorIndexStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

// Run starts automatic runs until ctx is cancelled.
func (s *indexScheduler) Run(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()

	for {
		var due <-chan time.Time
		var timer *time.Timer
		s.mu.Lock()
		if s.dirty && !s.indexing {
			timer = time.NewTimer(time.Until(s.lastStart.Add(s.interval)))
			due = timer.C
		}
		s.mu.Unlock()

		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-s.wake:
		case <-due:
		}
		if timer != nil {
			timer.Stop()
		}

		s.mu.Lock()
		if s.dirty && !s.indexing && !time.Now().Before(s.lastStart.Add(s.interval)) {
			s.startLocked("auto")
		}
		s.mu.Unlock()
	}
}

func (s *indexScheduler) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// startLocked begins a run unless one is going. The caller holds s.mu.
func (s *indexScheduler) startLocked(trigger string) bool {
	if s.indexing {
		return false
	}
	s.indexing = true
	s.dirty = false
	s.hasRun = true
	s.lastStart = time.Now()
	started := s.lastStart
	ctx := s.ctx
	st := s.statusLocked()

	go s.execute(ctx, trigger, started, st)
	return true
}

func (s *indexScheduler) execute(ctx context.Context, trigger string, started time.Time, startStatus VexorIndexStatus) {
	log.Printf("vexor index: run started (%s)", trigger)
	if s.notify != nil {
		s.notify(startStatus)
	}

	err := s.run(ctx)
	took := time.Since(started)

	s.mu.Lock()
	s.indexing = false
	s.lastDuration = took
	if err != nil {
		s.lastErr = err.Error()
		s.dirty = true // the changes are still unindexed; retry one interval after this start
	} else {
		s.lastErr = ""
	}
	st := s.statusLocked()
	s.mu.Unlock()

	if err != nil {
		log.Printf("vexor index: failed after %v: %v", took.Round(time.Millisecond), err)
	} else {
		log.Printf("vexor index: finished in %v", took.Round(time.Millisecond))
	}
	if s.notify != nil {
		s.notify(st)
	}
	s.poke() // edits made during the run may now be due
}

func (s *indexScheduler) statusLocked() VexorIndexStatus {
	st := VexorIndexStatus{
		Indexing:    s.indexing,
		Pending:     s.dirty,
		LastError:   s.lastErr,
		IntervalMin: int(s.interval / time.Minute),
	}
	if s.hasRun {
		t := s.lastStart
		st.LastStartedAt = &t
		st.LastDurationMs = s.lastDuration.Milliseconds()
	}
	if s.dirty {
		next := s.lastStart.Add(s.interval)
		st.NextRunAt = &next
	}
	return st
}
