package flow

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// PathKind classifies a file by its role in the Superpowers flow.
type PathKind int

const (
	PathNone PathKind = iota
	PathDesign
	PathPlan
	PathLedger
)

var (
	designPathRe = regexp.MustCompile(`^docs/superpowers/specs/[^/]+\.md$`)
	planPathRe   = regexp.MustCompile(`^docs/superpowers/plans/[^/]+\.md$`)
	ledgerPathRe = regexp.MustCompile(`^\.superpowers/sdd/[^/]+/progress\.md$`)

	taskHeadingRe = regexp.MustCompile(`^#{2,4}\s+Task\s+(\d+)\s*[:.]\s*(.+?)\s*$`)
	fenceRe       = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	ledgerHeadRe  = regexp.MustCompile(`^# SDD ledger\s+[—-]\s+plan:\s*(.+?)\s*$`)
	completeRe    = regexp.MustCompile(`(?m)^Task\s+(\d+):\s*complete\b(?:\s*\(commits\s+([0-9a-f]{4,40}\.\.[0-9a-f]{4,40}))?`)
	refRe         = regexp.MustCompile(`docs/superpowers/(?:specs|plans)/[^/\s"'` + "`" + `()<>]+\.md`)

	// difficultyLineRe matches `**Náročnosť:** <level> — <reason>`, with the
	// colon inside or outside the bold and an optional list marker. Group 1 is
	// the level word, group 2 the reason.
	difficultyLineRe = regexp.MustCompile(`(?i)^\s*(?:[-*]\s+)?\*\*(?:Náročnosť|Narocnost|Difficulty)(?::\*\*|\*\*:)\s*(\p{L}+)\s*(?:[—–-]\s*(.*?))?\s*$`)
)

var pathMarkers = []string{"docs/superpowers/", ".superpowers/sdd/"}

