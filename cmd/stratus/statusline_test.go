package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/planusage"
)

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(s string) string { return ansi.ReplaceAllString(s, "") }

func slInputOf(t *testing.T, raw string) slInput {
	t.Helper()
	var in slInput
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatalf("parse input: %v", err)
	}
	return in
}

func TestFmtModel_ShowsEffortLevel(t *testing.T) {
	in := slInputOf(t, `{"model": {"display_name": "Opus 5.5"}, "effort": {"level": "high"}}`)
	if got := plain(fmtModel(in)); got != "[Opus 5.5 · high]" {
		t.Fatalf("fmtModel = %q", got)
	}
	in = slInputOf(t, `{"model": {"display_name": "Opus 5.5"}}`)
	if got := plain(fmtModel(in)); got != "[Opus 5.5]" {
		t.Fatalf("fmtModel without effort = %q", got)
	}
}

func TestFmtWorktree(t *testing.T) {
	in := slInputOf(t, `{"worktree": {"name": "my-feature", "path": "/p/.claude/worktrees/my-feature"}}`)
	if got := plain(fmtWorktree(in)); got != "🌳 my-feature" {
		t.Fatalf("fmtWorktree = %q", got)
	}
	if got := fmtWorktree(slInputOf(t, `{}`)); got != "" {
		t.Fatalf("fmtWorktree outside a worktree = %q, want empty", got)
	}
}

func TestFmtRateLimit_FiveHourWindow(t *testing.T) {
	cases := map[string]string{
		`{"rate_limits": {"five_hour": {"used_percentage": 42.4}}}`: "5h 42%",
		`{"rate_limits": {"five_hour": {"used_percentage": 0}}}`:    "5h 0%",
		`{}`: "",
	}
	for raw, want := range cases {
		if got := plain(fmtRateLimit(slInputOf(t, raw))); got != want {
			t.Errorf("fmtRateLimit(%s) = %q, want %q", raw, got, want)
		}
	}
	if got := fmtRateLimit(slInputOf(t, `{"rate_limits": {"five_hour": {"used_percentage": 95}}}`)); !strings.Contains(got, ansiRed) {
		t.Errorf("a nearly spent window should be red: %q", got)
	}
}

func TestFormatStatusline_PlacesNewSegments(t *testing.T) {
	in := slInputOf(t, `{"model": {"display_name": "Opus 5.5"}, "effort": {"level": "high"},
		"worktree": {"name": "wt1"}, "rate_limits": {"five_hour": {"used_percentage": 10}},
		"context_window": {"used_percentage": 20}}`)
	lines := strings.Split(plain(formatStatusline(in, nil)), "\n")
	if len(lines) != 2 {
		t.Fatalf("want two lines, got %q", lines)
	}
	if !strings.Contains(lines[0], "[Opus 5.5 · high]") || !strings.Contains(lines[0], "🌳 wt1") {
		t.Errorf("first line = %q", lines[0])
	}
	if !strings.Contains(lines[1], "5h 10%") {
		t.Errorf("second line = %q", lines[1])
	}
}

func slFlowOf(t *testing.T, raw string) *slFlow {
	t.Helper()
	var f slFlow
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		t.Fatalf("parse flow: %v", err)
	}
	return &f
}

func TestFmtStratus_FlowOfThisSession(t *testing.T) {
	other := slFlowOf(t, `{"id":"a","title":"Other flow","status":"running","sessions":["s-other"],
		"steps":[{"key":"clarify","status":"running"}],"tasks":[]}`)
	mine := slFlowOf(t, `{"id":"b","title":"Dashboard redesign for the whole product line","status":"running","sessions":["s-mine"],
		"steps":[{"key":"clarify","status":"done"},{"key":"plan","status":"done"},{"key":"implement","status":"running"}],
		"tasks":[{"index":1,"title":"A","status":"done"},{"index":2,"title":"B","status":"done"},{"index":3,"title":"C","status":"pending"}]}`)
	state := &slDashboard{Flows: []*slFlow{other, mine}}

	got := plain(fmtStratus(state, "s-mine"))
	want := "◆ Dashboard redesign for the who… · Realizácia 2/3"
	if got != want {
		t.Errorf("fmtStratus = %q, want %q", got, want)
	}
}

