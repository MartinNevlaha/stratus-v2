package db

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var sessionT0 = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

// storedSession reads one session back through ListClaudeSessions.
func storedSession(t *testing.T, d *DB, id string) ClaudeSession {
	t.Helper()
	list, err := d.ListClaudeSessions(sessionT0.Add(-48 * time.Hour))
	if err != nil {
		t.Fatalf("ListClaudeSessions: %v", err)
	}
	for _, s := range list {
		if s.SessionID == id {
			return s
		}
	}
	t.Fatalf("session %s not stored", id)
	return ClaudeSession{}
}

func mustApply(t *testing.T, d *DB, ev SessionEvent, now time.Time) (ClaudeSession, bool) {
	t.Helper()
	s, changed, err := d.ApplySessionEvent(ev, now)
	if err != nil {
		t.Fatalf("ApplySessionEvent(%s): %v", ev.Event, err)
	}
	return s, changed
}

func TestApplySessionEvent_PromptMarksWorking(t *testing.T) {
	d := openTestDB(t)
	s, changed := mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0)
	if s.State != "working" || !changed {
		t.Fatalf("state=%q changed=%v, want working/true", s.State, changed)
	}
	if s.StartedAt == "" || s.UpdatedAt == "" {
		t.Errorf("timestamps not set: %+v", s)
	}
}

func TestApplySessionEvent_WaitingKeepsTypeAndMessage(t *testing.T) {
	d := openTestDB(t)
	s, _ := mustApply(t, d, SessionEvent{
		Event: SessionEventWaiting, SessionID: "s1",
		WaitingType: "permission_prompt", Message: "Claude needs your permission to use Bash",
	}, sessionT0)
	if s.State != "waiting" || s.WaitingType != "permission_prompt" || s.Message != "Claude needs your permission to use Bash" {
		t.Fatalf("got %+v", s)
	}
}

func TestApplySessionEvent_RepeatedWaitingReportsNoChange(t *testing.T) {
	d := openTestDB(t)
	ev := SessionEvent{Event: SessionEventWaiting, SessionID: "s1", WaitingType: "idle_prompt", Message: "m"}
	first, _ := mustApply(t, d, ev, sessionT0)
	second, changed := mustApply(t, d, ev, sessionT0.Add(time.Minute))
	if changed {
		t.Error("second identical waiting reported changed")
	}
	if second.UpdatedAt != first.UpdatedAt {
		t.Errorf("UpdatedAt moved: %q -> %q", first.UpdatedAt, second.UpdatedAt)
	}
}

func TestApplySessionEvent_StopFailureStoresError(t *testing.T) {
	d := openTestDB(t)
	s, _ := mustApply(t, d, SessionEvent{Event: SessionEventStopFailure, SessionID: "s1", Error: "rate_limit"}, sessionT0)
	if s.State != "failed" || s.Error != "rate_limit" {
		t.Fatalf("got %+v", s)
	}
}

func TestApplySessionEvent_ToolClearsWaiting(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventWaiting, SessionID: "s1", WaitingType: "permission_prompt", Message: "m"}, sessionT0)
	s, _ := mustApply(t, d, SessionEvent{Event: SessionEventTool, SessionID: "s1"}, sessionT0.Add(time.Second))
	if s.State != "working" || s.WaitingType != "" || s.Message != "" {
		t.Fatalf("got %+v", s)
	}
	if got := storedSession(t, d, "s1"); !reflect.DeepEqual(got, s) {
		t.Fatalf("stored %+v differs from returned %+v", got, s)
	}
}

func TestApplySessionEvent_ModeAndTerminalOnlyWhenPresent(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1", PermissionMode: "plan", TerminalID: "lead-1"}, sessionT0)
	s, _ := mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0.Add(time.Second))
	if s.PermissionMode != "plan" || s.TerminalID != "lead-1" {
		t.Fatalf("empty fields overwrote: %+v", s)
	}
	s, _ = mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1", PermissionMode: "auto"}, sessionT0.Add(2*time.Second))
	if s.PermissionMode != "auto" || s.TerminalID != "lead-1" {
		t.Fatalf("got %+v", s)
	}
	if got := storedSession(t, d, "s1"); !reflect.DeepEqual(got, s) {
		t.Fatalf("stored %+v differs from returned %+v", got, s)
	}
}

