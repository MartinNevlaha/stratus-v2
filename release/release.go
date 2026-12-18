// Package release recognises shell commands that publish work: a push, a merge into the
// main branch, a pull request merge or a deploy. The release_guard hook holds them for
// the user's approval.
package release

import (
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// HoldTimeout is how long a release command waits for the user's decision in the window.
const HoldTimeout = 10 * time.Minute

// Kind is what a release command does.
type Kind string

const (
	Push      Kind = "push"
	MergeMain Kind = "merge-main"
	PRMerge   Kind = "pr-merge"
	Deploy    Kind = "deploy"
)

// Label names the kind for the user.
func (k Kind) Label() string {
	switch k {
	case Push:
		return "push"
	case MergeMain:
		return "zlúčenie do hlavnej vetvy"
	case PRMerge:
		return "zlúčenie PR"
	case Deploy:
		return "nasadenie"
	}
	return string(k)
}

// BranchOf returns the branch checked out in the repository that holds dir, "" when there is
// none or it is unknown. Detection asks it about "." (where the command runs), about paths
// relative to that, and about absolute and ~ paths, as cd and git -C name them.
type BranchOf func(dir string) string

// Detect reports which release command the shell command holds, and the segment of it that
// does: "" when there is none. branchOf tells the branch of a directory (nil: unknown);
// deploy lists the command prefixes (for example "make release") that deploy.
func Detect(command string, branchOf BranchOf, deploy []string) (Kind, string) {
	var kind Kind
	var segment string
	eachRelease(command, branchOf, deploy, func(k Kind, seg string) bool {
		kind, segment = k, seg
		return false
	})
	return kind, segment
}

// DetectAll reports every kind of release command the shell command holds, in order and
// without duplicates; nil when there is none. Its arguments are those of Detect.
func DetectAll(command string, branchOf BranchOf, deploy []string) []Kind {
	var kinds []Kind
	eachRelease(command, branchOf, deploy, func(k Kind, _ string) bool {
		for _, seen := range kinds {
			if seen == k {
				return true
			}
		}
		kinds = append(kinds, k)
		return true
	})
	return kinds
}

// Segments returns the text of every segment of the shell command that is a release
// command, in order; nil when there is none. Its arguments are those of Detect.
func Segments(command string, branchOf BranchOf, deploy []string) []string {
	var segs []string
	eachRelease(command, branchOf, deploy, func(_ Kind, seg string) bool {
		segs = append(segs, seg)
		return true
	})
	return segs
}

// eachRelease calls fn with the kind and text of every release segment of command, in
// order, until fn returns false. A cd or pushd carries its directory to the segments after
// it, up to the ) that closes its subshell, and a checkout or switch carries the branch of
// its directory; git -C names the directory of one git call.
//
// Once the command goes somewhere it cannot follow (cd alone, cd -, popd, pushd +N, a
// directory the shell computes, a subshell, a pipeline or a background job), a later
// merge counts as merge-main when the command's cwd or any directory it named so far is on
// main, by a checkout of the command or on disk.
//
// A merge in a directory the command computes itself (a cd or git -C target with a command
// substitution, or with a variable the command assigns) counts as merge-main: that directory
// may be any checkout, the main one included, and asking once too often is the safe side.
func eachRelease(command string, branchOf BranchOf, deploy []string, fn func(Kind, string) bool) {
	type place struct {
		dir      string
		computed bool
	}
	dir := "."                        // where the next segment runs, as cd named it
	computed := false                 // dir is a directory the command computed (see above)
	var outer []place                 // where to return at the ) of each open subshell
	unsure := false                   // the command may run somewhere dir does not name
	named := []string{"."}            // every directory the command named so far
	checkedOut := map[string]string{} // branches the command checked out, by resolved directory
	assigned := map[string]bool{}     // variables the command assigns
	isMain := func(b string) bool { return b == "main" || b == "master" }
	onDisk := func(d string) string {
		if branchOf == nil {
			return ""
		}
		return branchOf(d)
	}
	onMain := func(d string) bool {
		if unsure {
			for _, n := range named {
				if isMain(checkedOut[n]) || isMain(onDisk(n)) {
					return true
				}
			}
			return false
		}
		b, ok := checkedOut[d]
		if !ok {
			b = onDisk(d)
		}
		return isMain(b)
	}
	for _, seg := range splitSegments(command) {
		switch seg {
		case "(":
			outer, unsure = append(outer, place{dir, computed}), true
			continue
		case ")":
			if n := len(outer); n > 0 {
				dir, computed, outer = outer[n-1].dir, outer[n-1].computed, outer[:n-1]
			}
			unsure = true
			continue
		case "|", "&":
			unsure = true
			continue
		}
		words := tokenize(seg)
		noteAssignments(words, assigned)
		words = skipLeading(words)
		if len(words) == 0 {
			continue
		}
		var kind Kind
		switch name := path.Base(words[0]); name {
		case "cd", "pushd", "popd":
			target, ok := firstPositional(words[1:])
			next, known := resolveDir(dir, target)
			if ok && name != "popd" && isComputed(target, assigned) {
				computed, unsure = true, true
			} else if !ok || !known || name == "popd" || strings.HasPrefix(target, "+") {
				unsure = true
			} else {
				dir, named = next, append(named, next)
				computed = computed && !isRooted(next)
			}
		case "git":
			dirs, sub, args := gitSubcommand(words[1:])
			gitDir, gitComputed := dir, computed
			for _, d := range dirs {
				next, known := resolveDir(gitDir, d)
				gitDir, unsure = next, unsure || !known
				if isComputed(d, assigned) {
					gitComputed = true
				} else if known && isRooted(next) {
					gitComputed = false
				}
			}
			named = append(named, gitDir)
			switch sub {
			case "push":
				kind = Push
			case "merge":
				if !hasAny(args, "--abort", "--continue") && (gitComputed || onMain(gitDir)) {
					kind = MergeMain
				}
			case "checkout", "switch":
				if target, ok := firstPositional(args); ok {
					checkedOut[gitDir] = target
				}
			}
		case "gh":
			if sub, rest := ghSubcommand(words[1:]); sub == "pr" && len(rest) > 0 && rest[0] == "merge" {
				kind = PRMerge
			}
		}
		if kind == "" {
			for _, entry := range deploy {
				if hasWordPrefix(words, strings.Fields(entry)) {
					kind = Deploy
					break
				}
			}
		}
		if kind != "" && !fn(kind, seg) {
			return
		}
	}
}

// declarers assign the NAME=value words after them (and their options).
var declarers = map[string]bool{"export": true, "local": true, "declare": true, "typeset": true, "readonly": true}

// noteAssignments adds the variables a segment assigns to assigned: its leading NAME=value
// words, and those after export, local, declare, typeset or readonly.
func noteAssignments(words []string, assigned map[string]bool) {
	i := 0
	for ; i < len(words); i++ {
		m := assignRe.FindStringSubmatch(words[i])
		if m == nil {
			break
		}
		assigned[m[1]] = true
	}
	if i < len(words) && declarers[words[i]] {
		for _, w := range words[i+1:] {
			if m := assignRe.FindStringSubmatch(w); m != nil {
				assigned[m[1]] = true
			}
		}
	}
}

// varRefRe matches a $NAME or ${NAME reference and captures NAME.
var varRefRe = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)

