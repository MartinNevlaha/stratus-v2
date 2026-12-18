package hooks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/MartinNevlaha/stratus-v2/roles"
)

const (
	agentGuardTimeout  = 5 * time.Second
	agentGuardDownText = "Stratus server neodpovedá, preto sa agent roly nespustí. Spusti server (stratus serve) a skús znova."
)

// AgentGuard asks the Stratus API whether a launch of a role agent through the Agent tool
// (or its legacy name, Task) may go ahead: the role's difficulty, model and effort and the
// plan the prompt cites are checked there. Any other tool or agent type is allowed
// unchecked. It fails closed: an unanswered check blocks the launch.
func AgentGuard(event HookEvent) Decision {
	return agentGuard(event, "http://localhost:"+getPort(), &http.Client{})
}

func agentGuard(event HookEvent, base string, client *http.Client) Decision {
	if event.ToolName != "Agent" && event.ToolName != "Task" {
		return Decision{Continue: true}
	}
	subagent, _ := event.ToolInput["subagent_type"].(string)
	if _, ok := roles.RoleForAgent(subagent); !ok {
		return Decision{Continue: true}
	}

	field := func(k string) string { s, _ := event.ToolInput[k].(string); return s }
	body, err := json.Marshal(map[string]any{
		"session_id": event.SessionID, "tool_use_id": event.ToolUseID, "subagent_type": subagent,
		"model": field("model"), "effort": field("effort"), "prompt": field("prompt"),
	})
	if err != nil {
		return blockAudited(event, "agent_guard", agentGuardDownText, nil)
	}
	var verdict struct {
		Allow  bool   `json:"allow"`
		Reason string `json:"reason"`
	}
	if err := askDo(client, agentGuardTimeout, http.MethodPost, base+"/api/roles/check", body, &verdict); err != nil {
		fmt.Fprintf(os.Stderr, "agent_guard: %v\n", err)
		return blockAudited(event, "agent_guard", downReason(agentGuardDownText, err), nil)
	}
	if !verdict.Allow {
		if verdict.Reason == "" {
			return blockAudited(event, "agent_guard", agentGuardDownText, nil)
		}
		return blockAudited(event, "agent_guard", verdict.Reason, nil)
	}
	return Decision{Continue: true}
}
