package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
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
	// SessionEventModelSwitch records the session's new model; the state does not change.
	SessionEventModelSwitch = "model_switch"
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
	// Model is the model id Claude Code reports for the session; Role is the role Stratus
	// started it for (lead, coordinator), "" for a session started outside the app.
	Model string `json:"model"`
	Role  string `json:"role"`
	// Effort is the effort level Claude Code last reported for the session's main thread
	// (effort.level of its hook events); "" until one is reported.
	Effort string `json:"effort"`
	// Overrides are the NAME=value pairs of the model and effort variables the session runs with.
	Overrides []string `json:"overrides,omitempty"`
	// TokensIn (input + cache read + cache creation) and TokensOut are the totals of the
	// session's transcript when it was last read.
	TokensIn  int `json:"tokens_in"`
	TokensOut int `json:"tokens_out"`
	// ContextTokens and ContextSize are the context window's fill and size, CostUSD the cost,
	// as the status line last reported them; 0 until it does.
	ContextTokens int     `json:"context_tokens"`
	ContextSize   int     `json:"context_size"`
	CostUSD       float64 `json:"cost_usd"`
	TerminalLabel string  `json:"terminal_label,omitempty"` // filled by the API, never stored
}

// SessionUsage is a session's token totals read from its transcript.
type SessionUsage struct{ TokensIn, TokensOut int }

// SessionEvent is one hook event about a session. Model, Role, Effort and Overrides are
// stored only when present.
type SessionEvent struct {
	Event, SessionID, TerminalID, PermissionMode, WaitingType, Message, Error string

	Model, Role, Effort string
	Overrides           []string
	Usage               *SessionUsage // read from the transcript for this event; nil keeps the stored totals
}

// ValidSessionEvent reports whether event is one of the SessionEvent* constants.
func ValidSessionEvent(event string) bool {
	switch event {
	case SessionEventStart, SessionEventPrompt, SessionEventTool, SessionEventSubagent,
		SessionEventWaiting, SessionEventStop, SessionEventStopFailure, SessionEventEnd, SessionEventModelSwitch:
		return true
	}
	return false
}

const claudeSessionCols = `session_id, terminal_id, state, waiting_type, message, error, permission_mode, started_at, updated_at,
	model, role, overrides, tokens_in, tokens_out, effort`

// claudeSessionSelectCols adds the meter columns, which only SetSessionMeter writes.
const claudeSessionSelectCols = claudeSessionCols + `, context_tokens, context_size, cost_usd`

func scanClaudeSession(row interface{ Scan(...any) error }) (ClaudeSession, error) {
	var s ClaudeSession
	var overrides string
	err := row.Scan(&s.SessionID, &s.TerminalID, &s.State, &s.WaitingType, &s.Message, &s.Error,
		&s.PermissionMode, &s.StartedAt, &s.UpdatedAt, &s.Model, &s.Role, &overrides, &s.TokensIn, &s.TokensOut, &s.Effort,
		&s.ContextTokens, &s.ContextSize, &s.CostUSD)
	if err == nil && overrides != "" {
		if jerr := json.Unmarshal([]byte(overrides), &s.Overrides); jerr != nil {
			return s, fmt.Errorf("decode overrides of session %s: %w", s.SessionID, jerr)
		}
	}
	return s, err
}

// encodeOverrides is the stored form of overrides: a JSON list, or "" for none.
func encodeOverrides(overrides []string) (string, error) {
	if len(overrides) == 0 {
		return "", nil
	}
	data, err := json.Marshal(overrides)
	if err != nil {
		return "", fmt.Errorf("encode overrides: %w", err)
	}
	return string(data), nil
}