// isComputed reports whether a cd or git -C target is a directory the command computes
// itself: it holds a command substitution ($( or a backtick) or a variable the command assigns.
func isComputed(target string, assigned map[string]bool) bool {
	if strings.Contains(target, "$(") || strings.Contains(target, "`") {
		return true
	}
	for _, m := range varRefRe.FindAllStringSubmatch(target, -1) {
		if assigned[m[1]] {
			return true
		}
	}
	return false
}

// isRooted reports whether a resolved directory stands on its own (absolute or ~), rather than
// relative to the directory before it.
func isRooted(dir string) bool {
	return path.IsAbs(dir) || dir == "~" || strings.HasPrefix(dir, "~/")
}

// joinDir is the directory target names from base: an absolute or ~ path itself, else
// target taken from base.
func joinDir(base, target string) string {
	if path.IsAbs(target) || target == "~" || strings.HasPrefix(target, "~/") {
		return path.Clean(target)
	}
	return path.Join(base, target)
}

// resolveDir is the directory a cd or git -C target names from base, and whether it is
// known: a leading $PWD or $HOME (also ${PWD}, ${HOME}) is read as base or ~, and a leading
// $STRATUS_PROJECT_ROOT or $CLAUDE_PROJECT_DIR as its value in this process's environment
// when that is an absolute path. Any other expansion, or one of those two unset, leaves the
// directory unknown.
func resolveDir(base, target string) (string, bool) {
	for _, v := range [...]struct{ name, dir string }{
		{"PWD", base}, {"HOME", "~"},
		{"STRATUS_PROJECT_ROOT", absEnv("STRATUS_PROJECT_ROOT")}, {"CLAUDE_PROJECT_DIR", absEnv("CLAUDE_PROJECT_DIR")},
	} {
		for _, ref := range []string{"$" + v.name, "${" + v.name + "}"} {
			if rest, ok := strings.CutPrefix(target, ref); ok && (rest == "" || rest[0] == '/') && v.dir != "" {
				return path.Join(v.dir, "."+rest), !strings.ContainsAny(rest, "$`")
			}
		}
	}
	return joinDir(base, target), !strings.ContainsAny(target, "$`")
}

