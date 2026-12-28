package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/db"
)

// The real database must satisfy Store.
var _ Store = (*db.DB)(nil)

// fakeStore keeps flows in memory with the lookup semantics of db.DB.
type fakeStore struct {
	mu       sync.Mutex
	rows     map[string]db.FlowRow
	sessions map[string]map[string]bool // flow id → session ids
	saves    int
	fail     error
}

func newFakeStore() *fakeStore {
	return &fakeStore{rows: map[string]db.FlowRow{}, sessions: map[string]map[string]bool{}}
}

func sortRows(rs []db.FlowRow) {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].UpdatedAt != rs[j].UpdatedAt {
			return rs[i].UpdatedAt > rs[j].UpdatedAt
		}
		return rs[i].ID > rs[j].ID
	})
}

func (s *fakeStore) SaveFlow(r db.FlowRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	if old, ok := s.rows[r.ID]; ok {
		r.CreatedAt = old.CreatedAt
	}
	s.rows[r.ID] = r
	s.saves++
	return nil
}

func (s *fakeStore) GetFlow(id string) (db.FlowRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return db.FlowRow{}, s.fail
	}
	r, ok := s.rows[id]
	if !ok {
		return db.FlowRow{}, fmt.Errorf("get flow %s: %w", id, db.ErrFlowNotFound)
	}
	return r, nil
}

func (s *fakeStore) ListFlows(status string, limit int) ([]db.FlowRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return nil, s.fail
	}
	if limit <= 0 {
		limit = 50
	}
	out := []db.FlowRow{}
	for _, r := range s.rows {
		if status == "" || r.Status == status {
			out = append(out, r)
		}
	}
	sortRows(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeStore) RunningFlowForSession(sessionID string) (db.FlowRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return db.FlowRow{}, false, s.fail
	}
	var hits []db.FlowRow
	for id, ss := range s.sessions {
		if r, ok := s.rows[id]; ok && ss[sessionID] && r.Status == "running" {
			hits = append(hits, r)
		}
	}
	if len(hits) == 0 {
		return db.FlowRow{}, false, nil
	}
	sortRows(hits)
	return hits[0], true, nil
}

func (s *fakeStore) RunningFlowByRel(rel string) (db.FlowRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return db.FlowRow{}, false, s.fail
	}
	var hits []db.FlowRow
	for _, r := range s.rows {
		if rel != "" && r.Status == "running" && (r.PlanRel == rel || r.DesignRel == rel) {
			hits = append(hits, r)
		}
	}
	if len(hits) == 0 {
		return db.FlowRow{}, false, nil
	}
	sortRows(hits)
	return hits[0], true, nil
}

func (s *fakeStore) AttachFlowSession(flowID, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	if s.sessions[flowID] == nil {
		s.sessions[flowID] = map[string]bool{}
	}
	s.sessions[flowID][sessionID] = true
	return nil
}

func (s *fakeStore) DetachFlowSession(flowID, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	delete(s.sessions[flowID], sessionID)
	return nil
}

func (s *fakeStore) attached(flowID, sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[flowID][sessionID]
}

func (s *fakeStore) saveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saves
}

// fakeDoc records the flows it was asked to document.
type fakeDoc struct {
	mu  sync.Mutex
	ids []string
}

func (d *fakeDoc) DocumentFlow(f *Flow) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ids = append(d.ids, f.ID)
}

func (d *fakeDoc) calls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.ids...)
}

// newTestTracker returns a tracker over a fake store whose clock ticks one
// second per reading, with a recording documenter and a notify counter.
func newTestTracker(t *testing.T) (*Tracker, *fakeStore, *fakeDoc, *atomic.Int64) {
	t.Helper()
	s := newFakeStore()
	tr := NewTracker(s)
	d := &fakeDoc{}
	tr.SetDocumenter(d)
	notified := &atomic.Int64{}
	tr.SetNotify(func(*Flow) { notified.Add(1) })
	var tick atomic.Int64
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	tr.now = func() time.Time { return base.Add(time.Duration(tick.Add(1)) * time.Second) }
	return tr, s, d, notified
}

func mustStart(t *testing.T, tr *Tracker, title, session string, steps ...string) *Flow {
	t.Helper()
	f, err := tr.Start(StartInput{Title: title, Reason: "because", SessionID: session, Steps: steps})
	if err != nil {
		t.Fatalf("Start(%q): %v", title, err)
	}
	return f
}

func mustObserve(t *testing.T, tr *Tracker, o Observation) *Flow {
	t.Helper()
	f, err := tr.Observe(o)
	if err != nil {
		t.Fatalf("Observe(%+v): %v", o, err)
	}
	return f
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendFile(path, content string) error {
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := fh.WriteString(content); err != nil {
		fh.Close()
		return err
	}
	return fh.Close()
}

// storedFlow decodes the flow as the store holds it.
func storedFlow(t *testing.T, s *fakeStore, id string) *Flow {
	t.Helper()
	r, err := s.GetFlow(id)
	if err != nil {
		t.Fatalf("stored flow %s: %v", id, err)
	}
	f := &Flow{}
	if err := json.Unmarshal([]byte(r.StateJSON), f); err != nil {
		t.Fatalf("decode stored flow %s: %v", id, err)
	}
	if r.Status != f.Status || r.LeadSession != f.LeadSession || r.PlanRel != f.PlanRel ||
		r.DesignRel != f.DesignRel || r.UpdatedAt != f.UpdatedAt {
		t.Fatalf("row columns do not mirror the state: %+v vs %+v", r, f)
	}
	return f
}

func TestTrackerStart_ValidatesInput(t *testing.T) {
	valid := StartInput{Title: "X", Reason: "r", SessionID: "s1", Steps: []string{"plan"}}
	cases := []struct {
		name  string
		edit  func(*StartInput)
		field string
	}{
		{"empty title", func(in *StartInput) { in.Title = "" }, "title"},
		{"long title", func(in *StartInput) { in.Title = strings.Repeat("ž", 201) }, "title"},
		{"empty reason", func(in *StartInput) { in.Reason = "  " }, "reason"},
		{"long reason", func(in *StartInput) { in.Reason = strings.Repeat("a", 1001) }, "reason"},
		{"no steps", func(in *StartInput) { in.Steps = nil }, "steps"},
		{"six steps", func(in *StartInput) {
			in.Steps = []string{"clarify", "diagnose", "plan", "implement", "finish", "plan"}
		}, "steps"},
		{"unknown step", func(in *StartInput) { in.Steps = []string{"plan", "deploy"} }, "steps"},
		{"duplicate step", func(in *StartInput) { in.Steps = []string{"plan", "implement", "plan"} }, "steps"},
		{"no session", func(in *StartInput) { in.SessionID = "" }, "session_id"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr, s, _, _ := newTestTracker(t)
			in := valid
			in.Steps = append([]string(nil), valid.Steps...)
			c.edit(&in)
			f, err := tr.Start(in)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
			if !strings.Contains(err.Error(), c.field) {
				t.Fatalf("message %q does not name %q", err.Error(), c.field)
			}
			if f != nil || s.saveCount() != 0 {
				t.Fatalf("invalid start returned %v and saved %d times", f, s.saveCount())
			}
		})
	}
	tr, _, _, _ := newTestTracker(t)
	in := valid
	in.Title = strings.Repeat("ž", 200)
	if _, err := tr.Start(in); err != nil {
		t.Fatalf("200-rune title rejected: %v", err)
	}
}

func TestTrackerStart_UniqueIDAndReplacesSessionFlow(t *testing.T) {
	tr, s, d, notified := newTestTracker(t)
	first := mustStart(t, tr, "X", "s1", "clarify", "plan")
	if first.ID != "flow-x" || first.LeadSession != "s1" || first.History[0].By != "vedenie" {
		t.Fatalf("first = %+v", first)
	}
	if !s.attached("flow-x", "s1") {
		t.Fatal("lead session not attached")
	}
	second := mustStart(t, tr, "X", "s1", "plan")
	if second.ID != "flow-x-2" || second.Status != "running" {
		t.Fatalf("second = %+v", second)
	}
	old := storedFlow(t, s, "flow-x")
	if old.Status != "abandoned" || old.Outcome != "replaced" || old.EndedAt == "" {
		t.Fatalf("first flow after replace: %s/%s ended %q", old.Status, old.Outcome, old.EndedAt)
	}
	got, err := tr.RunningForSession("s1")
	if err != nil || got == nil || got.ID != "flow-x-2" {
		t.Fatalf("RunningForSession = %v, %v", got, err)
	}
	if n := notified.Load(); n != 3 {
		t.Fatalf("notify calls = %d, want 3", n)
	}
	if calls := d.calls(); len(calls) != 0 {
		t.Fatalf("flow without design or plan documented: %v", calls)
	}
}

func TestTrackerStart_JoinedSessionDetachesInsteadOfReplacing(t *testing.T) {
	tr, s, d, _ := newTestTracker(t)
	root := t.TempDir()
	a := mustStart(t, tr, "Flow A", "sA", "clarify", "plan")
	spec := filepath.Join(root, "docs/superpowers/specs/a-design.md")
	writeFile(t, spec, "# A\n")
	mustObserve(t, tr, Observation{SessionID: "sA", Kind: "file", Paths: []string{spec}})
	joined := mustObserve(t, tr, Observation{SessionID: "sB", Kind: "skill", Skill: "superpowers:writing-plans",
		Args: "plan docs/superpowers/specs/a-design.md"})
	if joined == nil || joined.ID != a.ID || !s.attached(a.ID, "sB") {
		t.Fatalf("session B did not join: %+v", joined)
	}

	b := mustStart(t, tr, "Flow B", "sB", "diagnose")
	old := storedFlow(t, s, a.ID)
	if old.Status != "running" || old.Outcome != "" {
		t.Fatalf("A's flow after B's start: %s/%s", old.Status, old.Outcome)
	}
	for _, id := range old.Sessions {
		if id == "sB" {
			t.Fatalf("B still in A's sessions: %v", old.Sessions)
		}
	}
	if s.attached(a.ID, "sB") || !s.attached(a.ID, "sA") {
		t.Fatal("store links not updated")
	}
	if got, err := tr.RunningForSession("sB"); err != nil || got == nil || got.ID != b.ID {
		t.Fatalf("RunningForSession(sB) = %+v, %v; want %s", got, err, b.ID)
	}
	if got, err := tr.RunningForSession("sA"); err != nil || got == nil || got.ID != a.ID {
		t.Fatalf("RunningForSession(sA) = %+v, %v; want %s", got, err, a.ID)
	}
	if len(d.calls()) != 0 {
		t.Fatalf("running flow documented: %v", d.calls())
	}
}

