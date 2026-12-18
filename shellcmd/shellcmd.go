// Package shellcmd reads shell commands for the hooks: whether one calls a Stratus approval
// endpoint.
package shellcmd

import (
	"path"
	"regexp"
	"strings"
)

// decisionPathRe matches a Stratus endpoint through which the user approves a plan, answers
// a question or hands it to the terminal.
var decisionPathRe = regexp.MustCompile(`/api/(flows|waits)/[^/\s"']+/(approve|answer|release)\b`)

// httpClients are the programs that can call such an endpoint.
var httpClients = map[string]bool{"curl": true, "wget": true, "http": true, "httpie": true, "xh": true, "nc": true}

// CallsDecisionEndpoint reports whether one segment of the shell command runs an HTTP client
// on a Stratus approval endpoint (/api/flows/<id>/approve, /api/waits/<id>/answer, …/release).
// Only the user approves, so phase_guard blocks such a command.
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