// absEnv is the environment variable's value when it is an absolute path, else "".
func absEnv(name string) string {
	if v := os.Getenv(name); path.IsAbs(v) {
		return v
	}
	return ""
}

// commandOptions are git options that make git run a command the caller chooses.
var commandOptions = []string{"--config-env", "--exec-path", "--receive-pack", "--upload-pack", "--exec"}

// Direct reports whether a release segment runs git, gh or a deploy entry itself: no
// wrapper, keyword or assignment before it, no git option that runs another command
// (-c, --config-env, --exec-path, --receive-pack, --upload-pack, --exec, or a shortened
// form of one of the long ones), and no deploy argument that changes what the entry runs
// (see plainDeployArgs).
func Direct(segment string, deploy []string) bool {
	words := tokenize(segment)
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "git":
		for _, w := range words[1:] {
			if w == "-c" || carriesCommand(w) {
				return false
			}
		}
		return true
	case "gh":
		return true
	}
	for _, entry := range deploy {
		fields := strings.Fields(entry)
		if hasWordPrefix(words, fields) && plainDeployArgs(words[len(fields):]) {
			return true
		}
	}
	return false
}

// deployFileOptions are make's long options that pick another makefile, directory or code to
// run; deployFileShorts are their short forms (-f, -C, -E).
var deployFileOptions = []string{"--file", "--makefile", "--directory", "--eval"}

const deployFileShorts = "fCE"

// plainDeployArgs reports whether the arguments after a deploy entry leave it running what
// it names: no word with = (VAR=value, any make assignment, --option=value) and none of
// -f, --file, --makefile, -C, --directory, --eval or -E (a short one also inside a cluster
// or with its value attached, a long one also shortened).
func plainDeployArgs(args []string) bool {
	for _, a := range args {
		switch {
		case strings.Contains(a, "="):
			return false
		case strings.HasPrefix(a, "--"):
			if len(a) < 3 {
				continue
			}
			for _, o := range deployFileOptions {
				if strings.HasPrefix(o, a) {
					return false
				}
			}
		case strings.HasPrefix(a, "-") && strings.ContainsAny(a[1:], deployFileShorts):
			return false
		}
	}
	return true
}

// carriesCommand reports whether w is one of the commandOptions, whole or shortened, with or
// without its =value.
func carriesCommand(w string) bool {
	name, _, _ := strings.Cut(w, "=")
	if len(name) < 3 || !strings.HasPrefix(name, "--") {
		return false
	}
	for _, o := range commandOptions {
		if strings.HasPrefix(o, name) {
			return true
		}
	}
	return false
}

// decisionPathRe matches a Stratus endpoint through which the user approves a plan, grants
// a flow or answers a wait.
var decisionPathRe = regexp.MustCompile(`/api/(flows|waits)/[^/\s"']+/(approve|release-grant|decide|answer|release)\b`)