func TestTrackerObserve_JoiningAFlowForgetsPreFlowMemory(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	a := mustStart(t, tr, "Flow A", "sA", "clarify", "plan")
	spec := filepath.Join(root, "docs/superpowers/specs/a-design.md")
	writeFile(t, spec, "# A\n")
	mustObserve(t, tr, Observation{SessionID: "sA", Kind: "file", Paths: []string{spec}})
	mustObserve(t, tr, Observation{SessionID: "sB", Kind: "skill", Skill: "superpowers:brainstorming"})
	if _, ok := tr.pre["sB"]; !ok {
		t.Fatal("session B's earlier work was not remembered")
	}

	joined := mustObserve(t, tr, Observation{SessionID: "sB", Kind: "skill", Skill: "superpowers:writing-plans",
		Args: "plan docs/superpowers/specs/a-design.md"})
	if joined == nil || joined.ID != a.ID {
		t.Fatalf("session B did not join: %+v", joined)
	}
	if _, kept := tr.pre["sB"]; kept {
		t.Fatal("joining a flow left the session's pre-flow memory behind")
	}

	b := mustStart(t, tr, "Flow B", "sB", "clarify", "plan")
	if stepOf(b, Clarify).Status != "pending" {
		t.Fatalf("later Start took stale pre-flow work: clarify = %+v", stepOf(b, Clarify))
	}
}

func TestTrackerStart_FinishedSessionFlowEndsDone(t *testing.T) {
	tr, s, d, _ := newTestTracker(t)
	root := t.TempDir()
	f := mustStart(t, tr, "Hotové", "s1", "plan", "implement")
	plan := filepath.Join(root, "docs/superpowers/plans/h.md")
	writeFile(t, plan, planMD)
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:writing-plans"})
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:executing-plans"})
	if _, err := tr.SetSteps(f.ID, []string{"plan"}, "implementation dropped"); err != nil {
		t.Fatal(err)
	}
	mustStart(t, tr, "Ďalšie", "s1", "clarify")
	old := storedFlow(t, s, f.ID)
	if old.Status != "done" || old.Outcome != "replaced" {
		t.Fatalf("finished flow replaced as %s/%s", old.Status, old.Outcome)
	}
	if calls := d.calls(); len(calls) != 1 || calls[0] != f.ID {
		t.Fatalf("documenter calls = %v", calls)
	}
}

func TestTrackerStart_AdoptsStratusCreatedFlow(t *testing.T) {
	tr, s, d, _ := newTestTracker(t)
	root := t.TempDir()
	auto := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:writing-plans", Args: "Tmavý režim"})
	if auto == nil || auto.History[0].By != "stratus" {
		t.Fatalf("auto flow = %+v", auto)
	}
	spec := filepath.Join(root, "docs/superpowers/specs/a-design.md")
	plan := filepath.Join(root, "docs/superpowers/plans/a.md")
	writeFile(t, spec, "# A\n")
	writeFile(t, plan, planMD)
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{spec, plan}})

	got := mustStart(t, tr, "Tmavý režim v dashboarde", "s1", "clarify", "plan", "implement", "finish")
	if got.ID != auto.ID || got.Title != "Tmavý režim v dashboarde" || got.Reason != "because" || got.Status != "running" {
		t.Fatalf("adopted flow = %+v", got)
	}
	if got.DesignRel != "docs/superpowers/specs/a-design.md" || got.PlanRel != "docs/superpowers/plans/a.md" || len(got.Tasks) != 2 {
		t.Fatalf("design %q plan %q tasks %+v", got.DesignRel, got.PlanRel, got.Tasks)
	}
	if len(got.Steps) != 4 || stepOf(got, Plan).Status != "running" || stepOf(got, Finish).Status != "pending" {
		t.Fatalf("steps = %+v", got.Steps)
	}
	if last := got.History[len(got.History)-1]; last.By != "vedenie" {
		t.Fatalf("history = %+v", got.History)
	}
	if calls := d.calls(); len(calls) != 0 {
		t.Fatalf("adopted flow documented: %v", calls)
	}
	if all, err := tr.List("all", 0); err != nil || len(all) != 1 {
		t.Fatalf("List = %d flows, %v; want 1", len(all), err)
	}
	if st := storedFlow(t, s, auto.ID); st.Title != got.Title || st.Status != "running" || len(st.Steps) != 4 {
		t.Fatalf("stored = %+v", st)
	}

	// Once adopted the flow is Vedenie's: the next flow_start replaces it.
	next := mustStart(t, tr, "Ďalšia zmena", "s1", "plan")
	if next.ID == auto.ID {
		t.Fatalf("second start adopted again: %+v", next)
	}
	if old := storedFlow(t, s, auto.ID); old.Status != "abandoned" || old.Outcome != "replaced" {
		t.Fatalf("adopted flow after the next start: %s/%s", old.Status, old.Outcome)
	}
	if calls := d.calls(); len(calls) != 1 || calls[0] != auto.ID {
		t.Fatalf("documenter calls = %v", calls)
	}
}

func TestTrackerObserve_SkillStartsStep(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := mustStart(t, tr, "Krok", "s1", "clarify", "plan")
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:writing-plans", Args: "go"})
	if got == nil || got.ID != f.ID {
		t.Fatalf("Observe = %+v", got)
	}
	if stepOf(got, Plan).Status != "running" || stepOf(got, Clarify).Status != "skipped" {
		t.Fatalf("steps = %+v", got.Steps)
	}
	st := storedFlow(t, s, f.ID)
	if stepOf(st, Plan).Status != "running" || st.UpdatedAt != "2026-12-17T10:00:02Z" {
		t.Fatalf("stored = %+v", st)
	}
	saves, notes := s.saveCount(), notified.Load()
	again := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:writing-plans"})
	if again == nil || again.ID != f.ID {
		t.Fatalf("repeat Observe = %+v", again)
	}
	if s.saveCount() != saves || notified.Load() != notes {
		t.Fatalf("unchanged flow saved or notified again: saves %d→%d, notify %d→%d",
			saves, s.saveCount(), notes, notified.Load())
	}
}

func TestTrackerObserve_WritingPlansWithoutFlowCreatesFlow(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:writing-plans",
		Args: "Oprava písma v termináli\nviac podrobností"})
	if f == nil {
		t.Fatal("no flow created")
	}
	if f.ID != "flow-oprava-pisma-v-terminali" || f.Title != "Oprava písma v termináli" || f.LeadSession != "s1" {
		t.Fatalf("flow = %+v", f)
	}
	if f.Reason != "Stratus založil flow, lebo sa spustil skill superpowers:writing-plans." {
		t.Fatalf("reason = %q", f.Reason)
	}
	if len(f.Steps) != 1 || f.Steps[0].Key != Plan || f.Steps[0].Status != "running" {
		t.Fatalf("steps = %+v", f.Steps)
	}
	if f.History[0].By != "stratus" || len(f.Sessions) != 1 || !s.attached(f.ID, "s1") {
		t.Fatalf("history %+v sessions %v", f.History, f.Sessions)
	}
	storedFlow(t, s, f.ID)

	for _, skill := range []string{"subagent-driven-development", "superpowers:executing-plans"} {
		session := "s-" + skill
		g := mustObserve(t, tr, Observation{SessionID: session, Kind: "skill", Skill: skill})
		if g == nil || g.Title != "Flow Realizácia" || stepOf(g, Implement).Status != "running" {
			t.Fatalf("%s without args = %+v", skill, g)
		}
		name := strings.TrimPrefix(skill, "superpowers:")
		if g.Reason != "Stratus založil flow, lebo sa spustil skill superpowers:"+name+"." {
			t.Fatalf("reason = %q", g.Reason)
		}
	}

	if h := mustObserve(t, tr, Observation{SessionID: "s3", Kind: "skill", Skill: "superpowers:test-driven-development"}); h != nil {
		t.Fatalf("skill without a step created %+v", h)
	}
}

func TestTrackerObserve_AutoTitleFromSpecHeading(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "docs/superpowers/specs/2026-12-17-dark-design.md"),
		"Úvod\n\n## Kontext\n\n# Tmavý režim\n\n# Druhý nadpis\n")
	f := mustObserve(t, tr, Observation{SessionID: "s1", Cwd: root, Kind: "skill", Skill: "superpowers:writing-plans",
		Args: " docs/superpowers/specs/2026-12-17-dark-design.md\n"})
	if f == nil || f.Title != "Tmavý režim" || f.ID != "flow-tmavy-rezim" {
		t.Fatalf("flow from a spec with a heading = %+v", f)
	}

	plain := filepath.Join(root, "docs/superpowers/specs/2026-12-17-plain-design.md")
	writeFile(t, plain, "no heading here\n## Only a subheading\n")
	g := mustObserve(t, tr, Observation{SessionID: "s2", Kind: "skill", Skill: "superpowers:writing-plans", Args: plain})
	if g == nil || g.Title != "2026-12-17-plain-design" {
		t.Fatalf("flow from a spec without a heading = %+v", g)
	}

	missing := "docs/superpowers/specs/missing.md"
	h := mustObserve(t, tr, Observation{SessionID: "s3", Cwd: root, Kind: "skill", Skill: "superpowers:writing-plans", Args: missing})
	if h == nil || h.Title != missing {
		t.Fatalf("flow from a missing file = %+v", h)
	}
}

// assertNoFlowFrom checks that a step skill run in a session without a flow
// creates none and stores nothing.
func assertNoFlowFrom(t *testing.T, skill string) {
	t.Helper()
	tr, s, _, notified := newTestTracker(t)
	f, err := tr.Observe(Observation{SessionID: "s1", Kind: "skill", Skill: skill, Args: "Oprava písma"})
	if f != nil || err != nil {
		t.Fatalf("Observe(%s) = %+v, %v; want no flow", skill, f, err)
	}
	if all, err := tr.List("all", 0); err != nil || len(all) != 0 {
		t.Fatalf("List = %d flows, %v; want none", len(all), err)
	}
	if s.saveCount() != 0 || notified.Load() != 0 {
		t.Fatalf("%s saved %d times, notified %d times", skill, s.saveCount(), notified.Load())
	}
}

func TestTrackerObserve_BrainstormingWithoutFlowCreatesNone(t *testing.T) {
	assertNoFlowFrom(t, "superpowers:brainstorming")
}

func TestTrackerObserve_DebuggingWithoutFlowCreatesNone(t *testing.T) {
	assertNoFlowFrom(t, "superpowers:systematic-debugging")
}

func TestTrackerObserve_FinishingWithoutFlowCreatesNone(t *testing.T) {
	assertNoFlowFrom(t, "superpowers:finishing-a-development-branch")
}

