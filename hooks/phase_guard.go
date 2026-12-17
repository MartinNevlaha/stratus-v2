package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/roles"
)

// PhaseGuard holds the role agents to rule 2: navrh-a-plan writes only Markdown under docs/,
// kontrola writes nothing, diagnostika writes only inside its own git worktree. Every other
// agent, and every other tool call, is allowed.
func PhaseGuard(event HookEvent) Decision {
	if event.ToolName == "" || !isWriteTool(event.ToolName) {
		return Decision{Continue: true}
	}
	if reason := roleWriteDenial(event); reason != "" {
		return blockAudited(event, "phase_guard", reason, nil)
	}
	return Decision{Continue: true}
}

const (
	kontrolaDenial = "Kontrola nič nezapisuje. Nález opíš v správe; opraví ho Implementácia."

	diagnostikaDenial = "Diagnostika zapisuje len vo svojej kópii projektu (isolation: worktree). " +
		"Výpis alebo test pridaj tam a test odovzdaj v správe ako text."
)

// roleWriteDenial returns why the event's agent may not make this tool call, or "" when it may.
func roleWriteDenial(event HookEvent) string {
	role, ok := roles.RoleForAgent(event.AgentType)
	if !ok {
		return ""
	}
	switch role {
	case roles.Plan:
		return architectWriteDenial(event)
	case roles.Review:
		if event.ToolName != "Bash" || isWriteBashCommand(stripTempDirWrites(bashCommand(event), architectProjectRoot(event))) {
			return kontrolaDenial
		}
	case roles.Diagnose:
		if !diagnostikaMayWrite(event) {
			return diagnostikaDenial
		}
	}
	return ""
}

func bashCommand(event HookEvent) string {
	command, _ := event.ToolInput["command"].(string)
	return command
}

// toolTargetPath is the file a Write, Edit or NotebookEdit call aims at.
func toolTargetPath(event HookEvent) string {
	path, _ := event.ToolInput["file_path"].(string)
	if path == "" {
		path, _ = event.ToolInput["notebook_path"].(string)
	}
	return path
}

// diagnostikaMayWrite reports whether the tool call stays inside the agent's own worktree: a
// file for Write and Edit, the working directory and every redirect and mkdir target for Bash.
func diagnostikaMayWrite(event HookEvent) bool {
	root := architectProjectRoot(event)
	inWorktree := func(path string) bool { return inOwnWorktree(path, root) }
	if event.ToolName != "Bash" {
		path := toolTargetPath(event)
		if path != "" && !filepath.IsAbs(path) {
			path = filepath.Join(event.Cwd, path)
		}
		return inWorktree(path)
	}
	command := stripTempDirWrites(bashCommand(event), root)
	if !isWriteBashCommand(command) {
		return true
	}
	return event.Cwd != "" && inWorktree(filepath.Join(event.Cwd, "x")) &&
		isConfinedBashWrite(command, event.Cwd, inWorktree, inWorktree)
}

