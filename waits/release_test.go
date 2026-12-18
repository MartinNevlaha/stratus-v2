package waits

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MartinNevlaha/stratus-v2/release"
)

func TestStore_OpenReleaseAndDecide(t *testing.T) {
	s := newStore()
	w := s.OpenRelease("s1", "a1", "t1", release.Push, []release.Kind{release.MergeMain, release.Push}, "git merge x && git push origin main", nil)
	if w.Kind != KindRelease || w.State != StateHeld || w.ReleaseKind != "push" || w.Command != "git merge x && git push origin main" ||
		w.SessionID != "s1" || w.AgentID != "a1" || w.TerminalID != "t1" {
		t.Fatalf("opened %+v", w)
	}
	if len(w.ReleaseKinds) != 2 || w.ReleaseKinds[0] != "merge-main" || w.ReleaseKinds[1] != "push" {
		t.Fatalf("release kinds = %v, want [merge-main push]", w.ReleaseKinds)
	}
	if got, ok := s.Get(w.ID); !ok || got.ID != w.ID || got.Command != w.Command {
		t.Fatalf("Get = %+v, %v", got, ok)
	}

	out := startAwait(context.Background(), s, w.ID, 5*time.Second)
	waitAwaiters(t, s, 1)
	if err := s.Decide(w.ID, "flow"); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	o := recv(t, out)
	if o.err != nil || o.res.Decision != "flow" || o.res.Released {
		t.Fatalf("await = %+v err=%v, want decision flow", o.res, o.err)
	}
	if len(s.List()) != 0 {
		t.Errorf("a decided wait stays listed: %+v", s.List())
	}
	if _, ok := s.Get(w.ID); ok {
		t.Error("Get finds a decided wait")
	}
}

func TestStoreDecide_BeforeAwait(t *testing.T) {
	s := newStore()
	w := s.OpenRelease("s1", "", "", release.Deploy, []release.Kind{release.Deploy}, "make release", nil)
	if err := s.Decide(w.ID, "deny"); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	r, err := s.Await(context.Background(), w.ID, 5*time.Second)
	if err != nil || r.Decision != "deny" {
		t.Fatalf("await = %+v err=%v, want decision deny", r, err)
	}
}

func TestStoreDecide_Errors(t *testing.T) {
	s := newStore()
	w := s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, "git push", nil)
	if err := s.Decide(w.ID, "maybe"); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown decision: err = %v, want ErrInvalid", err)
	}
	if err := s.Decide("nope", "once"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: err = %v, want ErrNotFound", err)
	}
	q := mustOpen(t, s, "s1", "", oneQ("Q"))
	if err := s.Decide(q.ID, "once"); !errors.Is(err, ErrInvalid) {
		t.Errorf("decide on a question: err = %v, want ErrInvalid", err)
	}
	if err := s.Answer(w.ID, map[string]string{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("answer on a release wait: err = %v, want ErrInvalid", err)
	}
	if err := s.Release(w.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Decide(w.ID, "once"); !errors.Is(err, ErrNotHeld) {
		t.Errorf("decide after release: err = %v, want ErrNotHeld", err)
	}
}

func TestStoreAwait_TimeoutSaysTimedOut(t *testing.T) {
	s := newStore()
	w := s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, "git push", nil)
	r, err := s.Await(context.Background(), w.ID, 30*time.Millisecond)
	if err != nil || !r.Released || !r.TimedOut || r.Decision != "" {
		t.Fatalf("result = %+v err=%v, want released and timed out", r, err)
	}

	w = s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, "git push", nil)
	out := startAwait(context.Background(), s, w.ID, 5*time.Second)
	waitAwaiters(t, s, 2)
	if err := s.Release(w.ID); err != nil {
		t.Fatal(err)
	}
	if o := recv(t, out); o.err != nil || !o.res.Released || o.res.TimedOut {
		t.Fatalf("released: %+v err=%v, want released, not timed out", o.res, o.err)
	}
}

func TestStoreAnnotateRelease_SetsKind(t *testing.T) {
	s := newStore()
	p := s.OpenPermission("s1", "", "t1", "Bash", "git merge x && git push")
	s.AnnotateRelease(p.ID, release.Push, []release.Kind{release.MergeMain, release.Push})
	s.AnnotateRelease("nope", release.Push, nil) // must not panic
	got := s.List()[0]
	if got.ReleaseKind != "push" || len(got.ReleaseKinds) != 2 || got.ReleaseKinds[0] != "merge-main" || got.ReleaseKinds[1] != "push" {
		t.Errorf("release kind = %q, kinds %v; want push of [merge-main push]", got.ReleaseKind, got.ReleaseKinds)
	}
}

func TestStore_OpenReleaseKeepsSegments(t *testing.T) {
	s := newStore()
	segs := []string{"git push origin HEAD:main --force"}
	w := s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, "git commit -m x && "+segs[0], segs)
	segs[0] = "changed by the caller"
	if len(w.ReleaseSegments) != 1 || w.ReleaseSegments[0] != "git push origin HEAD:main --force" || w.CommandTruncated {
		t.Fatalf("opened %+v, want the push segment and no cut", w)
	}
	if got := s.List()[0]; len(got.ReleaseSegments) != 1 || got.ReleaseSegments[0] != "git push origin HEAD:main --force" {
		t.Fatalf("listed segments = %q", got.ReleaseSegments)
	}
}

func TestStore_OpenReleaseCutsAt64KiB(t *testing.T) {
	s := newStore()
	whole := strings.Repeat("a", 64<<10)
	if w := s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, whole, nil); w.Command != whole || w.CommandTruncated {
		t.Fatalf("a 64 KiB command: %d bytes, truncated %v; want it whole", len(w.Command), w.CommandTruncated)
	}
	// A two-byte character straddles the cap: the cut keeps it out instead of splitting it.
	long := strings.Repeat("a", 64<<10-1) + "š" + " && git push --force"
	w := s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, long, []string{long})
	want := strings.Repeat("a", 64<<10-1) + "… (skrátené)"
	if w.Command != want || !w.CommandTruncated {
		t.Fatalf("a longer command: %d bytes ending %q, truncated %v; want the first 64 KiB and the marker",
			len(w.Command), w.Command[len(w.Command)-20:], w.CommandTruncated)
	}
	if !utf8.ValidString(w.Command) || w.ReleaseSegments[0] != want {
		t.Errorf("command valid UTF-8 %v, segment cut like the command %v", utf8.ValidString(w.Command), w.ReleaseSegments[0] == want)
	}
}