func TestTrackerObserve_DiagnoseDuringImplementKeepsImplement(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Funkcia", "s1", "clarify", "plan", "implement", "finish")
	for _, skill := range []string{"brainstorming", "writing-plans", "executing-plans"} {
		mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:" + skill})
	}
	before := len(storedFlow(t, s, f.ID).History)

	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:systematic-debugging"})
	if got == nil || got.ID != f.ID {
		t.Fatalf("Observe = %+v", got)
	}
	want := map[StepKey]string{Clarify: "done", Plan: "done", Implement: "running", Finish: "pending"}
	if len(got.Steps) != 4 {
		t.Fatalf("steps = %+v, want no diagnose step", got.Steps)
	}
	for k, status := range want {
		if stepOf(got, k).Status != status {
			t.Fatalf("step %s = %+v, want %s (steps %+v)", k, stepOf(got, k), status, got.Steps)
		}
	}
	if len(got.History) != before+1 {
		t.Fatalf("history = %+v, want one note added", got.History)
	}
	note := got.History[len(got.History)-1]
	if note.By != "stratus" || note.Change != "Vedenie použilo systematic-debugging počas Realizácie" {
		t.Fatalf("note = %+v", note)
	}
	st := storedFlow(t, s, f.ID)
	if stepOf(st, Implement).Status != "running" || stepOf(st, Finish).Status != "pending" || len(st.History) != before+1 {
		t.Fatalf("stored steps %+v history %+v", st.Steps, st.History)
	}

	// brainstorming once planning has started is only noted too
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:brainstorming"})
	if stepOf(got, Clarify).Status != "done" || stepOf(got, Implement).Status != "running" {
		t.Fatalf("brainstorming moved the steps: %+v", got.Steps)
	}
	if last := got.History[len(got.History)-1]; last.Change != "Vedenie použilo brainstorming počas Realizácie" {
		t.Fatalf("note = %+v", last)
	}
}

func TestTrackerObserve_DiagnoseBeforePlanMovesSteps(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	mustStart(t, tr, "Chyba", "s1", "clarify", "plan", "implement")
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:brainstorming"})
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:systematic-debugging"})
	if stepOf(got, Clarify).Status != "done" || stepOf(got, Diagnose).Status != "running" {
		t.Fatalf("steps = %+v", got.Steps)
	}
}

func TestTrackerObserve_DesignPlanLedgerLifecycle(t *testing.T) {
	tr, s, d, _ := newTestTracker(t)
	root := t.TempDir()
	f := mustStart(t, tr, "Celý cyklus", "s1", "clarify", "plan", "implement")

	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:brainstorming"})
	writeFile(t, filepath.Join(root, "docs/superpowers/specs/x-design.md"), "# Design\n")
	got := mustObserve(t, tr, Observation{SessionID: "s1", Cwd: root, Kind: "file",
		Paths: []string{"docs/superpowers/specs/x-design.md"}})
	if got.DesignRel != "docs/superpowers/specs/x-design.md" || got.DesignContent != "# Design\n" ||
		got.DesignPath != filepath.Join(root, "docs/superpowers/specs/x-design.md") {
		t.Fatalf("design = %q %q %q", got.DesignPath, got.DesignRel, got.DesignContent)
	}

	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:writing-plans"})
	plan := filepath.Join(root, "docs/superpowers/plans/x.md")
	writeFile(t, plan, "# Plan\n\n### Task 1: One\n\n### Task 2: Two\n\n### Task 3: Three\n")
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})
	if got.PlanRel != "docs/superpowers/plans/x.md" || len(got.Tasks) != 3 {
		t.Fatalf("plan rel %q tasks %+v", got.PlanRel, got.Tasks)
	}

	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:subagent-driven-development"})
	ledgerDir := filepath.Join(root, ".superpowers/sdd/x")
	writeFile(t, filepath.Join(ledgerDir, "progress.md"), "# SDD ledger — plan: docs/superpowers/plans/x.md\n\n"+
		"Task 1: complete (commits 1111111..2222222, review clean)\n"+
		"Ruling: keep the old parser\n"+
		"Task 2: complete (commits 2222222..3333333, review clean)\n")
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{filepath.Join(ledgerDir, "progress.md")}})
	if got.DoneTasks() != 2 || len(got.Tasks) != 3 || got.Tasks[1].Commits != "2222222..3333333" {
		t.Fatalf("tasks = %+v", got.Tasks)
	}
	if len(got.Rulings) != 1 || got.Rulings[0] != "Ruling: keep the old parser" {
		t.Fatalf("rulings = %v", got.Rulings)
	}
	if got.Status != "running" || stepOf(got, Implement).Status != "running" {
		t.Fatalf("flow ended early: %+v", got)
	}
	if len(d.calls()) != 0 {
		t.Fatal("documented before the end")
	}

	if err := os.RemoveAll(ledgerDir); err != nil {
		t.Fatal(err)
	}
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "bash", Command: "rm -rf " + ledgerDir, Paths: []string{ledgerDir}})
	if stepOf(got, Implement).Status != "done" {
		t.Fatalf("implement = %+v", stepOf(got, Implement))
	}
	if got.Status != "running" {
		t.Fatalf("flow ended when the ledger went: %s/%s", got.Status, got.Outcome)
	}
	if st := storedFlow(t, s, f.ID); st.Status != "running" || stepOf(st, Implement).Status != "done" {
		t.Fatalf("stored = %s, implement %+v", st.Status, stepOf(st, Implement))
	}
	if len(d.calls()) != 0 {
		t.Fatal("documented a running flow")
	}

	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:finishing-a-development-branch"})
	if got == nil || got.ID != f.ID || stepOf(got, Finish).Status != "running" {
		t.Fatalf("finishing did not continue the flow: %+v", got)
	}
	if all, err := tr.List("all", 0); err != nil || len(all) != 1 {
		t.Fatalf("List = %d flows, %v; want 1", len(all), err)
	}
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "bash", Command: "gh pr create --fill"})
	if got.Status != "done" || got.Outcome != "pr" {
		t.Fatalf("flow = %s/%s", got.Status, got.Outcome)
	}
	if st := storedFlow(t, s, f.ID); st.Status != "done" || st.Outcome != "pr" {
		t.Fatalf("stored = %s/%s", st.Status, st.Outcome)
	}
	if after := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "bash", Command: "ls"}); after != nil {
		t.Fatalf("ended flow still observed: %+v", after)
	}
	if calls := d.calls(); len(calls) != 1 || calls[0] != f.ID {
		t.Fatalf("documenter calls = %v", calls)
	}
}

func TestTrackerObserve_LedgerRereadRules(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	mustStart(t, tr, "Záznam", "s1", "plan", "implement")
	ledger := filepath.Join(root, ".superpowers/sdd/l/progress.md")
	writeFile(t, ledger, "# SDD ledger — plan: docs/superpowers/plans/l.md\n\nTask 1: complete\n")
	stamp := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	if err := os.Chtimes(ledger, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{ledger}}); got.DoneTasks() != 1 {
		t.Fatalf("done = %d", got.DoneTasks())
	}

	// The event names the ledger: it is re-read although its mtime did not move.
	if err := appendFile(ledger, "Task 2: complete\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(ledger, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{ledger}}); got.DoneTasks() != 2 {
		t.Fatalf("ledger event with the same mtime: done = %d, want 2", got.DoneTasks())
	}

	// Another event re-reads the ledger only when its mtime moved.
	if err := appendFile(ledger, "Task 3: complete\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(ledger, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	other := Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:test-driven-development"}
	if got := mustObserve(t, tr, other); got.DoneTasks() != 2 {
		t.Fatalf("unchanged mtime re-read: done = %d, want 2", got.DoneTasks())
	}
	later := stamp.Add(time.Minute)
	if err := os.Chtimes(ledger, later, later); err != nil {
		t.Fatal(err)
	}
	got := mustObserve(t, tr, other)
	if got.DoneTasks() != 3 || got.LedgerMTime != later.UnixNano() {
		t.Fatalf("changed mtime: done = %d, mtime %d", got.DoneTasks(), got.LedgerMTime)
	}
}

func TestTrackerObserve_CapsFileReads(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	mustStart(t, tr, "Veľký plán", "s1", "plan")
	plan := filepath.Join(root, "docs/superpowers/plans/big.md")
	writeFile(t, plan, "### Task 1: One\n"+strings.Repeat("x", 600<<10))
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})
	if len(got.PlanContent) != 512<<10 || len(got.Tasks) != 1 {
		t.Fatalf("plan content %d bytes, tasks %d", len(got.PlanContent), len(got.Tasks))
	}
}

func TestTrackerObserve_MissingFileSkipped(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	mustStart(t, tr, "Zmazané", "s1", "plan")
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "bash", Command: "rm docs/superpowers/plans/gone.md",
		Paths: []string{filepath.Join(root, "docs/superpowers/plans/gone.md")}})
	if got == nil || got.PlanRel != "" {
		t.Fatalf("missing plan applied: %+v", got)
	}
}

func TestTrackerObserve_FinishOutcomeEndsFlow(t *testing.T) {
	tr, s, d, _ := newTestTracker(t)
	f := mustStart(t, tr, "Koniec", "s1", "plan", "implement", "finish")
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:writing-plans"})
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "bash", Command: "gh pr create --fill"})
	if got.Status != "running" {
		t.Fatalf("finish command during plan ended the flow: %s/%s", got.Status, got.Outcome)
	}
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:finishing-a-development-branch"})
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "bash", Command: `git push -u origin x && gh pr create --title "X"`})
	if got.Status != "done" || got.Outcome != "pr" || stepOf(got, Finish).Status != "done" {
		t.Fatalf("flow = %s/%s finish %+v", got.Status, got.Outcome, stepOf(got, Finish))
	}
	if st := storedFlow(t, s, f.ID); st.Status != "done" || st.Outcome != "pr" {
		t.Fatalf("stored = %s/%s", st.Status, st.Outcome)
	}
	if calls := d.calls(); len(calls) != 0 {
		t.Fatalf("flow without design or plan documented: %v", calls)
	}
}

func TestTrackerObserve_WorktreePathMatchesFlow(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	root := t.TempDir()
	f := mustStart(t, tr, "Worktree", "s1", "plan", "implement")
	plan := filepath.Join(root, "docs/superpowers/plans/x.md")
	writeFile(t, plan, planMD)
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})

	ledger := filepath.Join(root, ".worktrees/f/.superpowers/sdd/x/progress.md")
	writeFile(t, ledger, "# SDD ledger — plan: docs/superpowers/plans/x.md\n\nTask 1: complete (commits aaaaaaa..bbbbbbb, review clean)\n")
	got := mustObserve(t, tr, Observation{SessionID: "s2", Cwd: filepath.Join(root, ".worktrees/f"), Kind: "file", Paths: []string{ledger}})
	if got == nil || got.ID != f.ID {
		t.Fatalf("worktree ledger did not find the flow: %+v", got)
	}
	if !s.attached(f.ID, "s2") || len(got.Sessions) != 2 || got.Sessions[1] != "s2" {
		t.Fatalf("session not attached: %v", got.Sessions)
	}
	if got.DoneTasks() != 1 || got.Tasks[0].Status != "done" || got.LedgerPath != ledger {
		t.Fatalf("tasks = %+v ledger %q", got.Tasks, got.LedgerPath)
	}
	if again, _ := tr.RunningForSession("s2"); again == nil || again.ID != f.ID {
		t.Fatalf("RunningForSession(s2) = %+v", again)
	}
}