// httpClients are the programs that can call such an endpoint.
var httpClients = map[string]bool{"curl": true, "wget": true, "http": true, "httpie": true, "xh": true, "nc": true}

// CallsDecisionEndpoint reports whether one segment of the shell command runs an HTTP client
// on a Stratus approval or decision endpoint (/api/flows/<id>/approve, …/release-grant,
// /api/waits/<id>/decide, …/answer, …/release). Only the user approves, so the release
// guard blocks such a command.
func CallsDecisionEndpoint(command string) bool {
	for _, seg := range splitSegments(command) {
		if !decisionPathRe.MatchString(seg) {
			continue
		}
		if words := skipLeading(tokenize(seg)); len(words) > 0 && httpClients[path.Base(words[0])] {
			return true
		}
	}
	return false
}

// assignRe matches a leading VAR=value assignment and captures VAR.
var assignRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=`)

// keywords start a command without being it (`if x; then git push`, `{ git push; }`).
var keywords = map[string]bool{
	"then": true, "do": true, "else": true, "{": true, "!": true, "exec": true,
	"if": true, "elif": true, "while": true, "until": true,
}

// wrappers run the rest of their line as a command. The value is the short options that
// take a separate argument (`sudo -u me`, `env -u VAR`, `timeout -s KILL`).
var wrappers = map[string]string{"sudo": "ugChprtUT", "env": "uCS", "timeout": "ks", "nohup": "", "command": "", "time": ""}

// skipLeading drops what comes before the command: VAR=value assignments, shell keywords
// and wrappers with their options (and timeout's duration).
func skipLeading(words []string) []string {
	for len(words) > 0 {
		w := words[0]
		if valued, ok := wrappers[w]; ok {
			words = skipOptions(words[1:], valued)
			if w == "timeout" && len(words) > 0 {
				words = words[1:]
			}
		} else if assignRe.MatchString(w) || keywords[w] {
			words = words[1:]
		} else {
			break
		}
	}
	return words
}

// skipOptions drops leading options; valued lists the short ones that take an argument.
func skipOptions(words []string, valued string) []string {
	for len(words) > 0 && strings.HasPrefix(words[0], "-") {
		n := 1
		if len(words[0]) == 2 && strings.ContainsRune(valued, rune(words[0][1])) {
			n = 2
		}
		words = words[min(n, len(words)):]
	}
	return words
}

// gitSubcommand reads git's global options and returns the directories of its -C options,
// the subcommand and its arguments.
func gitSubcommand(words []string) (dirs []string, sub string, args []string) {
	for i := 0; i < len(words); i++ {
		switch w := words[i]; {
		case w == "-C" && i+1 < len(words):
			dirs = append(dirs, words[i+1])
			i++
		case w == "-C" || w == "-c" || w == "--git-dir" || w == "--work-tree" || w == "--namespace":
			i++
		case strings.HasPrefix(w, "-"):
		default:
			return dirs, w, words[i+1:]
		}
	}
	return dirs, "", nil
}

// ghSubcommand reads gh's global options (-R/--repo takes a value) and returns the command
// and the words after it.
func ghSubcommand(words []string) (string, []string) {
	for i := 0; i < len(words); i++ {
		switch w := words[i]; {
		case w == "-R" || w == "--repo":
			i++
		case strings.HasPrefix(w, "-"):
		default:
			return w, words[i+1:]
		}
	}
	return "", nil
}

func hasAny(words []string, flags ...string) bool {
	for _, w := range words {
		for _, f := range flags {
			if w == f {
				return true
			}
		}
	}
	return false
}

func firstPositional(words []string) (string, bool) {
	for _, w := range words {
		if !strings.HasPrefix(w, "-") {
			return w, true
		}
	}
	return "", false
}

// hasWordPrefix reports whether words starts with every word of prefix, on word boundaries.
func hasWordPrefix(words, prefix []string) bool {
	if len(prefix) == 0 || len(words) < len(prefix) {
		return false
	}
	for i, p := range prefix {
		if words[i] != p {
			return false
		}
	}
	return true
}

// splitSegments splits a shell command at &&, ||, ;, |, a lone &, parentheses and newlines
// outside quotes. Heredoc bodies and comments are dropped: they are data, not commands.
// Each parenthesis, pipe and lone & is also a segment of its own ("(", ")", "|", "&"): the
// commands they enclose or join run in a subshell. The commands of a substitution inside
// double quotes or between backticks come first, between "(" and ")", as a subshell does.
func splitSegments(cmd string) []string {
	var segs []string
	var cur strings.Builder
	var heredocs []string // delimiters waiting for their bodies at the next newline
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			segs = append(segs, s)
		}
		cur.Reset()
	}
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && i+1 < len(rs):
			cur.WriteRune(c)
			i++
			cur.WriteRune(rs[i])
		case c == '\'' || c == '"':
			end := closingQuote(rs, i)
			cur.WriteString(string(rs[i : end+1]))
			if c == '"' {
				segs = append(segs, substitutionSegments(inside(rs, i, end, '"'))...)
			}
			i = end
		case c == '`':
			end := closingBacktick(rs, i)
			cur.WriteString(string(rs[i : end+1]))
			segs = append(segs, subshell(inside(rs, i, end, '`'))...)
			i = end
		case c == '#' && (cur.Len() == 0 || strings.HasSuffix(cur.String(), " ") || strings.HasSuffix(cur.String(), "\t")):
			for i+1 < len(rs) && rs[i+1] != '\n' {
				i++
			}
		case heredocAt(rs, i):
			delim, next := heredocDelimiter(rs, i+2)
			if delim != "" {
				heredocs = append(heredocs, delim)
			}
			cur.WriteString("<<")
			i = next - 1
		case c == '\n':
			flush()
			i = skipHeredocBodies(rs, i+1, heredocs) - 1
			heredocs = nil
		case c == ';' || c == '|' || c == '(' || c == ')':
			flush()
			if c == '|' && i+1 < len(rs) && rs[i+1] == '|' {
				i++
			} else if c != ';' {
				segs = append(segs, string(c))
			}
		case c == '&':
			prevRedirect := strings.HasSuffix(cur.String(), ">") || strings.HasSuffix(cur.String(), "<")
			nextRedirect := i+1 < len(rs) && rs[i+1] == '>'
			if prevRedirect || nextRedirect {
				cur.WriteRune(c)
				continue
			}
			flush()
			if i+1 < len(rs) && rs[i+1] == '&' {
				i++
			} else {
				segs = append(segs, "&")
			}
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return segs
}

