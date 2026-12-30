package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// shippedRules returns every embedded rule file by name.
func shippedRules(t *testing.T) map[string]string {
	t.Helper()
	rules := map[string]string{}
	err := fs.WalkDir(rulesFS, "rules", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := rulesFS.ReadFile(p)
		if err != nil {
			return err
		}
		rules[p] = string(data)
		return nil
	})
	if err != nil || len(rules) == 0 {
		t.Fatalf("no embedded rules found: %v", err)
	}
	return rules
}

// A rule with a paths: frontmatter loads only when the session touches matching files.
func hasPaths(rule string) bool {
	return strings.HasPrefix(rule, "---\npaths:\n")
}

// Rules without paths: ride along in every session, so they stay short.
func TestRules_AlwaysLoadedBudget(t *testing.T) {
	const limit = 2000
	total := 0
	for name, rule := range shippedRules(t) {
		if !hasPaths(rule) {
			total += len(rule)
			t.Logf("always loaded: %s (%d B)", name, len(rule))
		}
	}
	if total > limit {
		t.Errorf("always-loaded rules take %d B, limit %d B", total, limit)
	}
}

func TestRules_LanguageRulesAreScoped(t *testing.T) {
	rules := shippedRules(t)
	for _, name := range []string{"rules/go.md", "rules/python.md", "rules/typescript.md"} {
		rule, ok := rules[name]
		if !ok {
			t.Errorf("%s is not embedded", name)
			continue
		}
		if !hasPaths(rule) {
			t.Errorf("%s does not start with a paths: frontmatter", name)
		}
	}
}

var shoutingRe = regexp.MustCompile(`\b(MUST|NEVER|ALWAYS)\b`)

func TestRules_AreCalm(t *testing.T) {
	for name, rule := range shippedRules(t) {
		if m := shoutingRe.FindString(rule); m != "" {
			t.Errorf("%s shouts %q", name, m)
		}
	}
}

// What a review reports is set by the kontrola agent alone.
func TestRules_LeaveTheReviewToKontrola(t *testing.T) {
	for name, rule := range shippedRules(t) {
		for _, banned := range []string{"kontrola", "[must_fix]", "Verdict:"} {
			if strings.Contains(strings.ToLower(rule), strings.ToLower(banned)) {
				t.Errorf("%s mentions %q", name, banned)
			}
		}
	}
}

func TestRules_RemovedFilesAreNotShipped(t *testing.T) {
	shipped := shippedAssets()
	for _, key := range []string{"rules/error-handling.md", "rules/review-verdict-format.md", "rules/tdd-requirements.md"} {
		if shipped[key] {
			t.Errorf("shippedAssets() still lists %s", key)
		}
	}
}

// Skills only the user starts: the model does not load them on its own.
func TestSkills_UserOnlySkillsDisableModelInvocation(t *testing.T) {
	for _, skill := range []string{"sync-stratus", "react-native-best-practices"} {
		data, err := skillsFS.ReadFile("skills/" + skill + "/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := frontmatterLine(t, string(data), "disable-model-invocation"); v != "true" {
			t.Errorf("%s: disable-model-invocation = %q, want true", skill, v)
		}
		if _, has := frontmatterLine(t, string(data), "paths"); has && skill == "react-native-best-practices" {
			t.Errorf("%s still has paths:", skill)
		}
	}
}

