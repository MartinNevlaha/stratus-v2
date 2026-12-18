package hooks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/MartinNevlaha/stratus-v2/roles"
)

const (
	agentGuardTimeout  = 5 * time.Second
	agentGuardDownText = "Stratus server neodpovedá, preto sa agent roly nespustí. Spusti server (stratus serve) a skús znova."

	// coordinatorRole is the STRATUS_ROLE of a Koordinátor session.
	coordinatorRole = "coordinator"
	// coordinatorDenyText is the block reason when a Koordinátor session launches an agent type
	// it does not use; %s is the requested type.
	coordinatorDenyText = "V relácii Koordinátora bežia len agenti rolí a Explore. Namiesto %s použi implementacia (úlohy), kontrola (kontroly), navrh-a-plan (plán) alebo diagnostika (príčina)."
)

// coordinatorAgents are the agent types a Koordinátor session may launch: the role agents and Explore.
var coordinatorAgents = []string{"navrh-a-plan", "diagnostika", "implementacia", "kontrola", "Explore"}

// AgentGuard asks the Stratus API whether a launch of a role agent through the Agent tool
// (or its legacy name, Task) may go ahead: the role's difficulty, model and effort and the
// plan the prompt cites are checked there. Any other tool or agent type is allowed
// unchecked, except in a Koordinátor session (STRATUS_ROLE=coordinator), which may launch
// only the role agents and Explore; that restriction needs no server. It fails closed: an unanswered check blocks the launch.
func AgentGuard(event HookEvent) Decision {
	return agentGuard(event, "http://localhost:"+getPort(), &http.Client{})
}

func agentGuard(event HookEvent, base string, client *http.Client) Decision {
	if event.ToolName != "Agent" && event.ToolName != "Task" {
		return Decision{Continue: true}
	}
	subagent, _ := event.ToolInput["subagent_type"].(string)
	if os.Getenv("STRATUS_ROLE") == coordinatorRole {
		if !slices.Contains(coordinatorAgents, subagent) {
			shown := subagent
			if shown == "" {
				shown = "general-purpose"
			}
			return blockAudited(event, "agent_guard", fmt.Sprintf(coordinatorDenyText, shown), nil)
		}
		if subagent == "Explore" {
			return Decision{Continue: true}
		}
	}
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
