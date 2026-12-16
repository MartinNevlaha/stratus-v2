package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/vexor"
)

// startSkew absorbs the delay between the scheduler stamping a start and the
// run function recording it, which differs from run to run by microseconds.
const startSkew = 10 * time.Millisecond

// runRecorder is a run function that records start times and the highest
// number of runs seen at once.
type runRecorder struct {
	mu      sync.Mutex
	starts  []time.Time
	cur     int
	maxSeen int
	took    time.Duration
	err     error
	block   chan struct{} // when non-nil, a run waits for it to be closed
}

func (r *runRecorder) run(ctx context.Context) error {
	r.mu.Lock()
	r.starts = append(r.starts, time.Now())
	r.cur++
	if r.cur > r.maxSeen {
		r.maxSeen = r.cur
	}
	block, took, err := r.block, r.took, r.err
	r.mu.Unlock()

	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
		}
	}
	if took > 0 {
		time.Sleep(took)
	}

	r.mu.Lock()
	r.cur--
	r.mu.Unlock()
	return err
}

func (r *runRecorder) startTimes() []time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Time(nil), r.starts...)
}

func (r *runRecorder) maxConcurrent() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.maxSeen
}

func startScheduler(t *testing.T, interval time.Duration, run func(context.Context) error, notify func(VexorIndexStatus)) *indexScheduler {
	t.Helper()
	s := newIndexScheduler(interval, run, notify)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return s
}

func waitFor(t *testing.T, limit time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", limit, what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestIndexScheduler_NoEditsNoRun(t *testing.T) {
	rec := &runRecorder{}
	startScheduler(t, 50*time.Millisecond, rec.run, nil)

	time.Sleep(300 * time.Millisecond)

	if n := len(rec.startTimes()); n != 0 {
		t.Fatalf("expected no runs without edits, got %d", n)
	}
}

func TestIndexScheduler_FirstAutomaticRunWaitsOneInterval(t *testing.T) {
	rec := &runRecorder{}
	created := time.Now()
	s := startScheduler(t, 200*time.Millisecond, rec.run, nil)
	s.MarkDirty()

	time.Sleep(150*time.Millisecond - time.Since(created))
	if n := len(rec.startTimes()); n != 0 {
		t.Fatalf("run started before one interval passed (%d runs)", n)
	}
	st := s.Status()
	if !st.Pending || st.NextRunAt == nil {
		t.Fatalf("expected pending status with next_run_at, got %+v", st)
	}

	waitFor(t, 400*time.Millisecond-time.Since(created), func() bool { return len(rec.startTimes()) == 1 }, "the first automatic run")
	if first := rec.startTimes()[0]; first.Sub(created) < 200*time.Millisecond {
		t.Fatalf("first run started %v after creation, want >= 200ms", first.Sub(created))
	}
}

func TestIndexScheduler_ManyEditsRunAtMostOncePerInterval(t *testing.T) {
	rec := &runRecorder{}
	s := startScheduler(t, 100*time.Millisecond, rec.run, nil)

	end := time.Now().Add(450 * time.Millisecond)
	for time.Now().Before(end) {
		s.MarkDirty()
		time.Sleep(5 * time.Millisecond)
	}

	starts := rec.startTimes()
	if len(starts) == 0 {
		t.Fatal("expected at least one run")
	}
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < 100*time.Millisecond-startSkew {
			t.Fatalf("runs %d and %d started %v apart, want >= 100ms (minus skew)", i-1, i, gap)
		}
	}
}

func TestIndexScheduler_IndexNowWhileRunning(t *testing.T) {
	rec := &runRecorder{block: make(chan struct{})}
	s := startScheduler(t, time.Hour, rec.run, nil)

	if !s.IndexNow() {
		t.Fatal("first IndexNow should start a run")
	}
	waitFor(t, time.Second, func() bool { return len(rec.startTimes()) == 1 }, "the run to start")
	if s.IndexNow() {
		t.Fatal("IndexNow while a run is going should return false")
	}
	if !s.Status().Indexing {
		t.Fatal("expected Indexing true while the run blocks")
	}

	close(rec.block)
	waitFor(t, time.Second, func() bool { return !s.Status().Indexing }, "the run to end")

	if got := rec.maxConcurrent(); got != 1 {
		t.Fatalf("max concurrent runs = %d, want 1", got)
	}
	if n := len(rec.startTimes()); n != 1 {
		t.Fatalf("runs = %d, want 1", n)
	}
}

func TestIndexScheduler_EditsDuringRunWaitForNextInterval(t *testing.T) {
	rec := &runRecorder{took: 50 * time.Millisecond}
	s := startScheduler(t, 200*time.Millisecond, rec.run, nil)

	if !s.IndexNow() {
		t.Fatal("IndexNow should start a run")
	}
	waitFor(t, time.Second, func() bool { return len(rec.startTimes()) == 1 }, "the manual run to start")
	s.MarkDirty()

	waitFor(t, time.Second, func() bool { return !s.Status().Indexing }, "the manual run to end")
	if st := s.Status(); !st.Pending {
		t.Fatalf("edits during the run should leave it pending, got %+v", st)
	}
	if n := len(rec.startTimes()); n != 1 {
		t.Fatalf("second run started before the interval passed (%d runs)", n)
	}

	waitFor(t, 2*time.Second, func() bool { return len(rec.startTimes()) == 2 }, "the second run")
	starts := rec.startTimes()
	if gap := starts[1].Sub(starts[0]); gap < 200*time.Millisecond-startSkew {
		t.Fatalf("second run started %v after the first, want >= 200ms (minus skew)", gap)
	}
}

