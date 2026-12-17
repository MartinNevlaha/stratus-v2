package hooks

import (
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/MartinNevlaha/stratus-v2/flow"
)

// maxObservedCommand bounds the Bash command sent with a flow observation. It is large
// enough that a finish (gh pr create, git merge) after a long commit message or heredoc
// still reaches the server, which reads the outcome from the command it receives.
const maxObservedCommand = 16 << 10

// superpowersPrefix marks the Superpowers skills a flow follows.
const superpowersPrefix = "superpowers:"

// flowObservation maps a hook event to the /api/flows/observe payload: a Superpowers
// skill run through the Skill tool or a /superpowers:<name> prompt, a write to a
// Superpowers spec, plan or ledger, or a Bash command that writes one, touches the SDD
// workspace or ends a branch. ok is false for every other event.
func flowObservation(e HookEvent) (map[string]any, bool) {
	if e.SessionID == "" {
		return nil, false
	}
	observation := func(kind string) map[string]any {
		return map[string]any{"session_id": e.SessionID, "cwd": e.Cwd, "kind": kind}
	}

	if e.HookEventName == "UserPromptSubmit" {
		skill, args, ok := slashSkill(e.Prompt)
		if !ok {
			return nil, false
		}
		p := observation("skill")
		p["skill"], p["args"] = skill, args
		return p, true
	}
	if e.HookEventName != "PostToolUse" {
		return nil, false
	}

	switch e.ToolName {
	case "Skill":
		skill, _ := e.ToolInput["skill"].(string)
		if !isSuperpowersSkill(skill) {
			return nil, false
		}
		args, _ := e.ToolInput["args"].(string)
		p := observation("skill")
		p["skill"], p["args"] = skill, args
		return p, true
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		written := watcherExtractPaths(e) // Write, Edit and NotebookEdit
		if path, _ := e.ToolInput["file_path"].(string); e.ToolName == "MultiEdit" && path != "" {
			written = []string{path}
		}
		paths := flowPaths(e.Cwd, written)
		if len(paths) == 0 {
			return nil, false
		}
		p := observation("file")
		p["paths"] = paths
		return p, true
	case "Bash":
		command, _ := e.ToolInput["command"].(string)
		paths := flowPaths(e.Cwd, bashWrittenPaths(command))
		if len(paths) == 0 && !strings.Contains(command, ".superpowers/sdd") && flow.FinishOutcome(command) == "" {
			return nil, false
		}
		p := observation("bash")
		p["command"], p["paths"] = truncateUTF8(command, maxObservedCommand), paths
		return p, true
	}
	return nil, false
}

// slashSkill reads a prompt whose first word is /superpowers:<name>: the skill and the
// rest of that first line as its arguments.
func slashSkill(prompt string) (skill, args string, ok bool) {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "/") {
		return "", "", false
	}
	skill = line[1:]
	if i := strings.IndexAny(skill, " \t"); i >= 0 {
		skill, args = skill[:i], skill[i+1:]
	}
	if !isSuperpowersSkill(skill) {
		return "", "", false
	}
	return skill, strings.TrimSpace(args), true
}

func isSuperpowersSkill(name string) bool {
	return strings.HasPrefix(name, superpowersPrefix) && len(name) > len(superpowersPrefix)
}

// flowPaths keeps the Superpowers files among paths, made absolute (relative ones are
// taken from cwd). Never nil, so the payload carries [] rather than null.
func flowPaths(cwd string, paths []string) []string {
	out := []string{}
	for _, p := range paths {
		if kind, _ := flow.ClassifyPath(p); kind == flow.PathNone {
			continue
		}
		if !filepath.IsAbs(p) && cwd != "" {
			p = filepath.Join(cwd, p)
		}
		out = append(out, p)
	}
	return out
}

// truncateUTF8 cuts s to at most n bytes without splitting a character.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
