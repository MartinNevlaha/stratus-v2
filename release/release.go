// Package release recognises shell commands that publish work: a push, a merge into the
// main branch, a pull request merge or a deploy. The release_guard hook holds them for
// the user's approval.
package release

import (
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

// Detect reports which release command the shell command holds, and the segment of it that
// does: "" when there is none. branch is the branch checked out where the command runs;
// deploy lists the command prefixes (for example "make release") that deploy.
func Detect(command, branch string, deploy []string) (Kind, string) {
	var kind Kind
	var segment string
	eachRelease(command, branch, deploy, func(k Kind, seg string) bool {
		kind, segment = k, seg
		return false
	})
	return kind, segment
}

// DetectAll reports every kind of release command the shell command holds, in order and
// without duplicates; nil when there is none. Its arguments are those of Detect.
func DetectAll(command, branch string, deploy []string) []Kind {
	var kinds []Kind
	eachRelease(command, branch, deploy, func(k Kind, _ string) bool {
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

// eachRelease calls fn with the kind and text of every release segment of command, in
// order, until fn returns false. A checkout or switch carries the branch to the segments
// after it.
func eachRelease(command, branch string, deploy []string, fn func(Kind, string) bool) {
	onMain := branch == "main" || branch == "master"
	for _, seg := range splitSegments(command) {
		words := tokenize(seg)
		words = skipLeading(words)
		if len(words) == 0 {
			continue
		}
		var kind Kind
		switch path.Base(words[0]) {
		case "git":
			sub, args := gitSubcommand(words[1:])
			switch sub {
			case "push":
				kind = Push
			case "merge":
				if onMain && !hasAny(args, "--abort", "--continue") {
					kind = MergeMain
				}
			case "checkout", "switch":
				if target, ok := firstPositional(args); ok {
					onMain = target == "main" || target == "master"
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

// assignRe matches a leading VAR=value assignment.
var assignRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// keywords start a command without being it (`if x; then git push`, `{ git push; }`).
var keywords = map[string]bool{
	"then": true, "do": true, "else": true, "{": true, "!": true, "time": true, "exec": true,
	"if": true, "elif": true, "while": true, "until": true,
}

// wrappers run the rest of their line as a command. The value is the short options that
// take a separate argument (`sudo -u me`, `env -u VAR`, `timeout -s KILL`).
var wrappers = map[string]string{"sudo": "ugChprtUT", "env": "uCS", "timeout": "ks", "nohup": "", "command": ""}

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

// gitSubcommand reads git's global options and returns the subcommand and its arguments.
func gitSubcommand(words []string) (string, []string) {
	for i := 0; i < len(words); i++ {
		switch w := words[i]; {
		case w == "-C" || w == "-c" || w == "--git-dir" || w == "--work-tree" || w == "--namespace":
			i++
		case strings.HasPrefix(w, "-"):
		default:
			return w, words[i+1:]
		}
	}
	return "", nil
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
			i = end
		case c == '#' && (cur.Len() == 0 || strings.HasSuffix(cur.String(), " ") || strings.HasSuffix(cur.String(), "\t")):
			for i+1 < len(rs) && rs[i+1] != '\n' {
				i++
			}
		case c == '<' && i+1 < len(rs) && rs[i+1] == '<' && (i == 0 || rs[i-1] != '<') && (i+2 >= len(rs) || rs[i+2] != '<'):
			delim, next := heredocDelimiter(rs, i+2)
			// A numeric word is a shift (`$((1<<3))`), not a delimiter; `<<<` is a here-string.
			if delim != "" && strings.Trim(delim, "0123456789") != "" {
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
			}
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return segs
}

// closingQuote returns the index of the quote that closes the one at rs[i], or the last
// index when it is never closed. Backslash escapes inside double quotes.
func closingQuote(rs []rune, i int) int {
	q := rs[i]
	for j := i + 1; j < len(rs); j++ {
		if q == '"' && rs[j] == '\\' {
			j++
			continue
		}
		if rs[j] == q {
			return j
		}
	}
	return len(rs) - 1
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
			inner := rs[i+1 : end]
			if end == len(rs)-1 && rs[end] != c {
				inner = rs[i+1:]
			}
			cur.WriteString(string(inner))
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