// closingQuote returns the index of the quote that closes the one at rs[i], or the last
// index when it is never closed. Inside double quotes a backslash escapes the next rune and a
// substitution ($(…) or `…`) runs to its own end: its quotes and heredoc bodies do not close
// the string.
func closingQuote(rs []rune, i int) int {
	q := rs[i]
	for j := i + 1; j < len(rs); j++ {
		switch {
		case q == '"' && rs[j] == '\\':
			j++
		case q == '"' && rs[j] == '$' && j+1 < len(rs) && rs[j+1] == '(':
			j = closingParen(rs, j+1)
		case q == '"' && rs[j] == '`':
			j = closingBacktick(rs, j)
		case rs[j] == q:
			return j
		}
	}
	return len(rs) - 1
}

// closingParen returns the index of the ) that closes the ( at rs[i], or the last index when
// it is never closed. Quotes, substitutions, comments and heredoc bodies inside are skipped.
func closingParen(rs []rune, i int) int {
	depth := 0
	var heredocs []string
	for j := i; j < len(rs); j++ {
		c := rs[j]
		switch {
		case c == '\\':
			j++
		case c == '\'' || c == '"':
			j = closingQuote(rs, j)
		case c == '`':
			j = closingBacktick(rs, j)
		case c == '#' && j > i && strings.ContainsRune(" \t\n", rs[j-1]):
			for j+1 < len(rs) && rs[j+1] != '\n' {
				j++
			}
		case heredocAt(rs, j):
			delim, next := heredocDelimiter(rs, j+2)
			if delim != "" {
				heredocs = append(heredocs, delim)
			}
			j = next - 1
		case c == '\n':
			j = skipHeredocBodies(rs, j+1, heredocs) - 1
			heredocs = nil
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return j
			}
		}
	}
	return len(rs) - 1
}

