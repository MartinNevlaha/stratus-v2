package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

var roleAgentNames = []string{"Explore", "diagnostika", "implementacia", "kontrola", "navrh-a-plan"}

// frontmatterLine returns the value of a top-level frontmatter key of an embedded agent.
func frontmatterLine(t *testing.T, content, key string) (string, bool) {
	t.Helper()
	front, _, ok := strings.Cut(strings.TrimPrefix(content, "---\n"), "\n---\n")
	if !ok {
		t.Fatalf("no frontmatter in:\n%s", content)
	}
	for _, line := range strings.Split(front, "\n") {
		if v, found := strings.CutPrefix(line, key+":"); found {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// The embedded agents are the four role agents, Explore on Haiku and koordinator, the agent
// of a Koordinátor session: the delivery agents are gone.
func TestEmbeddedAgents_AreTheRoleAgents(t *testing.T) {
	entries, err := agentsFS.ReadDir("agents")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, strings.TrimSuffix(e.Name(), ".md"))
	}
	slices.Sort(got)
	want := append([]string{"koordinator"}, roleAgentNames...)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("embedded agents = %v, want %v", got, want)
	}

	for _, name := range roleAgentNames {
		data, err := agentsFS.ReadFile("agents/" + name + ".md")
		if err != nil {
			t.Fatal(err)
		}
		content := string(data)
		if v, _ := frontmatterLine(t, content, "name"); v != name {
			t.Errorf("%s: name = %q, want the file stem", name, v)
		}
		agent, err := agents.ParseAgentFile(filepath.Join("agents", name+".md"))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, shout := range []string{"MUSÍŠ", "NIKDY", "MUST", "NEVER"} {
			if strings.Contains(agent.Body, shout) {
				t.Errorf("%s: body shouts %q", name, shout)
			}
		}
		if lines := strings.Count(agent.Body, "\n") + 1; lines >= 40 {
			t.Errorf("%s: body has %d lines, want fewer than 40", name, lines)
		}
	}

	kontrola, err := agents.ParseAgentFile(filepath.Join("agents", "kontrola.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range kontrola.Tools {
		if tool == "Write" || tool == "Edit" {
			t.Errorf("kontrola writes nothing but has %s: %v", tool, kontrola.Tools)
		}
	}

	explore, _ := agentsFS.ReadFile("agents/Explore.md")
	if v, _ := frontmatterLine(t, string(explore), "model"); v != "haiku" {
		t.Errorf("Explore model = %q, want haiku", v)
	}
	diag, _ := agentsFS.ReadFile("agents/diagnostika.md")
	if v, _ := frontmatterLine(t, string(diag), "isolation"); v != "worktree" {
		t.Errorf("diagnostika isolation = %q, want worktree", v)
	}
}

// The skills that fork into an agent name a role agent.
func TestSkills_ForkIntoRoleAgents(t *testing.T) {
	want := map[string]string{
		"code-review":          "kontrola",
		"security-review":      "kontrola",
		"run-tests":            "kontrola",
		"find-bugs":            "diagnostika",
		"explain-architecture": "navrh-a-plan",
		"create-architecture":  "navrh-a-plan",
	}
	for skill, agent := range want {
		data, err := skillsFS.ReadFile("skills/" + skill + "/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := frontmatterLine(t, string(data), "agent"); v != agent {
			t.Errorf("%s: agent = %q, want %q", skill, v, agent)
		}
	}
}

// kontrola and diagnostika get the Stratus MCP tools that read, never the whole server, which
// could move phases or register workflows. kontrola also writes nothing at all.
func TestEmbeddedAgents_ReadOnlyAgentsGetReadOnlyStratusTools(t *testing.T) {
	for _, name := range []string{"kontrola", "diagnostika"} {
		agent, err := agents.ParseAgentFile(filepath.Join("agents", name+".md"))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, tool := range agent.Tools {
			if tool == "mcp__stratus" {
				t.Errorf("%s has the whole Stratus server: %v", name, agent.Tools)
			}
		}
		if !slices.Contains(agent.Tools, "mcp__stratus__retrieve") {
			t.Errorf("%s lacks mcp__stratus__retrieve: %v", name, agent.Tools)
		}
	}
}

// koordinator is the main-thread agent of a Koordinátor session (claude --agent koordinator).
// It sets no tools, model, effort or permission mode: the session gets them from its launch,
// and the role agents it dispatches carry their own.
func TestKoordinatorDefinition_Frontmatter(t *testing.T) {
	data, err := agentsFS.ReadFile("agents/koordinator.md")
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if v, _ := frontmatterLine(t, content, "name"); v != "koordinator" {
		t.Errorf("name = %q, want koordinator", v)
	}
	if v, _ := frontmatterLine(t, content, "description"); v == "" {
		t.Error("description is empty")
	}
	for _, key := range []string{"tools", "model", "effort", "permissionMode"} {
		if v, found := frontmatterLine(t, content, key); found {
			t.Errorf("%s = %q, want the key absent", key, v)
		}
	}
	agent, err := agents.ParseAgentFile(filepath.Join("agents", "koordinator.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, shout := range []string{"MUSÍŠ", "NIKDY", "MUST", "NEVER"} {
		if strings.Contains(agent.Body, shout) {
			t.Errorf("body shouts %q", shout)
		}
	}
	if lines := strings.Count(agent.Body, "\n") + 1; lines > 60 {
		t.Errorf("body has %d lines, want at most 60", lines)
	}
	for _, name := range []string{"subagent-driven-development", "implementacia", "kontrola", "navrh-a-plan", "diagnostika", "AskUserQuestion", "SendMessage"} {
		if !strings.Contains(agent.Body, name) {
			t.Errorf("body does not mention %s", name)
		}
	}
}
