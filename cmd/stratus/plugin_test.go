package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Skills and agents stay project files with bare names, as before the plugin: plugin skills
// would lose /bug, /resume, /code-review and /security-review to Claude Code's own commands.
// The stratus plugin carries only the hooks.
func TestInitClaudeCode_WritesProjectAssetsAndHooksPlugin(t *testing.T) {
	root := t.TempDir()
	initClaudeCode(root, map[string]string{})

	review, err := os.ReadFile(filepath.Join(root, ".claude", "skills", "code-review", "SKILL.md"))
	if err != nil {
		t.Fatalf("project skill missing: %v", err)
	}
	if !strings.Contains(string(review), "agent: delivery-code-reviewer\n") {
		t.Errorf("forked skill should name the project agent by its bare name:\n%s", review)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "agents", "delivery-code-reviewer.md")); err != nil {
		t.Errorf("project agent missing: %v", err)
	}
	for _, rel := range []string{".claude/skills/stratus/.claude-plugin/plugin.json", ".claude/skills/stratus/hooks/hooks.json"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	for _, rel := range []string{".claude/skills/stratus/skills", ".claude/skills/stratus/agents"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			t.Errorf("%s exists; skills and agents are project files", rel)
		}
	}
}

// A project initialized by an earlier version keeps its layout: refresh updates the files it
// wrote in place and leaves a customized one alone.
func TestRefreshClaudeCode_UpdatesAnOlderInstallInPlace(t *testing.T) {
	root := t.TempDir()
	stored := map[string]string{}
	older := func(embedded, rel, content string) {
		stored[embedded] = sha256hex([]byte(content))
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	older("skills/code-review/SKILL.md", ".claude/skills/code-review/SKILL.md", "an older code-review skill\n")
	older("agents/delivery-debugger.md", ".claude/agents/delivery-debugger.md", "an older debugger\n")
	older("skills/find-bugs/SKILL.md", ".claude/skills/find-bugs/SKILL.md", "an older find-bugs skill\n")
	if err := os.WriteFile(filepath.Join(root, ".claude", "skills", "find-bugs", "SKILL.md"), []byte("my own bug hunt\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	skipped := refreshClaudeCode(root, stored, map[string]string{})

	review, _ := skillsFS.ReadFile("skills/code-review/SKILL.md")
	if got, _ := os.ReadFile(filepath.Join(root, ".claude", "skills", "code-review", "SKILL.md")); string(got) != string(review) {
		t.Errorf("an unchanged older skill was not updated in place")
	}
	debugger, _ := agentsFS.ReadFile("agents/delivery-debugger.md")
	if got, _ := os.ReadFile(filepath.Join(root, ".claude", "agents", "delivery-debugger.md")); string(got) != string(debugger) {
		t.Errorf("an unchanged older agent was not updated in place")
	}
	if got, _ := os.ReadFile(filepath.Join(root, ".claude", "skills", "find-bugs", "SKILL.md")); string(got) != "my own bug hunt\n" {
		t.Errorf("a customized skill was overwritten: %q", got)
	}
	if !slices.Contains(skipped, "skills/find-bugs/SKILL.md") {
		t.Errorf("skipped = %v, want the customized find-bugs skill reported", skipped)
	}
}

// A file whose new content is already on disk is no customization to report.
func TestWriteAssetsTo_FileAlreadyCurrentIsNotSkipped(t *testing.T) {
	root := t.TempDir()
	data, err := rulesFS.ReadFile("rules/error-handling.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "error-handling.md"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{"rules/error-handling.md": "hash-of-an-older-version"}

	res, err := writeAssetsTo(rulesFS, "rules", root, stored)
	if err != nil {
		t.Fatalf("writeAssetsTo: %v", err)
	}
	if slices.Contains(res.skipped, "rules/error-handling.md") {
		t.Fatalf("a file already holding the new content was reported as customized")
	}
	if res.hashes["rules/error-handling.md"] != sha256hex(data) {
		t.Fatalf("the current hash was not recorded")
	}
}

// A file Stratus never wrote, sitting where a new Stratus file goes (a mod someone installed
// themselves in .claude/skills/mdview, say), is left alone and reported.
func TestWriteAssetsTo_KeepsSomeoneElsesFile(t *testing.T) {
	root := t.TempDir()
	mine := filepath.Join(root, "mdview", "LICENSE")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("someone else's mdview\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := writeAssetsTo(modsFS, "mods", root, map[string]string{})
	if err != nil {
		t.Fatalf("writeAssetsTo: %v", err)
	}
	if got, _ := os.ReadFile(mine); string(got) != "someone else's mdview\n" {
		t.Fatalf("someone else's file was overwritten: %q", got)
	}
	if !slices.Contains(res.skipped, "mods/mdview/LICENSE") {
		t.Fatalf("skipped = %v, want mods/mdview/LICENSE", res.skipped)
	}
}
