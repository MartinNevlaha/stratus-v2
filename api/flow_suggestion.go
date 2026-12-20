package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	insightllm "github.com/MartinNevlaha/stratus-v2/internal/insight/llm"
)

const (
	// lessonHeading is the CLAUDE.md section the added lessons collect under.
	lessonHeading = "## Poučenia z flowov"
	// maxLessonLength is the longest lesson, in characters.
	maxLessonLength = 300
	// minRepeats is how often a denial or a finding must come back to be worth a lesson.
	minRepeats = 2
	// lessonAskTimeout bounds the one LLM call that words a lesson.
	lessonAskTimeout = 60 * time.Second
	// maxDenialEvents is how many recent denial events are looked through when a flow ends.
	maxDenialEvents = 1000
)

const lessonSystemPrompt = `You read the repeated review findings and the repeated blocked tool calls of one finished development flow. ` +
	`Write at most one instruction for the project's CLAUDE.md that would have prevented them: a single sentence of up to 300 characters, ` +
	`in the language of the findings. Answer exactly "KIND: claude_md", "KIND: rule" or "KIND: hook" on the first line ` +
	`(rule when it applies only to some files, hook when it must hold every time) and the sentence on the second line. ` +
	`Answer NONE when nothing repeats.`

// denialGroup is one kind of blocked tool call that came back several times in a flow.
type denialGroup struct {
	Hook, AgentType, Reason string
	Count                   int
}

// repeatedDenials groups the hook_denial events of the flow's sessions by hook, agent type and
// reason, keeps the groups that came back at least twice and puts the most frequent first.
func repeatedDenials(events []db.Event, sessions []string) []denialGroup {
	own := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		own[s] = true
	}
	var groups []*denialGroup
	index := map[denialGroup]*denialGroup{}
	for _, e := range events {
		if sess, _ := e.Refs["session_id"].(string); !own[sess] {
			continue
		}
		key := denialGroup{}
		key.Hook, _ = e.Refs["hook"].(string)
		key.AgentType, _ = e.Refs["agent_type"].(string)
		key.Reason, _ = e.Refs["reason"].(string)
		g := index[key]
		if g == nil {
			g = &denialGroup{Hook: key.Hook, AgentType: key.AgentType, Reason: key.Reason}
			index[key] = g
			groups = append(groups, g)
		}
		g.Count++
	}
	var out []denialGroup
	for _, g := range groups {
		if g.Count >= minRepeats {
			out = append(out, *g)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}

// suggestFor builds the one lesson of a flow, or nil when nothing came back often enough. With
// ask (the LLM) it words the lesson from the denials and the review findings; without it, or when
// ask fails or answers something unusable, the most frequent denial becomes the lesson.
func suggestFor(denials []denialGroup, findings []string, ask func(system, user string) (string, error)) *flow.Suggestion {
	if len(denials) == 0 && len(findings) < minRepeats {
		return nil
	}
	if ask != nil {
		answer, err := ask(lessonSystemPrompt, lessonPrompt(denials, findings))
		switch {
		case err != nil:
			log.Printf("flow lesson: ask the LLM: %v", err)
		default:
			kind, text, none, ok := parseLessonAnswer(answer)
			if none {
				return nil
			}
			if ok {
				return &flow.Suggestion{Kind: kind, Text: text, Why: "Z opakovaných nálezov Kontroly a zamietnutí hookov.", Status: "open"}
			}
		}
	}
	if len(denials) == 0 {
		return nil
	}
	top := denials[0]
	who := top.AgentType
	if who == "" {
		who = "Relácia"
	}
	text := lessonLine(who+": "+top.Reason, maxLessonLength)
	if text == "" {
		return nil
	}
	return &flow.Suggestion{
		Kind: "claude_md", Text: text,
		Why:    fmt.Sprintf("Zablokované %d× počas flowu (%s).", top.Count, top.Hook),
		Status: "open",
	}
}

func lessonPrompt(denials []denialGroup, findings []string) string {
	var b strings.Builder
	if len(denials) > 0 {
		b.WriteString("Blocked tool calls (hook, agent, times, reason):\n")
		for i, d := range denials {
			if i == 5 {
				break
			}
			fmt.Fprintf(&b, "- %s, %s, %d×, %s\n", d.Hook, d.AgentType, d.Count, lessonLine(d.Reason, maxLessonLength))
		}
	}
	if len(findings) > 0 {
		b.WriteString("Review findings:\n")
		for i, f := range findings {
			if i == 20 {
				break
			}
			b.WriteString("- " + lessonLine(f, maxLessonLength) + "\n")
		}
	}
	return b.String()
}

var lessonKindRe = regexp.MustCompile(`(?i)^KIND:\s*(claude_md|rule|hook)\s*$`)

// parseLessonAnswer reads the LLM's answer: none for NONE, else the kind and the one-line
// sentence; ok is false for anything else.
func parseLessonAnswer(answer string) (kind, text string, none, ok bool) {
	answer = strings.TrimSpace(answer)
	if strings.EqualFold(strings.TrimRight(answer, ". \t"), "NONE") {
		return "", "", true, false
	}
	lines := strings.Split(answer, "\n")
	m := lessonKindRe.FindStringSubmatch(strings.TrimSpace(lines[0]))
	if m == nil {
		return "", "", false, false
	}
	text = lessonLine(strings.Join(lines[1:], " "), maxLessonLength)
	if text == "" {
		return "", "", false, false
	}
	return strings.ToLower(m[1]), text, false, true
}

// lessonLine turns text from an LLM or a hook into a single line of at most max characters: control
// characters and line breaks become spaces, runs of spaces collapse and the ends are trimmed.
func lessonLine(text string, max int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, text)
	return strings.TrimSpace(truncateRunes(strings.Join(strings.Fields(text), " "), max))
}

