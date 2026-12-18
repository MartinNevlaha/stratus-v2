package hooks

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"time"
)

// nudgeTimeout bounds the call that asks the server whether to remind the coordinator.
const nudgeTimeout = 3 * time.Second

// CoordinatorStop keeps a coordinator session going while its flow has plan tasks left: when
// the session stops, it asks the server for a reminder and, when there is one, blocks the stop
// with the reminder as the reason, so Claude Code continues the session with it. Nudging is
// help, not a rule: other sessions, a server that is down and any error let the stop through.
func CoordinatorStop(event HookEvent) Decision {
	return coordinatorStop(event, "http://localhost:"+getPort(), os.Getenv("STRATUS_ROLE"), os.Getenv("STRATUS_FLOW_ID"), &http.Client{})
}

// coordinatorStop talks to the API at base; client must have no Timeout (the request has its own).
func coordinatorStop(event HookEvent, base, role, flowID string, client *http.Client) Decision {
	allow := Decision{Continue: true}
	if role != "coordinator" || flowID == "" || event.SessionID == "" || event.AgentID != "" {
		return allow
	}
	body, err := json.Marshal(map[string]string{"session_id": event.SessionID})
	if err != nil {
		return allow
	}
	var answer struct {
		Nudge  bool   `json:"nudge"`
		Reason string `json:"reason"`
	}
	if err := askDo(client, nudgeTimeout, http.MethodPost, base+"/api/flows/"+url.PathEscape(flowID)+"/nudge", body, &answer); err != nil {
		return allow
	}
	if !answer.Nudge || answer.Reason == "" {
		return allow
	}
	return Decision{Reason: answer.Reason}
}
