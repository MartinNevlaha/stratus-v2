package db

import (
	"testing"
	"time"
)

func TestUpsertSessionUsage_KeepsOneRowWithTheLatestTotals(t *testing.T) {
	d := openTestDB(t)
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "s1", Role: "coordinator", Model: "claude-opus-5-5",
		FlowID: "flow-1", TokensIn: 100, TokensOut: 10}, sessionT0); err != nil {
		t.Fatal(err)
	}
	// A later read without a flow or role (the flow finished meanwhile) keeps the known ones.
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "s1", Model: "claude-sonnet-5",
		TokensIn: 250, TokensOut: 30}, sessionT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows, err := d.ListSessionUsage(sessionT0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want one", rows)
	}
	want := SessionUsageRow{SessionID: "s1", Role: "coordinator", Model: "claude-sonnet-5", FlowID: "flow-1",
		TokensIn: 250, TokensOut: 30, UpdatedAt: "2026-12-17T10:01:00.000Z"}
	if rows[0] != want {
		t.Errorf("row = %+v, want %+v", rows[0], want)
	}
}

func TestListSessionUsage_Since(t *testing.T) {
	d := openTestDB(t)
	for i, id := range []string{"old", "new"} {
		if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: id, TokensIn: 1}, sessionT0.Add(time.Duration(i)*48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.ListSessionUsage(sessionT0.Add(24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].SessionID != "new" {
		t.Fatalf("rows = %+v, want only the session updated after the cutoff", rows)
	}
}

func TestSessionUsage_SessionEndKeepsTheRow(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1", Role: "lead"}, sessionT0)
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "s1", Role: "lead", TokensIn: 70, TokensOut: 7}, sessionT0); err != nil {
		t.Fatal(err)
	}
	mustApply(t, d, SessionEvent{Event: SessionEventEnd, SessionID: "s1"}, sessionT0.Add(time.Second))
	rows, err := d.ListSessionUsage(sessionT0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].TokensIn != 70 {
		t.Fatalf("rows = %+v, want the usage of the ended session kept", rows)
	}
}

func TestUpsertSessionUsage_ContextFollowsAndCostNeverDrops(t *testing.T) {
	d := openTestDB(t)
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "s1", ContextTokens: 200000, CostUSD: 8}, sessionT0); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "s1", ContextTokens: 50000, CostUSD: 3}, sessionT0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows, err := d.ListSessionUsage(sessionT0.Add(-time.Hour))
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	if rows[0].ContextTokens != 50000 || rows[0].CostUSD != 8 {
		t.Errorf("row = %+v, want the latest context 50000 and the highest cost 8", rows[0])
	}
}

func TestSessionCosts_TakesTheLargerOfLiveAndKept(t *testing.T) {
	d := openTestDB(t)
	if _, _, err := d.ApplySessionEvent(SessionEvent{Event: SessionEventPrompt, SessionID: "live"}, sessionT0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.SetSessionMeter(SessionMeter{SessionID: "live", CostUSD: 20}, sessionT0); err != nil {
		t.Fatal(err)
	}
	// "live" also has an older kept figure, "gone" only a kept one, "both" a larger kept one.
	for id, cost := range map[string]float64{"live": 15, "gone": 11.2} {
		if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: id, CostUSD: cost}, sessionT0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := d.ApplySessionEvent(SessionEvent{Event: SessionEventPrompt, SessionID: "both"}, sessionT0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.SetSessionMeter(SessionMeter{SessionID: "both", CostUSD: 1}, sessionT0); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "both", CostUSD: 4}, sessionT0); err != nil {
		t.Fatal(err)
	}

	got, err := d.SessionCosts([]string{"live", "gone", "both", "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"live": 20, "gone": 11.2, "both": 4}
	if len(got) != len(want) {
		t.Fatalf("costs = %v, want %v", got, want)
	}
	for id, c := range want {
		if got[id] != c {
			t.Errorf("cost of %s = %v, want %v", id, got[id], c)
		}
	}
	if empty, err := d.SessionCosts(nil); err != nil || len(empty) != 0 {
		t.Errorf("no ids = %v, %v, want an empty map", empty, err)
	}
}
