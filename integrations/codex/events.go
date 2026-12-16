// Package codex adapts the lifecycle hooks of Codex sessions to Stratus comms.
package codex

import (
	"encoding/json"
	"fmt"
	"io"
)

type HookEvent struct {
	Name                 string          `json:"hook_event_name"`
	SessionID            string          `json:"session_id"`
	Cwd                  string          `json:"cwd"`
	TurnID               string          `json:"turn_id"`
	AgentID              string          `json:"agent_id"`
	AgentType            string          `json:"agent_type"`
	ToolName             string          `json:"tool_name"`
	ToolUseID            string          `json:"tool_use_id"`
	ToolInput            map[string]any  `json:"tool_input"`
	ToolResponse         json.RawMessage `json:"tool_response"`
	LastAssistantMessage string          `json:"last_assistant_message"`
	MainAgent            bool            `json:"main_agent"`
}

func Decode(r io.Reader) (HookEvent, error) {
	var h HookEvent
	d := json.NewDecoder(io.LimitReader(r, 2<<20))
	e := d.Decode(&h)
	if e == nil {
		var extra any
		if d.Decode(&extra) != io.EOF {
			e = fmt.Errorf("multiple hook payloads")
		}
	}
	return h, e
}
