package mcp

import (
	"net/http"
	"strings"
	"testing"
)

// runtimeServers builds the tool lists the way `stratus mcp-serve` does, for every
// runtime. Some tools (the comms tools, the Codex-only ones) exist only there; the
// bare RegisterTools list of newTestServer misses them.
func runtimeServers() map[string]*Server {
	servers := map[string]*Server{}
	for name, opts := range map[string]RuntimeOptions{"default": {}, "codex": {Runtime: "codex"}} {
		s := &Server{tools: make(map[string]Tool)}
		RegisterToolsForRuntime(s, "http://127.0.0.1:1", http.DefaultClient, opts)
		servers[name] = s
	}
	return servers
}

// removedToolPrefixes holds the name prefix of every removed feature's MCP tools.
// Each removal task appends its prefixes here.
var removedToolPrefixes = []string{
	"guardian_", // Guardian, removed in 9f4f9ce
	"team_",     // managed teams
	"swarm_",
	"bind_", // bind_agent_role and bind_workflow_session of the Codex adapter
	"shared_task_",
}

// removedInstructionWords holds words that the server instructions must no longer
// use. Matching is case-insensitive.
var removedInstructionWords = []string{
	"guardian",
	"OpenCode",
	"swarm",
	"shared_task",
	"e2e",
}

func TestToolsList_ExcludesRemovedTools(t *testing.T) {
	for runtime, s := range runtimeServers() {
		for name := range s.tools {
			for _, prefix := range removedToolPrefixes {
				if strings.HasPrefix(name, prefix) {
					t.Errorf("runtime %s: tool %q belongs to a removed feature (prefix %q)", runtime, name, prefix)
				}
			}
		}
	}
}

func TestInstructions_NameNoRemovedFeature(t *testing.T) {
	// A bare test server leaves s.instructions empty and falls back to the
	// package constant, as the initialize handler does.
	text := instructions
	for _, s := range runtimeServers() {
		text += "\n" + s.instructions
	}
	text = strings.ToLower(text)
	for _, word := range removedInstructionWords {
		if strings.Contains(text, strings.ToLower(word)) {
			t.Errorf("instructions still mention %q", word)
		}
	}
}
