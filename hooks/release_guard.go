package hooks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/release"
)

const (
	releaseCheckTimeout  = 5 * time.Second
	releaseRecordTimeout = 2 * time.Second

	releaseGrantedText = "Stratus: povolené do konca flow."
	releaseTimeoutText = "Na povolenie v okne sa čakalo 10 minút. Opýtaj sa používateľa a príkaz zopakuj, keď súhlasí."
	decisionByUserText = "Schválenie a povolenia dáva len používateľ: v termináli, cez Remote Control alebo v okne Stratusu."
)

// ReleaseGuard holds rule 3: a push, a merge into the main branch, a pull request merge or a
// deploy command runs only with the user's permission. Before the command (PreToolUse) it
// asks the Stratus API about every release kind of the command: flow grants for all of them
// let it through, bypass mode holds it for the window, and otherwise Claude Code asks in the
// terminal. It fails closed: an unanswered check blocks the command. After the command
// (PostToolUse) it records each kind in the flow; that fails open. An HTTP client call to
// Stratus's own approval and decision endpoints is blocked in every mode: only the user
// approves. Any other command is allowed without a request.
func ReleaseGuard(event HookEvent) Decision {
	return releaseGuard(event, "http://localhost:"+getPort(), os.Getenv("STRATUS_TERMINAL_ID"), &http.Client{})
}

// releaseGuard talks to the API at base. client must have no Timeout: each request gets
// its own context, as the hold outlasts any fixed client timeout.
func releaseGuard(event HookEvent, base, terminalID string, client *http.Client) Decision {
	allow := Decision{Continue: true}
	if event.ToolName != "Bash" || (event.HookEventName != "PreToolUse" && event.HookEventName != "PostToolUse") {
		return allow
	}
	command, _ := event.ToolInput["command"].(string)
	if event.HookEventName == "PreToolUse" && release.CallsDecisionEndpoint(command) {
		return blockAudited(event, "release_guard", decisionByUserText, nil)
	}
	cwd := event.Cwd
	if cwd == "" {
		cwd = mustGetwd()
	}
	branchOf, deploy := BranchResolver(cwd), deployCommands(event)
	kinds := release.DetectAll(command, branchOf, deploy)
	if len(kinds) == 0 {
		return allow
	}
	if event.HookEventName == "PostToolUse" {
		for _, k := range kinds {
			recordRelease(event, base, client, k, command)
		}
		return allow
	}
	if roleWriteDenial(event) != "" {
		// Rule 2 denies this call (phase_guard runs beside this hook), so there is nothing
		// for the user to approve.
		return allow
	}
	kind, segment := release.Detect(command, branchOf, deploy) // kind is kinds[0]

	down := fmt.Sprintf("Stratus server neodpovedá, preto %s čaká. Spusti server (stratus serve) a príkaz zopakuj.", kind.Label())
	body, err := json.Marshal(map[string]any{
		"session_id": event.SessionID, "agent_id": event.AgentID, "terminal_id": terminalID,
		"command": command, "kinds": kinds, "permission_mode": event.PermissionMode,
		"release_segments": release.Segments(command, branchOf, deploy),
	})
	if err != nil {
		return blockAudited(event, "release_guard", down, nil)
	}
	var verdict struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
		WaitID   string `json:"wait_id"`
	}
	if err := askDo(client, releaseCheckTimeout, http.MethodPost, base+"/api/release/check", body, &verdict); err != nil {
		fmt.Fprintf(os.Stderr, "release_guard: check: %v\n", err)
		return blockAudited(event, "release_guard", downReason(down, err), nil)
	}
	switch {
	case verdict.Decision == "allow" && !wholeReleaseCommand(segment, command, deploy):
		// The grants cover the release commands, not the rest of the line: Claude Code's
		// own permission check decides the whole command.
		return allow
	case verdict.Decision == "allow":
		return Decision{Continue: true, PreToolUse: &PreToolUseOutput{PermissionDecision: "allow", PermissionDecisionReason: releaseGrantedText}}
	case verdict.Decision == "ask" && verdict.Reason != "":
		return Decision{Continue: true, PreToolUse: &PreToolUseOutput{PermissionDecision: "ask", PermissionDecisionReason: verdict.Reason}}
	case verdict.Decision != "hold" || verdict.WaitID == "":
		return blockAudited(event, "release_guard", down, nil)
	}

	// The hold: the same await route and per-request deadline as ask_question.
	var res struct {
		Decision string `json:"decision"`
		Released bool   `json:"released"`
		TimedOut bool   `json:"timed_out"`
	}
	if err := askDo(client, release.HoldTimeout+askAwaitSlack, http.MethodGet, base+"/api/waits/"+verdict.WaitID+"/await", nil, &res); err != nil {
		fmt.Fprintf(os.Stderr, "release_guard: await: %v\n", err)
		return blockAudited(event, "release_guard", downReason(down, err), nil)
	}
	switch {
	case res.Decision == "once":
		return Decision{Continue: true, PreToolUse: &PreToolUseOutput{PermissionDecision: "allow"}}
	case res.Decision == "flow":
		return Decision{Continue: true, PreToolUse: &PreToolUseOutput{PermissionDecision: "allow", PermissionDecisionReason: releaseGrantedText}}
	case res.Decision == "deny":
		return blockAudited(event, "release_guard", fmt.Sprintf("Používateľ %s v okne Stratusu nepovolil.", kind.Label()), nil)
	case res.TimedOut:
		return blockAudited(event, "release_guard", releaseTimeoutText, nil)
	case res.Released:
		return blockAudited(event, "release_guard", fmt.Sprintf("Relácia beží v režime bez povolení a okno Stratusu nie je otvorené, "+
			"preto %s čaká na povolenie v okne. Otvor okno a príkaz zopakuj.", kind.Label()), nil)
	}
	return blockAudited(event, "release_guard", down, nil)
}

