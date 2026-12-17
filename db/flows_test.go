package db

import (
	"errors"
	"testing"
)

func flowRow(id, status, plan, design, updated string) FlowRow {
	return FlowRow{ID: id, Status: status, LeadSession: "lead-" + id, PlanRel: plan, DesignRel: design,
		StateJSON: `{"id":"` + id + `"}`, CreatedAt: "2026-12-01T10:00:00Z", UpdatedAt: updated}
}

func TestSaveFlow_UpsertAndGet(t *testing.T) {
	d := openTestDB(t)
	first := flowRow("f1", "running", "docs/superpowers/plans/a.md", "", "2026-12-01T10:00:00Z")
	if err := d.SaveFlow(first); err != nil {
		t.Fatalf("SaveFlow: %v", err)
	}
	got, err := d.GetFlow("f1")
	if err != nil || got != first {
		t.Fatalf("GetFlow = %+v, %v; want %+v", got, err, first)
	}

	second := flowRow("f1", "done", "docs/superpowers/plans/b.md", "docs/superpowers/specs/s.md", "2026-12-02T10:00:00Z")
	second.CreatedAt = "2099-01-01T00:00:00Z"
	second.StateJSON = `{"v":2}`
	if err := d.SaveFlow(second); err != nil {
		t.Fatalf("SaveFlow upsert: %v", err)
	}
	got, err = d.GetFlow("f1")
	if err != nil {
		t.Fatalf("GetFlow: %v", err)
	}
	second.CreatedAt = first.CreatedAt
	if got != second {
		t.Fatalf("after upsert = %+v; want %+v (created_at must keep its first value)", got, second)
	}
}

func TestGetFlow_Missing(t *testing.T) {
	d := openTestDB(t)
	_, err := d.GetFlow("nope")
	if !errors.Is(err, ErrFlowNotFound) {
		t.Fatalf("err = %v; want ErrFlowNotFound", err)
	}
}

func TestListFlows_FiltersAndOrders(t *testing.T) {
	d := openTestDB(t)
	for _, r := range []FlowRow{
		flowRow("a", "running", "", "", "2026-12-01T10:00:00Z"),
		flowRow("b", "done", "", "", "2026-12-03T10:00:00Z"),
		flowRow("c", "running", "", "", "2026-12-02T10:00:00Z"),
		flowRow("d", "running", "", "", "2026-12-02T10:00:00Z"),
	} {
		if err := d.SaveFlow(r); err != nil {
			t.Fatalf("SaveFlow: %v", err)
		}
	}
	ids := func(rows []FlowRow) string {
		s := ""
		for _, r := range rows {
			s += r.ID
		}
		return s
	}
	all, err := d.ListFlows("", 0)
	if err != nil || ids(all) != "bdca" {
		t.Fatalf("all = %q, %v; want bdca", ids(all), err)
	}
	running, err := d.ListFlows("running", 10)
	if err != nil || ids(running) != "dca" {
		t.Fatalf("running = %q, %v; want dca", ids(running), err)
	}
	limited, err := d.ListFlows("", 2)
	if err != nil || ids(limited) != "bd" {
		t.Fatalf("limited = %q, %v; want bd", ids(limited), err)
	}
	none, err := d.ListFlows("abandoned", 10)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("none = %#v, %v; want empty non-nil slice", none, err)
	}
}

func TestRunningFlowForSession_IgnoresEnded(t *testing.T) {
	d := openTestDB(t)
	for _, r := range []FlowRow{
		flowRow("old", "running", "", "", "2026-12-01T10:00:00Z"),
		flowRow("new", "running", "", "", "2026-12-02T10:00:00Z"),
		flowRow("ended", "done", "", "", "2026-12-03T10:00:00Z"),
	} {
		if err := d.SaveFlow(r); err != nil {
			t.Fatalf("SaveFlow: %v", err)
		}
	}
	for _, id := range []string{"old", "new", "ended"} {
		if err := d.AttachFlowSession(id, "s1"); err != nil {
			t.Fatalf("AttachFlowSession: %v", err)
		}
	}
	got, ok, err := d.RunningFlowForSession("s1")
	if err != nil || !ok || got.ID != "new" {
		t.Fatalf("got %+v, %v, %v; want flow new", got, ok, err)
	}
	if _, ok, err := d.RunningFlowForSession("other"); err != nil || ok {
		t.Fatalf("unknown session: ok=%v err=%v; want false, nil", ok, err)
	}
	if err := d.SaveFlow(flowRow("new", "done", "", "", "2026-12-04T10:00:00Z")); err != nil {
		t.Fatal(err)
	}
	got, ok, err = d.RunningFlowForSession("s1")
	if err != nil || !ok || got.ID != "old" {
		t.Fatalf("got %+v, %v, %v; want flow old", got, ok, err)
	}
}