func TestFmtStratus_FirstRunningFlow(t *testing.T) {
	finished := slFlowOf(t, `{"id":"a","title":"Old","status":"done","sessions":["s1"],"steps":[],"tasks":[]}`)
	first := slFlowOf(t, `{"id":"b","title":"Fix login","status":"running","sessions":["s-other"],
		"steps":[{"key":"diagnose","status":"running"},{"key":"plan","status":"pending"}],"tasks":[]}`)
	second := slFlowOf(t, `{"id":"c","title":"Second","status":"running","sessions":[],"steps":[],"tasks":[]}`)
	state := &slDashboard{Flows: []*slFlow{finished, first, second}}

	if got, want := plain(fmtStratus(state, "s-unknown")), "◆ Fix login · Príčina"; got != want {
		t.Errorf("fmtStratus = %q, want %q (no task count without tasks)", got, want)
	}

	// With no running step, the last finished step names the flow's position.
	between := slFlowOf(t, `{"id":"d","title":"Between","status":"running","sessions":[],
		"steps":[{"key":"clarify","status":"done"},{"key":"plan","status":"done"},{"key":"implement","status":"pending"}],"tasks":[]}`)
	if got, want := plain(fmtStratus(&slDashboard{Flows: []*slFlow{between}}, "")), "◆ Between · Plán"; got != want {
		t.Errorf("fmtStratus = %q, want %q", got, want)
	}

	// With neither a running nor a finished step, only the title shows.
	fresh := slFlowOf(t, `{"id":"e","title":"Fresh","status":"running","sessions":[],
		"steps":[{"key":"clarify","status":"pending"}],"tasks":[]}`)
	if got, want := plain(fmtStratus(&slDashboard{Flows: []*slFlow{fresh}}, "")), "◆ Fresh"; got != want {
		t.Errorf("fmtStratus = %q, want %q", got, want)
	}
}

func TestFmtStratus_NoFlowsKeepsWorkflowSegment(t *testing.T) {
	if got := plain(fmtStratus(nil, "s1")); got != "◈ offline" {
		t.Errorf("nil state = %q", got)
	}
	if got, want := plain(fmtStratus(&slDashboard{}, "s1")), "◈ idle v"+Version; got != want {
		t.Errorf("idle = %q, want %q", got, want)
	}
	done := slFlowOf(t, `{"id":"a","title":"Old","status":"done","sessions":["s1"],"steps":[],"tasks":[]}`)
	wf := &slWorkflow{ID: "w1", Phase: "implement", Title: "Spec work", TotalTasks: 3,
		Tasks: []slTask{{Status: "done"}}}
	state := &slDashboard{Flows: []*slFlow{done}, Workflows: []*slWorkflow{wf}}
	if got, want := plain(fmtStratus(state, "s1")), "◈ implement (Spec work) 1/3"; got != want {
		t.Errorf("workflow segment = %q, want %q", got, want)
	}
}

func TestFormatStatusline_PassesSessionIDToFlowSegment(t *testing.T) {
	in := slInputOf(t, `{"session_id":"s-mine","context_window":{"used_percentage":20}}`)
	mine := slFlowOf(t, `{"id":"b","title":"Mine","status":"running","sessions":["s-mine"],"steps":[],"tasks":[]}`)
	other := slFlowOf(t, `{"id":"a","title":"Other","status":"running","sessions":["s-other"],"steps":[],"tasks":[]}`)
	got := plain(formatStatusline(in, &slDashboard{Flows: []*slFlow{other, mine}}))
	if !strings.Contains(got, "◆ Mine") {
		t.Errorf("status line = %q, want this session's flow", got)
	}
}

func TestRecordPlanUsage_SavesBothWindows(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	in := slInputOf(t, `{"rate_limits": {"five_hour": {"used_percentage": 42.4, "resets_at": 1797590000}, "seven_day": {"used_percentage": 12, "resets_at": 1798000000}}}`)
	if err := recordPlanUsage(dir, in, now); err != nil {
		t.Fatalf("recordPlanUsage: %v", err)
	}
	got, err := planusage.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := planusage.Usage{
		FiveHour:  &planusage.Window{UsedPercentage: 42.4, ResetsAt: 1797590000},
		SevenDay:  &planusage.Window{UsedPercentage: 12, ResetsAt: 1798000000},
		UpdatedAt: now,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("saved %+v, want %+v", got, want)
	}
}