// stripTempDirWrites drops redirects and mkdir into the system temp directory: output there
// (a test log) is not a write to the project, which is all rule 2 protects. Only kontrola and
// diagnostika use it; navrh-a-plan stays docs-only. Targets that climb out with `..`, a mkdir
// with further arguments, and anything inside the project root (a project under /tmp) stay
// visible and are judged as ordinary writes.
func stripTempDirWrites(command, root string) string {
	tmp := filepath.Clean(os.TempDir())
	quoted := regexp.QuoteMeta(tmp)
	inProject := func(path string) bool {
		if root == "" {
			return false
		}
		rel, err := filepath.Rel(root, filepath.Clean(path))
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	keep := func(path string) bool { return strings.Contains(path, "..") || inProject(path) }

	redirect := regexp.MustCompile(`\d?&?>>?\s*(` + quoted + `/[^\s"';|&()<>]+)`)
	command = redirect.ReplaceAllStringFunc(command, func(m string) string {
		if keep(redirect.FindStringSubmatch(m)[1]) {
			return m
		}
		return " "
	})
	mkdir := regexp.MustCompile(`\bmkdir(?:\s+-\S+)*\s+(` + quoted + `/[^\s"';|&()<>]+)(\s*(?:$|[;&|]))`)
	return mkdir.ReplaceAllStringFunc(command, func(m string) string {
		sub := mkdir.FindStringSubmatch(m)
		if keep(sub[1]) {
			return m
		}
		return sub[2]
	})
}

// inOwnWorktree reports whether path lies in a linked git worktree of the project's repository
// that is not the project's own checkout.
func inOwnWorktree(path, root string) bool {
	if path == "" || root == "" {
		return false
	}
	path = filepath.Clean(path)
	top := sameRepoWorktree(path, root)
	rootTop, _ := gitWorktreeOf(root)
	return top != "" && canonicalPath(top) != canonicalPath(rootTop)
}

// docsOnlyAgent is held to design docs and ADRs, never source.
const docsOnlyAgent = "navrh-a-plan"

// architectWriteDenial returns why navrh-a-plan may not write, or "" when it may: Write
// and Edit to a Markdown file under the docs/ directory of the project or of another
// git worktree of the same repository. Bash may read but not write.
func architectWriteDenial(event HookEvent) string {
	if event.AgentType != docsOnlyAgent {
		return ""
	}
	if event.ToolName == "Bash" {
		command := bashCommand(event)
		if command != "" && !isWriteBashCommand(command) {
			return ""
		}
		if command != "" && isDocsOnlyBashWrite(command, architectProjectRoot(event)) {
			return ""
		}
		return fmt.Sprintf("%s may not write through Bash except Markdown files under docs/ "+
			"(cat > docs/plans/x.md <<'EOF'); write design docs and ADRs with Write or Edit "+
			"under docs/ (for example docs/plans/ or docs/decisions/).", event.AgentType)
	}
	path := toolTargetPath(event)
	if isProjectDoc(path, architectProjectRoot(event)) {
		return ""
	}
	return fmt.Sprintf("%s writes only Markdown design docs and ADRs under a docs/ directory "+
		"(for example docs/plans/ or docs/decisions/); %q is not one. Hand source changes to an engineering agent.",
		event.AgentType, path)
}

func architectProjectRoot(event HookEvent) string {
	if root := os.Getenv("CLAUDE_PROJECT_DIR"); root != "" {
		return root
	}
	return event.Cwd
}

// docsRedirectRe captures the target of a redirect; docsMkdirRe the directories of mkdir.
var (
	docsRedirectRe = regexp.MustCompile(`\d?>>?\s*["']?([^\s"'|;&<>()]+)["']?`)
	docsMkdirRe    = regexp.MustCompile(`\bmkdir(?:\s+-\S+)*\s+(?:"[^"]+"|'[^']+'|[^\s;&|]+)(?:\s+(?:"[^"]+"|'[^']+'|[^\s;&|]+))*`)
)

// isDocsOnlyBashWrite reports whether every write in a Bash command lands on a Markdown file
// (redirect) or directory (mkdir) under docs/ -- the same files Write and Edit allow
// navrh-a-plan. Any other write command or target means the command is not docs-only.
func isDocsOnlyBashWrite(command, root string) bool {
	return isConfinedBashWrite(command, root,
		func(path string) bool { return isProjectDoc(path, root) },
		func(dir string) bool { return isProjectDoc(filepath.Join(dir, "x.md"), root) })
}

// isConfinedBashWrite reports whether every write in a Bash command is a redirect that fileOK
// accepts or a mkdir whose directory dirOK accepts. Relative targets are resolved against cwd.
// Any other write command means the command is not confined.
func isConfinedBashWrite(command, cwd string, fileOK, dirOK func(path string) bool) bool {
	abs := func(path string) string {
		if cwd != "" && !filepath.IsAbs(path) {
			return filepath.Join(cwd, path)
		}
		return path
	}
	rest := stripScratchpadWrites(stripHeredocBodies(command))
	rest = fdDupRe.ReplaceAllString(rest, " ")
	rest = devNullRe.ReplaceAllString(rest, " ")
	for _, m := range docsRedirectRe.FindAllStringSubmatch(rest, -1) {
		if !fileOK(abs(m[1])) {
			return false
		}
	}
	rest = docsRedirectRe.ReplaceAllString(rest, " ")
	var mkdirOK = true
	rest = docsMkdirRe.ReplaceAllStringFunc(rest, func(m string) string {
		for _, arg := range strings.Fields(m)[1:] {
			arg = strings.Trim(arg, `"'`)
			if strings.HasPrefix(arg, "-") {
				continue
			}
			if !dirOK(abs(arg)) {
				mkdirOK = false
			}
		}
		return " "
	})
	return mkdirOK && !isWriteBashCommand(rest)
}

func isProjectDoc(path, root string) bool {
	if path == "" || root == "" || !strings.EqualFold(filepath.Ext(path), ".md") {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		// Outside the project directory: allowed only in another worktree of the same
		// repository (a workflow branch checked out next to the project).
		top := sameRepoWorktree(path, root)
		if top == "" {
			return false
		}
		if rel, err = filepath.Rel(top, path); err != nil {
			return false
		}
	}
	// docs/ at the top of the project, never one nested elsewhere
	// (.claude/rules/docs/ would be read as instructions, node_modules/*/docs/ is not ours).
	dirs := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
	return len(dirs) > 0 && strings.EqualFold(dirs[0], "docs")
}

// sameRepoWorktree returns the top of the git worktree holding path when that worktree
// belongs to the same repository as root, or "" when it does not (or is not a worktree).
func sameRepoWorktree(path, root string) string {
	top, common := gitWorktreeOf(filepath.Dir(path))
	if top == "" {
		return ""
	}
	if _, rootCommon := gitWorktreeOf(root); rootCommon != common {
		return ""
	}
	return top
}

// gitWorktreeOf walks up from dir to the nearest .git and returns that worktree's top and
// the repository's common git directory. A linked worktree's .git is a file pointing at
// <common>/worktrees/<name>, whose commondir file leads back to <common>. A submodule's
// .git points at a gitdir without commondir, so it never matches its superproject.
func gitWorktreeOf(dir string) (top, common string) {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		dotGit := filepath.Join(d, ".git")
		if info, err := os.Stat(dotGit); err == nil {
			if info.IsDir() {
				return d, canonicalPath(dotGit)
			}
			data, err := os.ReadFile(dotGit)
			if err != nil {
				return "", ""
			}
			gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
			if !ok {
				return "", ""
			}
			gitdir = resolveFrom(d, strings.TrimSpace(gitdir))
			common = gitdir
			if c, err := os.ReadFile(filepath.Join(gitdir, "commondir")); err == nil {
				common = resolveFrom(gitdir, strings.TrimSpace(string(c)))
			}
			return d, canonicalPath(common)
		}
		if filepath.Dir(d) == d {
			return "", ""
		}
	}
}

func resolveFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

func canonicalPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return filepath.Clean(p)
}

// blockAudited returns a denial and records it, so a coordinator can find out later which
// tool call was refused and why -- the Reason string alone only ever reaches the agent.
func blockAudited(event HookEvent, hookName, reason string, refs map[string]any) Decision {
	auditDenial(event, hookName, reason, refs)
	return Decision{Continue: false, Reason: reason}
}

// fdDupRe matches descriptor duplication (`2>&1`, `1>&2`, `>&2`). It redirects one
// stream into another -- nothing reaches disk -- so it must not read as a redirect.
var fdDupRe = regexp.MustCompile(`\d?>&\d`)

// devNullRe matches a redirect into /dev/null (`2>/dev/null`, `>/dev/null`, `&> /dev/null`,
// `>> /dev/null`). The stream is discarded, so nothing reaches disk. Without this, the write
// pattern " 2>" below matched `grep ... 2>/dev/null` and -- because write patterns are tested
// before the read-only ones -- denied a reviewer a plain grep. Measured live 2026-09-01.
//
// The trailing group keeps the boundary: `>> /dev/null/notes.md` writes a real file and must
// still read as a write, so /dev/null only counts when nothing path-like follows it.
var devNullRe = regexp.MustCompile(`\d?&?>>?\s*/dev/null(\s|;|\||&|$)`)

