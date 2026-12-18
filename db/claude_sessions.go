package db

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Session events fed by the Claude Code hooks.
const (
	SessionEventStart       = "session_start"
	SessionEventPrompt      = "prompt"
	SessionEventTool        = "tool"
	SessionEventSubagent    = "subagent_start"
	SessionEventWaiting     = "waiting"
	SessionEventStop        = "stop"
	SessionEventStopFailure = "stop_failure"
	SessionEventEnd         = "session_end"
)

const (
	sessionMessageMaxRunes = 500
	sessionStateEnded      = "ended"
)

// ClaudeSession is the live state of one Claude Code session.
type ClaudeSession struct {
	SessionID      string `json:"session_id"`
	TerminalID     string `json:"terminal_id"`
	State          string `json:"state"` // working | waiting | idle | failed; "ended" only in returned/broadcast copies
	WaitingType    string `json:"waiting_type"`
	Message        string `json:"message"`
	Error          string `json:"error"`
	PermissionMode string `json:"permission_mode"`
	StartedAt      string `json:"started_at"`
	UpdatedAt      string `json:"updated_at"`
	TerminalLabel  string `json:"terminal_label,omitempty"` // filled by the API, never stored
}

// SessionEvent is one hook event about a session.
type SessionEvent struct{ Event, SessionID, TerminalID, PermissionMode, WaitingType, Message, Error string }

// ValidSessionEvent reports whether event is one of the SessionEvent* constants.
func ValidSessionEvent(event string) bool {
	switch event {
	case SessionEventStart, SessionEventPrompt, SessionEventTool, SessionEventSubagent,
		SessionEventWaiting, SessionEventStop, SessionEventStopFailure, SessionEventEnd:
		return true
	}
	return false
}

const claudeSessionCols = `session_id, terminal_id, state, waiting_type, message, error, permission_mode, started_at, updated_at`

func scanClaudeSession(row interface{ Scan(...any) error }) (ClaudeSession, error) {
	var s ClaudeSession
	err := row.Scan(&s.SessionID, &s.TerminalID, &s.State, &s.WaitingType, &s.Message, &s.Error,
		&s.PermissionMode, &s.StartedAt, &s.UpdatedAt)
	return s, err
}

func truncateRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

// ApplySessionEvent folds one hook event into the session's row. The bool reports
// whether anything stored changed (so callers broadcast only real transitions).
//
// There is deliberately no explicit transaction: in WAL mode a read-then-write
// transaction that has to upgrade its lock fails with SQLITE_BUSY_SNAPSHOT (517)
// under concurrent hooks. The state columns are last-writer-wins, so racing events can
// cause one extra or one missed broadcast; terminal_id and permission_mode are merged
// in SQL ("only when non-empty") so a stale read never puts an old value back.
func (d *DB) ApplySessionEvent(ev SessionEvent, now time.Time) (ClaudeSession, bool, error) {
	if !ValidSessionEvent(ev.Event) {
		return ClaudeSession{}, false, fmt.Errorf("apply session event: unknown event %q", ev.Event)
	}
	ts := now.UTC().Format(time.RFC3339Nano)

	cur, err := scanClaudeSession(d.sql.QueryRow(
		`SELECT `+claudeSessionCols+` FROM claude_sessions WHERE session_id = ?`, ev.SessionID))
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ClaudeSession{}, false, fmt.Errorf("read session %s: %w", ev.SessionID, err)
	}

	if ev.Event == SessionEventEnd {
		if !exists {
			return ClaudeSession{SessionID: ev.SessionID, State: sessionStateEnded}, false, nil
		}
		if _, err := d.sql.Exec(`DELETE FROM claude_sessions WHERE session_id = ?`, ev.SessionID); err != nil {
			return ClaudeSession{}, false, fmt.Errorf("delete session %s: %w", ev.SessionID, err)
		}
		cur.State = sessionStateEnded
		return cur, true, nil
	}

	next := cur
	if !exists {
		next = ClaudeSession{SessionID: ev.SessionID, State: "idle", StartedAt: ts, UpdatedAt: ts}
	}
	switch ev.Event {
	case SessionEventPrompt, SessionEventTool, SessionEventSubagent:
		next.State, next.WaitingType, next.Message, next.Error = "working", "", "", ""
	case SessionEventWaiting:
		next.State, next.WaitingType, next.Message, next.Error = "waiting", ev.WaitingType, truncateRunes(ev.Message, sessionMessageMaxRunes), ""
	case SessionEventStop:
		next.State, next.WaitingType, next.Message, next.Error = "idle", "", "", ""
	case SessionEventStopFailure:
		next.State, next.WaitingType, next.Message, next.Error = "failed", "", "", ev.Error
	}
	if ev.TerminalID != "" {
		next.TerminalID = ev.TerminalID
	}
	if ev.PermissionMode != "" {
		next.PermissionMode = ev.PermissionMode
	}

	if exists && next == cur {
		return cur, false, nil
	}
	next.UpdatedAt = ts
	_, err = d.sql.Exec(`INSERT INTO claude_sessions (`+claudeSessionCols+`) VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET
		terminal_id=COALESCE(NULLIF(excluded.terminal_id, ''), claude_sessions.terminal_id),
		state=excluded.state, waiting_type=excluded.waiting_type, message=excluded.message, error=excluded.error,
		permission_mode=COALESCE(NULLIF(excluded.permission_mode, ''), claude_sessions.permission_mode),
		updated_at=excluded.updated_at`,
		next.SessionID, ev.TerminalID, next.State, next.WaitingType, next.Message, next.Error,
		ev.PermissionMode, next.StartedAt, next.UpdatedAt)
	if err != nil {
		return ClaudeSession{}, false, fmt.Errorf("store session %s: %w", ev.SessionID, err)
	}
	return next, true, nil
}