func TestIndexScheduler_FailureIsReportedAndRetriedNextInterval(t *testing.T) {
	rec := &runRecorder{err: errors.New("boom")}
	var notified atomic.Int32
	s := startScheduler(t, 100*time.Millisecond, rec.run, func(VexorIndexStatus) { notified.Add(1) })

	s.MarkDirty()
	// The end notify comes after the status is updated, so wait for both notifies (start and end).
	waitFor(t, time.Second, func() bool { return notified.Load() == 2 }, "the failing run to end")

	st := s.Status()
	if st.LastError != "boom" {
		t.Fatalf("LastError = %q, want %q", st.LastError, "boom")
	}
	if st.LastStartedAt == nil {
		t.Fatal("LastStartedAt should be set after a run")
	}
	// A failure leaves the work pending: no new edit is needed for the retry.
	if !st.Pending || st.NextRunAt == nil {
		t.Fatalf("a failed run should stay pending with next_run_at, got %+v", st)
	}

	// The next attempt comes after one interval, not 30 minutes.
	waitFor(t, 2*time.Second, func() bool { return len(rec.startTimes()) >= 2 }, "the retry")
	starts := rec.startTimes()
	if gap := starts[1].Sub(starts[0]); gap < 100*time.Millisecond-startSkew {
		t.Fatalf("retry started %v after the failure, want >= 100ms (minus skew)", gap)
	}
}

func TestIndexScheduler_SuccessClearsLastError(t *testing.T) {
	rec := &runRecorder{err: errors.New("boom")}
	s := startScheduler(t, time.Hour, rec.run, nil)

	s.IndexNow()
	waitFor(t, time.Second, func() bool { st := s.Status(); return !st.Indexing && st.LastError != "" }, "the failing run")

	rec.mu.Lock()
	rec.err = nil
	rec.mu.Unlock()
	s.IndexNow()
	waitFor(t, time.Second, func() bool { return len(rec.startTimes()) == 2 && !s.Status().Indexing }, "the second run")

	if st := s.Status(); st.LastError != "" {
		t.Fatalf("LastError = %q after a successful run, want empty", st.LastError)
	}
}

// fakeVexorBinary writes an executable stand-in for vexor and returns its path.
func fakeVexorBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "vexor")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake vexor: %v", err)
	}
	return bin
}

func TestHandleVexorIndexNow_Returns409WhenRunning(t *testing.T) {
	rec := &runRecorder{block: make(chan struct{})}
	sched := startScheduler(t, time.Hour, rec.run, nil)
	s := &Server{vexor: vexor.New(fakeVexorBinary(t), "", 1, 1), indexSched: sched}
	t.Cleanup(func() { close(rec.block) })

	do := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.handleVexorIndexNow(w, httptest.NewRequest("POST", "/api/retrieve/vexor-index", nil))
		return w
	}

	first := do()
	if first.Code != http.StatusAccepted {
		t.Fatalf("first request status = %d, want 202: %s", first.Code, first.Body.String())
	}
	var st VexorIndexStatus
	if err := json.NewDecoder(first.Body).Decode(&st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.Indexing {
		t.Fatalf("202 body should show indexing, got %+v", st)
	}

	second := do()
	if second.Code != http.StatusConflict {
		t.Fatalf("second request status = %d, want 409", second.Code)
	}
	var body map[string]string
	_ = json.NewDecoder(second.Body).Decode(&body)
	if body["error"] != "an index run is already going" {
		t.Fatalf("409 body = %v", body)
	}
}

func TestHandleVexorIndexNow_Returns503WithoutVexor(t *testing.T) {
	s := &Server{vexor: vexor.New("__nonexistent_vexor_binary__", "", 1, 1)}

	w := httptest.NewRecorder()
	s.handleVexorIndexNow(w, httptest.NewRequest("POST", "/api/retrieve/vexor-index", nil))

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	var body map[string]string
	_ = json.NewDecoder(w.Body).Decode(&body)
	if body["error"] != "vexor is not available" {
		t.Fatalf("503 body = %v", body)
	}
}

func TestHandleRetrieveStatus_IncludesVexorIndex(t *testing.T) {
	database := setupTestDB(t)
	defer database.Close()

	s := newRetrievalServer(t, database)
	s.indexSched = newIndexScheduler(15*time.Minute, func(context.Context) error { return nil }, nil)

	w := httptest.NewRecorder()
	s.handleRetrieveStatus(w, httptest.NewRequest("GET", "/api/retrieve/status", nil))

	var resp struct {
		VexorIndex *VexorIndexStatus `json:"vexor_index"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.VexorIndex == nil {
		t.Fatal("expected vexor_index in the status response")
	}
	if resp.VexorIndex.IntervalMin != 15 {
		t.Fatalf("interval_min = %d, want 15", resp.VexorIndex.IntervalMin)
	}
}
