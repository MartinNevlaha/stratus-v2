package hooks

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/roles"
)

// SessionStart registers the session with Stratus and tells it how Stratus flows work and
// which running flow it takes part in, and gives it the role agents with their model and
// effort, so a new, resumed, cleared or compacted session knows where the work stands. A
// session other than the Koordinátor also learns who carries out an approved plan; the
// Koordinátor learns the flow it carries out instead of how to start and approve flows.
// Fail-open: an unreachable API adds no flow line, falls back to the default roles table
// and blocks nothing.
func SessionStart(event HookEvent) Decision {
	registerSession(event)
	var parts []string
	// Independent of the API: a disabled MCP server removes every mcp__stratus__* tool.
	if notice := mcpDisabledNotice(candidateProjectDirs(event)); notice != "" {
		parts = append(parts, notice)
	}
	var flowText string
	rolesText := rolesContext()
	if os.Getenv("STRATUS_ROLE") == coordinatorRole {
		flowText = coordinatorFlowContext()
	} else {
		flowText, rolesText = flowContext(event), rolesText+"\n"+roles.LeadNote
	}
	parts = append(parts, flowText, rolesText)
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
	if msgs, err := client.ClaimInbox(event.SessionID); err == nil && len(msgs) > 0 {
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