func TestRunningFlowByRel_MatchesPlanOrDesign(t *testing.T) {
	d := openTestDB(t)
	for _, r := range []FlowRow{
		flowRow("planned", "running", "docs/superpowers/plans/p.md", "", "2026-12-01T10:00:00Z"),
		flowRow("designed", "running", "", "docs/superpowers/specs/s.md", "2026-12-02T10:00:00Z"),
		flowRow("finished", "done", "docs/superpowers/plans/x.md", "", "2026-12-03T10:00:00Z"),
		flowRow("noplan", "running", "", "", "2026-12-04T10:00:00Z"),
	} {
		if err := d.SaveFlow(r); err != nil {
			t.Fatalf("SaveFlow: %v", err)
		}
	}
	for rel, want := range map[string]string{
		"docs/superpowers/plans/p.md": "planned",
		"docs/superpowers/specs/s.md": "designed",
	} {
		got, ok, err := d.RunningFlowByRel(rel)
		if err != nil || !ok || got.ID != want {
			t.Fatalf("rel %q: got %+v, %v, %v; want %s", rel, got, ok, err, want)
		}
	}
	for _, rel := range []string{"docs/superpowers/plans/x.md", "unknown.md", ""} {
		if _, ok, err := d.RunningFlowByRel(rel); err != nil || ok {
			t.Fatalf("rel %q: ok=%v err=%v; want false, nil", rel, ok, err)
		}
	}
}

func TestAttachFlowSession_IsIdempotent(t *testing.T) {
	d := openTestDB(t)
	if err := d.SaveFlow(flowRow("f", "running", "", "", "2026-12-01T10:00:00Z")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := d.AttachFlowSession("f", "s1"); err != nil {
			t.Fatalf("attach #%d: %v", i, err)
		}
	}
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM flow_sessions WHERE flow_id='f' AND session_id='s1'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v; want 1", n, err)
	}
}

func TestDetachFlowSession_RemovesOnlyThatSession(t *testing.T) {
	d := openTestDB(t)
	for _, r := range []FlowRow{
		flowRow("f", "running", "", "", "2026-12-02T10:00:00Z"),
		flowRow("g", "running", "", "", "2026-12-01T10:00:00Z"),
	} {
		if err := d.SaveFlow(r); err != nil {
			t.Fatalf("SaveFlow: %v", err)
		}
	}
	for _, link := range [][2]string{{"f", "s1"}, {"f", "s2"}, {"g", "s1"}} {
		if err := d.AttachFlowSession(link[0], link[1]); err != nil {
			t.Fatalf("AttachFlowSession: %v", err)
		}
	}
	if err := d.DetachFlowSession("f", "s1"); err != nil {
		t.Fatalf("DetachFlowSession: %v", err)
	}
	if got, ok, err := d.RunningFlowForSession("s1"); err != nil || !ok || got.ID != "g" {
		t.Fatalf("s1: got %+v, %v, %v; want flow g", got, ok, err)
	}
	if got, ok, err := d.RunningFlowForSession("s2"); err != nil || !ok || got.ID != "f" {
		t.Fatalf("s2: got %+v, %v, %v; want flow f", got, ok, err)
	}
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(*) FROM flow_sessions`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows = %d, %v; want 2", n, err)
	}
	if err := d.DetachFlowSession("f", "nobody"); err != nil {
		t.Fatalf("detaching an absent session: %v", err)
	}
}