func TestTrackerObserve_NewSessionJoinsBySpecPath(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	root := t.TempDir()
	f := mustStart(t, tr, "Spec", "s1", "clarify", "plan")
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:brainstorming"})
	spec := filepath.Join(root, "docs/superpowers/specs/s-design.md")
	writeFile(t, spec, "# S\n")
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{spec}})

	got := mustObserve(t, tr, Observation{SessionID: "s2", Kind: "skill", Skill: "superpowers:writing-plans",
		Args: "Write the plan for docs/superpowers/specs/s-design.md"})
	if got == nil || got.ID != f.ID {
		t.Fatalf("session B did not join: %+v", got)
	}
	if stepOf(got, Plan).Status != "running" || !s.attached(f.ID, "s2") {
		t.Fatalf("plan %+v attached %v", stepOf(got, Plan), s.attached(f.ID, "s2"))
	}
	all, err := tr.List("all", 0)
	if err != nil || len(all) != 1 {
		t.Fatalf("List = %d flows, %v", len(all), err)
	}
}

func TestTrackerObserve_UnrelatedEventIgnored(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f, err := tr.Observe(Observation{SessionID: "s1", Kind: "bash", Command: "ls"})
	if f != nil || err != nil {
		t.Fatalf("Observe = %+v, %v", f, err)
	}
	if s.saveCount() != 0 || notified.Load() != 0 {
		t.Fatal("unrelated event saved or notified")
	}
}

func TestTrackerObserve_StoreErrorReturned(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	s.fail = errors.New("disk full")
	f, err := tr.Observe(Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:brainstorming"})
	if f != nil || err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("Observe = %+v, %v", f, err)
	}
}

func TestTrackerObserve_ConcurrentEventsKeepAllTasks(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	root := t.TempDir()
	f := mustStart(t, tr, "Paralelne", "lead", "plan", "implement")
	var plan strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&plan, "### Task %d: Úloha %d\n\n", i, i)
	}
	planPath := filepath.Join(root, "docs/superpowers/plans/p.md")
	writeFile(t, planPath, plan.String())
	mustObserve(t, tr, Observation{SessionID: "lead", Kind: "file", Paths: []string{planPath}})
	ledger := filepath.Join(root, ".superpowers/sdd/p/progress.md")
	writeFile(t, ledger, "# SDD ledger — plan: docs/superpowers/plans/p.md\n\n")

	var appendMu sync.Mutex
	var wg sync.WaitGroup
	for i := 1; i <= 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			appendMu.Lock()
			err := appendFile(ledger, fmt.Sprintf("Task %d: complete (commits aaaaaaa..bbbbbbb, review clean)\n", n))
			appendMu.Unlock()
			if err != nil {
				t.Error(err)
				return
			}
			session := "lead"
			if n%2 == 0 {
				session = fmt.Sprintf("worker-%d", n)
			}
			if _, err := tr.Observe(Observation{SessionID: session, Kind: "file", Paths: []string{ledger}}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	got := storedFlow(t, s, f.ID)
	if got.DoneTasks() != 20 {
		t.Fatalf("done tasks = %d, want 20", got.DoneTasks())
	}
	if len(got.Sessions) != 11 {
		t.Fatalf("sessions = %v", got.Sessions)
	}
}

func TestTrackerClose_UserClose(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Zatvor", "s1", "plan", "implement")
	got, err := tr.Close(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "done" || got.Outcome != "closed" {
		t.Fatalf("closed = %s/%s", got.Status, got.Outcome)
	}
	last := got.History[len(got.History)-1]
	if last.By != "používateľ" || last.At != got.EndedAt {
		t.Fatalf("history = %+v", got.History)
	}
	if st := storedFlow(t, s, f.ID); st.Status != "done" || st.Outcome != "closed" {
		t.Fatalf("stored = %s/%s", st.Status, st.Outcome)
	}
	if _, err := tr.Close(f.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second close err = %v", err)
	}
	if _, err := tr.Close("flow-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown close err = %v", err)
	}
}

func TestTrackerSetSteps_ValidatesAndRecords(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Kroky", "s1", "plan")
	if _, err := tr.SetSteps(f.ID, []string{"plan", "deploy"}, "why"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown step err = %v", err)
	}
	if _, err := tr.SetSteps(f.ID, []string{"plan"}, ""); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "reason") {
		t.Fatalf("empty reason err = %v", err)
	}
	if _, err := tr.SetSteps("flow-none", []string{"plan"}, "why"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown flow err = %v", err)
	}
	got, err := tr.SetSteps(f.ID, []string{"diagnose", "plan", "implement"}, "it is a bug")
	if err != nil {
		t.Fatal(err)
	}
	last := got.History[len(got.History)-1]
	if len(got.Steps) != 3 || last.By != "vedenie" || last.Reason != "it is a bug" {
		t.Fatalf("steps %+v history %+v", got.Steps, last)
	}
	if st := storedFlow(t, s, f.ID); len(st.Steps) != 3 {
		t.Fatalf("stored steps = %+v", st.Steps)
	}
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.SetSteps(f.ID, []string{"plan"}, "why"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ended flow err = %v", err)
	}
}

func TestTrackerGet_UnknownIsNotFound(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Get", "s1", "plan")
	got, err := tr.Get(f.ID)
	if err != nil || got.ID != f.ID || got.Title != "Get" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := tr.Get("flow-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestTrackerList_FiltersStatus(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	mustStart(t, tr, "A", "s1", "plan")
	mustStart(t, tr, "B", "s1", "plan") // replaces A
	for status, want := range map[string][]string{
		"all":       {"flow-b", "flow-a"},
		"":          {"flow-b", "flow-a"},
		"running":   {"flow-b"},
		"abandoned": {"flow-a"},
		"done":      {},
	} {
		got, err := tr.List(status, 10)
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, f := range got {
			ids = append(ids, f.ID)
		}
		if strings.Join(ids, ",") != strings.Join(want, ",") {
			t.Errorf("List(%q) = %v, want %v", status, ids, want)
		}
	}
}

func TestTrackerRunningForSession_NoneIsNil(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f, err := tr.RunningForSession("nobody")
	if f != nil || err != nil {
		t.Fatalf("RunningForSession = %+v, %v", f, err)
	}
}

const approvalPlan = "# Plan\n\n### Task 1: One\n\n**Náročnosť:** bežná\n\n### Task 2: Two\n\n**Náročnosť:** bežná\n"

func TestTrackerObserve_ImplementWithoutApprovalWarns(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	root := t.TempDir()
	f := mustStart(t, tr, "Schválenie", "s1", "plan", "implement")
	plan := filepath.Join(root, "docs/superpowers/plans/x.md")
	writeFile(t, plan, approvalPlan)
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:subagent-driven-development"})
	if !hasWarning(got, warnNoApproval) {
		t.Fatalf("warnings = %v; want %q", got.Warnings, warnNoApproval)
	}
	got, err := tr.Approve(f.ID, "súhlasím", "")
	if err != nil {
		t.Fatal(err)
	}
	if hasWarning(got, warnNoApproval) || got.Approval == nil || got.Approval.Tasks != 2 {
		t.Fatalf("approved = %+v", got)
	}
	last := got.History[len(got.History)-1]
	if last.By != "používateľ" || last.Change != "plán schválený" || last.Reason != "súhlasím" {
		t.Errorf("history = %+v", last)
	}
	st := storedFlow(t, s, f.ID)
	if st.Approval == nil || hasWarning(st, warnNoApproval) {
		t.Fatalf("stored = %+v", st)
	}
	// An approved plan gives no warning when implement starts again.
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "skill", Skill: "superpowers:executing-plans"})
	if hasWarning(got, warnNoApproval) {
		t.Errorf("warnings = %v", got.Warnings)
	}
}

// A plan written through Bash sends no file event, so the approval names the file itself.
func TestTrackerApprove_ReadsTheNamedPlan(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Plán z Bashu", "s1", "plan", "implement")
	plan := filepath.Join(t.TempDir(), "docs/superpowers/plans/x.md")
	writeFile(t, plan, approvalPlan)
	got, err := tr.Approve(f.ID, "ok", plan)
	if err != nil {
		t.Fatal(err)
	}
	if got.Approval == nil || got.Approval.Tasks != 2 || got.PlanPath != plan {
		t.Fatalf("approved = %+v", got)
	}
	// The plan changed unseen: naming it again renews the approval instead of a conflict.
	writeFile(t, plan, approvalPlan+"\n### Task 3: Three\n")
	if got, err = tr.Approve(f.ID, "ok", plan); err != nil || got.Approval.Tasks != 3 || got.Approval.Stale {
		t.Fatalf("approved again = %+v, %v", got, err)
	}
}

func TestTrackerApprove_RejectsABadPlanPath(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Zlá cesta", "s1", "plan")
	root := t.TempDir()
	other := filepath.Join(root, "notes.md")
	writeFile(t, other, approvalPlan)
	for _, p := range []string{"docs/superpowers/plans/x.md", other, filepath.Join(root, "docs/superpowers/plans/none.md")} {
		if _, err := tr.Approve(f.ID, "ok", p); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "plan_path") {
			t.Errorf("plan_path %q: err = %v, want ErrInvalid naming plan_path", p, err)
		}
	}
}

func TestTrackerApprove_ClosedFlowInvalid(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Zatvorený", "s1", "plan")
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Approve(f.ID, "x", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("closed err = %v", err)
	}
	if _, err := tr.Approve("flow-none", "x", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown err = %v", err)
	}
}

func TestTrackerApprove_ValidatesSummary(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Súhrn", "s1", "plan")
	for _, sum := range []string{"", "   ", strings.Repeat("š", 501)} {
		if _, err := tr.Approve(f.ID, sum, ""); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "summary") {
			t.Errorf("summary len %d err = %v", len(sum), err)
		}
	}
	// No plan yet: valid summary, but nothing to approve.
	if _, err := tr.Approve(f.ID, "ok", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("no plan err = %v", err)
	}
}

func TestTrackerSetDifficulty_BadKeyInvalid(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	root := t.TempDir()
	f := mustStart(t, tr, "Stupeň", "s1", "plan")
	plan := filepath.Join(root, "docs/superpowers/plans/x.md")
	writeFile(t, plan, approvalPlan)
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})
	for _, bad := range []string{"bežná", "jednoduchá", "náročná", "Hard", "", "easy"} {
		if _, err := tr.SetDifficulty(f.ID, 1, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("key %q err = %v", bad, err)
		}
	}
	if _, err := tr.SetDifficulty(f.ID, 9, "hard"); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown task err = %v", err)
	}
	if _, err := tr.SetDifficulty("flow-none", 1, "hard"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow err = %v", err)
	}
	got, err := tr.SetDifficulty(f.ID, 2, "hard")
	if err != nil {
		t.Fatal(err)
	}
	if got.Tasks[1].Difficulty != Hard || got.Tasks[1].DifficultyBy != "používateľ" {
		t.Fatalf("task = %+v", got.Tasks[1])
	}
	if st := storedFlow(t, s, f.ID); st.DifficultyOverrides[2] != Hard {
		t.Fatalf("stored overrides = %v", st.DifficultyOverrides)
	}
	if _, err := tr.Approve(f.ID, "ok", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.SetDifficulty(f.ID, 1, "simple"); !errors.Is(err, ErrConflict) {
		t.Errorf("after approval err = %v", err)
	}
}

