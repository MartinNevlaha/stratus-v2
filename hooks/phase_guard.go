package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/roles"
	"github.com/MartinNevlaha/stratus-v2/shellcmd"
)

// decisionByUserText is the reason a Bash call to a Stratus approval endpoint is blocked.
const decisionByUserText = "Schválenie a povolenia dáva len používateľ: v termináli, cez Remote Control alebo v okne Stratusu."

// PhaseGuard holds the role agents to rule 2: navrh-a-plan writes only Markdown under docs/,
// kontrola writes nothing, diagnostika writes only inside its own git worktree. Every other
// agent, and every other tool call, is allowed, except that no session may call Stratus's
// approval endpoints from Bash with an HTTP client: only the user approves a plan or answers.
func PhaseGuard(event HookEvent) Decision {
	if event.ToolName == "" || !isWriteTool(event.ToolName) {
		return Decision{Continue: true}
	}
	if event.ToolName == "Bash" && shellcmd.CallsDecisionEndpoint(bashCommand(event)) {
		return blockAudited(event, "phase_guard", decisionByUserText, nil)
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
		if event.ToolName != "Bash" || !roleBashAllowed(event, nil) {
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
	return roleBashAllowed(event, inWorktree)
}

// stripTempDirWrites drops redirects and mkdir into the system temp directory: output there
// (a test log) is not a write to the project, which is all rule 2 protects. Only kontrola and
// diagnostika use it; navrh-a-plan stays docs-only. Targets that climb out with `..`, a mkdir
// with further arguments, and anything inside the project root (a project under /tmp) stay
// visible and are judged as ordinary writes.
func stripTempDirWrites(command, root string) string {
	tmp := filepath.Clean(os.TempDir())
	quoted := regexp.QuoteMeta(tmp)
	inProject := func(path string) bool { return underRoot(path, root) }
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
	rest, _, ok := confinedWrites(command, cwd, fileOK, dirOK, false)
	return ok && !isWriteBashCommand(rest)
}

// unresolvable reports whether the shell may expand a path to something the hook cannot see.
func unresolvable(path string) bool {
	return strings.ContainsAny(path, "$`") || strings.HasPrefix(path, "~")
}

// confinedWrites checks every redirect and mkdir target of a Bash command against fileOK and
// dirOK, and returns the command with them removed, whether there were any, and whether they
// were all accepted. A target the shell expands (`$PWD/x`, `~/x`, backticks) is never accepted.
// strict (the role agents) reads redirects from the command with quoted text blanked, so a
// quoted `>` is data but any other `>` that is not a parsable target is refused; the
// non-strict reading is the one navrh-a-plan has always had.
func confinedWrites(command, cwd string, fileOK, dirOK func(path string) bool, strict bool) (rest string, wrote, ok bool) {
	abs := func(path string) string {
		if cwd != "" && !filepath.IsAbs(path) {
			return filepath.Join(cwd, path)
		}
		return path
	}
	rest = stripScratchpadWrites(stripHeredocBodies(command))
	rest = fdDupRe.ReplaceAllString(rest, " ")
	rest = devNullRe.ReplaceAllString(rest, " ")

	view := rest
	if strict {
		view = operatorArrowRe.ReplaceAllString(stripQuotedStrings(rest), " ")
	}
	for _, m := range docsRedirectRe.FindAllStringSubmatch(view, -1) {
		wrote = true
		if unresolvable(m[1]) || !fileOK(abs(m[1])) {
			return rest, wrote, false
		}
	}
	if strict && strings.Contains(docsRedirectRe.ReplaceAllString(view, " "), ">") {
		// a redirect whose target cannot be read (`> ""`, `>|f`): treat it as a write nobody vouches for
		return rest, true, false
	}
	rest = docsRedirectRe.ReplaceAllString(rest, " ")
	ok = true
	rest = docsMkdirRe.ReplaceAllStringFunc(rest, func(m string) string {
		for _, arg := range strings.Fields(m)[1:] {
			arg = strings.Trim(arg, `"'`)
			if strings.HasPrefix(arg, "-") {
				continue
			}
			wrote = true
			if unresolvable(arg) || !dirOK(abs(arg)) {
				ok = false
			}
		}
		return " "
	})
	return rest, wrote, ok
}

// roleBashAllowed decides a Bash call of kontrola (inside == nil: nothing may be written) or of
// diagnostika (inside says whether a path is in its own worktree). The read-only shortcut of
// isWriteBashCommand is not used: `go test ./... ; echo x>f.go` must not pass for containing
// `go test`. A redirect or mkdir needs an accepted target; a verb that always writes
// (isWriteBashCommand's list: rm, cp, touch, git add and commit ...) is refused; a verb that
// rewrites files when asked (git checkout, gofmt -w, go mod tidy ...) is refused for kontrola
// and allowed for diagnostika only from its worktree, with no git path option pointing out of it.
func roleBashAllowed(event HookEvent, inside func(path string) bool) bool {
	root := architectProjectRoot(event)
	command := teeNullRe.ReplaceAllString(stripTempDirWrites(bashCommand(event), root), "$1")
	none := func(string) bool { return false }
	fileOK, dirOK := none, none
	if inside != nil {
		fileOK, dirOK = inside, inside
	}
	rest, wrote, ok := confinedWrites(command, event.Cwd, fileOK, dirOK, true)
	if !ok {
		return false
	}
	view := stripQuotedStrings(rest)
	if hasWriteVerb(strings.ToLower(view)) {
		return false
	}
	if roleHardVerb(view) {
		return false
	}
	soft := hasSoftWriteVerb(view)
	if !wrote && !soft {
		return true
	}
	if inside == nil || event.Cwd == "" || !inside(filepath.Join(event.Cwd, "x")) {
		return false
	}
	if soft && !(gitPathsInside(rest, event.Cwd, inside) && writeArgsInside(rest, event.Cwd, root, inside)) {
		return false
	}
	return cdInside(rest, event.Cwd, inside)
}

// outsideOK reports whether a path outside the worktree is one a write command may name: the
// system temp directory (the project itself excluded, as it may live under it, and the
// scratchpad is inside it) and /dev.
func outsideOK(path, root string) bool {
	if underRoot(path, root) {
		return false
	}
	tmp := filepath.Clean(os.TempDir())
	return path == tmp || strings.HasPrefix(path, tmp+string(filepath.Separator)) ||
		path == "/dev" || strings.HasPrefix(path, "/dev/")
}

// writeArgsInside reports whether, in every segment of the command that holds a write verb,
// each argument that is an absolute path or climbs with `..` resolves inside the worktree (or
// to a place outsideOK allows), and no argument is one the shell expands.
func writeArgsInside(command, cwd, root string, inside func(path string) bool) bool {
	for _, seg := range commandSplit.Split(command, -1) {
		if !hasSoftWriteVerb(stripQuotedStrings(seg)) {
			continue
		}
		for _, tok := range strings.Fields(seg) {
			tok = strings.Trim(tok, `"'`)
			if strings.Contains(tok, "://") {
				continue
			}
			if i := strings.Index(tok, "="); i >= 0 {
				tok = strings.Trim(tok[i+1:], `"'`)
			}
			if unresolvable(tok) {
				return false
			}
			if !filepath.IsAbs(tok) && !strings.Contains(tok, "..") {
				continue
			}
			if !filepath.IsAbs(tok) {
				tok = filepath.Join(cwd, tok)
			}
			tok = filepath.Clean(tok)
			if !inside(filepath.Join(tok, "x")) && !outsideOK(tok, root) {
				return false
			}
		}
	}
	return true
}

// cdRe finds a cd or pushd and its target (empty when it has none: it goes home).
// A backslash before the name (`\cd`) and options or `--` before the target are skipped.
var cdRe = regexp.MustCompile(`(?:^|[\s;&|(])\\?(?:cd|pushd)(?:\s+-[A-Za-z@]+)*(?:\s+--)?(?:\s+("[^"]*"|'[^']*'|[^\s;&|)]+))?`)

// cdInside reports whether every cd or pushd in a command that writes stays in the worktree: a
// later relative write would otherwise land wherever it went.
func cdInside(command, cwd string, inside func(path string) bool) bool {
	for _, m := range cdRe.FindAllStringSubmatch(command, -1) {
		target := strings.Trim(m[1], `"'`)
		if target == "" || target == "-" || unresolvable(target) {
			return false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(cwd, target)
		}
		if !inside(filepath.Join(filepath.Clean(target), "x")) {
			return false
		}
	}
	return true
}

// underRoot reports whether path lies in the project root.
func underRoot(path, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// softWriteVerbRes match commands that rewrite files only when run for that: git verbs that
// change the working tree, formatters in write mode, installers and downloads. They are matched
// on the original case, since flags like -O and -o differ.
var softWriteVerbRes = []*regexp.Regexp{
	regexp.MustCompile(gitPrefix + `(?:checkout|restore|clean|apply|am|revert|switch|pull)` + wordEnd),
	regexp.MustCompile(`\b(?:gofmt|goimports)\b[^;&|]*\s-w\b`),
	regexp.MustCompile(`\bgo\s+(?:fmt|generate|get)\b`),
	regexp.MustCompile(`\bgo\s+mod\s+(?:tidy|vendor)\b`),
	regexp.MustCompile(`\bgo\s+(?:build|test)\b[^;&|]*\s-o\b`),
	regexp.MustCompile(`(?:^|[\s;&|(])(?:patch|ln|rsync|wget)` + wordEnd),
	regexp.MustCompile(`\bsort\b[^;&|]*\s(?:-o|--output)\b`),
	regexp.MustCompile(`\bcurl\b[^;&|]*\s(?:-[a-zA-Z]*[oO]|--output|--remote-name\S*)(?:\s|=|$)`),
	regexp.MustCompile(`\btar\b[^;&|]*\s(?:-[a-zA-Z]*[xcru][a-zA-Z]*|--extract|--create|--append|--update)(?:\s|$)`),
	regexp.MustCompile(`\btar\s+[xcru][a-z]*(?:\s|$)`),
	regexp.MustCompile(`\b(?:npm|pnpm|yarn)\s+(?:install|i|add|ci)\b`),
	regexp.MustCompile(`\bprettier\b[^;&|]*\s(?:--write|-w)\b`),
	regexp.MustCompile(`\beslint\b[^;&|]*\s--fix\b`),
	regexp.MustCompile(`\bruff\b[^;&|]*\s--fix\b`),
	regexp.MustCompile(`\bsed\b[^;&|]*\s(?:-[a-zA-Z]*i\S*|--in-place\S*)(?:\s|$)`),
}

// wordEnd ends a command or subcommand name: whitespace, a shell operator or the end, so that
// `git stash;ls` and `(git pull)` are read as the verb they run.
const wordEnd = `(?:[\s;&|()<>]|$)`

// cmdPrefix matches a command that runs the rest of its line as a command, with its options.
// Options that take a separate value are named per prefix (`sudo -u root`, `nice -n 10`,
// `xargs -I {}`), and timeout takes a duration.
const cmdPrefix = `(?:sudo(?:\s+(?:-[a-zA-Z]*[ugCDhprtTU]\s+\S+|-\S+))*` +
	`|nice(?:\s+(?:-n\s+\S+|-\S+))*` +
	`|env(?:\s+(?:-[a-zA-Z]*[uCS]\s+\S+|-\S+))*` +
	`|xargs(?:\s+(?:-[a-zA-Z0-9]*[IdEanLPs]\s+\S+|-\S+))*` +
	`|timeout(?:\s+(?:-[ks]\s+\S+|-\S+))*\s+\S+` +
	`|(?:nohup|time|command|exec|builtin|if|then|else|elif|do|while|until|!)(?:\s+-\S+)*)`

// cmdPos matches where a command starts: the start of a segment, after `$(`, a backtick or a
// brace, past environment assignments, cmdPrefix and shell keywords, and an optional
// backslash. Verbs matched here are not mistaken for an argument (`grep unlink .`).
const cmdPos = "(?:^|[;&|(`{\n])\\s*(?:(?:[A-Za-z_][A-Za-z0-9_]*=\\S*|" + cmdPrefix + ")\\s+)*\\\\?"

// roleHardVerbRes match commands that delete files or change the repository's refs and index.
// Both roles are refused them everywhere: refs are shared with the project's checkout.
var roleHardVerbRes = []*regexp.Regexp{
	regexp.MustCompile(cmdPos + `find\b[^;&|]*\s-(?:delete|fprint\w*|fls)\b`),
	regexp.MustCompile(cmdPos + `(?:unlink|shred)` + wordEnd),
	regexp.MustCompile(cmdPos + gitPrefix + `branch\b[^;&|]*\s(?:-[a-zA-Z]*[fdDmMcCu][a-zA-Z]*|` +
		`--(?:force|delete|move|copy|set-upstream-to|unset-upstream|edit-description))(?:\s|=|$)`),
	regexp.MustCompile(cmdPos + gitPrefix + `tag\b[^;&|]*\s(?:-[a-zA-Z]*[dfasmu][a-zA-Z]*|--(?:delete|force|annotate|sign|message))(?:\s|=|$)`),
	regexp.MustCompile(cmdPos + gitPrefix + `worktree\s+(?:remove|prune|move|lock|unlock|repair)` + wordEnd),
	regexp.MustCompile(cmdPos + gitPrefix + `(?:update-ref|update-index|read-tree|symbolic-ref)` + wordEnd),
}

// helpRe matches a command, or a git subcommand, whose first argument is --help: it only prints
// text. A --help anywhere else (`unlink f # --help`) does not make the command harmless.
var helpRe = regexp.MustCompile(cmdPos + `(?:` + gitPrefix + `)?[A-Za-z][\w-]*\s+--help\b`)

// sortValueRe is `--sort <key>`: the key may start with a dash (`-creatordate`) and is no flag.
var sortValueRe = regexp.MustCompile(`--sort\s+(\S+)`)

var gitTagRe = regexp.MustCompile(cmdPos + gitPrefix + `tag(?:\s+([^;&|\n]*)|$)`)

// tagListFlags make `git tag` a listing: its positional arguments are patterns or commits.
var tagListFlags = map[string]bool{
	"-l": true, "--list": true, "-v": true, "--verify": true, "--contains": true, "--no-contains": true,
	"--points-at": true, "--merged": true, "--no-merged": true, "--column": true, "--no-column": true,
}

// gitTagCreates reports whether the segment runs `git tag <name>`: a positional argument and no
// listing flag.
func gitTagCreates(seg string) bool {
	for _, m := range gitTagRe.FindAllStringSubmatch(seg, -1) {
		listing, positional := false, false
		for _, arg := range strings.Fields(m[1]) {
			switch {
			case tagListFlags[arg] || strings.HasPrefix(arg, "--sort") || strings.HasPrefix(arg, "--format") ||
				strings.HasPrefix(arg, "-n") || strings.HasPrefix(arg, "--points-at"):
				listing = true
			case !strings.HasPrefix(arg, "-"):
				positional = true
			}
		}
		if positional && !listing {
			return true
		}
	}
	return false
}

// roleHardVerb reports whether a segment of the command runs one of roleHardVerbRes or creates
// a tag. A command that asks for its own --help only prints text.
func roleHardVerb(view string) bool {
	for _, seg := range commandSplit.Split(view, -1) {
		seg = sortValueRe.ReplaceAllString(helpRe.ReplaceAllString(seg, " "), "--sort=$1")
		for _, re := range roleHardVerbRes {
			if re.MatchString(seg) {
				return true
			}
		}
		if gitTagCreates(seg) {
			return true
		}
	}
	return false
}

// gitStashRe captures what ends the word `stash`.
var gitStashRe = regexp.MustCompile(gitPrefix + `stash(` + wordEnd + `)`)

// stashReadRe is what, on the same line, makes `git stash` a read: its next word.
var stashReadRe = regexp.MustCompile(`^[ \t]+(?:list|show)` + wordEnd)

// gitStashWrites reports whether the command runs `git stash` as anything but `list` or `show`.
// Only the next word on the same line counts, so a newline, `#`, CRLF or an operator (`;`,
// `&&`, `|`, `)`) cannot hide a bare stash.
func gitStashWrites(view string) bool {
	for _, m := range gitStashRe.FindAllStringSubmatchIndex(view, -1) {
		if !stashReadRe.MatchString(view[m[2]:]) {
			return true
		}
	}
	return false
}

// toNullRe is a download or output flag that goes to /dev/null: nothing is written.
var toNullRe = regexp.MustCompile(`(?:-[a-zA-Z]*[oO]|--output)\s+/dev/null\b`)

var (
	blackRe      = regexp.MustCompile(`(?:^|[\s;&|(])black(?:\s|$)`)
	unzipRe      = regexp.MustCompile(`(?:^|[\s;&|(])unzip(?:\s|$)`)
	unzipReadRe  = regexp.MustCompile(`\s-[a-zA-Z]*[ltvZp][a-zA-Z]*(?:\s|$)`)
	teeNullRe    = regexp.MustCompile(`\btee(?:\s+-\S+)*\s+/dev/null(\s*(?:$|[;&|)]))`)
	commandSplit = regexp.MustCompile(`[;&|\n]+`)
)

// hasSoftWriteVerb reports whether the command contains one of softWriteVerbRes. black counts
// unless the same command says --check or --diff, unzip unless it only lists, tests or prints.
func hasSoftWriteVerb(view string) bool {
	view = toNullRe.ReplaceAllString(view, " ")
	for _, re := range softWriteVerbRes {
		if re.MatchString(view) {
			return true
		}
	}
	if gitStashWrites(view) {
		return true
	}
	for _, seg := range commandSplit.Split(view, -1) {
		if blackRe.MatchString(seg) && !strings.Contains(seg, "--check") && !strings.Contains(seg, "--diff") {
			return true
		}
		if unzipRe.MatchString(seg) && !unzipReadRe.MatchString(seg) {
			return true
		}
	}
	return false
}

// gitPathOptionRe captures the path of git's -C, --git-dir and --work-tree options (also
// tar's -C); gitEnvRe the environment variables that redirect git.
var (
	gitPathOptionRe = regexp.MustCompile(`(?:^|\s)(?:-C|--git-dir|--work-tree)(?:\s+|=)("[^"]*"|'[^']*'|\S+)`)
	gitEnvRe        = regexp.MustCompile(`\bGIT_(?:DIR|WORK_TREE|INDEX_FILE|COMMON_DIR)=`)
)

// gitPathsInside reports whether the command points git (or tar) at no path outside the worktree.
func gitPathsInside(command, cwd string, inside func(path string) bool) bool {
	if gitEnvRe.MatchString(command) {
		return false
	}
	for _, m := range gitPathOptionRe.FindAllStringSubmatch(command, -1) {
		path := strings.Trim(m[1], `"'`)
		if unresolvable(path) {
			return false
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		if !inside(filepath.Join(path, "x")) {
			return false
		}
	}
	return true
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

// gitPrefix matches `git` and its global options, so that what follows is the subcommand and
// not a later word (`git --no-pager log --grep restore` has no `restore` subcommand). The
// options that take a value are named; any other `-x` is a flag on its own.
const gitPrefix = `\bgit\s+(?:(?:-C|-c|--git-dir|--work-tree|--namespace|--super-prefix|--config-env)\s+\S+\s+|-\S+\s+)*`

// writeCommandRe matches file-modifying commands on word boundaries. The git alternative
// skips leading global flags and their values, so it matches `git -C /repo commit` but not
// `git worktree add` -- a scratch tree is not a repository write, and a reviewer needs one
// to compare against a baseline.
var writeCommandRe = regexp.MustCompile(
	`\b(?:tee|install|rmdir|rm|mkdir|mv|cp|touch|chmod|chown|truncate)\b` +
		// dd only writes with if=/of=; bare `dd` is also a date-format token (`MM-DD`).
		`|\bdd\s+(?:if|of|bs|count|conv|seek|skip)=` +
		`|` + gitPrefix + `(?:(?:add|commit|push|rebase|cherry-pick|reset)\b|merge` + wordEnd + `)`)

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

// hasWriteVerb reports whether a lower-cased command holds a redirect pattern or a command that
// always writes (rm, cp, touch, git add and commit ...).
func hasWriteVerb(lowerCmd string) bool {
	for _, p := range redirectWritePatterns {
		if strings.Contains(lowerCmd, p) {
			return true
		}
	}
	// Command names are matched on word boundaries, not as substrings: " dd " lived
	// inside "git worktree add --detach" and denied a reviewer the baseline tree it needs
	// to tell a regression from a pre-existing failure (measured 2026-09-02).
	return writeCommandRe.MatchString(lowerCmd)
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
	if hasWriteVerb(lowerCmd) {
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
