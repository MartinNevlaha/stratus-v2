package db

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrFlowNotFound is returned (wrapped) when no flow has the requested id.
var ErrFlowNotFound = errors.New("flow not found")

const defaultFlowListLimit = 50

// FlowRow is one stored flow. StateJSON holds the full flow state; the other
// columns only mirror what lookups need.
type FlowRow struct {
	ID, Status, LeadSession, PlanRel, DesignRel, StateJSON, CreatedAt, UpdatedAt string
}

const flowCols = `id, status, lead_session, plan_rel, design_rel, state_json, created_at, updated_at`

func scanFlow(row interface{ Scan(...any) error }) (FlowRow, error) {
	var r FlowRow
	err := row.Scan(&r.ID, &r.Status, &r.LeadSession, &r.PlanRel, &r.DesignRel, &r.StateJSON, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

// SaveFlow inserts the flow or updates every column except created_at.
func (d *DB) SaveFlow(r FlowRow) error {
	_, err := d.sql.Exec(`INSERT INTO flows (`+flowCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			lead_session = excluded.lead_session,
			plan_rel = excluded.plan_rel,
			design_rel = excluded.design_rel,
			state_json = excluded.state_json,
			updated_at = excluded.updated_at`,
		r.ID, r.Status, r.LeadSession, r.PlanRel, r.DesignRel, r.StateJSON, r.CreatedAt, r.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save flow %s: %w", r.ID, err)
	}
	return nil
}

// GetFlow returns the flow with the given id, or a wrapped ErrFlowNotFound.
func (d *DB) GetFlow(id string) (FlowRow, error) {
	r, err := scanFlow(d.sql.QueryRow(`SELECT `+flowCols+` FROM flows WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return FlowRow{}, fmt.Errorf("get flow %s: %w", id, ErrFlowNotFound)
	}
	if err != nil {
		return FlowRow{}, fmt.Errorf("get flow %s: %w", id, err)
	}
	return r, nil
}

// ListFlows returns flows newest first. An empty status lists every status; a
// limit of zero or less means 50. The result is never nil.
func (d *DB) ListFlows(status string, limit int) ([]FlowRow, error) {
	if limit <= 0 {
		limit = defaultFlowListLimit
	}
	q := `SELECT ` + flowCols + ` FROM flows`
	args := []any{}
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY updated_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := d.sql.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	defer rows.Close()
	out := []FlowRow{}
	for rows.Next() {
		r, err := scanFlow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan flow: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	return out, nil
}

// RunningFlowForSession returns the most recently updated running flow the
// session is attached to.
func (d *DB) RunningFlowForSession(sessionID string) (FlowRow, bool, error) {
	r, err := scanFlow(d.sql.QueryRow(`SELECT f.id, f.status, f.lead_session, f.plan_rel, f.design_rel,
			f.state_json, f.created_at, f.updated_at
		FROM flow_sessions s JOIN flows f ON f.id = s.flow_id
		WHERE s.session_id = ? AND f.status = 'running'
		ORDER BY f.updated_at DESC, f.id DESC LIMIT 1`, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return FlowRow{}, false, nil
	}
	if err != nil {
		return FlowRow{}, false, fmt.Errorf("running flow for session %s: %w", sessionID, err)
	}
	return r, true, nil
}

// RunningFlowByRel returns the most recently updated running flow whose plan or
// design file is rel. An empty rel never matches.
func (d *DB) RunningFlowByRel(rel string) (FlowRow, bool, error) {
	if rel == "" {
		return FlowRow{}, false, nil
	}
	r, err := scanFlow(d.sql.QueryRow(`SELECT `+flowCols+` FROM flows
		WHERE status = 'running' AND (plan_rel = ? OR design_rel = ?)
		ORDER BY updated_at DESC, id DESC LIMIT 1`, rel, rel))
	if errors.Is(err, sql.ErrNoRows) {
		return FlowRow{}, false, nil
	}
	if err != nil {
		return FlowRow{}, false, fmt.Errorf("running flow by rel %s: %w", rel, err)
	}
	return r, true, nil
}

// AttachFlowSession links a session to a flow; attaching twice is a no-op.
func (d *DB) AttachFlowSession(flowID, sessionID string) error {
	_, err := d.sql.Exec(`INSERT OR IGNORE INTO flow_sessions (flow_id, session_id, attached_at) VALUES (?, ?, ?)`,
		flowID, sessionID, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("attach session %s to flow %s: %w", sessionID, flowID, err)
	}
	return nil
}

// DetachFlowSession unlinks a session from a flow; a missing link is no error.
func (d *DB) DetachFlowSession(flowID, sessionID string) error {
	_, err := d.sql.Exec(`DELETE FROM flow_sessions WHERE flow_id = ? AND session_id = ?`, flowID, sessionID)
	if err != nil {
		return fmt.Errorf("detach session %s from flow %s: %w", sessionID, flowID, err)
	}
	return nil
}
