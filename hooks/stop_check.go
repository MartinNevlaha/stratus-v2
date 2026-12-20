package hooks

import (
	"encoding/json"
	"fmt"
	"github.com/MartinNevlaha/stratus-v2/config"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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
// When all plan tasks are done the server may say that a verify is due: the hook then runs the
// command of the project's own .stratus.json (none configured there: nothing runs) in the
// session's directory and blocks the stop with the end of its output when it fails.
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
			FlowID string `json:"flow_id"`
		} `json:"verify"`
	}
	if err := askDo(client, nudgeTimeout, http.MethodPost, base+"/api/flows/nudge", body, &answer); err != nil {
		return allow
	}
	if answer.Block && answer.Reason != "" {
		return Decision{Reason: answer.Reason}
	}
	if answer.Verify != nil && answer.Verify.FlowID != "" {
		// The server only says that a verify is due. The command is the one in the project's own
		// .stratus.json: a reply from the port is never something this hook executes.
		if local := localVerifyConfig(); local.Command != "" {
			return verifyStop(event, base, client, answer.Verify.FlowID, local.Command, local.EffectiveTimeout())
		}
	}
	return allow
}

// verifyStop runs the verify command, tells the server how it went and blocks the stop when it
// failed. A command that could not be started is no failed verification: the stop passes. The
// block does not depend on the server taking the report.
func verifyStop(event HookEvent, base string, client *http.Client, flowID, command string, timeoutSeconds int) Decision {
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
	return Decision{Reason: fmt.Sprintf("Overenie zlyhalo („%s“, %s):\n%s\nOprav to a skús znova. Ak ťa používateľ požiadal prestať, skonči bez ďalšej práce.",
		command, how, strings.TrimSpace(res.Tail))}
}

// localVerifyConfig reads the verify setting of the project's own .stratus.json: the file of
// STRATUS_PROJECT_ROOT when it is set (a Koordinátor's worktree may hold a stale copy), else the
// first one found walking up from the working directory, as getPort does, skipping a flow
// worktree (<root>/.stratus/worktrees/<id>). It is empty when there is none or it cannot be read.
func localVerifyConfig() config.VerifyConfig {
	if root := os.Getenv("STRATUS_PROJECT_ROOT"); root != "" {
		return readVerifyConfig(filepath.Join(root, ".stratus.json"))
	}
	dir := mustGetwd()
	for {
		if !isFlowWorktree(dir) {
			if _, err := os.Stat(filepath.Join(dir, ".stratus.json")); err == nil {
				return readVerifyConfig(filepath.Join(dir, ".stratus.json"))
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return config.VerifyConfig{}
		}
		dir = parent
	}
}

// isFlowWorktree is true for <root>/.stratus/worktrees/<id>.
func isFlowWorktree(dir string) bool {
	worktrees := filepath.Dir(dir)
	return filepath.Base(worktrees) == "worktrees" && filepath.Base(filepath.Dir(worktrees)) == ".stratus"
}

func readVerifyConfig(path string) config.VerifyConfig {
	data, err := os.ReadFile(path)
	if err != nil {
		return config.VerifyConfig{}
	}
	var cfg struct {
		Verify config.VerifyConfig `json:"verify"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return config.VerifyConfig{}
	}
	// The server checks the bounds when it saves; a hand-edited file gets the same ceiling.
	if cfg.Verify.TimeoutSeconds < 0 {
		cfg.Verify.TimeoutSeconds = 0
	}
	if cfg.Verify.TimeoutSeconds > config.MaxVerifyTimeout {
		cfg.Verify.TimeoutSeconds = config.MaxVerifyTimeout
	}
	return cfg.Verify
}
