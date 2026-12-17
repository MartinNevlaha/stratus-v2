package waits

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/release"
)

func TestStore_OpenReleaseAndDecide(t *testing.T) {
	s := newStore()
	w := s.OpenRelease("s1", "a1", "t1", release.Push, []release.Kind{release.MergeMain, release.Push}, "git merge x && git push origin main")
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
	w := s.OpenRelease("s1", "", "", release.Deploy, []release.Kind{release.Deploy}, "make release")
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
	w := s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, "git push")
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
	w := s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, "git push")
	r, err := s.Await(context.Background(), w.ID, 30*time.Millisecond)
	if err != nil || !r.Released || !r.TimedOut || r.Decision != "" {
		t.Fatalf("result = %+v err=%v, want released and timed out", r, err)
	}

	w = s.OpenRelease("s1", "", "", release.Push, []release.Kind{release.Push}, "git push")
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