// A stale read must not put old mode/terminal values back. The BEFORE INSERT trigger runs
// inside the upsert, after ApplySessionEvent has read the row, and plays the part of a
// concurrent hook that stored a new mode and terminal in between.
func TestApplySessionEvent_StaleReadDoesNotOverwriteModeOrTerminal(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventWaiting, SessionID: "s1", PermissionMode: "plan", TerminalID: "old"}, sessionT0)
	if _, err := d.sql.Exec(`CREATE TRIGGER race BEFORE INSERT ON claude_sessions BEGIN
		UPDATE claude_sessions SET permission_mode='auto', terminal_id='new' WHERE session_id=NEW.session_id; END`); err != nil {
		t.Fatal(err)
	}
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0.Add(time.Second))
	got := storedSession(t, d, "s1")
	if got.State != "working" || got.PermissionMode != "auto" || got.TerminalID != "new" {
		t.Fatalf("stored %+v, want working/auto/new", got)
	}
}

func TestApplySessionEvent_SessionStartKeepsExistingState(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventWaiting, SessionID: "s1", WaitingType: "idle_prompt"}, sessionT0)
	s, changed := mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1"}, sessionT0.Add(time.Second))
	if s.State != "waiting" || changed {
		t.Fatalf("state=%q changed=%v, want waiting/false", s.State, changed)
	}
}

func TestApplySessionEvent_SessionStartInsertsIdle(t *testing.T) {
	d := openTestDB(t)
	s, changed := mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1"}, sessionT0)
	if s.State != "idle" || !changed {
		t.Fatalf("state=%q changed=%v, want idle/true", s.State, changed)
	}
}

func TestApplySessionEvent_MessageCutTo500Runes(t *testing.T) {
	d := openTestDB(t)
	long := ""
	for i := 0; i < 600; i++ {
		long += "š"
	}
	s, _ := mustApply(t, d, SessionEvent{Event: SessionEventWaiting, SessionID: "s1", Message: long}, sessionT0)
	if n := len([]rune(s.Message)); n != 500 {
		t.Fatalf("message runes = %d, want 500", n)
	}
}

func TestApplySessionEvent_SessionEndDeletes(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0)
	s, changed := mustApply(t, d, SessionEvent{Event: SessionEventEnd, SessionID: "s1"}, sessionT0.Add(time.Second))
	if !changed || s.State != "ended" {
		t.Fatalf("state=%q changed=%v, want ended/true", s.State, changed)
	}
	list, err := d.ListClaudeSessions(sessionT0.Add(-time.Hour))
	if err != nil || len(list) != 0 {
		t.Fatalf("list = %v err=%v, want empty", list, err)
	}
}

func TestApplySessionEvent_SessionEndWithoutRowChangesNothing(t *testing.T) {
	d := openTestDB(t)
	_, changed := mustApply(t, d, SessionEvent{Event: SessionEventEnd, SessionID: "ghost"}, sessionT0)
	if changed {
		t.Error("session_end of unknown session reported changed")
	}
}

func TestApplySessionEvent_UnknownEventIsRejected(t *testing.T) {
	d := openTestDB(t)
	if _, _, err := d.ApplySessionEvent(SessionEvent{Event: "bogus", SessionID: "s1"}, sessionT0); err == nil {
		t.Fatal("want error for unknown event")
	}
}

func TestListClaudeSessions_ExpiresOnlyUnboundRows(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1", TerminalID: "t1"}, sessionT0.Add(-30*time.Hour))
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s2"}, sessionT0.Add(-30*time.Hour))
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s3"}, sessionT0)
	list, err := d.ListClaudeSessions(sessionT0.Add(-24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].SessionID != "s1" || list[1].SessionID != "s3" {
		t.Fatalf("list = %+v, want s1, s3", list)
	}
}

func TestEndTerminalSessions_OnlyThatTerminal(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1", TerminalID: "t1"}, sessionT0)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s2", TerminalID: "t2"}, sessionT0)
	ended, err := d.EndTerminalSessions("t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ended) != 1 || ended[0].SessionID != "s1" || ended[0].State != "ended" {
		t.Fatalf("ended = %+v", ended)
	}
	list, _ := d.ListClaudeSessions(sessionT0.Add(-time.Hour))
	if len(list) != 1 || list[0].SessionID != "s2" {
		t.Fatalf("list = %+v, want only s2", list)
	}
}