// truncateRunes cuts s to at most n characters, never inside one.
func truncateRunes(s string, n int) string {
	if n < 0 {
		n = 0
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// appendLesson adds "- <text>" to the lessons section of <root>/CLAUDE.md. The text is cut to one
// line of at most 300 characters, so it cannot start a heading or a second line. The section is
// created at the end when it is missing and the file when it does not exist; the rest of the file
// and its mode stay as they are. The file is replaced through a temp file in the same directory, so
// a crash leaves the old one whole; a CLAUDE.md that is a symlink is written at its target.
func appendLesson(root, text string) error {
	if root == "" {
		return fmt.Errorf("append lesson: the project root is unknown")
	}
	text = lessonLine(text, maxLessonLength)
	if text == "" {
		return fmt.Errorf("append lesson: the text is empty")
	}
	bullet := "- " + text
	path := filepath.Join(root, "CLAUDE.md")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("append lesson: read CLAUDE.md: %w", err)
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := writeFileAtomic(path, []byte(withLesson(string(raw), bullet)), mode); err != nil {
		return fmt.Errorf("append lesson: write CLAUDE.md: %w", err)
	}
	return nil
}

// writeFileAtomic writes data to a temp file next to path and renames it over path.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

// withLesson returns content with the bullet at the end of the lessons section.
func withLesson(content, bullet string) string {
	lines := strings.Split(content, "\n")
	heading := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == lessonHeading {
			heading = i
			break
		}
	}
	if heading < 0 {
		sep := "\n"
		switch {
		case content == "":
			sep = ""
		case !strings.HasSuffix(content, "\n"):
			sep = "\n\n"
		}
		return content + sep + lessonHeading + "\n\n" + bullet + "\n"
	}
	end := len(lines)
	for i := heading + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "#") {
			end = i
			break
		}
	}
	last := heading
	for i := heading + 1; i < end; i++ {
		if strings.TrimSpace(lines[i]) != "" {
			last = i
		}
	}
	insert := []string{bullet}
	if last == heading {
		insert = []string{"", bullet}
	}
	out := append([]string{}, lines[:last+1]...)
	out = append(out, insert...)
	out = append(out, lines[last+1:]...)
	return strings.Join(out, "\n")
}

// lessonAsker adapts the shared LLM client to the one question the lesson builder asks; it is nil
// without a client.
func (s *Server) lessonAsker() func(system, user string) (string, error) {
	c := s.llmClient
	if c == nil {
		return nil
	}
	return func(system, user string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), lessonAskTimeout)
		defer cancel()
		resp, err := c.Complete(ctx, insightllm.CompletionRequest{
			SystemPrompt: system,
			Messages:     []insightllm.Message{{Role: "user", Content: user}},
			MaxTokens:    300,
		})
		if err != nil {
			return "", fmt.Errorf("complete: %w", err)
		}
		return resp.Content, nil
	}
}

// suggestLesson proposes one lesson for the ended flow from the denials of its sessions and the
// findings of its reviews. It runs in the background and only logs what goes wrong.
func (s *Server) suggestLesson(id string, sessions []string) {
	events, err := s.db.SearchEvents(db.SearchEventsInput{Type: "hook_denial", Limit: maxDenialEvents})
	if err != nil {
		log.Printf("flow %s: search denials for a lesson: %v", id, err)
	}
	findings, err := s.db.FlowFindings(id)
	if err != nil {
		log.Printf("flow %s: read review findings for a lesson: %v", id, err)
	}
	sug := suggestFor(repeatedDenials(events, sessions), findings, s.lessonAsker())
	if sug == nil {
		return
	}
	if _, err := s.flows.SetSuggestion(id, *sug); err != nil {
		log.Printf("flow %s: store the lesson: %v", id, err)
	}
}

// handleFlowSuggestion adds the flow's open suggestion to the project's CLAUDE.md or dismisses
// it. Nothing is written for a dismissal, and a failed write leaves the suggestion open.
func (s *Server) handleFlowSuggestion(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if !decodeFlowBody(w, r, &in) {
		return
	}
	if in.Action != "add" && in.Action != "dismiss" {
		jsonErr(w, http.StatusBadRequest, `action must be "add" or "dismiss"`)
		return
	}
	id := r.PathValue("id")
	// The open → added transition and the write are one step: a second request finds it resolved.
	s.suggestMu.Lock()
	defer s.suggestMu.Unlock()
	f, err := s.flows.Get(id)
	if err != nil {
		flowError(w, "get flow", err)
		return
	}
	if f.Suggestion == nil || f.Suggestion.Status != "open" {
		jsonErr(w, http.StatusConflict, "flow nemá otvorený návrh")
		return
	}
	status := "dismissed"
	if in.Action == "add" {
		if err := appendLesson(s.projectRoot, f.Suggestion.Text); err != nil {
			log.Printf("flows: add the lesson of %s: %v", id, err)
			jsonErr(w, http.StatusInternalServerError, "Zápis do CLAUDE.md zlyhal.")
			return
		}
		status = "added"
	}
	f, err = s.flows.ResolveSuggestion(id, status)
	if err != nil {
		flowError(w, "resolve suggestion", err)
		return
	}
	json200(w, withoutContents(f))
}
