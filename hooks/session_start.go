package hooks

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SessionStart registers the session with Stratus and gives it its state: the notice that
// the Stratus MCP server is disabled, the running flow it takes part in (the Koordinátor the
// flow it carries out) and its comms identity. The static guidance (how flows work, the role
// agents and their model and effort) comes with the MCP server instructions; only when the
// MCP server is disabled does the hook carry the role instruction, once per fresh context
// (not on resume or fork, where the session already has it). Fail-open: an unreachable API
// adds no flow line and blocks nothing. The session is reported first (it is the one hook of
// the event, so no second process races it), and only then is the flow read: a session that
// takes over a flow after /clear is already the flow's lead when its line is read.
func SessionStart(event HookEvent) Decision {
	AgentActivity(event)
	registerSession(event)
	var parts []string
	// Independent of the API: a disabled MCP server removes every mcp__stratus__* tool.
	notice := mcpDisabledNotice(candidateProjectDirs(event))
	if notice != "" {
		parts = append(parts, notice)
		if event.Source != "resume" && event.Source != "fork" {
			parts = append(parts, rolesContext())
		}
	}
	if os.Getenv("STRATUS_ROLE") == coordinatorRole {
		parts = append(parts, coordinatorFlowContext())
	} else if flowText := flowContext(event); flowText != "" {
		parts = append(parts, flowText)
	}
	if comms := commsContext(event); comms != "" {
		parts = append(parts, comms)
	}
	return Decision{Continue: true, Context: strings.Join(parts, "\n\n")}
}

// commsContext registers the session as a comms peer and returns its identity, the other
// active sessions and any message already waiting. "" when the API is unreachable.
func commsContext(event HookEvent) string {
	if event.SessionID == "" {
		return ""
	}
	project := ""
	if event.Cwd != "" {
		project = filepath.Base(event.Cwd)
	}
	client := defaultCommsClient()
	self, err := client.RegisterPeer(event.SessionID, "claude-code", project, event.Cwd)
	if err != nil || self.Handle == "" {
		return ""
	}
	peers, _ := client.ActivePeers(event.SessionID)
	parts := []string{CommsIntro(self, peers, event.SessionID)}
	// SessionStart also fires after /compact, which no Stop follows: the claim must not end
	// the waking wait, or nothing would wait any more.
	if msgs, err := client.claimRegistered(event.SessionID); err == nil && len(msgs) > 0 {
		parts = append(parts, FormatInbox(msgs))
	}
	return strings.Join(parts, "\n\n")
}

// mcpDisabledNotice returns a notice when the project's Claude Code settings list the
// stratus MCP server in disabledMcpjsonServers (typically after declining the one-time
// approval prompt). Without the server every mcp__stratus__* tool is missing for the main
// agent and for subagents, so flow_start and flow_steps fail and the session needs to be
// told why.
func mcpDisabledNotice(dirs []string) string {
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		for _, name := range []string{"settings.local.json", "settings.json"} {
			data, err := os.ReadFile(filepath.Join(dir, ".claude", name))
			if err != nil {
				continue
			}
			var cfg struct {
				Disabled []string `json:"disabledMcpjsonServers"`
			}
			if json.Unmarshal(data, &cfg) != nil {
				continue
			}
			for _, s := range cfg.Disabled {
				if s == "stratus" {
					return "The Stratus MCP server is disabled for this project (\"stratus\" is in disabledMcpjsonServers in " +
						filepath.Join(dir, ".claude", name) + "). The mcp__stratus__* tools (flow_start, flow_steps, " +
						"...) are unavailable to you and to every subagent, so a flow cannot be started or changed from here. " +
						"Ask the user to enable it with /mcp (or remove \"stratus\" from disabledMcpjsonServers) and restart the session."
				}
			}
		}
	}
	return ""
}

// registerSession records the session in Stratus; the API keeps the first record of a
// session, so a resume or compaction re-registering it changes nothing. Best-effort.
func registerSession(event HookEvent) {
	if event.SessionID == "" {
		return
	}
	project := ""
	if event.Cwd != "" {
		project = filepath.Base(event.Cwd)
	}
	body, _ := json.Marshal(map[string]string{"content_session_id": event.SessionID, "project": project})
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Post("http://localhost:"+getPort()+"/api/sessions", "application/json", bytes.NewReader(body))
	if err == nil {
		resp.Body.Close()
	}
}