func TestTrackerObserve_LedgerSetsWorktreeAndBranch(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	tmp := t.TempDir()
	wt, main := filepath.Join(tmp, "wt"), filepath.Join(tmp, "main")
	writeFile(t, filepath.Join(wt, ".git/HEAD"), "ref: refs/heads/feat\n")
	writeFile(t, filepath.Join(main, ".git/HEAD"), "ref: refs/heads/main\n")
	mustStart(t, tr, "Vetva", "s1", "plan", "implement")

	ledger := filepath.Join(wt, ".superpowers/sdd/x/progress.md")
	writeFile(t, ledger, "# SDD ledger — plan: docs/superpowers/plans/x.md\n")
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{ledger}})
	if got.Worktree != wt || got.Branch != "feat" {
		t.Fatalf("after the ledger: worktree %q branch %q", got.Worktree, got.Branch)
	}

	plan := filepath.Join(main, "docs/superpowers/plans/x.md")
	writeFile(t, plan, planMD)
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})
	if got.Worktree != wt || got.Branch != "feat" {
		t.Fatalf("a plan write overwrote them: worktree %q branch %q", got.Worktree, got.Branch)
	}
}

func TestTrackerObserve_PlanSetsWorktreeUntilLedger(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	tmp := t.TempDir()
	a, b := filepath.Join(tmp, "a"), filepath.Join(tmp, "b")
	writeFile(t, filepath.Join(a, ".git/HEAD"), "ref: refs/heads/one\n")
	writeFile(t, filepath.Join(b, ".git/HEAD"), "ref: refs/heads/two\n")
	mustStart(t, tr, "Plán", "s1", "plan")

	planA := filepath.Join(a, "docs/superpowers/plans/x.md")
	writeFile(t, planA, planMD)
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{planA}})
	if got.Worktree != a || got.Branch != "one" {
		t.Fatalf("plan before any ledger: worktree %q branch %q", got.Worktree, got.Branch)
	}
	planB := filepath.Join(b, "docs/superpowers/plans/x.md")
	writeFile(t, planB, planMD)
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{planB}})
	if got.Worktree != b || got.Branch != "two" {
		t.Fatalf("later plan before any ledger: worktree %q branch %q", got.Worktree, got.Branch)
	}
}

// While a coordinator runs, the flow's checkout and ledger are those of its worktree: plan and
// ledger writes in the main checkout leave them, writes in the worktree (here under another
// spelling than the one recorded) move them. Once the coordinator has exited, the main checkout
// moves them again.
func TestTrackerObserve_CoordinatorWorktreeKeepsCheckoutAndLedger(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	wt := filepath.Join(main, ".stratus/worktrees/flow-x")
	writeFile(t, filepath.Join(main, ".git/HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(wt, ".git/HEAD"), "ref: refs/heads/flow/x\n")
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	f := mustStart(t, tr, "Koordinátor", "s1", "plan", "implement")
	mainPlan := filepath.Join(main, "docs/superpowers/plans/x.md")
	writeFile(t, mainPlan, planMD)
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{mainPlan}})

	if _, err := tr.SetCoordinator(f.ID, CoordinatorInfo{TerminalID: "term-1", Label: "Koordinátor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.SetWorktree(f.ID, filepath.Join(link, ".stratus/worktrees/flow-x"), "flow/x"); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.AttachCoordinatorSession(f.ID, "c1"); err != nil {
		t.Fatal(err)
	}

	wtLedger := filepath.Join(wt, ".superpowers/sdd/x/progress.md")
	writeFile(t, wtLedger, "# SDD ledger — plan: docs/superpowers/plans/x.md\n\nTask 1: complete (commits a..b)\n")
	got := mustObserve(t, tr, Observation{SessionID: "c1", Kind: "file", Paths: []string{wtLedger}})
	if got.LedgerPath != wtLedger || got.Worktree != wt || got.Branch != "flow/x" || got.DoneTasks() != 1 {
		t.Fatalf("coordinator's ledger: ledger %q worktree %q branch %q done %d", got.LedgerPath, got.Worktree, got.Branch, got.DoneTasks())
	}

	mainLedger := filepath.Join(main, ".superpowers/sdd/x/progress.md")
	writeFile(t, mainLedger, "# SDD ledger — plan: docs/superpowers/plans/x.md\n")
	writeFile(t, mainPlan, planMD+"\n")
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{mainLedger}})
	got = mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{mainPlan}})
	if got.LedgerPath != wtLedger || got.Worktree != wt || got.Branch != "flow/x" || got.DoneTasks() != 1 {
		t.Fatalf("main checkout writes moved the coordinator's: ledger %q worktree %q branch %q done %d",
			got.LedgerPath, got.Worktree, got.Branch, got.DoneTasks())
	}
	if got.PlanContent != planMD+"\n" {
		t.Errorf("the plan written in the main checkout was not read")
	}

	if _, err := tr.CoordinatorExited("term-1"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, mainLedger, "# SDD ledger — plan: docs/superpowers/plans/x.md\n\n")
	mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{mainLedger}})
	if st := storedFlow(t, s, f.ID); st.LedgerPath != mainLedger || st.Worktree != main || st.Branch != "main" {
		t.Errorf("after the coordinator exited: ledger %q worktree %q branch %q, want the main checkout's", st.LedgerPath, st.Worktree, st.Branch)
	}
}

func TestTrackerStart_TakesBrainstormingBeforeStart(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	root := t.TempDir()
	spec := filepath.Join(root, "docs/superpowers/specs/a.md")
	writeFile(t, spec, "# A\n")
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:brainstorming"})
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "file", Paths: []string{spec}})
	if all, _ := tr.List("all", 0); len(all) != 0 {
		t.Fatalf("remembering created %d flows", len(all))
	}

	f := mustStart(t, tr, "Funkcia", "S", "clarify", "plan")
	// Brainstorming goes on after flow_start: the step runs from the skill's start.
	if c := stepOf(f, Clarify); c.Status != "running" || c.EndedAt != "" || c.StartedAt == "" || c.StartedAt >= f.CreatedAt {
		t.Fatalf("clarify = %+v, want running since before the flow (created %s)", c, f.CreatedAt)
	}
	if f.DesignRel != "docs/superpowers/specs/a.md" || f.DesignPath != spec || f.DesignContent != "# A\n" {
		t.Fatalf("design = %q %q %q", f.DesignPath, f.DesignRel, f.DesignContent)
	}
	last := f.History[len(f.History)-1]
	if last.By != "stratus" || last.Change != "Krok „Ujasnenie“ začal pred založením flow" {
		t.Fatalf("history = %+v", f.History)
	}
	if st := storedFlow(t, s, f.ID); stepOf(st, Clarify).Status != "running" || st.DesignRel != f.DesignRel {
		t.Fatalf("stored = %+v", st)
	}
	// It ends when the plan starts.
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:writing-plans"})
	if st := storedFlow(t, s, f.ID); stepOf(st, Clarify).Status != "done" || stepOf(st, Clarify).EndedAt == "" || stepOf(st, Plan).Status != "running" {
		t.Fatalf("after writing-plans: steps %+v, want clarify done and plan running", st.Steps)
	}

	// The entry was consumed: a second flow of the session gets nothing.
	g := mustStart(t, tr, "Druhá", "S", "clarify", "plan")
	if stepOf(g, Clarify).Status != "pending" || g.DesignRel != "" {
		t.Fatalf("second flow took consumed work: %+v design %q", g.Steps, g.DesignRel)
	}
}

func TestTrackerStart_PreFlowStepMissingFromFlowIsSkipped(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:systematic-debugging"})
	f := mustStart(t, tr, "Oprava", "S", "plan", "implement")
	if len(f.Steps) != 2 || stepOf(f, Diagnose).Key != "" {
		t.Fatalf("steps %+v; the flow must not gain a step", f.Steps)
	}
	if len(f.History) != 2 || f.History[1].By != "stratus" || f.History[1].Change != "Krok „Príčina“ začal pred založením flow" {
		t.Fatalf("history = %+v; the line is written even without the step", f.History)
	}
}

func TestTrackerStart_TakesDebuggingBeforeStart(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:systematic-debugging"})
	f := mustStart(t, tr, "Chyba", "S", "diagnose", "plan")
	if got := stepOf(f, Diagnose).Status; got != "running" {
		t.Fatalf("diagnose = %q, want running", got)
	}
	last := f.History[len(f.History)-1]
	if last.By != "stratus" || last.Change != "Krok „Príčina“ začal pred založením flow" {
		t.Fatalf("history = %+v", f.History)
	}
}

func TestTrackerStart_UnreadableRememberedSpecIsLeftOut(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	spec := filepath.Join(root, "docs/superpowers/specs/dir.md")
	if err := os.MkdirAll(spec, 0o755); err != nil { // reading it fails with EISDIR
		t.Fatal(err)
	}
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:brainstorming"})
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "file", Paths: []string{spec}})

	f := mustStart(t, tr, "Nečitateľná", "S", "clarify", "plan")
	if f.DesignRel != "" || f.DesignContent != "" {
		t.Fatalf("unreadable spec became the design: %q", f.DesignRel)
	}
	if stepOf(f, Clarify).Status != "running" {
		t.Fatalf("clarify = %+v", stepOf(f, Clarify))
	}
	if _, kept := tr.pre["S"]; kept {
		t.Fatal("the memory survived the failed read")
	}
	if _, err := tr.Start(StartInput{Title: "Ďalšia", Reason: "r", SessionID: "S", Steps: []string{"plan"}}); err != nil {
		t.Fatalf("later Start: %v", err)
	}
}

func TestTrackerObserve_AutoFlowWithUnreadableSpecArgsStillCreated(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs/superpowers/specs/dir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := mustObserve(t, tr, Observation{SessionID: "s1", Cwd: root, Kind: "skill", Skill: "superpowers:writing-plans",
		Args: "docs/superpowers/specs/dir.md"})
	if f == nil || f.DesignRel != "" {
		t.Fatalf("flow = %+v", f)
	}
}

func TestTrackerStart_AdoptingDoesNotTakePreFlowMemory(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	auto := mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:writing-plans", Args: "Auto"})
	if auto == nil {
		t.Fatal("no auto flow")
	}
	tr.pre["S"] = preFlow{step: Clarify, at: tr.now()}

	f := mustStart(t, tr, "Prevzatý", "S", "clarify", "plan")
	if f.ID != auto.ID || stepOf(f, Clarify).Status != "pending" {
		t.Fatalf("adopted %s steps %+v; adopting must not take pre-flow memory", f.ID, f.Steps)
	}
	if _, kept := tr.pre["S"]; !kept {
		t.Fatal("adopting consumed the memory")
	}
}