// GetClaudeSession returns the stored session with the id; ok is false when there is none.
func (d *DB) GetClaudeSession(sessionID string) (s ClaudeSession, ok bool, err error) {
	s, err = scanClaudeSession(d.sql.QueryRow(`SELECT `+claudeSessionCols+` FROM claude_sessions WHERE session_id = ?`, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return ClaudeSession{}, false, nil
	}
	if err != nil {
		return ClaudeSession{}, false, fmt.Errorf("get session %s: %w", sessionID, err)
	}
	return s, true, nil
}

// ListClaudeSessions returns sessions bound to a terminal plus unbound ones updated at or
// after since, oldest start first. Timestamps are compared as parsed times: RFC3339Nano
// strings do not sort reliably because trailing zeros are trimmed.
func (d *DB) ListClaudeSessions(since time.Time) ([]ClaudeSession, error) {
	rows, err := d.sql.Query(`SELECT ` + claudeSessionCols + ` FROM claude_sessions`)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()
	type item struct {
		s       ClaudeSession
		started time.Time
	}
	var items []item
	for rows.Next() {
		s, err := scanClaudeSession(rows)
		if err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		started, _ := time.Parse(time.RFC3339Nano, s.StartedAt)
		if s.TerminalID == "" {
			if updated, err := time.Parse(time.RFC3339Nano, s.UpdatedAt); err != nil || updated.Before(since) {
				continue
			}
		}
		items = append(items, item{s, started})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].started.Before(items[j].started) })
	out := make([]ClaudeSession, len(items))
	for i, it := range items {
		out[i] = it.s
	}
	return out, nil
}

// EndTerminalSessions deletes the sessions bound to a terminal and returns them as ended.
func (d *DB) EndTerminalSessions(terminalID string) ([]ClaudeSession, error) {
	rows, err := d.sql.Query(`SELECT `+claudeSessionCols+` FROM claude_sessions WHERE terminal_id = ?`, terminalID)
	if err != nil {
		return nil, fmt.Errorf("list terminal sessions: %w", err)
	}
	var out []ClaudeSession
	for rows.Next() {
		s, err := scanClaudeSession(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan session: %w", err)
		}
		s.State = sessionStateEnded
		out = append(out, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, fmt.Errorf("list terminal sessions: %w", err)
	}
	if _, err := d.sql.Exec(`DELETE FROM claude_sessions WHERE terminal_id = ?`, terminalID); err != nil {
		return nil, fmt.Errorf("delete terminal sessions: %w", err)
	}
	return out, nil
}

// DeleteSessionsNotInTerminals deletes rows bound to a terminal that is not in live and
// returns how many it removed. Unbound rows are kept.
func (d *DB) DeleteSessionsNotInTerminals(live []string) (int, error) {
	q := `DELETE FROM claude_sessions WHERE terminal_id != ''`
	args := make([]any, len(live))
	for i, id := range live {
		args[i] = id
	}
	if len(live) > 0 {
		q += ` AND terminal_id NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(live)), ",") + `)`
	}
	res, err := d.sql.Exec(q, args...)
	if err != nil {
		return 0, fmt.Errorf("delete stale terminal sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count deleted sessions: %w", err)
	}
	return int(n), nil
}
