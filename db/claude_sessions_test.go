package db

import (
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
	if got := storedSession(t, d, "s1"); got != s {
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
	if got := storedSession(t, d, "s1"); got != s {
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
