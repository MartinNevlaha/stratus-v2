package db

import (
	"reflect"
	"testing"
	"time"
)

func TestCountToolCall_SumsPerDayAndTool(t *testing.T) {
	d := openTestDB(t)
	at := time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)
	for _, tool := range []string{"search", "search", "save_memory"} {
		if err := d.CountToolCall(tool, at); err != nil {
			t.Fatalf("count %s: %v", tool, err)
		}
	}
	// 01:00 at +02:00 is still the previous day in UTC.
	local := time.Date(2026, 12, 21, 1, 0, 0, 0, time.FixedZone("x", 2*3600))
	if err := d.CountToolCall("search", local); err != nil {
		t.Fatal(err)
	}
	var calls int
	if err := d.sql.QueryRow(`SELECT calls FROM tool_calls WHERE day = '2026-12-20' AND tool = 'search'`).Scan(&calls); err != nil {
		t.Fatalf("row of 2026-12-20: %v", err)
	}
	if calls != 3 {
		t.Errorf("search calls on 2026-12-20 = %d, want 3", calls)
	}
}

func TestToolCalls_SinceCutsOlderDays(t *testing.T) {
	d := openTestDB(t)
	day := func(n int) time.Time { return time.Date(2026, 12, n, 12, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		tool string
		at   time.Time
	}{{"search", day(1)}, {"search", day(10)}, {"search", day(11)}, {"save_memory", day(11)}, {"retrieve", day(2)}} {
		if err := d.CountToolCall(c.tool, c.at); err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.ToolCalls(day(10).Add(-6 * time.Hour)) // inside 2026-12-10: that whole day counts
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"search": 2, "save_memory": 1}
	have := map[string]int{}
	for _, c := range got {
		have[c.Tool] = c.Calls
	}
	if !reflect.DeepEqual(have, want) {
		t.Errorf("ToolCalls = %v, want %v", have, want)
	}
}

func TestEventCounts_GroupsByActorAndType(t *testing.T) {
	d := openTestDB(t)
	ins := func(actor, typ, ts string) {
		t.Helper()
		if _, err := d.sql.Exec(`INSERT INTO events (ts, actor, type, text) VALUES (?,?,?,'x')`, ts, actor, typ); err != nil {
			t.Fatal(err)
		}
	}
	ins("agent", "decision", "2026-12-15T10:00:00.000Z")
	ins("agent", "decision", "2026-12-16T10:00:00.000Z")
	ins("user", "decision", "2026-12-16T10:00:00.000Z")
	ins("agent", "bugfix", "2026-12-16T10:00:00.000Z")
	ins("agent", "decision", "2026-11-01T10:00:00.000Z") // older than since

	got, err := d.EventCounts(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := []EventCount{
		{Actor: "agent", Type: "decision", Count: 2},
		{Actor: "agent", Type: "bugfix", Count: 1},
		{Actor: "user", Type: "decision", Count: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("EventCounts = %+v, want %+v", got, want)
	}
}