func TestDeleteSessionsNotInTerminals_KeepsLiveAndUnbound(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1", TerminalID: "t1"}, sessionT0)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s2", TerminalID: "t2"}, sessionT0)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s3"}, sessionT0)
	n, err := d.DeleteSessionsNotInTerminals([]string{"t1"})
	if err != nil || n != 1 {
		t.Fatalf("deleted %d err=%v, want 1", n, err)
	}
	list, _ := d.ListClaudeSessions(sessionT0.Add(-time.Hour))
	ids := map[string]bool{}
	for _, s := range list {
		ids[s.SessionID] = true
	}
	if len(list) != 2 || !ids["s1"] || !ids["s3"] {
		t.Fatalf("list = %+v, want exactly s1 and s3", list)
	}
}

func TestDeleteSessionsNotInTerminals_EmptyLiveDeletesAllBound(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1", TerminalID: "t1"}, sessionT0)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s3"}, sessionT0)
	n, err := d.DeleteSessionsNotInTerminals(nil)
	if err != nil || n != 1 {
		t.Fatalf("deleted %d err=%v, want 1", n, err)
	}
}

func TestGetClaudeSession_FindsStoredSession(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1", TerminalID: "lead-1"}, sessionT0)
	got, ok, err := d.GetClaudeSession("s1")
	if err != nil || !ok {
		t.Fatalf("GetClaudeSession(s1) ok=%v err=%v", ok, err)
	}
	if got.SessionID != "s1" || got.TerminalID != "lead-1" {
		t.Errorf("session = %+v", got)
	}
	if _, ok, err := d.GetClaudeSession("nope"); ok || err != nil {
		t.Errorf("unknown session ok=%v err=%v, want false and no error", ok, err)
	}
}

func TestApplySessionEvent_StoresModelRoleAndOverrides(t *testing.T) {
	d := openTestDB(t)
	overrides := []string{"CLAUDE_CODE_EFFORT_LEVEL=max", "ANTHROPIC_MODEL=claude-sonnet-5"}
	mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1", Model: "claude-opus-5-5",
		Role: "lead", Overrides: overrides}, sessionT0)
	// Events that carry none of them keep what is stored.
	s, _ := mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0.Add(time.Second))
	if s.Model != "claude-opus-5-5" || s.Role != "lead" || !reflect.DeepEqual(s.Overrides, overrides) {
		t.Fatalf("session = %+v, want the model, role and overrides of the start", s)
	}
	if got := storedSession(t, d, "s1"); !reflect.DeepEqual(got, s) {
		t.Fatalf("stored %+v differs from returned %+v", got, s)
	}
}

// The effort level Claude Code reports for the main thread: the latest one is kept, and an
// event without one keeps what is stored.
func TestApplySessionEvent_KeepsTheLatestReportedEffort(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1", Role: "lead"}, sessionT0)
	s, changed := mustApply(t, d, SessionEvent{Event: SessionEventTool, SessionID: "s1", Effort: "high"}, sessionT0.Add(time.Second))
	if !changed || s.Effort != "high" {
		t.Fatalf("effort = %q changed = %v, want high/true", s.Effort, changed)
	}
	s, _ = mustApply(t, d, SessionEvent{Event: SessionEventStop, SessionID: "s1"}, sessionT0.Add(2*time.Second))
	if s.Effort != "high" {
		t.Errorf("an event without effort: effort = %q, want high kept", s.Effort)
	}
	mustApply(t, d, SessionEvent{Event: SessionEventStop, SessionID: "s1", Effort: "low"}, sessionT0.Add(3*time.Second))
	if got := storedSession(t, d, "s1"); got.Effort != "low" {
		t.Errorf("stored effort = %q, want low", got.Effort)
	}
}