// redirectWritePatterns are shell syntax fragments that always write, matched literally.
var redirectWritePatterns = []string{
	" > ", " >> ", ">|",
	" 1>", " 2>", " &>",
	"sed -i", "awk -i",
}

// writeCommandRe matches file-modifying commands on word boundaries. The git alternative
// skips leading global flags and their values, so it matches `git -C /repo commit` but not
// `git worktree add` -- a scratch tree is not a repository write, and a reviewer needs one
// to compare against a baseline.
var writeCommandRe = regexp.MustCompile(
	`\b(?:tee|install|rmdir|rm|mkdir|mv|cp|touch|chmod|chown|truncate)\b` +
		// dd only writes with if=/of=; bare `dd` is also a date-format token (`MM-DD`).
		`|\bdd\s+(?:if|of|bs|count|conv|seek|skip)=` +
		`|\bgit\s+(?:-\S+\s+(?:\S+\s+)?)*(?:(?:add|commit|push|rebase|cherry-pick|reset)\b|merge(?:\s|$))`)

// heredocStartRe matches a heredoc opener (`<<EOF`, `<<-'EOF'`, `<<"EOF"`) and captures its delimiter.
var heredocStartRe = regexp.MustCompile(`<<-?\s*['"]?(\w+)['"]?`)

// stripHeredocBodies removes the body of every heredoc, keeping the shell text around it.
// A body is data handed to a program, not shell syntax: `>` in `python - <<EOF` source
// (`missing_count>0`, `"->x"`) is not a redirect. A redirect on the opener line
// (`cat > f <<EOF`) or after the terminator stays visible. An unterminated body is dropped
// to the end of the command.
func stripHeredocBodies(cmd string) string {
	lines := strings.Split(cmd, "\n")
	var kept []string
	for i := 0; i < len(lines); i++ {
		kept = append(kept, lines[i])
		m := heredocStartRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		for i++; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == m[1] {
				break
			}
		}
	}
	return strings.Join(kept, "\n")
}

// scratchpadWriteRe matches a write whose target is the session scratchpad
// (/tmp/claude-<uid>/<project>/<session>/scratchpad[/...]): a redirect, or mkdir/touch/tee
// aimed at it. The scratchpad is where Claude keeps throwaway output, and a reviewer needs
// it for test logs. Only these operators are exempt -- `cp x <scratchpad>` or a second,
// out-of-scratchpad target in the same command still reads as a write.
var scratchpadWriteRe = regexp.MustCompile(
	`(?:\d?&?>>?|\b(?:mkdir(?:\s+-\S+)*|touch|tee(?:\s+-\S+)*))\s*` +
		`/tmp/claude-\d+/[^\s/"']+/[^\s/"']+/scratchpad(?:/[^\s"';|&()<>]*)?`)

// stripScratchpadWrites drops scratchpad-targeted writes. A path with `..` could climb out
// of the scratchpad, so it is left in place and judged as an ordinary write.
func stripScratchpadWrites(cmd string) string {
	return scratchpadWriteRe.ReplaceAllStringFunc(cmd, func(m string) string {
		if strings.Contains(m, "..") {
			return m
		}
		return " "
	})
}

// operatorArrowRe matches operators that contain `>` but are not redirects: jsonb
// `->`/`->>`/`#>`/`#>>`, and `=>`.
var operatorArrowRe = regexp.MustCompile(`->>?|#>>?|=>`)

// quotedStringRe matches a single- or double-quoted string.
var quotedStringRe = regexp.MustCompile(`'[^']*'|"(?:[^"\\]|\\.)*"`)

// opaqueQuotesRe matches commands whose quoted text can itself be executed or be a program
// (`sh -c "rm x"`, `awk '{print > "f"}'`, `$(...)`), so quoted text must stay visible.
var opaqueQuotesRe = regexp.MustCompile("\\b(?:ba|z)?sh\\b|\\beval\\b|\\bxargs\\b|\\bsource\\b|\\b(?:g?awk|sed|perl)\\b|\\$\\(|`")