func TestRecordPlanUsage_NothingWithoutRateLimits(t *testing.T) {
	dir := t.TempDir()
	saved := planusage.Usage{FiveHour: &planusage.Window{UsedPercentage: 7}, UpdatedAt: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)}
	if err := planusage.Save(dir, saved); err != nil {
		t.Fatal(err)
	}
	if err := recordPlanUsage(dir, slInputOf(t, `{"model": {"id": "claude-opus-5-5"}}`), time.Now()); err != nil {
		t.Fatalf("recordPlanUsage: %v", err)
	}
	got, err := planusage.Load(dir)
	if err != nil || !reflect.DeepEqual(got, saved) {
		t.Errorf("a status line without rate limits changed the saved usage: %+v, %v", got, err)
	}
}

func TestRecordPlanUsage_IdleSessionKeepsNewerFigures(t *testing.T) {
	dir := t.TempDir()
	first := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	fresh := slInputOf(t, `{"rate_limits": {"five_hour": {"used_percentage": 60, "resets_at": 1797590000}}}`)
	if err := recordPlanUsage(dir, fresh, first); err != nil {
		t.Fatal(err)
	}
	stale := slInputOf(t, `{"rate_limits": {"five_hour": {"used_percentage": 20, "resets_at": 1797500000}}}`)
	if err := recordPlanUsage(dir, stale, first.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := planusage.Load(dir)
	want := planusage.Usage{FiveHour: &planusage.Window{UsedPercentage: 60, ResetsAt: 1797590000}, UpdatedAt: first}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("after an idle session's status line = %+v, %v; want %+v", got, err, want)
	}
}

func TestRecordPlanUsage_ReturnsSaveError(t *testing.T) {
	in := slInputOf(t, `{"rate_limits": {"five_hour": {"used_percentage": 1, "resets_at": 1}}}`)
	if err := recordPlanUsage(filepath.Join(t.TempDir(), "missing"), in, time.Now()); err == nil {
		t.Error("recordPlanUsage should pass on a failed save")
	}
}

// meterServer is a fake API that records the bodies posted to the meter route.
func meterServer(t *testing.T) (string, *[]map[string]any) {
	t.Helper()
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/claude-sessions/meter" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Errorf("body %s: %v", raw, err)
		}
		got = append(got, m)
		w.Write([]byte(`{"changed":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &got
}

func TestStatusline_PostsTheMeter(t *testing.T) {
	base, got := meterServer(t)
	in := slInputOf(t, `{"session_id": "s1", "context_window": {"total_input_tokens": 215000, "context_window_size": 1000000}, "cost": {"total_cost_usd": 12.4}}`)
	postSessionMeter(base, in)
	want := []map[string]any{{"session_id": "s1", "context_tokens": 215000.0, "context_size": 1000000.0, "cost_usd": 12.4}}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("posted %v, want %v", *got, want)
	}
}

func TestStatusline_NoSessionIDPostsNothing(t *testing.T) {
	base, got := meterServer(t)
	postSessionMeter(base, slInputOf(t, `{"context_window": {"total_input_tokens": 5}, "cost": {"total_cost_usd": 1}}`))
	if len(*got) != 0 {
		t.Errorf("posted %v, want nothing without a session id", *got)
	}
}

func TestStatusline_APIDownStillPrints(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	in := slInputOf(t, `{"session_id": "s1", "model": {"display_name": "Opus 5.5"}, "context_window": {"total_input_tokens": 5}, "cost": {"total_cost_usd": 1}}`)
	before := formatStatusline(in, nil)
	start := time.Now()
	postSessionMeter(base, in) // must neither panic, block nor print
	if d := time.Since(start); d > time.Second {
		t.Errorf("a down server held the status line for %v", d)
	}
	if after := formatStatusline(in, nil); after != before {
		t.Errorf("status line changed: %q vs %q", after, before)
	}
}
