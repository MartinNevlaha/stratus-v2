package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WorkflowAgent is a subagent run observed by hooks inside a workflow.
type WorkflowAgent struct {
	ReviewGeneration int64    `json:"review_generation,omitempty"`
	NativeAgentID    string   `json:"native_agent_id,omitempty"`
	TurnID           string   `json:"turn_id,omitempty"`
	ID               string   `json:"id"`
	WorkflowID       string   `json:"workflow_id"`
	SessionID        string   `json:"session_id"`
	AgentType        string   `json:"agent_type"`
	Phase            string   `json:"phase"`
	TaskIndex        *int     `json:"task_index,omitempty"`
	Status           string   `json:"status"` // running | done | failed
	StartedAt        string   `json:"started_at"`
	EndedAt          string   `json:"ended_at,omitempty"`
	LastActivity     string   `json:"last_activity"`
	ToolCalls        int      `json:"tool_calls"`
	LastTool         string   `json:"last_tool,omitempty"`
	Files            []string `json:"files"`
	TranscriptPath   string   `json:"transcript_path,omitempty"`
	Verdict          string   `json:"verdict,omitempty"`
	MustFix          int      `json:"must_fix"`
	ShouldFix        int      `json:"should_fix"`
	Suggestion       int      `json:"suggestion"`
	// TokensIn counts input plus cache tokens, TokensOut output tokens; filled when the agent stops.
	TokensIn  int `json:"tokens_in"`
	TokensOut int `json:"tokens_out"`
	// Role, Difficulty and Effort come from the role launch linked to the agent, ToolUseID
	// is that launch's Agent call. Model is the requested model until the call's result
	// names the model the agent ran on; agents that are not role agents have only that.
	Role       string `json:"role,omitempty"`
	Difficulty string `json:"difficulty,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	ToolUseID  string `json:"tool_use_id,omitempty"`
	// ReportedEffort is the effort level the agent last reported in its own hook events.
	ReportedEffort string `json:"reported_effort,omitempty"`
}

// ReviewVerdict is the structured outcome parsed from a reviewer agent's final message.
type ReviewVerdict struct {
	Verdict    string // PASS | FAIL | ""
	MustFix    int
	ShouldFix  int
	Suggestion int
	// Findings are the must_fix and should_fix lines of the verdict.
	Findings []string
}

// AgentRole is what an agent row keeps of the role launch linked to it; the zero value
// clears it.
type AgentRole struct {
	Role, Difficulty, Model, Effort, ToolUseID string
}

// AgentUsage is the token usage of the agents of one flow (or workflow) that share a role,
// a level and a model.
type AgentUsage struct {
	FlowID     string `json:"flow_id"`
	Role       string `json:"role"`
	Difficulty string `json:"difficulty"`
	Model      string `json:"model"`
	Count      int    `json:"count"`
	TokensIn   int    `json:"tokens_in"`
	TokensOut  int    `json:"tokens_out"`
}

const wfAgentCols = `id, workflow_id, session_id, agent_type, phase, task_index, status, started_at,
	ended_at, last_activity, tool_calls, last_tool, files, transcript_path, verdict, must_fix, should_fix, suggestion,
	tokens_in, tokens_out, native_agent_id, turn_id, review_generation, role, difficulty, model, effort, tool_use_id,
	reported_effort`

func nowTS() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// StartWorkflowAgent records a running agent. Claude Code reports another start when the lead
// resumes an ended agent: the agent then runs again, without its old end and verdict. A repeated
// start of a running agent is ignored.
func (d *DB) StartWorkflowAgent(a WorkflowAgent) error {
	ts := nowTS()
	var task any
	if a.TaskIndex != nil {
		task = *a.TaskIndex
	}
	_, err := d.sql.Exec(
		`INSERT INTO workflow_agents
		 (id, workflow_id, session_id, agent_type, phase, task_index, status, started_at, last_activity, transcript_path,
		  role, difficulty, model, effort, tool_use_id)
		 VALUES (?, ?, ?, ?, ?, ?, 'running', ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET status = 'running', ended_at = '', last_activity = excluded.last_activity,
		  verdict = '', must_fix = 0, should_fix = 0, suggestion = 0
		 WHERE status != 'running'`,
		a.ID, a.WorkflowID, a.SessionID, a.AgentType, a.Phase, task, ts, ts, a.TranscriptPath,
		a.Role, a.Difficulty, a.Model, a.Effort, a.ToolUseID,
	)
	if err != nil {
		return fmt.Errorf("start workflow agent: %w", err)
	}
	return nil
}

// TouchWorkflowAgent counts one tool call for the agent and merges the touched files.
// An unknown agent id is a no-op.
func (d *DB) TouchWorkflowAgent(id, tool string, files []string) error {
	var raw string
	err := d.sql.QueryRow(`SELECT files FROM workflow_agents WHERE id = ?`, id).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("touch workflow agent: read files: %w", err)
	}
	merged := mergeFiles(raw, files)
	b, _ := json.Marshal(merged)
	_, err = d.sql.Exec(
		`UPDATE workflow_agents SET tool_calls = tool_calls + 1, last_tool = ?, files = ?, last_activity = ? WHERE id = ?`,
		tool, string(b), nowTS(), id,
	)
	if err != nil {
		return fmt.Errorf("touch workflow agent: %w", err)
	}
	return nil
}

func mergeFiles(raw string, add []string) []string {
	var cur []string
	_ = json.Unmarshal([]byte(raw), &cur)
	seen := make(map[string]bool, len(cur))
	for _, f := range cur {
		seen[f] = true
	}
	for _, f := range add {
		if f != "" && !seen[f] {
			seen[f] = true
			cur = append(cur, f)
		}
	}
	if cur == nil {
		cur = []string{}
	}
	return cur
}

// StopWorkflowAgent closes the agent with a final status and the parsed review verdict.
func (d *DB) StopWorkflowAgent(id, status string, v ReviewVerdict) error {
	ts := nowTS()
	findings := v.Findings
	if findings == nil {
		findings = []string{}
	}
	fb, err := json.Marshal(findings)
	if err != nil {
		return fmt.Errorf("stop workflow agent: encode findings: %w", err)
	}
	_, err = d.sql.Exec(
		`UPDATE workflow_agents SET status = ?, ended_at = ?, last_activity = ?,
		 verdict = ?, must_fix = ?, should_fix = ?, suggestion = ?, findings = ? WHERE id = ?`,
		status, ts, ts, v.Verdict, v.MustFix, v.ShouldFix, v.Suggestion, string(fb), id,
	)
	if err != nil {
		return fmt.Errorf("stop workflow agent: %w", err)
	}
	return nil
}

// FlowFindings returns the findings the review agents of the flow (or workflow) reported, in the
// order the agents started.
func (d *DB) FlowFindings(workflowID string) ([]string, error) {
	rows, err := d.sql.Query(`SELECT findings FROM workflow_agents WHERE workflow_id = ? AND findings != '[]' ORDER BY started_at, id`, workflowID)
	if err != nil {
		return nil, fmt.Errorf("flow findings: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("flow findings: scan: %w", err)
		}
		var one []string
		if err := json.Unmarshal([]byte(raw), &one); err != nil {
			return nil, fmt.Errorf("flow findings: decode: %w", err)
		}
		out = append(out, one...)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("flow findings: %w", err)
	}
	return out, nil
}

// SetWorkflowAgentUsage stores the token totals read from the agent's transcript.
func (d *DB) SetWorkflowAgentUsage(id string, tokensIn, tokensOut int) error {
	if _, err := d.sql.Exec(`UPDATE workflow_agents SET tokens_in = ?, tokens_out = ? WHERE id = ?`, tokensIn, tokensOut, id); err != nil {
		return fmt.Errorf("set workflow agent usage: %w", err)
	}
	return nil
}

// SetWorkflowAgentRole writes the role launch linked to the agent: its role, level, model,
// effort and tool_use_id.
func (d *DB) SetWorkflowAgentRole(id string, r AgentRole) error {
	if _, err := d.sql.Exec(`UPDATE workflow_agents SET role = ?, difficulty = ?, model = ?, effort = ?, tool_use_id = ? WHERE id = ?`,
		r.Role, r.Difficulty, r.Model, r.Effort, r.ToolUseID, id); err != nil {
		return fmt.Errorf("set workflow agent role: %w", err)
	}
	return nil
}

// SetWorkflowAgentReportedEffort stores the effort level the agent reported. An unknown agent
// id is a no-op.
func (d *DB) SetWorkflowAgentReportedEffort(id, effort string) error {
	if _, err := d.sql.Exec(`UPDATE workflow_agents SET reported_effort = ? WHERE id = ? AND reported_effort != ?`, effort, id, effort); err != nil {
		return fmt.Errorf("set workflow agent reported effort: %w", err)
	}
	return nil
}

// SetWorkflowAgentModel stores the model the agent ran on.
func (d *DB) SetWorkflowAgentModel(id, model string) error {
	if _, err := d.sql.Exec(`UPDATE workflow_agents SET model = ? WHERE id = ?`, model, id); err != nil {
		return fmt.Errorf("set workflow agent model: %w", err)
	}
	return nil
}

// SumWorkflowAgentUsage sums the tokens of the agents started at or after since, by flow,
// role, level and model, the largest total first.
func (d *DB) SumWorkflowAgentUsage(since time.Time) ([]AgentUsage, error) {
	rows, err := d.sql.Query(`SELECT workflow_id, role, difficulty, model, COUNT(*), SUM(tokens_in), SUM(tokens_out)
		FROM workflow_agents WHERE started_at >= ?
		GROUP BY workflow_id, role, difficulty, model
		ORDER BY SUM(tokens_in) + SUM(tokens_out) DESC, workflow_id, role, difficulty, model`,
		since.UTC().Format("2006-01-02T15:04:05.000Z"))
	if err != nil {
		return nil, fmt.Errorf("sum workflow agent usage: %w", err)
	}
	defer rows.Close()
	out := []AgentUsage{}
	for rows.Next() {
		var u AgentUsage
		if err := rows.Scan(&u.FlowID, &u.Role, &u.Difficulty, &u.Model, &u.Count, &u.TokensIn, &u.TokensOut); err != nil {
			return nil, fmt.Errorf("scan workflow agent usage: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sum workflow agent usage: %w", err)
	}
	return out, nil
}

// GetWorkflowAgent returns one agent of a workflow, or sql.ErrNoRows.
func (d *DB) GetWorkflowAgent(workflowID, id string) (WorkflowAgent, error) {
	rows, err := d.sql.Query(`SELECT `+wfAgentCols+` FROM workflow_agents WHERE workflow_id = ? AND id = ?`, workflowID, id)
	if err != nil {
		return WorkflowAgent{}, fmt.Errorf("get workflow agent: %w", err)
	}
	defer rows.Close()
	list, err := scanWorkflowAgents(rows)
	if err != nil {
		return WorkflowAgent{}, err
	}
	if len(list) == 0 {
		return WorkflowAgent{}, sql.ErrNoRows
	}
	return list[0], nil
}

// FindWorkflowAgent looks an agent up by id alone (found is false when it does not exist).
func (d *DB) FindWorkflowAgent(id string) (WorkflowAgent, bool, error) {
	rows, err := d.sql.Query(`SELECT `+wfAgentCols+` FROM workflow_agents WHERE id = ?`, id)
	if err != nil {
		return WorkflowAgent{}, false, fmt.Errorf("find workflow agent: %w", err)
	}
	defer rows.Close()
	list, err := scanWorkflowAgents(rows)
	if err != nil || len(list) == 0 {
		return WorkflowAgent{}, false, err
	}
	return list[0], true, nil
}

// ListWorkflowAgents returns the agents of a workflow, oldest first.
func (d *DB) ListWorkflowAgents(workflowID string) ([]WorkflowAgent, error) {
	rows, err := d.sql.Query(`SELECT `+wfAgentCols+` FROM workflow_agents WHERE workflow_id = ? ORDER BY started_at, id`, workflowID)
	if err != nil {
		return nil, fmt.Errorf("list workflow agents: %w", err)
	}
	defer rows.Close()
	return scanWorkflowAgents(rows)
}

func scanWorkflowAgents(rows *sql.Rows) ([]WorkflowAgent, error) {
	out := []WorkflowAgent{}
	for rows.Next() {
		var a WorkflowAgent
		var task sql.NullInt64
		var files string
		if err := rows.Scan(&a.ID, &a.WorkflowID, &a.SessionID, &a.AgentType, &a.Phase, &task, &a.Status,
			&a.StartedAt, &a.EndedAt, &a.LastActivity, &a.ToolCalls, &a.LastTool, &files, &a.TranscriptPath,
			&a.Verdict, &a.MustFix, &a.ShouldFix, &a.Suggestion, &a.TokensIn, &a.TokensOut, &a.NativeAgentID, &a.TurnID, &a.ReviewGeneration,
			&a.Role, &a.Difficulty, &a.Model, &a.Effort, &a.ToolUseID, &a.ReportedEffort); err != nil {
			return nil, fmt.Errorf("scan workflow agent: %w", err)
		}
		if task.Valid {
			n := int(task.Int64)
			a.TaskIndex = &n
		}
		if err := json.Unmarshal([]byte(files), &a.Files); err != nil || a.Files == nil {
			a.Files = []string{}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