// closingBacktick returns the index of the backtick that closes the one at rs[i], or the last
// index when it is never closed.
func closingBacktick(rs []rune, i int) int {
	for j := i + 1; j < len(rs); j++ {
		if rs[j] == '\\' {
			j++
		} else if rs[j] == '`' {
			return j
		}
	}
	return len(rs) - 1
}

// substitutionSegments returns the segments of every substitution ($(…) or `…`) in the text
// of a double-quoted string, each between "(" and ")".
func substitutionSegments(rs []rune) []string {
	var segs []string
	for j := 0; j < len(rs); j++ {
		switch {
		case rs[j] == '\\':
			j++
		case rs[j] == '$' && j+1 < len(rs) && rs[j+1] == '(':
			end := closingParen(rs, j+1)
			segs = append(segs, subshell(inside(rs, j+1, end, ')'))...)
			j = end
		case rs[j] == '`':
			end := closingBacktick(rs, j)
			segs = append(segs, subshell(inside(rs, j, end, '`'))...)
			j = end
		}
	}
	return segs
}

// inside returns the text between the opener at rs[open] and its closer at rs[end], as the
// closing* functions found it; an unterminated one (rs[end] is not its closer, or the opener
// is the last rune) runs to the end of rs.
func inside(rs []rune, open, end int, closer rune) []rune {
	if end > open && rs[end] == closer {
		return rs[open+1 : end]
	}
	return rs[open+1:]
}

// subshell returns the segments of a command that runs in a subshell, between "(" and ")".
func subshell(cmd []rune) []string {
	return append(append([]string{"("}, splitSegments(string(cmd))...), ")")
}

// heredocAt reports whether rs[i] starts a heredoc: `<<` that is neither `<<<` (a
// here-string) nor followed by a number (a shift, as in `$((1<<3))`).
func heredocAt(rs []rune, i int) bool {
	if rs[i] != '<' || i+1 >= len(rs) || rs[i+1] != '<' || (i > 0 && rs[i-1] == '<') || (i+2 < len(rs) && rs[i+2] == '<') {
		return false
	}
	delim, _ := heredocDelimiter(rs, i+2)
	return delim == "" || strings.Trim(delim, "0123456789") != ""
}

// heredocDelimiter reads the delimiter after `<<` starting at rs[i] (`<<-'EOF'`, `<< EOF`)
// and returns it with the index past it.
func heredocDelimiter(rs []rune, i int) (string, int) {
	if i < len(rs) && rs[i] == '-' {
		i++
	}
	for i < len(rs) && (rs[i] == ' ' || rs[i] == '\t') {
		i++
	}
	start := i
	for i < len(rs) && !strings.ContainsRune(" \t\n;&|()<>", rs[i]) {
		i++
	}
	return strings.Trim(string(rs[start:i]), `'"`), i
}

// skipHeredocBodies returns the index of the line after the bodies of the heredocs opened
// on the previous line; an unterminated body runs to the end.
func skipHeredocBodies(rs []rune, i int, delims []string) int {
	for _, d := range delims {
		for i < len(rs) {
			end := i
			for end < len(rs) && rs[end] != '\n' {
				end++
			}
			line := strings.TrimSpace(string(rs[i:end]))
			i = min(end+1, len(rs))
			if line == d {
				break
			}
		}
	}
	return i
}

// tokenize splits one segment into words, removing quotes. Whitespace inside quotes stays
// part of its word.
func tokenize(seg string) []string {
	var words []string
	var cur strings.Builder
	inWord := false
	rs := []rune(seg)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && i+1 < len(rs):
			i++
			if rs[i] == '\n' {
				if inWord {
					words, inWord = append(words, cur.String()), false
					cur.Reset()
				}
				continue
			}
			cur.WriteRune(rs[i])
			inWord = true
		case c == '\'' || c == '"':
			end := closingQuote(rs, i)
			cur.WriteString(string(inside(rs, i, end, c)))
			inWord = true
			i = end
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				words, inWord = append(words, cur.String()), false
				cur.Reset()
			}
		default:
			cur.WriteRune(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}
