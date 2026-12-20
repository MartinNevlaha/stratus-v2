package db

import (
	"fmt"
	"time"
)

// toolCallDayLayout is the UTC day a tool call is counted under.
const toolCallDayLayout = "2006-01-02"

// ToolCallCount is how many times a tool was called over a period.
type ToolCallCount struct {
	Tool  string `json:"tool"`
	Calls int    `json:"calls"`
}

// EventCount is how many memory events one author saved with one type over a period.
type EventCount struct {
	Actor string `json:"actor"`
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// CountToolCall adds one call of tool to the counter of the UTC day of at.
func (d *DB) CountToolCall(tool string, at time.Time) error {
	_, err := d.sql.Exec(`INSERT INTO tool_calls (day, tool, calls) VALUES (?, ?, 1)
		ON CONFLICT(day, tool) DO UPDATE SET calls = calls + 1`,
		at.UTC().Format(toolCallDayLayout), tool)
	if err != nil {
		return fmt.Errorf("count call of %s: %w", tool, err)
	}
	return nil
}

// ToolCalls sums the calls per tool over the UTC days from the day of since on.
func (d *DB) ToolCalls(since time.Time) ([]ToolCallCount, error) {
	rows, err := d.sql.Query(`SELECT tool, SUM(calls) FROM tool_calls WHERE day >= ? GROUP BY tool ORDER BY tool`,
		since.UTC().Format(toolCallDayLayout))
	if err != nil {
		return nil, fmt.Errorf("sum tool calls: %w", err)
	}
	defer rows.Close()
	var out []ToolCallCount
	for rows.Next() {
		var c ToolCallCount
		if err := rows.Scan(&c.Tool, &c.Calls); err != nil {
			return nil, fmt.Errorf("scan tool calls: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sum tool calls: %w", err)
	}
	return out, nil
}

// EventCounts counts the memory events saved since the given time by author and type, the
// most numerous first.
func (d *DB) EventCounts(since time.Time) ([]EventCount, error) {
	rows, err := d.sql.Query(`SELECT actor, type, COUNT(*) FROM events WHERE ts >= ?
		GROUP BY actor, type ORDER BY COUNT(*) DESC, actor, type`,
		since.UTC().Format(sessionUsageTSLayout))
	if err != nil {
		return nil, fmt.Errorf("count events: %w", err)
	}
	defer rows.Close()
	var out []EventCount
	for rows.Next() {
		var c EventCount
		if err := rows.Scan(&c.Actor, &c.Type, &c.Count); err != nil {
			return nil, fmt.Errorf("scan event counts: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count events: %w", err)
	}
	return out, nil
}