// wholeReleaseCommand reports whether the release segment is the whole command and runs
// nothing else: git, gh or the deploy entry itself (release.Direct: no wrapper, no leading
// assignment, no git option that runs a command), no command substitution ($(…), `…`) and
// no process substitution (<(…), >(…)).
func wholeReleaseCommand(segment, command string, deploy []string) bool {
	if segment != strings.TrimSpace(command) || !release.Direct(segment, deploy) {
		return false
	}
	for _, runsMore := range []string{"$(", "`", "<(", ">("} {
		if strings.Contains(segment, runsMore) {
			return false
		}
	}
	return true
}

// recordRelease notes a release command that ran in the session's flow. Best effort.
func recordRelease(event HookEvent, base string, client *http.Client, kind release.Kind, command string) {
	body, err := json.Marshal(map[string]any{"session_id": event.SessionID, "command": command, "kind": string(kind)})
	if err != nil {
		return
	}
	var out struct{}
	if err := askDo(client, releaseRecordTimeout, http.MethodPost, base+"/api/release/record", body, &out); err != nil {
		fmt.Fprintf(os.Stderr, "release_guard: record: %v\n", err)
	}
}

// deployCommands reads release.deploy_commands from .stratus.json in the project root
// (CLAUDE_PROJECT_DIR, else the event's cwd); none when the file cannot be read.
func deployCommands(event HookEvent) []string {
	root := os.Getenv("CLAUDE_PROJECT_DIR")
	if root == "" {
		root = event.Cwd
	}
	data, err := os.ReadFile(filepath.Join(root, ".stratus.json"))
	if err != nil {
		return nil
	}
	var cfg struct {
		Release struct {
			DeployCommands []string `json:"deploy_commands"`
		} `json:"release"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return nil
	}
	return cfg.Release.DeployCommands
}

// BranchResolver returns the release.BranchOf of a command that runs in cwd: a ~ path is
// taken from the home directory and a relative one from cwd, and the branch is read from
// the nearest .git parent.
func BranchResolver(cwd string) release.BranchOf {
	return func(dir string) string {
		switch {
		case dir == "~" || strings.HasPrefix(dir, "~/"):
			home, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			dir = filepath.Join(home, dir[1:])
		case !filepath.IsAbs(dir):
			dir = filepath.Join(cwd, dir)
		}
		return gitBranchAt(dir)
	}
}

// gitBranchAt returns the branch checked out in the repository that holds dir (dir or the
// nearest parent with a .git), or "" when there is none.
func gitBranchAt(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return flow.GitBranch(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