func TestTrackerObserve_AutoFlowTakesPreFlowMemory(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	spec := filepath.Join(root, "docs/superpowers/specs/a.md")
	writeFile(t, spec, "# A\n")
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:brainstorming"})
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "file", Paths: []string{spec}})
	f := mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:writing-plans", Args: "Pokračovanie"})
	if f == nil || f.DesignRel != "docs/superpowers/specs/a.md" {
		t.Fatalf("auto flow = %+v", f)
	}
	if len(f.Steps) != 1 || f.Steps[0].Key != Plan {
		t.Fatalf("steps = %+v", f.Steps)
	}
}

func TestTrackerObserve_AutoFlowTakesSpecFromArgs(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	spec := filepath.Join(root, "docs/superpowers/specs/a.md")
	writeFile(t, spec, "# Zadanie\n")
	f := mustObserve(t, tr, Observation{SessionID: "s1", Cwd: root, Kind: "skill", Skill: "superpowers:writing-plans",
		Args: "docs/superpowers/specs/a.md"})
	if f == nil || f.DesignRel != "docs/superpowers/specs/a.md" || f.DesignPath != spec || f.DesignContent != "# Zadanie\n" {
		t.Fatalf("flow = %+v", f)
	}

	missing := mustObserve(t, tr, Observation{SessionID: "s2", Cwd: root, Kind: "skill", Skill: "superpowers:writing-plans",
		Args: "docs/superpowers/specs/missing.md"})
	if missing == nil || missing.DesignRel != "" {
		t.Fatalf("missing spec produced a design: %+v", missing)
	}
}

func TestTrackerStart_PreFlowMemoryExpires(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	spec := filepath.Join(root, "docs/superpowers/specs/a.md")
	writeFile(t, spec, "# A\n")
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:brainstorming"})
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "file", Paths: []string{spec}})
	inner := tr.now
	tr.now = func() time.Time { return inner().Add(13 * time.Hour) }

	f := mustStart(t, tr, "Neskoro", "S", "clarify", "plan")
	if stepOf(f, Clarify).Status != "pending" || f.DesignRel != "" || len(f.History) != 1 {
		t.Fatalf("expired memory was taken: %+v design %q history %+v", f.Steps, f.DesignRel, f.History)
	}
}

func TestTrackerStart_PreFlowMemoryJustUnderTTLIsTaken(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	root := t.TempDir()
	spec := filepath.Join(root, "docs/superpowers/specs/a.md")
	writeFile(t, spec, "# A\n")
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:brainstorming"})
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "file", Paths: []string{spec}})
	inner := tr.now
	tr.now = func() time.Time { return inner().Add(11*time.Hour + 59*time.Minute) }

	f := mustStart(t, tr, "Včas", "S", "clarify", "plan")
	if stepOf(f, Clarify).Status != "running" || f.DesignRel != "docs/superpowers/specs/a.md" {
		t.Fatalf("memory just under the TTL was not taken: %+v design %q", f.Steps, f.DesignRel)
	}
}

func TestTrackerObserve_PreFlowMemoryCapsSessions(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	for i := 0; i < maxPreFlows+10; i++ {
		mustObserve(t, tr, Observation{SessionID: fmt.Sprintf("s%d", i), Kind: "skill", Skill: "superpowers:brainstorming"})
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.pre) != maxPreFlows {
		t.Fatalf("pre-flow memory holds %d sessions, want %d", len(tr.pre), maxPreFlows)
	}
	if _, ok := tr.pre["s0"]; ok {
		t.Fatal("the oldest session was kept")
	}
	if _, ok := tr.pre[fmt.Sprintf("s%d", maxPreFlows+9)]; !ok {
		t.Fatal("the newest session was dropped")
	}
}

func TestTrackerRecordRaise_AppendsToRunningFlow(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := mustStart(t, tr, "Zvýšenie", "s1", "plan", "implement")
	before := notified.Load()
	if err := tr.RecordRaise("s1", "Zvýšený stupeň pre Implementácia: jednoduchá → bežná", "BLOCKED twice"); err != nil {
		t.Fatal(err)
	}
	st := storedFlow(t, s, f.ID)
	last := st.History[len(st.History)-1]
	if last.By != "vedenie" || last.Change != "Zvýšený stupeň pre Implementácia: jednoduchá → bežná" || last.Reason != "BLOCKED twice" {
		t.Errorf("history = %+v", last)
	}
	if notified.Load() != before+1 {
		t.Errorf("notified %d times, want %d", notified.Load(), before+1)
	}
}

