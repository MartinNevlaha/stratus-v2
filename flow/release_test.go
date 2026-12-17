package flow

import (
	"errors"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/release"
)

func TestTrackerGrantRelease_RecordsGrantPerKind(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := mustStart(t, tr, "Vydanie", "s1", "plan", "implement")
	before := notified.Load()

	got, err := tr.GrantRelease(f.ID, release.Push)
	if err != nil {
		t.Fatalf("GrantRelease: %v", err)
	}
	st := storedFlow(t, s, f.ID)
	g, ok := st.ReleaseGrants[release.Push]
	if !ok || g.By != "používateľ" || g.At == "" || len(got.ReleaseGrants) != 1 {
		t.Fatalf("grants = %+v (returned %+v)", st.ReleaseGrants, got.ReleaseGrants)
	}
	if _, ok := st.ReleaseGrants[release.Deploy]; ok {
		t.Error("a push grant also granted deploy")
	}
	last := st.History[len(st.History)-1]
	if last.By != "používateľ" || last.Change != "Pravidlo 3: push povolené do konca flow" {
		t.Errorf("history = %+v", last)
	}
	if notified.Load() != before+1 {
		t.Errorf("notified %d times, want 1", notified.Load()-before)
	}

	if _, err := tr.GrantRelease(f.ID, release.Push); err != nil {
		t.Fatalf("second GrantRelease: %v", err)
	}
	if n := len(storedFlow(t, s, f.ID).History); n != len(st.History) {
		t.Errorf("a second push grant added history: %d entries, want %d", n, len(st.History))
	}

	if _, err := tr.GrantRelease(f.ID, release.MergeMain); err != nil {
		t.Fatalf("GrantRelease merge-main: %v", err)
	}
	st = storedFlow(t, s, f.ID)
	if len(st.ReleaseGrants) != 2 {
		t.Errorf("grants = %+v, want push and merge-main", st.ReleaseGrants)
	}
	if got := st.History[len(st.History)-1].Change; got != "Pravidlo 3: zlúčenie do hlavnej vetvy povolené do konca flow" {
		t.Errorf("merge-main change = %q", got)
	}
}

func TestTrackerGrantRelease_EndedFlowConflicts(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Vydanie", "s1", "plan")
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.GrantRelease(f.ID, release.Push); !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
	if _, err := tr.GrantRelease("nope", release.Push); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow: err = %v, want ErrNotFound", err)
	}
}

func TestTrackerRecordRelease_AppendsToRunningFlow(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Vydanie", "s1", "plan")
	long := "git push origin main # " + strings.Repeat("ž", 300)

	if err := tr.RecordRelease("s1", release.Push, long); err != nil {
		t.Fatalf("RecordRelease: %v", err)
	}
	last := storedFlow(t, s, f.ID).History
	entry := last[len(last)-1]
	if entry.By != "stratus" || entry.Change != "Pravidlo 3: push – hotovo" {
		t.Errorf("history = %+v", entry)
	}
	if want := string([]rune(long)[:200]); entry.Reason != want {
		t.Errorf("reason has %d runes, want the first 200 of the command", len([]rune(entry.Reason)))
	}

	// The copy reads the same for the neuter labels.
	if err := tr.RecordRelease("s1", release.Deploy, "make release"); err != nil {
		t.Fatalf("RecordRelease: %v", err)
	}
	last = storedFlow(t, s, f.ID).History
	if got := last[len(last)-1].Change; got != "Pravidlo 3: nasadenie – hotovo" {
		t.Errorf("deploy change = %q", got)
	}
}

func TestTrackerRecordRelease_NoRunningFlowIsNoOp(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	if err := tr.RecordRelease("nobody", release.Deploy, "make release"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if s.saveCount() != 0 {
		t.Errorf("saves = %d, want 0", s.saveCount())
	}
}
