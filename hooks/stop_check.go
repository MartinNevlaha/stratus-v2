package hooks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// nudgeTimeout bounds the call that asks the server whether to remind the session; the call that
// reports a verify result has the same limit. The verify command itself has its own limit.
const nudgeTimeout = 3 * time.Second

// StopCheck keeps a session going while its flow has plan tasks left: when the session stops,
// it asks the server for a reminder and, when there is one, blocks the stop with the reminder
// as the reason, so Claude Code continues the session with it. The server decides who is
// reminded (Vedenie with an approved plan, the Koordinátor), so no role is checked here.
// Reminding is help, not a rule: a server that is down and any error let the stop through.
// When all plan tasks are done the server may name a verify command instead: the hook runs it
// in the session's directory and blocks the stop with the end of its output when it fails.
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
		Verify *struct {
			FlowID         string `json:"flow_id"`
			Command        string `json:"command"`
			TimeoutSeconds int    `json:"timeout_seconds"`
		} `json:"verify"`
	}
	if err := askDo(client, nudgeTimeout, http.MethodPost, base+"/api/flows/nudge", body, &answer); err != nil {
		return allow
	}
	if answer.Block && answer.Reason != "" {
		return Decision{Reason: answer.Reason}
	}
	if answer.Verify != nil && answer.Verify.Command != "" && answer.Verify.FlowID != "" {
		return verifyStop(event, base, client, answer.Verify.FlowID, answer.Verify.Command, answer.Verify.TimeoutSeconds)
	}
	return allow
}

// verifyStop runs the verify command, tells the server how it went and blocks the stop when it
// failed. A command that could not be started is no failed verification: the stop passes. The
// block does not depend on the server taking the report.
func verifyStop(event HookEvent, base string, client *http.Client, flowID, command string, timeoutSeconds int) Decision {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 300
	}
	res, started := runVerify(command, event.Cwd, time.Duration(timeoutSeconds)*time.Second)
	if !started || res.Interrupted { // no result: the command did not run, or the hook was told to end
		return Decision{Continue: true}
	}
	if report, err := json.Marshal(map[string]any{
		"session_id": event.SessionID, "ok": res.OK, "exit_code": res.ExitCode, "output_tail": res.Tail,
	}); err == nil {
		_ = askDo(client, nudgeTimeout, http.MethodPost, base+"/api/flows/"+url.PathEscape(flowID)+"/verify", report, &struct{}{})
	}
	if res.OK {
		return Decision{Continue: true}
	}
	how := fmt.Sprintf("kód %d", res.ExitCode)
	if res.TimedOut {
		how = fmt.Sprintf("po %d s vypršal čas", timeoutSeconds)
	}
	return Decision{Reason: fmt.Sprintf("Overenie zlyhalo („%s“, %s):\n%s\nOprav to a skús znova.",
		command, how, strings.TrimSpace(res.Tail))}
}