func TestTrackerRecordRaise_NoRunningFlowIsNoOp(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	if err := tr.RecordRaise("nobody", "change", "reason"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if s.saveCount() != 0 {
		t.Errorf("saves = %d, want 0", s.saveCount())
	}
}

func TestTrackerSetCoordinator_RecordsStartAndFailure(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := mustStart(t, tr, "Koordinátor", "s1", "plan", "implement")
	before := notified.Load()

	got, err := tr.SetCoordinator(f.ID, CoordinatorInfo{TerminalID: "coordinator-1", Label: "Koordinátor"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Coordinator == nil || got.Coordinator.TerminalID != "coordinator-1" || got.Coordinator.Label != "Koordinátor" || got.Coordinator.StartedAt == "" {
		t.Fatalf("coordinator = %+v", got.Coordinator)
	}
	st := storedFlow(t, s, f.ID)
	if last := st.History[len(st.History)-1]; last.By != "stratus" || last.Change != "Koordinátor spustený v záložke „Koordinátor“" {
		t.Errorf("history = %+v", last)
	}
	if notified.Load() != before+1 {
		t.Errorf("notified %d times, want %d", notified.Load(), before+1)
	}

	if _, err := tr.SetCoordinator(f.ID, CoordinatorInfo{Error: "claude sa nenašiel"}); err != nil {
		t.Fatal(err)
	}
	st = storedFlow(t, s, f.ID)
	if last := st.History[len(st.History)-1]; last.By != "stratus" || last.Change != "Koordinátor sa nespustil: claude sa nenašiel" {
		t.Errorf("history = %+v", last)
	}
	if st.Coordinator.Label != "" || st.Coordinator.Error != "claude sa nenašiel" {
		t.Errorf("coordinator = %+v, want only the error", st.Coordinator)
	}
}

func TestTrackerSetCoordinator_KeepsNudgesAndSkipsRepeatedHistory(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Pripomienky", "s1", "plan", "implement")
	if _, err := tr.SetCoordinator(f.ID, CoordinatorInfo{TerminalID: "c1", Label: "Koordinátor"}); err != nil {
		t.Fatal(err)
	}
	// The nudge count belongs to the flow; a new coordinator keeps it.
	st := storedFlow(t, s, f.ID)
	st.Coordinator.Nudges = 2
	if err := tr.save(st, st.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	got, err := tr.SetCoordinator(f.ID, CoordinatorInfo{TerminalID: "c1", Label: "Koordinátor", SessionID: "sess-c"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Coordinator.Nudges != 2 || got.Coordinator.SessionID != "sess-c" {
		t.Errorf("coordinator = %+v, want nudges 2 and the session", got.Coordinator)
	}
	if n := len(got.History); n != len(st.History) {
		t.Errorf("history grew to %d for the same terminal: %+v", n, got.History[n-1])
	}
}

func TestTrackerSetCoordinator_EndedOrUnknownFlow(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Koniec", "s1", "plan")
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.SetCoordinator(f.ID, CoordinatorInfo{Error: "x"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("ended flow err = %v, want ErrInvalid", err)
	}
	if _, err := tr.SetCoordinator("flow-none", CoordinatorInfo{Error: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow err = %v, want ErrNotFound", err)
	}
}

func TestTrackerSetWorktree_RecordsDirBranchAndHistory(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Worktree", "s1", "plan", "implement")
	got, err := tr.SetWorktree(f.ID, "/p/.stratus/worktrees/flow-worktree", "flow/flow-worktree")
	if err != nil {
		t.Fatal(err)
	}
	if got.Worktree != "/p/.stratus/worktrees/flow-worktree" || got.Branch != "flow/flow-worktree" {
		t.Errorf("worktree = %q branch = %q", got.Worktree, got.Branch)
	}
	st := storedFlow(t, s, f.ID)
	if last := st.History[len(st.History)-1]; last.By != "stratus" || last.Change != "Worktree pripravený: /p/.stratus/worktrees/flow-worktree (vetva flow/flow-worktree)" {
		t.Errorf("history = %+v", last)
	}
}

func TestTrackerSetWorktree_Validates(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Neplatný", "s1", "plan")
	for _, c := range []struct{ dir, branch string }{
		{"", "flow/x"}, {"relative/dir", "flow/x"}, {"/abs", ""}, {"/abs", "  "},
	} {
		if _, err := tr.SetWorktree(f.ID, c.dir, c.branch); !errors.Is(err, ErrInvalid) {
			t.Errorf("SetWorktree(%q, %q) err = %v, want ErrInvalid", c.dir, c.branch, err)
		}
	}
	if _, err := tr.SetWorktree("flow-none", "/abs", "b"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow err = %v, want ErrNotFound", err)
	}
}

func TestTrackerCoordinatorExited_ForgetsTheTab(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := mustStart(t, tr, "Koniec záložky", "s1", "plan", "implement")
	if _, err := tr.SetCoordinator(f.ID, CoordinatorInfo{TerminalID: "c1", Label: "Koordinátor 2", SessionID: "sess-c"}); err != nil {
		t.Fatal(err)
	}
	before := storedFlow(t, s, f.ID)
	notes := notified.Load()

	got, err := tr.CoordinatorExited("c1")
	if err != nil || got == nil || got.ID != f.ID {
		t.Fatalf("CoordinatorExited(c1) = %+v, %v; want the flow", got, err)
	}
	st := storedFlow(t, s, f.ID)
	c := st.Coordinator
	if c.TerminalID != "" || c.Label != "" || c.SessionID != "sess-c" || c.StartedAt != before.Coordinator.StartedAt {
		t.Errorf("coordinator = %+v, want the tab forgotten and the rest kept", c)
	}
	if last := st.History[len(st.History)-1]; last.By != "stratus" || last.Change != "Koordinátor skončil: záložka „Koordinátor 2“ sa zavrela." {
		t.Errorf("history = %+v", last)
	}
	if notified.Load() != notes+1 {
		t.Errorf("notified %d times, want %d", notified.Load(), notes+1)
	}
}

func TestTrackerCoordinatorExited_OtherTerminalOrEndedFlowChangesNothing(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Bez zmeny", "s1", "plan", "implement")
	if _, err := tr.SetCoordinator(f.ID, CoordinatorInfo{TerminalID: "c1", Label: "Koordinátor"}); err != nil {
		t.Fatal(err)
	}
	saves := s.saveCount()
	if got, err := tr.CoordinatorExited("lead-1"); got != nil || err != nil {
		t.Errorf("CoordinatorExited(lead-1) = %+v, %v; want nil", got, err)
	}
	if s.saveCount() != saves {
		t.Errorf("another terminal's exit saved: saves = %d, want %d", s.saveCount(), saves)
	}
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	saves = s.saveCount()
	if got, err := tr.CoordinatorExited("c1"); got != nil || err != nil {
		t.Errorf("CoordinatorExited(c1) on an ended flow = %+v, %v; want nil", got, err)
	}
	if s.saveCount() != saves {
		t.Errorf("saves = %d, want %d", s.saveCount(), saves)
	}
	if st := storedFlow(t, s, f.ID); st.Coordinator.Label != "Koordinátor" {
		t.Errorf("ended flow coordinator = %+v, want it unchanged", st.Coordinator)
	}
}

// coordinatedFlow is a running flow with a three-task plan, as a coordinator would work on it.
// ledger, when not empty, is the SDD ledger content the flow has read.
func coordinatedFlow(t *testing.T, tr *Tracker, ledger string) *Flow {
	t.Helper()
	root := t.TempDir()
	f := mustStart(t, tr, "Koordinovaný", "s1", "plan", "implement")
	plan := filepath.Join(root, "docs/superpowers/plans/x.md")
	writeFile(t, plan, "# Plan\n\n### Task 1: One\n\n### Task 2: Two\n\n### Task 3: Three\n")
	got := mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{plan}})
	if len(got.Tasks) != 3 {
		t.Fatalf("plan tasks = %+v", got.Tasks)
	}
	if ledger != "" {
		path := filepath.Join(root, ".superpowers/sdd/x/progress.md")
		writeFile(t, path, "# SDD ledger — plan: docs/superpowers/plans/x.md\n\n"+ledger)
		mustObserve(t, tr, Observation{SessionID: "s1", Kind: "file", Paths: []string{path}})
	}
	if _, err := tr.SetCoordinator(f.ID, CoordinatorInfo{TerminalID: "term-1", Label: "Koordinátor"}); err != nil {
		t.Fatalf("SetCoordinator: %v", err)
	}
	return f
}

func TestTrackerRemind_OnlyWhileTasksOpen(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)

	noLedger := coordinatedFlow(t, tr, "")
	if reason, ok, err := tr.Remind(noLedger.ID, "Koordinátorovi"); err != nil || ok || reason != "" {
		t.Fatalf("no ledger: Remind = %q %v %v, want no reminder", reason, ok, err)
	}

	partial := coordinatedFlow(t, tr, "Task 1: complete (commits aaaaaaa..bbbbbbb)\nTask 2: complete (commits bbbbbbb..ccccccc)\n")
	reason, ok, err := tr.Remind(partial.ID, "Koordinátorovi")
	want := "Realizácia ešte nie je hotová: chýbajú úlohy 3. Pokračuj podľa záznamu SDD. " +
		"Otvorené body rozhodni sám a rozhodnutie zapíš do záznamu; cez AskUserQuestion sa pýtaj len pred nevratným krokom, zlúčením, pushom alebo nasadením. " +
		"Ak ťa používateľ požiadal prestať, skonči bez ďalšej práce."
	if err != nil || !ok || reason != want {
		t.Fatalf("2 of 3 done: Remind = %q %v %v, want %q", reason, ok, err, want)
	}
	st := storedFlow(t, s, partial.ID)
	if st.Reminders == nil || st.Reminders.Count != 1 || st.Coordinator.TerminalID != "term-1" {
		t.Errorf("coordinator = %+v, want 1 reminder and the terminal kept", st.Coordinator)
	}
	if h := st.History[len(st.History)-1]; h.Change != "Pripomienka Koordinátorovi (1/3)" || h.By != "stratus" {
		t.Errorf("last history = %+v", h)
	}

	open := coordinatedFlow(t, tr, "Task 2: complete (commits bbbbbbb..ccccccc)\n")
	if reason, ok, _ := tr.Remind(open.ID, "Koordinátorovi"); !ok || !strings.Contains(reason, "chýbajú úlohy 1, 3.") {
		t.Errorf("tasks 1 and 3 open: Remind = %q %v, want them listed comma-separated", reason, ok)
	}

	all := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\nTask 2: complete (commits b..c)\nTask 3: complete (commits c..d)\n")
	if reason, ok, err := tr.Remind(all.ID, "Koordinátorovi"); err != nil || ok || reason != "" {
		t.Errorf("all complete: Remind = %q %v %v, want no reminder", reason, ok, err)
	}
}

func TestTrackerRemind_CapThree(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\n")
	for n := 1; n <= 3; n++ {
		if _, ok, err := tr.Remind(f.ID, "Koordinátorovi"); err != nil || !ok {
			t.Fatalf("nudge %d: ok=%v err=%v", n, ok, err)
		}
	}
	if reason, ok, err := tr.Remind(f.ID, "Koordinátorovi"); err != nil || ok || reason != "" {
		t.Fatalf("4th nudge = %q %v %v, want none", reason, ok, err)
	}
	st := storedFlow(t, s, f.ID)
	if st.Reminders.Count != 3 || st.History[len(st.History)-1].Change != "Pripomienka Koordinátorovi (3/3)" {
		t.Errorf("reminders = %+v, last history %+v", st.Reminders, st.History[len(st.History)-1])
	}
}

func TestTrackerRemind_EndedFlowAndUnknown(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\n")
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, ok, err := tr.Remind(f.ID, "Koordinátorovi"); err != nil || ok {
		t.Errorf("ended flow: ok=%v err=%v, want no reminder", ok, err)
	}
	if _, _, err := tr.Remind("nope", "Koordinátorovi"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow: err = %v, want ErrNotFound", err)
	}
}

func TestAttachCoordinatorSession_KeepsTheRestOfTheCoordinator(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := coordinatedFlow(t, tr, "")
	before := storedFlow(t, s, f.ID)
	n := notified.Load()

	got, err := tr.AttachCoordinatorSession(f.ID, "coord-session")
	if err != nil {
		t.Fatalf("AttachCoordinatorSession: %v", err)
	}
	c := got.Coordinator
	if c.SessionID != "coord-session" || c.TerminalID != "term-1" || c.Label != "Koordinátor" || c.StartedAt != before.Coordinator.StartedAt {
		t.Errorf("coordinator = %+v, want the session set and the rest of %+v kept", c, before.Coordinator)
	}
	if !s.attached(f.ID, "coord-session") {
		t.Error("session not attached in the store")
	}
	if running, err := tr.RunningForSession("coord-session"); err != nil || running == nil || running.ID != f.ID {
		t.Errorf("RunningForSession = %+v %v, want the flow", running, err)
	}
	if notified.Load() == n {
		t.Error("the change was not announced")
	}
	if st := storedFlow(t, s, f.ID); st.Coordinator.SessionID != "coord-session" {
		t.Errorf("stored coordinator = %+v", st.Coordinator)
	}
	// Again: nothing breaks and the session is listed once.
	again, err := tr.AttachCoordinatorSession(f.ID, "coord-session")
	if err != nil || len(again.Sessions) != len(got.Sessions) {
		t.Errorf("second attach: sessions %v -> %v, err %v", got.Sessions, again.Sessions, err)
	}
}

func TestAttachCoordinatorSession_EndedAndUnknown(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := coordinatedFlow(t, tr, "")
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := tr.AttachCoordinatorSession(f.ID, "s"); !errors.Is(err, ErrInvalid) {
		t.Errorf("ended flow: err = %v, want ErrInvalid", err)
	}
	if _, err := tr.AttachCoordinatorSession("nope", "s"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow: err = %v, want ErrNotFound", err)
	}
}

// ledgerOnDisk rewrites the ledger the flow follows, as a shell append would: the tracker
// is told nothing, only the file's content and mtime change.
func ledgerOnDisk(t *testing.T, s *fakeStore, id, lines string) string {
	t.Helper()
	path := storedFlow(t, s, id).LedgerPath
	if err := appendFile(path, lines); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTrackerRemind_ReadsTheLedgerAgain(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)

	done := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\n")
	ledgerOnDisk(t, s, done.ID, "Task 2: complete (commits b..c)\nTask 3: complete (commits c..d)\n")
	if reason, ok, err := tr.Remind(done.ID, "Koordinátorovi"); err != nil || ok || reason != "" {
		t.Errorf("ledger on disk is complete: Remind = %q %v %v, want no reminder", reason, ok, err)
	}
	if st := storedFlow(t, s, done.ID); st.DoneTasks() != 3 || st.Reminders != nil {
		t.Errorf("stored: done %d, reminders %+v, want the ledger read and no reminder counted", st.DoneTasks(), st.Reminders)
	}

	partial := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\n")
	ledgerOnDisk(t, s, partial.ID, "Task 2: complete (commits b..c)\n")
	reason, ok, err := tr.Remind(partial.ID, "Koordinátorovi")
	if err != nil || !ok || !strings.Contains(reason, "chýbajú úlohy 3.") {
		t.Errorf("2 of 3 on disk: Remind = %q %v %v, want a nudge naming task 3", reason, ok, err)
	}
}

func TestTrackerRemind_GoneLedgerMeansNoNudge(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\n")
	if err := os.Remove(storedFlow(t, s, f.ID).LedgerPath); err != nil {
		t.Fatal(err)
	}
	if reason, ok, err := tr.Remind(f.ID, "Koordinátorovi"); err != nil || ok || reason != "" {
		t.Errorf("ledger removed: Remind = %q %v %v, want no reminder", reason, ok, err)
	}
	if st := storedFlow(t, s, f.ID); st.Reminders != nil {
		t.Errorf("reminders = %+v, want none", st.Reminders)
	}
}

func TestTrackerStart_PreFlowStepStartsWhenItsSkillRan(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	clock := time.Date(2026, 12, 18, 9, 41, 9, 0, time.UTC)
	tr.now = func() time.Time { return clock }
	root := t.TempDir()
	spec := filepath.Join(root, "docs/superpowers/specs/a.md")
	writeFile(t, spec, "# A\n")

	mustObserve(t, tr, Observation{SessionID: "S", Kind: "skill", Skill: "superpowers:brainstorming"})
	// The design is written later, still before the flow: it must not move the step's start.
	clock = clock.Add(5 * time.Minute)
	mustObserve(t, tr, Observation{SessionID: "S", Kind: "file", Paths: []string{spec}})
	clock = clock.Add(time.Minute)
	f := mustStart(t, tr, "Funkcia", "S", "clarify", "plan")

	if got := stepOf(f, Clarify).StartedAt; got != "2026-12-18T09:41:09Z" {
		t.Errorf("clarify started %s, want 2026-12-18T09:41:09Z when brainstorming ran", got)
	}
}

func TestHandOverLead_MovesTheLeadAndKeepsTheApproval(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := coordinatedFlow(t, tr, "")
	if _, err := tr.Approve(f.ID, "súhlasím", ""); err != nil {
		t.Fatal(err)
	}
	before := storedFlow(t, s, f.ID)
	n := notified.Load()

	got, err := tr.HandOverLead(f.ID, "s2", "/t/s2.jsonl")
	if err != nil {
		t.Fatalf("HandOverLead: %v", err)
	}
	st := storedFlow(t, s, f.ID)
	if got.LeadSession != "s2" || st.LeadSession != "s2" || st.LeadTranscript != "/t/s2.jsonl" {
		t.Errorf("lead = %q, transcript = %q; want s2 and /t/s2.jsonl", st.LeadSession, st.LeadTranscript)
	}
	if !slicesContain(st.Sessions, "s1") || !slicesContain(st.Sessions, "s2") || !s.attached(f.ID, "s2") {
		t.Errorf("sessions = %v (store attached s2: %v), want s1 and s2", st.Sessions, s.attached(f.ID, "s2"))
	}
	if st.Approval == nil || *st.Approval != *before.Approval {
		t.Errorf("approval = %+v, want %+v kept", st.Approval, before.Approval)
	}
	if last := st.History[len(st.History)-1]; last.By != "stratus" || last.Change != "Vedenie pokračuje v novej relácii." {
		t.Errorf("last history = %+v", last)
	}
	if running, err := tr.RunningForSession("s2"); err != nil || running == nil || running.ID != f.ID {
		t.Errorf("RunningForSession(s2) = %+v, %v; want the flow", running, err)
	}
	if notified.Load() == n {
		t.Error("the change was not announced")
	}
}

func TestHandOverLead_SameSessionChangesNothing(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := mustStart(t, tr, "Rovnaká relácia", "s1", "plan", "implement")
	if _, err := tr.HandOverLead(f.ID, "s2", "/t/s2.jsonl"); err != nil {
		t.Fatal(err)
	}
	before := storedFlow(t, s, f.ID)
	saves, n := s.saveCount(), notified.Load()

	got, err := tr.HandOverLead(f.ID, "s2", "/t/other.jsonl")
	if err != nil || got.LeadSession != "s2" {
		t.Fatalf("HandOverLead again = %+v, %v", got, err)
	}
	st := storedFlow(t, s, f.ID)
	if st.UpdatedAt != before.UpdatedAt || len(st.History) != len(before.History) || st.LeadTranscript != "/t/s2.jsonl" {
		t.Errorf("second hand-over changed the flow: %+v -> %+v", before, st)
	}
	if s.saveCount() != saves || notified.Load() != n {
		t.Errorf("saves %d -> %d, notified %d -> %d; want no change", saves, s.saveCount(), n, notified.Load())
	}
}

func TestHandOverLead_EndedFlowIsAnError(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Skončený", "s1", "plan", "implement")
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.HandOverLead(f.ID, "s2", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("ended flow: err = %v, want ErrInvalid", err)
	}
	if _, err := tr.HandOverLead("nope", "s2", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow: err = %v, want ErrNotFound", err)
	}
}

func TestNoteLead_SavesOnlyOnChange(t *testing.T) {
	tr, s, _, notified := newTestTracker(t)
	f := mustStart(t, tr, "Záložka", "s1", "plan", "implement")
	histLen := len(storedFlow(t, s, f.ID).History)

	if _, err := tr.NoteLead(f.ID, "t1", "/t/s1.jsonl"); err != nil {
		t.Fatalf("NoteLead: %v", err)
	}
	st := storedFlow(t, s, f.ID)
	if st.LeadTerminal != "t1" || st.LeadTranscript != "/t/s1.jsonl" || len(st.History) != histLen {
		t.Fatalf("flow = terminal %q, transcript %q, history %d; want t1, the path and no new history", st.LeadTerminal, st.LeadTranscript, len(st.History))
	}
	saves, n, updated := s.saveCount(), notified.Load(), st.UpdatedAt

	if _, err := tr.NoteLead(f.ID, "t1", "/t/s1.jsonl"); err != nil {
		t.Fatal(err)
	}
	if s.saveCount() != saves || notified.Load() != n || storedFlow(t, s, f.ID).UpdatedAt != updated {
		t.Error("the same values saved again")
	}
	// Empty values keep what is stored.
	if _, err := tr.NoteLead(f.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if st := storedFlow(t, s, f.ID); st.LeadTerminal != "t1" || st.LeadTranscript != "/t/s1.jsonl" || s.saveCount() != saves {
		t.Errorf("empty values changed the flow: %+v", st)
	}
	// A new transcript replaces the old one.
	if _, err := tr.NoteLead(f.ID, "", "/t/s1b.jsonl"); err != nil {
		t.Fatal(err)
	}
	if st := storedFlow(t, s, f.ID); st.LeadTerminal != "t1" || st.LeadTranscript != "/t/s1b.jsonl" {
		t.Errorf("flow = %+v, want the new transcript and the same tab", st)
	}
}

func TestRunningLedFrom_FindsTheRunningFlowOfTheTab(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	old := mustStart(t, tr, "Starý", "s1", "plan", "implement")
	if _, err := tr.NoteLead(old.ID, "t1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Close(old.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := tr.RunningLedFrom("t1"); got != nil || err != nil {
		t.Fatalf("ended flow counted: %+v, %v", got, err)
	}
	if got, err := tr.RunningLedFrom(""); got != nil || err != nil {
		t.Fatalf("empty tab matched: %+v, %v", got, err)
	}
	a := mustStart(t, tr, "Prvý", "s2", "plan", "implement")
	b := mustStart(t, tr, "Druhý", "s3", "plan", "implement")
	for _, id := range []string{a.ID, b.ID} {
		if _, err := tr.NoteLead(id, "t1", ""); err != nil {
			t.Fatal(err)
		}
	}
	got, err := tr.RunningLedFrom("t1")
	if err != nil || got == nil || got.ID != b.ID {
		t.Fatalf("RunningLedFrom(t1) = %+v, %v; want the newest, %s", got, err, b.ID)
	}
	if got, err := tr.RunningLedFrom("t9"); got != nil || err != nil {
		t.Errorf("other tab: %+v, %v; want nil", got, err)
	}
}

func slicesContain(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestTrackerSetRemindersOff_TogglesAndKeepsTheCount(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\n")
	if _, _, err := tr.Remind(f.ID, "Vedeniu"); err != nil {
		t.Fatal(err)
	}
	got, err := tr.SetRemindersOff(f.ID, true)
	if err != nil || got.Reminders == nil || !got.Reminders.Off || got.Reminders.Count != 1 {
		t.Fatalf("SetRemindersOff(true) = %+v %v, want off with the count kept", got.Reminders, err)
	}
	if _, ok, _ := tr.Remind(f.ID, "Vedeniu"); ok {
		t.Error("a reminder went out while reminders are off")
	}
	if _, err := tr.SetRemindersOff(f.ID, false); err != nil {
		t.Fatal(err)
	}
	st := storedFlow(t, s, f.ID)
	if h := st.History[len(st.History)-1]; h.Change != "Pripomienky zapnuté." || h.By != "user" {
		t.Errorf("last history = %+v", h)
	}
	if _, ok, _ := tr.Remind(f.ID, "Vedeniu"); !ok {
		t.Error("no reminder after switching them back on")
	}
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.SetRemindersOff(f.ID, true); !errors.Is(err, ErrConflict) {
		t.Errorf("ended flow: err = %v, want ErrConflict", err)
	}
	if _, err := tr.SetRemindersOff("nope", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow: err = %v, want ErrNotFound", err)
	}
}

func TestTrackerRecordVerify_SavesAndRejectsEndedFlow(t *testing.T) {
	tr, s, _, _ := newTestTracker(t)
	f := coordinatedFlow(t, tr, "Task 1: complete (commits a..b)\nTask 2: complete (commits b..c)\nTask 3: complete (commits c..d)\n")
	got, err := tr.RecordVerify(f.ID, false, "boom")
	if err != nil || got.Verify == nil || got.Verify.Failures != 1 {
		t.Fatalf("RecordVerify = %+v, %v; want one failure", got, err)
	}
	if st := storedFlow(t, s, f.ID); st.Verify == nil || st.Verify.Tail != "boom" {
		t.Errorf("stored verify = %+v, want the tail saved", st.Verify)
	}
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := tr.RecordVerify(f.ID, true, ""); !errors.Is(err, ErrConflict) {
		t.Errorf("RecordVerify on an ended flow: err = %v, want ErrConflict", err)
	}
	if _, err := tr.RecordVerify("nope", true, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("RecordVerify on an unknown flow: err = %v, want ErrNotFound", err)
	}
}

func TestSetSuggestion_KeepsAnExistingOne(t *testing.T) {
	tr, store, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Add search", "s1", "plan")
	if _, err := tr.Close(f.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	first := Suggestion{Kind: "claude_md", Text: "first", Why: "w", Status: "open"}
	got, err := tr.SetSuggestion(f.ID, first)
	if err != nil || got.Suggestion == nil || *got.Suggestion != first {
		t.Fatalf("SetSuggestion = %+v, %v", got, err)
	}
	got, err = tr.SetSuggestion(f.ID, Suggestion{Kind: "rule", Text: "second", Status: "open"})
	if err != nil || *got.Suggestion != first {
		t.Errorf("second SetSuggestion = %+v, %v; want the first kept", got.Suggestion, err)
	}
	if s := storedFlow(t, store, f.ID).Suggestion; s == nil || s.Text != "first" {
		t.Errorf("stored suggestion = %+v", s)
	}
}

func TestSetSuggestion_RejectsInvalidInput(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Add search", "s1", "plan")
	for name, s := range map[string]Suggestion{
		"kind":   {Kind: "poem", Text: "x", Status: "open"},
		"status": {Kind: "rule", Text: "x", Status: "added"},
		"text":   {Kind: "rule", Text: " ", Status: "open"},
	} {
		if _, err := tr.SetSuggestion(f.ID, s); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := tr.SetSuggestion("nope", Suggestion{Kind: "rule", Text: "x", Status: "open"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown flow: err = %v", err)
	}
}

func TestResolveSuggestion_OnlyFromOpen(t *testing.T) {
	tr, _, _, _ := newTestTracker(t)
	f := mustStart(t, tr, "Add search", "s1", "plan")
	if _, err := tr.ResolveSuggestion(f.ID, "dismissed"); !errors.Is(err, ErrConflict) {
		t.Errorf("no suggestion: err = %v, want ErrConflict", err)
	}
	if _, err := tr.SetSuggestion(f.ID, Suggestion{Kind: "rule", Text: "x", Status: "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.ResolveSuggestion(f.ID, "open"); !errors.Is(err, ErrInvalid) {
		t.Errorf("status open: err = %v, want ErrInvalid", err)
	}
	got, err := tr.ResolveSuggestion(f.ID, "added")
	if err != nil || got.Suggestion.Status != "added" {
		t.Fatalf("Resolve = %+v, %v", got, err)
	}
	if _, err := tr.ResolveSuggestion(f.ID, "dismissed"); !errors.Is(err, ErrConflict) {
		t.Errorf("second resolve: err = %v, want ErrConflict", err)
	}
}