// sameSession reports whether two sessions hold the same values.
func sameSession(a, b ClaudeSession) bool {
	if !slices.Equal(a.Overrides, b.Overrides) {
		return false
	}
	a.Overrides, b.Overrides = nil, nil
	return reflect.DeepEqual(a, b)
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
		`SELECT `+claudeSessionSelectCols+` FROM claude_sessions WHERE session_id = ?`, ev.SessionID))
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
		if ev.Usage != nil {
			cur.TokensIn, cur.TokensOut = ev.Usage.TokensIn, ev.Usage.TokensOut
		}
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
	if ev.Model != "" {
		next.Model = ev.Model
	}
	if ev.Role != "" {
		next.Role = ev.Role
	}
	if ev.Effort != "" {
		next.Effort = ev.Effort
	}
	if len(ev.Overrides) > 0 {
		next.Overrides = ev.Overrides
	}
	var usage SessionUsage
	if ev.Usage != nil {
		usage = *ev.Usage
		next.TokensIn, next.TokensOut = usage.TokensIn, usage.TokensOut
	}

	if exists && sameSession(next, cur) {
		return cur, false, nil
	}
	overrides, err := encodeOverrides(ev.Overrides)
	if err != nil {
		return ClaudeSession{}, false, fmt.Errorf("store session %s: %w", ev.SessionID, err)
	}
	next.UpdatedAt = ts
	// Like terminal_id and permission_mode, model, role, effort, overrides and the token totals
	// are merged in SQL, so an event that does not carry them never puts a stale value back.
	_, err = d.sql.Exec(`INSERT INTO claude_sessions (`+claudeSessionCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET
		terminal_id=COALESCE(NULLIF(excluded.terminal_id, ''), claude_sessions.terminal_id),
		state=excluded.state, waiting_type=excluded.waiting_type, message=excluded.message, error=excluded.error,
		permission_mode=COALESCE(NULLIF(excluded.permission_mode, ''), claude_sessions.permission_mode),
		model=COALESCE(NULLIF(excluded.model, ''), claude_sessions.model),
		role=COALESCE(NULLIF(excluded.role, ''), claude_sessions.role),
		effort=COALESCE(NULLIF(excluded.effort, ''), claude_sessions.effort),
		overrides=COALESCE(NULLIF(excluded.overrides, ''), claude_sessions.overrides),
		tokens_in=CASE WHEN ? THEN excluded.tokens_in ELSE claude_sessions.tokens_in END,
		tokens_out=CASE WHEN ? THEN excluded.tokens_out ELSE claude_sessions.tokens_out END,
		updated_at=excluded.updated_at`,
		next.SessionID, ev.TerminalID, next.State, next.WaitingType, next.Message, next.Error,
		ev.PermissionMode, next.StartedAt, next.UpdatedAt, ev.Model, ev.Role, overrides,
		usage.TokensIn, usage.TokensOut, ev.Effort, ev.Usage != nil, ev.Usage != nil)
	if err != nil {
		return ClaudeSession{}, false, fmt.Errorf("store session %s: %w", ev.SessionID, err)
	}
	return next, true, nil
}

// GetClaudeSession returns the stored session with the id; ok is false when there is none.
func (d *DB) GetClaudeSession(sessionID string) (s ClaudeSession, ok bool, err error) {
	s, err = scanClaudeSession(d.sql.QueryRow(`SELECT `+claudeSessionSelectCols+` FROM claude_sessions WHERE session_id = ?`, sessionID))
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
	rows, err := d.sql.Query(`SELECT ` + claudeSessionSelectCols + ` FROM claude_sessions`)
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
	rows, err := d.sql.Query(`SELECT `+claudeSessionSelectCols+` FROM claude_sessions WHERE terminal_id = ?`, terminalID)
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

// SessionMeter is the context and cost figures the status line reports for a session.
type SessionMeter struct {
	SessionID                  string
	ContextTokens, ContextSize int
	CostUSD                    float64
}

// SetSessionMeter stores the status line's figures on an existing session row; a session it
// does not know is left alone. The cost is the larger of the stored and the reported one, so
// a session that restarts its count never lowers it. The bool reports whether a figure
// changed; updated_at stays as it is, so a status line alone never keeps a session listed. The update is one statement, so concurrent status lines cannot undo each other.
func (d *DB) SetSessionMeter(m SessionMeter, _ time.Time) (ClaudeSession, bool, error) {
	res, err := d.sql.Exec(`UPDATE claude_sessions
		SET context_tokens = ?, context_size = ?, cost_usd = MAX(cost_usd, ?)
		WHERE session_id = ? AND (context_tokens != ? OR context_size != ? OR cost_usd < ?)`,
		m.ContextTokens, m.ContextSize, m.CostUSD, m.SessionID, m.ContextTokens, m.ContextSize, m.CostUSD)
	if err != nil {
		return ClaudeSession{}, false, fmt.Errorf("store meter of session %s: %w", m.SessionID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return ClaudeSession{}, false, fmt.Errorf("count meter update of session %s: %w", m.SessionID, err)
	}
	if n == 0 {
		return ClaudeSession{}, false, nil
	}
	s, ok, err := d.GetClaudeSession(m.SessionID)
	if err != nil || !ok {
		return ClaudeSession{}, false, err
	}
	return s, true, nil
}

// SessionContextTokens is the context size the status line last reported for the session:
// from its live row, else from session_usage after it ended, else 0.
func (d *DB) SessionContextTokens(sessionID string) (int, error) {
	s, ok, err := d.GetClaudeSession(sessionID)
	if err != nil {
		return 0, fmt.Errorf("context tokens of session %s: %w", sessionID, err)
	}
	if ok {
		return s.ContextTokens, nil
	}
	var n int
	err = d.sql.QueryRow(`SELECT context_tokens FROM session_usage WHERE session_id = ?`, sessionID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("context tokens of ended session %s: %w", sessionID, err)
	}
	return n, nil
}
