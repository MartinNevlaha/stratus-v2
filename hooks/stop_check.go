package hooks

import (
	"encoding/json"
	"net/http"
	"time"
)

// nudgeTimeout bounds the call that asks the server whether to remind the session.
const nudgeTimeout = 3 * time.Second

// StopCheck keeps a session going while its flow has plan tasks left: when the session stops,
// it asks the server for a reminder and, when there is one, blocks the stop with the reminder
// as the reason, so Claude Code continues the session with it. The server decides who is
// reminded (Vedenie with an approved plan, the Koordinátor), so no role is checked here.
// Reminding is help, not a rule: a server that is down and any error let the stop through.
func StopCheck(event HookEvent) Decision {
	return stopCheck(event, "http://localhost:"+getPort(), &http.Client{})
}

// stopCheck talks to the API at base; client must have no Timeout (the request has its own).
func stopCheck(event HookEvent, base string, client *http.Client) Decision {
	allow := Decision{Continue: true}
	if event.SessionID == "" || event.AgentID != "" {
		return allow
	}
	body, err := json.Marshal(map[string]string{"session_id": event.SessionID})
	if err != nil {
		return allow
	}
	var answer struct {
		Block  bool   `json:"block"`
		Reason string `json:"reason"`
	}
	if err := askDo(client, nudgeTimeout, http.MethodPost, base+"/api/flows/nudge", body, &answer); err != nil {
		return allow
	}
	if !answer.Block || answer.Reason == "" {
		return allow
	}
	return Decision{Reason: answer.Reason}
}