func TestModelSwitch_UpdatesModel(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventStart, SessionID: "s1", Model: "claude-opus-5-5", Role: "lead"}, sessionT0)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0.Add(time.Second))

	s, changed := mustApply(t, d, SessionEvent{Event: SessionEventModelSwitch, SessionID: "s1", Model: "claude-sonnet-5"},
		sessionT0.Add(2*time.Second))
	if !changed || s.Model != "claude-sonnet-5" {
		t.Fatalf("model=%q changed=%v, want claude-sonnet-5/true", s.Model, changed)
	}
	if s.State != "working" || s.Role != "lead" {
		t.Errorf("session = %+v, want the state and role untouched by the switch", s)
	}
	if got := storedSession(t, d, "s1"); got.Model != "claude-sonnet-5" {
		t.Errorf("stored model = %q, want claude-sonnet-5", got.Model)
	}
	if _, changed := mustApply(t, d, SessionEvent{Event: SessionEventModelSwitch, SessionID: "s1", Model: "claude-sonnet-5"},
		sessionT0.Add(3*time.Second)); changed {
		t.Error("a switch to the model the session already has changes nothing")
	}
}

func TestApplySessionEvent_UsageOnlyWhenRead(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventStop, SessionID: "s1", Usage: &SessionUsage{TokensIn: 1200, TokensOut: 300}}, sessionT0)
	s, _ := mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0.Add(time.Second))
	if s.TokensIn != 1200 || s.TokensOut != 300 {
		t.Fatalf("tokens = %d/%d, want 1200/300 kept by an event without usage", s.TokensIn, s.TokensOut)
	}
	// The end deletes the row; the ended copy carries the last totals.
	s, _ = mustApply(t, d, SessionEvent{Event: SessionEventEnd, SessionID: "s1", Usage: &SessionUsage{TokensIn: 2000, TokensOut: 500}},
		sessionT0.Add(2*time.Second))
	if s.State != "ended" || s.TokensIn != 2000 || s.TokensOut != 500 {
		t.Fatalf("ended copy = %+v, want ended with 2000/500", s)
	}
}