// stripQuotedStrings blanks the content of quoted strings: a `>` or `MM-DD` inside a SQL
// literal is data, not a redirect or a command. Left alone when the quotes may hold code.
func stripQuotedStrings(cmd string) string {
	if opaqueQuotesRe.MatchString(cmd) {
		return cmd
	}
	return quotedStringRe.ReplaceAllString(cmd, `""`)
}

// isWriteBashCommand detects write operations in bash commands.
func isWriteBashCommand(cmd string) bool {
	cmd = stripQuotedStrings(stripScratchpadWrites(stripHeredocBodies(cmd)))
	cmd = operatorArrowRe.ReplaceAllString(cmd, " ")
	// Normalize whitespace: replace tabs with spaces for consistent pattern matching
	normalizedCmd := strings.ReplaceAll(cmd, "\t", " ")
	// Drop descriptor duplication first. `pytest ... 2>&1 | tail` is how this repo's
	// suites are run, and reading its `2>&1` as a file redirect denied a reviewer every
	// command it needed. A real redirect into a FILE still matches below.
	normalizedCmd = fdDupRe.ReplaceAllString(normalizedCmd, " ")
	// Same reasoning for /dev/null: discarding a stream is not a write.
	normalizedCmd = devNullRe.ReplaceAllString(normalizedCmd, " $1")
	lowerCmd := strings.ToLower(normalizedCmd)

	// Check write patterns FIRST - explicit redirects, file modifications, git write ops.
	for _, p := range redirectWritePatterns {
		if strings.Contains(lowerCmd, p) {
			return true
		}
	}
	// Command names are matched on word boundaries, not as substrings: " dd " lived
	// inside "git worktree add --detach" and denied a reviewer the baseline tree it needs
	// to tell a regression from a pre-existing failure (measured 2026-09-02).
	if writeCommandRe.MatchString(lowerCmd) {
		return true
	}

	// Check read-only patterns BEFORE generic redirect check
	// This handles URLs and other cases where > appears but isn't a redirect
	readOnlyPatterns := []string{
		"git status", "git log", "git diff", "git show", "git branch", "git remote",
		"cat ", "head ", "tail ", "less ", "more ",
		"ls ", "find ", "which ", "whereis ",
		"grep ", "rg ", "ag ", "ack ",
		"go test", "npm test", "npm run test", "pytest", "jest", "cargo test",
		"curl ", "wget ",
	}
	for _, p := range readOnlyPatterns {
		if strings.Contains(lowerCmd, p) {
			return false
		}
	}

	// Check for redirects without spaces: `cmd>file`
	// Only if > is not part of a URL (preceded by / or :) or query param (preceded by =)
	if idx := strings.Index(lowerCmd, ">"); idx >= 0 {
		precededByURLContext := false
		if idx > 0 {
			prev := lowerCmd[idx-1]
			// /, :, = indicate URL or query param context
			if prev == '/' || prev == ':' || prev == '=' {
				precededByURLContext = true
			}
		}
		// If not URL context, it's likely a redirect
		if !precededByURLContext {
			return true
		}
	}

	return false
}

// isWriteTool returns true for tools that modify files or run commands.
func isWriteTool(name string) bool {
	writeTools := map[string]bool{
		"Write": true, "Edit": true, "Bash": true,
		"NotebookEdit": true,
	}
	return writeTools[name]
}

func candidateProjectDirs(event HookEvent) []string {
	var dirs []string
	dirs = append(dirs, event.Cwd, os.Getenv("CLAUDE_PROJECT_DIR"))
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	return dirs
}

func getPort() string {
	// Env var takes highest priority.
	if p := os.Getenv("STRATUS_PORT"); p != "" {
		return p
	}
	// Walk up from cwd to find .stratus.json (matches config.Load behavior).
	dir := mustGetwd()
	for {
		data, err := os.ReadFile(filepath.Join(dir, ".stratus.json"))
		if err == nil {
			var cfg struct {
				Port int `json:"port"`
			}
			if json.Unmarshal(data, &cfg) == nil && cfg.Port > 0 {
				return fmt.Sprintf("%d", cfg.Port)
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "41777"
}

func mustGetwd() string {
	wd, _ := os.Getwd()
	return wd
}