// ClassifyPath reports which Superpowers file p is and its repo-relative path.
// p may be absolute or relative and may use backslashes. Anything else gives
// PathNone and "".
func ClassifyPath(p string) (PathKind, string) {
	p = strings.ReplaceAll(p, `\`, "/")
	start := -1
	for _, m := range pathMarkers {
		for i := strings.LastIndex(p, m); i >= 0; i = strings.LastIndex(p[:i], m) {
			if i == 0 || p[i-1] == '/' {
				if i > start {
					start = i
				}
				break
			}
		}
	}
	if start < 0 {
		return PathNone, ""
	}
	rel := p[start:]
	switch {
	case designPathRe.MatchString(rel):
		return PathDesign, rel
	case planPathRe.MatchString(rel):
		return PathPlan, rel
	case ledgerPathRe.MatchString(rel):
		return PathLedger, rel
	}
	return PathNone, ""
}

// PlanTask is one `### Task N: <name>` heading of a Superpowers plan.
type PlanTask struct {
	Index int
	Title string
	// Difficulty is the level the plan states for the task, "" when it states
	// none (or one that is not a known word).
	Difficulty       Difficulty
	DifficultyReason string
}

// ParsePlanTasks lists the task headings of a plan in document order, leaving
// out headings inside fenced code blocks. When a task number repeats, the
// first heading wins and dups lists the number once. A task's difficulty is
// the first level line between its heading and the next task heading, outside
// code blocks.
func ParsePlanTasks(md string) (tasks []PlanTask, dups []int) {
	tasks = []PlanTask{}
	seen := map[int]bool{}
	cur := -1   // index in tasks of the task whose heading was read last, -1 for none
	fence := "" // the fence of the open code block, "" outside one
	for _, line := range strings.Split(normalizeNewlines(md), "\n") {
		if f := fenceRe.FindStringSubmatch(line); f != nil {
			switch {
			case fence == "":
				fence = f[1]
			case f[1][0] == fence[0] && len(f[1]) >= len(fence) && strings.TrimSpace(line[len(f[0]):]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		m := taskHeadingRe.FindStringSubmatch(line)
		if m == nil {
			if d := difficultyLineRe.FindStringSubmatch(line); d != nil && cur >= 0 && tasks[cur].Difficulty == "" {
				if level, ok := ParseDifficulty(d[1]); ok {
					tasks[cur].Difficulty, tasks[cur].DifficultyReason = level, d[2]
				}
			}
			continue
		}
		cur = -1
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		if seen[n] {
			if !slices.Contains(dups, n) {
				dups = append(dups, n)
			}
			continue
		}
		seen[n] = true
		tasks = append(tasks, PlanTask{Index: n, Title: m[2]})
		cur = len(tasks) - 1
	}
	return tasks, dups
}

// Ledger is the parsed progress file of a subagent-driven run.
type Ledger struct {
	PlanPath string
	// Done maps a completed task number to "<base7>..<head7>", or "" when the
	// completion line names no commits.
	Done    map[int]string
	Rulings []string
	// Valid is true when the first line is the SDD ledger header.
	Valid bool
}

// ParseLedger reads a ledger tolerantly: it never fails, and completion lines
// are collected even when the header is not a ledger header.
func ParseLedger(md string) Ledger {
	md = normalizeNewlines(md)
	l := Ledger{Done: map[int]string{}}
	first, _, _ := strings.Cut(md, "\n")
	if m := ledgerHeadRe.FindStringSubmatch(first); m != nil {
		l.Valid = true
		l.PlanPath = m[1]
	}
	for _, m := range completeRe.FindAllStringSubmatch(md, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		l.Done[n] = m[2]
	}
	for _, line := range strings.Split(md, "\n") {
		if strings.Contains(line, "Ruling:") {
			l.Rulings = append(l.Rulings, strings.TrimSpace(line))
		}
	}
	return l
}

// RefsIn returns the repo-relative spec and plan paths mentioned in text,
// deduplicated, in order of first appearance.
func RefsIn(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range refRe.FindAllString(text, -1) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// FinishOutcome says how a Bash command ends a branch: "pr", "merged",
// "discarded", or "" when it is none of those.
func FinishOutcome(command string) string {
	for _, tokens := range splitCommands(command) {
		if out := finishOutcomeOf(tokens); out != "" {
			return out
		}
	}
	return ""
}

func finishOutcomeOf(t []string) string {
	if len(t) == 0 {
		return ""
	}
	switch t[0] {
	case "gh":
		if len(t) >= 3 && t[1] == "pr" && t[2] == "create" {
			return "pr"
		}
	case "git":
		i := 1
		for i < len(t) && strings.HasPrefix(t[i], "-") {
			if t[i] == "-C" || t[i] == "-c" {
				i++ // skip the option's value
			}
			i++
		}
		if i >= len(t) {
			return ""
		}
		args := t[i+1:]
		switch t[i] {
		case "merge":
			for _, a := range args {
				if a == "--abort" || a == "--continue" || a == "--quit" {
					return ""
				}
			}
			return "merged"
		case "branch":
			for _, a := range args {
				if a == "-D" {
					return "discarded"
				}
			}
		}
	}
	return ""
}

// splitCommands splits a shell line into simple commands (on && || ; | and
// newlines) and each into whitespace-separated words, honouring quotes.
func splitCommands(s string) [][]string {
	var cmds [][]string
	var cur []string
	var word strings.Builder
	inWord := false
	var quote rune
	flushWord := func() {
		if inWord {
			cur = append(cur, word.String())
			word.Reset()
			inWord = false
		}
	}
	flushCmd := func() {
		flushWord()
		if len(cur) > 0 {
			cmds = append(cmds, cur)
			cur = nil
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inWord = true
		case r == ' ' || r == '\t' || r == '\r':
			flushWord()
		case r == '&' || r == '|' || r == ';' || r == '\n':
			flushCmd()
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	flushCmd()
	return cmds
}

func normalizeNewlines(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}
