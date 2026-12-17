package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/agents"
)

// Skills an agent preloads only help when the agent has the tools they call; any of
// the listed tools will do.
var skillNeeds = map[string][]string{
	"governance-db": {"mcp__stratus", "mcp__stratus__retrieve"}, // the stratus MCP retrieve tool
	"run-tests":     {"Bash"},
	"vexor-cli":     {"Bash"},
}

func TestEmbeddedAgents_PreloadUsableSkills(t *testing.T) {
	files, err := filepath.Glob("agents/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no embedded agents found: %v", err)
	}
	for _, f := range files {
		agent, err := agents.ParseAgentFile(f)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, skill := range agent.Skills {
			if _, err := os.Stat(filepath.Join("skills", skill, "SKILL.md")); err != nil {
				t.Errorf("%s preloads skill %q, which is not embedded", agent.Name, skill)
			}
			if tools, ok := skillNeeds[skill]; ok && !slices.ContainsFunc(tools, func(tool string) bool { return slices.Contains(agent.Tools, tool) }) {
				t.Errorf("%s preloads %q but its tools lack any of %v: %v", agent.Name, skill, tools, agent.Tools)
			}
		}
	}
}

// Reviewers, the debugger and the strategic architect get the Stratus MCP tools that read,
// never the whole server, which could move phases or register workflows; the first three
// write nothing at all. delivery-system-architect keeps the server. Architects' Write/Edit are
// held to docs/ by the phase guard.
func TestEmbeddedAgents_ReadOnlyAgentsGetReadOnlyStratusTools(t *testing.T) {
	for _, name := range []string{"delivery-code-reviewer", "delivery-governance-checker", "delivery-debugger", "delivery-strategic-architect"} {
		agent, err := agents.ParseAgentFile(filepath.Join("agents", name+".md"))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, tool := range agent.Tools {
			writes := tool == "Edit" || tool == "Write"
			if tool == "mcp__stratus" || (writes && name != "delivery-strategic-architect") {
				t.Errorf("%s is read-only but has %s: %v", name, tool, agent.Tools)
			}
		}
		if !slices.Contains(agent.Tools, "mcp__stratus__retrieve") {
			t.Errorf("%s lacks mcp__stratus__retrieve: %v", name, agent.Tools)
		}
	}
}