// A database from before the model, role, overrides and token columns gets them on open.
func TestMigrate_AddsClaudeSessionColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE claude_sessions (
		session_id TEXT PRIMARY KEY, terminal_id TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'idle',
		waiting_type TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
		permission_mode TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, updated_at TEXT NOT NULL);
		INSERT INTO claude_sessions (session_id, terminal_id, started_at, updated_at) VALUES ('s1', 'lead-1', 'a', 'b');`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatalf("open the old database: %v", err)
	}
	defer d.Close()
	s, changed := mustApply(t, d, SessionEvent{Event: SessionEventModelSwitch, SessionID: "s1", Model: "claude-opus-5-5"}, sessionT0)
	if !changed || s.Model != "claude-opus-5-5" || s.TerminalID != "lead-1" {
		t.Fatalf("session = %+v changed=%v, want the old row with the new model", s, changed)
	}
	if s, _ = mustApply(t, d, SessionEvent{Event: SessionEventStop, SessionID: "s1", Effort: "max"}, sessionT0); s.Effort != "max" {
		t.Fatalf("session = %+v, want the reported effort stored in the old database", s)
	}
}

func TestSetSessionMeter_UpdatesAKnownSession(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0)
	got, changed, err := d.SetSessionMeter(SessionMeter{SessionID: "s1", ContextTokens: 215000, ContextSize: 1000000, CostUSD: 12.4}, sessionT0)
	if err != nil || !changed {
		t.Fatalf("SetSessionMeter changed=%v err=%v, want a change", changed, err)
	}
	if got.ContextTokens != 215000 || got.ContextSize != 1000000 || got.CostUSD != 12.4 || got.State != "working" {
		t.Errorf("returned session = %+v, want 215000 / 1000000 / 12.4 and the state kept", got)
	}
	if s := storedSession(t, d, "s1"); s.ContextTokens != 215000 || s.ContextSize != 1000000 || s.CostUSD != 12.4 {
		t.Errorf("stored session = %+v, want the meter", s)
	}
	if _, changed, _ := d.SetSessionMeter(SessionMeter{SessionID: "s1", ContextTokens: 215000, ContextSize: 1000000, CostUSD: 12.4}, sessionT0); changed {
		t.Error("the same meter reported twice should change nothing")
	}
}

func TestSetSessionMeter_UnknownSessionChangesNothing(t *testing.T) {
	d := openTestDB(t)
	_, changed, err := d.SetSessionMeter(SessionMeter{SessionID: "nope", ContextTokens: 5, ContextSize: 200000, CostUSD: 1}, sessionT0)
	if err != nil || changed {
		t.Fatalf("SetSessionMeter changed=%v err=%v, want no change and no error", changed, err)
	}
	if _, ok, _ := d.GetClaudeSession("nope"); ok {
		t.Error("a meter must not create a session row")
	}
}

func TestSetSessionMeter_CostNeverDrops(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0)
	d.SetSessionMeter(SessionMeter{SessionID: "s1", ContextTokens: 10, ContextSize: 200000, CostUSD: 5.0}, sessionT0)
	got, changed, err := d.SetSessionMeter(SessionMeter{SessionID: "s1", ContextTokens: 20, ContextSize: 200000, CostUSD: 0.4}, sessionT0)
	if err != nil || !changed {
		t.Fatalf("SetSessionMeter changed=%v err=%v, want the context change stored", changed, err)
	}
	if got.CostUSD != 5.0 || got.ContextTokens != 20 {
		t.Errorf("session = %+v, want cost 5.0 kept and context 20", got)
	}
}

func TestApplySessionEvent_KeepsTheMeter(t *testing.T) {
	d := openTestDB(t)
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0)
	d.SetSessionMeter(SessionMeter{SessionID: "s1", ContextTokens: 10, ContextSize: 200000, CostUSD: 5.0}, sessionT0)
	s, _ := mustApply(t, d, SessionEvent{Event: SessionEventStop, SessionID: "s1"}, sessionT0)
	if s.ContextTokens != 10 || s.CostUSD != 5.0 {
		t.Errorf("session after a stop = %+v, want the meter kept", s)
	}
	if st := storedSession(t, d, "s1"); st.ContextTokens != 10 || st.ContextSize != 200000 || st.CostUSD != 5.0 {
		t.Errorf("stored = %+v, want the meter kept", st)
	}
}

func TestSessionContextTokens_FallsBackToSessionUsage(t *testing.T) {
	d := openTestDB(t)
	if n, err := d.SessionContextTokens("none"); err != nil || n != 0 {
		t.Fatalf("unknown session = %d, %v; want 0", n, err)
	}
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "s1", ContextTokens: 150000}, sessionT0); err != nil {
		t.Fatal(err)
	}
	if n, err := d.SessionContextTokens("s1"); err != nil || n != 150000 {
		t.Errorf("ended session = %d, %v; want 150000 from session_usage", n, err)
	}
	mustApply(t, d, SessionEvent{Event: SessionEventPrompt, SessionID: "s1"}, sessionT0)
	d.SetSessionMeter(SessionMeter{SessionID: "s1", ContextTokens: 90000, ContextSize: 200000}, sessionT0)
	if n, err := d.SessionContextTokens("s1"); err != nil || n != 90000 {
		t.Errorf("live session = %d, %v; want 90000 from the live row", n, err)
	}
}

// A database from before the meter columns gets them on open.
func TestMigrate_AddsMeterColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE claude_sessions (
		session_id TEXT PRIMARY KEY, terminal_id TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'idle',
		waiting_type TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
		permission_mode TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		model TEXT NOT NULL DEFAULT '', role TEXT NOT NULL DEFAULT '', overrides TEXT NOT NULL DEFAULT '',
		tokens_in INTEGER NOT NULL DEFAULT 0, tokens_out INTEGER NOT NULL DEFAULT 0, effort TEXT NOT NULL DEFAULT '');
		INSERT INTO claude_sessions (session_id, terminal_id, started_at, updated_at) VALUES ('s1', 'lead-1', 'a', 'b');
		CREATE TABLE session_usage (session_id TEXT PRIMARY KEY, role TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
		flow_id TEXT NOT NULL DEFAULT '', tokens_in INTEGER NOT NULL DEFAULT 0, tokens_out INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL);`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	d, err := Open(path)
	if err != nil {
		t.Fatalf("open the old database: %v", err)
	}
	defer d.Close()
	s, changed, err := d.SetSessionMeter(SessionMeter{SessionID: "s1", ContextTokens: 7, ContextSize: 200000, CostUSD: 1.5}, sessionT0)
	if err != nil || !changed || s.ContextTokens != 7 || s.CostUSD != 1.5 {
		t.Fatalf("meter in the old database = %+v changed=%v err=%v", s, changed, err)
	}
	if err := d.UpsertSessionUsage(SessionUsageRow{SessionID: "s1", ContextTokens: 7, CostUSD: 1.5}, sessionT0); err != nil {
		t.Fatalf("session_usage in the old database: %v", err)
	}
}
