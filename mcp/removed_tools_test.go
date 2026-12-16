package mcp

import (
	"strings"
	"testing"
)

// removedToolPrefixes holds the name prefix of every removed feature's MCP tools.
// Each removal task appends its prefixes here.
var removedToolPrefixes = []string{
	"guardian_", // Guardian, removed in 9f4f9ce
	"team_",     // managed teams
	"swarm_",
}

// removedInstructionWords holds words that the server instructions must no longer
// use. Matching is case-insensitive.
var removedInstructionWords = []string{
	"guardian",
	"OpenCode",
	"swarm",
}

func TestToolsList_ExcludesRemovedTools(t *testing.T) {
	for name := range newTestServer().tools {
		for _, prefix := range removedToolPrefixes {
			if strings.HasPrefix(name, prefix) {
				t.Errorf("tool %q belongs to a removed feature (prefix %q)", name, prefix)
			}
		}
	}
}

func TestInstructions_NameNoRemovedFeature(t *testing.T) {
	// A bare test server leaves s.instructions empty and falls back to the
	// package constant, as the initialize handler does.
	s := newTestServer()
	text := strings.ToLower(s.instructions + "\n" + instructions)
	for _, word := range removedInstructionWords {
		if strings.Contains(text, strings.ToLower(word)) {
			t.Errorf("instructions still mention %q", word)
		}
	}
}
