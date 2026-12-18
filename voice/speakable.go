package voice

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// maxSpeakableRunes is the longest text read aloud for one text of a reply.
	// 1000 is also the most text a speech endpoint on the H200 accepts.
	maxSpeakableRunes = 1000
	// maxSpokenCodeRunes is the longest inline code read aloud.
	maxSpokenCodeRunes = 30
)

var (
	fenceRe       = regexp.MustCompile("^ {0,3}(```|~~~)")
	indentedRe    = regexp.MustCompile(`^( {4}|\t)`)
	blockMarkRe   = regexp.MustCompile(`^ {0,3}(#{1,6}|[-*+]|\d{1,9}[.)])\s+`)
	inlineCodeRe  = regexp.MustCompile("`[^`\n]*`")
	linkRe        = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	urlRe         = regexp.MustCompile(`https?://[^\s<>()]*[^\s<>().,;:!?'"]`)
	strongRe      = regexp.MustCompile(`\*\*(.+?)\*\*|__(.+?)__`)
	spaceBeforeRe = regexp.MustCompile(`\s+([.,;:!?])`)
)

// Speakable turns Markdown into text to read aloud: code blocks, tables, indented code and
// bare URLs are left out; headings, list items, bold and links become their plain text;
// inline code is kept only when short and not a path. Text over 1000 characters is cut at
// the last sentence end before that.
func Speakable(markdown string) string {
	var kept []string
	inFence := false
	for _, line := range strings.Split(markdown, "\n") {
		if fenceRe.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence || indentedRe.MatchString(line) || isTableLine(line) {
			continue
		}
		kept = append(kept, blockMarkRe.ReplaceAllString(line, ""))
	}
	text := strings.Join(kept, "\n")
	text = inlineCodeRe.ReplaceAllStringFunc(text, spokenCode)
	text = linkRe.ReplaceAllString(text, "$1")
	text = urlRe.ReplaceAllString(text, "")
	text = strongRe.ReplaceAllString(text, "$1$2")
	text = strings.Join(strings.Fields(text), " ")
	return cutAtSentenceEnd(spaceBeforeRe.ReplaceAllString(text, "$1"))
}

func isTableLine(line string) bool {
	t := strings.TrimSpace(line)
	return len(t) >= 2 && strings.HasPrefix(t, "|") && strings.HasSuffix(t, "|")
}

// spokenCode returns the content of an inline code span, or "" for a path or a long span.
func spokenCode(span string) string {
	code := strings.Trim(span, "`")
	if strings.Contains(code, "/") || utf8.RuneCountInString(code) > maxSpokenCodeRunes {
		return ""
	}
	return code
}

// cutAtSentenceEnd cuts text with collapsed whitespace that is over maxSpeakableRunes at the
// last sentence end before that, or at the limit when no sentence ends before it.
func cutAtSentenceEnd(text string) string {
	runes := []rune(text)
	if len(runes) <= maxSpeakableRunes {
		return text
	}
	for i := maxSpeakableRunes - 1; i > 0; i-- {
		if strings.ContainsRune(".!?", runes[i]) && runes[i+1] == ' ' {
			return string(runes[:i+1])
		}
	}
	return strings.TrimSpace(string(runes[:maxSpeakableRunes]))
}