// No embedded skill or agent names the delivery agents, the removed /spec and /bug commands
// or the removed review rule.
func TestAssets_NoStaleNames(t *testing.T) {
	for _, tree := range []struct {
		fsys fs.FS
		root string
	}{{skillsFS, "skills"}, {agentsFS, "agents"}} {
		err := fs.WalkDir(tree.fsys, tree.root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
				return err
			}
			data, err := fs.ReadFile(tree.fsys, p)
			if err != nil {
				return err
			}
			for _, banned := range []string{"delivery-", "/spec", "/bug", "review-verdict-format"} {
				if strings.Contains(string(data), banned) {
					t.Errorf("%s mentions %q", p, banned)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// askRules returns permissions.ask of the settings, or nil.
func askRules(settings map[string]any) []any {
	perms, _ := settings["permissions"].(map[string]any)
	ask, _ := perms["ask"].([]any)
	return ask
}

func TestInit_AskGitPush_AddsTheRuleOnce(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `{
  "env": {"FOO": "bar"},
  "model": "opus",
  "permissions": {"allow": ["Bash(go test *)"], "ask": ["Bash(rm *)"], "defaultMode": "plan"}
}
`
	path := filepath.Join(root, ".claude", "settings.json")
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	initClaudeCode(root, map[string]string{})
	for i := 0; i < 2; i++ {
		if err := initAskGitPush(root); err != nil {
			t.Fatalf("initAskGitPush #%d: %v", i+1, err)
		}
	}

	settings := readSettings(t, root)
	if got, want := askRules(settings), []any{"Bash(rm *)", "Bash(git push *)"}; !slices.Equal(got, want) {
		t.Errorf("permissions.ask = %v, want %v", got, want)
	}
	perms := settings["permissions"].(map[string]any)
	if allow, _ := perms["allow"].([]any); !slices.Equal(allow, []any{"Bash(go test *)"}) || perms["defaultMode"] != "plan" {
		t.Errorf("permissions = %v, want allow and defaultMode kept", perms)
	}
	if settings["model"] != "opus" || settings["env"].(map[string]any)["FOO"] != "bar" || settings["statusLine"] == nil {
		t.Errorf("settings = %v, want the other keys kept", settings)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(go test *)\"") {
		t.Errorf("settings.json is not indented with two spaces:\n%s", data)
	}
}

func TestInitAskGitPush_CreatesTheFile(t *testing.T) {
	root := t.TempDir()
	if err := initAskGitPush(root); err != nil {
		t.Fatal(err)
	}
	if got, want := askRules(readSettings(t, root)), []any{"Bash(git push *)"}; !slices.Equal(got, want) {
		t.Errorf("permissions.ask = %v, want %v", got, want)
	}
}

func TestInitAskGitPush_BadJSONLeavesTheFileUntouched(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".claude", "settings.json")
	const broken = "{\"permissions\": {"
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	err := initAskGitPush(root)
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("initAskGitPush = %v, want an error naming %s", err, path)
	}
	if data, _ := os.ReadFile(path); string(data) != broken {
		t.Errorf("settings.json = %q, want it untouched", data)
	}
}

func TestInitAskGitPush_RefusesAnAskThatIsNotAList(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".claude", "settings.json")
	const odd = `{"permissions":{"ask":"Bash(rm *)"}}`
	if err := os.WriteFile(path, []byte(odd), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := initAskGitPush(root); err == nil {
		t.Error("initAskGitPush accepted permissions.ask that is not a list")
	}
	if data, _ := os.ReadFile(path); string(data) != odd {
		t.Errorf("settings.json = %q, want it untouched", data)
	}
}

func TestInit_WithoutTheFlagWritesNoAskRule(t *testing.T) {
	root := t.TempDir()
	initClaudeCode(root, map[string]string{})
	if ask := askRules(readSettings(t, root)); len(ask) != 0 {
		t.Errorf("permissions.ask = %v, want none without --ask-git-push", ask)
	}
}

// initProject is what `stratus init` runs before its best-effort tail: the first run initialises
// the project, the second takes the already-initialised path; either one adds the rule once.
func TestInitProject_AskGitPushTwiceLeavesOneRule(t *testing.T) {
	root := t.TempDir()
	if !initProject(root, false, true) {
		t.Fatal("the first run reported an initialised project")
	}
	if got, want := askRules(readSettings(t, root)), []any{askGitPushRule}; !slices.Equal(got, want) {
		t.Fatalf("after the first run permissions.ask = %v, want %v", got, want)
	}
	if initProject(root, false, true) {
		t.Fatal("the second run initialised the project again")
	}
	if got, want := askRules(readSettings(t, root)), []any{askGitPushRule}; !slices.Equal(got, want) {
		t.Errorf("after the second run permissions.ask = %v, want %v", got, want)
	}
}

// The already-initialised path adds the rule by itself.
func TestInitProject_AskGitPushOnAnInitialisedProject(t *testing.T) {
	root := t.TempDir()
	if !initProject(root, false, false) {
		t.Fatal("the first run reported an initialised project")
	}
	if ask := askRules(readSettings(t, root)); len(ask) != 0 {
		t.Fatalf("permissions.ask = %v after init without the flag", ask)
	}
	if initProject(root, false, true) {
		t.Fatal("the second run initialised the project again")
	}
	if got := askRules(readSettings(t, root)); !slices.Equal(got, []any{askGitPushRule}) {
		t.Errorf("permissions.ask = %v, want the rule added on the already-initialised path", got)
	}
}

func TestInitSummary_ListsWhatShips(t *testing.T) {
	summary := initSummary()

	dirs, err := fs.ReadDir(skillsFS, "skills")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no embedded skills: %v", err)
	}
	for _, d := range dirs {
		if !strings.Contains(summary, "/"+d.Name()) {
			t.Errorf("summary does not name embedded skill /%s", d.Name())
		}
	}
	for _, want := range []string{
		"koordinator", "navrh-a-plan", "karpathy-principles",
		"phase_guard", "post_tool", "session_start", "stop", "wait_message",
		"ADRs and architecture docs are indexed for retrieve",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary is missing %q", want)
		}
	}
	for _, banned := range []string{
		"frontend-design", "system-reminder", "skill-creator", "delivery-",
		"CLAUDE.md, rules, skills", "review-verdict-format", "voice_prompt", "watcher", "inbox",
	} {
		if strings.Contains(summary, banned) {
			t.Errorf("summary names %q, which is not embedded", banned)
		}
	}
	if initSummary() != summary {
		t.Error("summary is not deterministic")
	}
}

func TestRepoClaudeMD_Budget(t *testing.T) {
	data, err := os.ReadFile("../../CLAUDE.md")
	if err != nil {
		t.Fatalf("read CLAUDE.md: %v", err)
	}
	if len(data) > 8000 {
		t.Errorf("CLAUDE.md is %d bytes, budget is 8000", len(data))
	}
	text := string(data)
	for _, heading := range []string{"## Architecture", "## Package Map"} {
		if strings.Contains(text, heading+"\n") {
			t.Errorf("CLAUDE.md has the heading %q; the architecture belongs in docs/architecture.md", heading)
		}
	}
	if !strings.Contains(text, "docs/architecture.md") {
		t.Error("CLAUDE.md does not link docs/architecture.md")
	}
}

func TestRepoRules_APIRulesAreScoped(t *testing.T) {
	for _, name := range []string{"config-validation.md", "api-parameter-passthrough.md"} {
		data, err := os.ReadFile(filepath.Join("../../.claude/rules", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !strings.HasPrefix(string(data), "---\npaths:\n") {
			t.Errorf("%s has no paths: frontmatter", name)
		}
	}
}
