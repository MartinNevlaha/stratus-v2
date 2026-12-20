package db

import (
	"fmt"
	"strings"
	"time"
)

// sessionUsageTSLayout has a fixed width, so its timestamps sort as text.
const sessionUsageTSLayout = "2006-01-02T15:04:05.000Z"

// SessionUsageRow is the token usage of one session as last read from its transcript. It
// outlives the session's claude_sessions row, so usage can be summed after a session ends.
type SessionUsageRow struct {
	SessionID string `json:"session_id"`
	Role      string `json:"role"`
	Model     string `json:"model"`
	FlowID    string `json:"flow_id"`
	TokensIn  int    `json:"tokens_in"`
	TokensOut int    `json:"tokens_out"`
	UpdatedAt string `json:"updated_at"`
	// ContextTokens is the session's context size and CostUSD its cost as the status line last
	// reported them; both come from the session row when it ends.
	ContextTokens int     `json:"context_tokens"`
	CostUSD       float64 `json:"cost_usd"`
}

// UpsertSessionUsage stores the session's latest totals. An empty role, model or flow id
// keeps the stored one: a session that left its flow still counts towards it. The cost never
// drops below the stored one.
func (d *DB) UpsertSessionUsage(u SessionUsageRow, now time.Time) error {
	_, err := d.sql.Exec(`INSERT INTO session_usage (session_id, role, model, flow_id, tokens_in, tokens_out, updated_at, context_tokens, cost_usd)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET
		role=COALESCE(NULLIF(excluded.role, ''), session_usage.role),
		model=COALESCE(NULLIF(excluded.model, ''), session_usage.model),
		flow_id=COALESCE(NULLIF(excluded.flow_id, ''), session_usage.flow_id),
		tokens_in=excluded.tokens_in, tokens_out=excluded.tokens_out, updated_at=excluded.updated_at,
		context_tokens=excluded.context_tokens, cost_usd=MAX(session_usage.cost_usd, excluded.cost_usd)`,
		u.SessionID, u.Role, u.Model, u.FlowID, u.TokensIn, u.TokensOut, now.UTC().Format(sessionUsageTSLayout),
		u.ContextTokens, u.CostUSD)
	if err != nil {
		return fmt.Errorf("store usage of session %s: %w", u.SessionID, err)
	}
	return nil
}

// ListSessionUsage returns the usage rows updated at or after since, oldest first.
func (d *DB) ListSessionUsage(since time.Time) ([]SessionUsageRow, error) {
	rows, err := d.sql.Query(`SELECT session_id, role, model, flow_id, tokens_in, tokens_out, updated_at, context_tokens, cost_usd
		FROM session_usage WHERE updated_at >= ? ORDER BY updated_at, session_id`, since.UTC().Format(sessionUsageTSLayout))
	if err != nil {
		return nil, fmt.Errorf("list session usage: %w", err)
	}
	defer rows.Close()
	var out []SessionUsageRow
	for rows.Next() {
		var u SessionUsageRow
		if err := rows.Scan(&u.SessionID, &u.Role, &u.Model, &u.FlowID, &u.TokensIn, &u.TokensOut, &u.UpdatedAt, &u.ContextTokens, &u.CostUSD); err != nil {
			return nil, fmt.Errorf("scan session usage: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list session usage: %w", err)
	}
	return out, nil
}

// SessionCosts returns for each of ids the larger of its cost in claude_sessions (live, as the
// status line last reported it) and in session_usage (kept after the session ended). A
// session in neither table is left out of the map.
func (d *DB) SessionCosts(ids []string) (map[string]float64, error) {
	out := make(map[string]float64, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, 2*len(ids))
	for range 2 {
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := d.sql.Query(`SELECT session_id, MAX(cost_usd) FROM (
		SELECT session_id, cost_usd FROM claude_sessions WHERE session_id IN (`+marks+`)
		UNION ALL
		SELECT session_id, cost_usd FROM session_usage WHERE session_id IN (`+marks+`)
	) GROUP BY session_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("read session costs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var cost float64
		if err := rows.Scan(&id, &cost); err != nil {
			return nil, fmt.Errorf("scan session cost: %w", err)
		}
		out[id] = cost
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read session costs: %w", err)
	}
	return out, nil
}
