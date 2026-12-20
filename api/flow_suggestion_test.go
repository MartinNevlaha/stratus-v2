package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

func denialEvent(session, hook, agent, reason string) db.Event {
	return db.Event{Type: "hook_denial", Refs: map[string]any{
		"session_id": session, "hook": hook, "agent_type": agent, "reason": reason,
	}}
}

func TestRepeatedDenials_GroupsWithinTheFlowsSessions(t *testing.T) {
	var events []db.Event
	for i := 0; i < 3; i++ {
		events = append(events, denialEvent("s1", "phase_guard", "navrh-a-plan", "R"))
	}
	events = append(events, denialEvent("s1", "agent_guard", "", "other"))
	for i := 0; i < 5; i++ {
		events = append(events, denialEvent("foreign", "phase_guard", "kontrola", "F"))
	}

	got := repeatedDenials(events, []string{"s1"})

	if len(got) != 1 {
		t.Fatalf("groups = %+v, want 1", got)
	}
	want := denialGroup{Hook: "phase_guard", AgentType: "navrh-a-plan", Reason: "R", Count: 3}
	if got[0] != want {
		t.Errorf("group = %+v, want %+v", got[0], want)
	}
}

func TestRepeatedDenials_MostFrequentFirst(t *testing.T) {
	var events []db.Event
	for i := 0; i < 2; i++ {
		events = append(events, denialEvent("s1", "h", "a", "two"))
	}
	for i := 0; i < 4; i++ {
		events = append(events, denialEvent("s1", "h", "a", "four"))
	}
	got := repeatedDenials(events, []string{"s1"})
	if len(got) != 2 || got[0].Reason != "four" || got[1].Reason != "two" {
		t.Errorf("groups = %+v", got)
	}
}

func TestSuggestFor_NothingRepeatedIsNil(t *testing.T) {
	called := false
	ask := func(string, string) (string, error) { called = true; return "KIND: claude_md\nx", nil }
	if got := suggestFor(nil, []string{"[must_fix] only one"}, ask); got != nil {
		t.Errorf("suggestion = %+v, want nil", got)
	}
	if called {
		t.Error("the LLM was asked although nothing repeated")
	}
}

func TestSuggestFor_FallbackUsesTheMostFrequentDenial(t *testing.T) {
	denials := []denialGroup{
		{Hook: "phase_guard", AgentType: "navrh-a-plan", Reason: "writes only Markdown under docs/", Count: 5},
		{Hook: "agent_guard", Reason: "less", Count: 2},
	}
	got := suggestFor(denials, nil, nil)
	if got == nil {
		t.Fatal("suggestion = nil")
	}
	want := flow.Suggestion{
		Kind: "claude_md", Text: "navrh-a-plan: writes only Markdown under docs/",
		Why: "Zablokované 5× počas flowu (phase_guard).", Status: "open",
	}
	if *got != want {
		t.Errorf("suggestion = %+v, want %+v", *got, want)
	}
}

func TestSuggestFor_FallbackNamesASessionWithoutAnAgentType(t *testing.T) {
	got := suggestFor([]denialGroup{{Hook: "phase_guard", Reason: "no writes", Count: 2}}, nil, nil)
	if got == nil || got.Text != "Relácia: no writes" {
		t.Errorf("suggestion = %+v", got)
	}
}

func TestSuggestFor_ParsesTheLLMAnswer(t *testing.T) {
	findings := []string{"[must_fix] a", "[should_fix] b"}
	var gotUser string
	ask := func(system, user string) (string, error) {
		gotUser = user
		return "KIND: rule\nV balíku api obaľ každú chybu kontextom.\n", nil
	}
	got := suggestFor(nil, findings, ask)
	if got == nil {
		t.Fatal("suggestion = nil")
	}
	want := flow.Suggestion{
		Kind: "rule", Text: "V balíku api obaľ každú chybu kontextom.",
		Why: "Z opakovaných nálezov Kontroly a zamietnutí hookov.", Status: "open",
	}
	if *got != want {
		t.Errorf("suggestion = %+v, want %+v", *got, want)
	}
	if !strings.Contains(gotUser, "[must_fix] a") {
		t.Errorf("the findings did not reach the LLM: %q", gotUser)
	}
}

func TestSuggestFor_LLMNoneIsNil(t *testing.T) {
	ask := func(string, string) (string, error) { return " NONE \n", nil }
	denials := []denialGroup{{Hook: "h", Reason: "r", Count: 3}}
	if got := suggestFor(denials, nil, ask); got != nil {
		t.Errorf("suggestion = %+v, want nil", got)
	}
}

func TestSuggestFor_LLMGarbageOrErrorFallsBack(t *testing.T) {
	denials := []denialGroup{{Hook: "phase_guard", AgentType: "kontrola", Reason: "no writes", Count: 3}}
	answers := map[string]func(string, string) (string, error){
		"garbage":      func(string, string) (string, error) { return "I think you should…", nil },
		"unknown kind": func(string, string) (string, error) { return "KIND: poem\nroses", nil },
		"no sentence":  func(string, string) (string, error) { return "KIND: rule\n", nil },
		"error":        func(string, string) (string, error) { return "", errors.New("down") },
	}
	for name, ask := range answers {
		got := suggestFor(denials, nil, ask)
		if got == nil || got.Text != "kontrola: no writes" || got.Why != "Zablokované 3× počas flowu (phase_guard)." {
			t.Errorf("%s: suggestion = %+v", name, got)
		}
	}
}

func TestSuggestFor_FindingsOnlyWithoutAnLLMIsNil(t *testing.T) {
	if got := suggestFor(nil, []string{"[must_fix] a", "[must_fix] b"}, nil); got != nil {
		t.Errorf("suggestion = %+v, want nil", got)
	}
}

// suggestionServer returns a flow route server whose project root is a temp dir, and an
// ended flow carrying an open suggestion.
func suggestionServer(t *testing.T, text string) (*Server, http.Handler, string, string) {
	t.Helper()
	s, h := flowTestServer(t)
	s.projectRoot = t.TempDir()
	w := doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"x","session_id":"s1","steps":["plan"]}`)
	f := decodeFlow(t, w)
	if w = doFlow(h, "POST", "/api/flows/"+f.ID+"/close", ""); w.Code != 200 {
		t.Fatalf("close = %d %s", w.Code, w.Body.String())
	}
	if _, err := s.flows.SetSuggestion(f.ID, flow.Suggestion{Kind: "claude_md", Text: text, Why: "w", Status: "open"}); err != nil {
		t.Fatalf("SetSuggestion: %v", err)
	}
	return s, h, f.ID, s.projectRoot
}

func TestSuggestion_AddAppendsOneBulletUnderTheHeading(t *testing.T) {
	s, h, id, root := suggestionServer(t, "first lesson")
	claude := filepath.Join(root, "CLAUDE.md")
	if err := os.WriteFile(claude, []byte("# Project\n\nSome text.\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	w := doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"add"}`)
	if w.Code != 200 {
		t.Fatalf("add = %d %s", w.Code, w.Body.String())
	}
	if got := decodeFlow(t, w).Suggestion; got == nil || got.Status != "added" {
		t.Errorf("suggestion = %+v", got)
	}
	b, _ := os.ReadFile(claude)
	want := "# Project\n\nSome text.\n\n## Poučenia z flowov\n\n- first lesson\n"
	if string(b) != want {
		t.Errorf("CLAUDE.md = %q, want %q", b, want)
	}
	if st, _ := os.Stat(claude); st.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640 kept", st.Mode().Perm())
	}

	// A second flow adds a bullet under the same heading, which is not the last section.
	if err := os.WriteFile(claude, append(b, []byte("\n## Other\n\nmore\n")...), 0o640); err != nil {
		t.Fatal(err)
	}
	w2 := doFlow(h, "POST", "/api/flows", `{"title":"Second","reason":"x","session_id":"s2","steps":["plan"]}`)
	id2 := decodeFlow(t, w2).ID
	doFlow(h, "POST", "/api/flows/"+id2+"/close", "")
	if _, err := s.flows.SetSuggestion(id2, flow.Suggestion{Kind: "claude_md", Text: "second lesson", Status: "open"}); err != nil {
		t.Fatal(err)
	}
	if w = doFlow(h, "POST", "/api/flows/"+id2+"/suggestion", `{"action":"add"}`); w.Code != 200 {
		t.Fatalf("second add = %d %s", w.Code, w.Body.String())
	}
	b, _ = os.ReadFile(claude)
	want = "# Project\n\nSome text.\n\n## Poučenia z flowov\n\n- first lesson\n- second lesson\n\n## Other\n\nmore\n"
	if string(b) != want {
		t.Errorf("CLAUDE.md = %q, want %q", b, want)
	}
	if n := strings.Count(string(b), "## Poučenia z flowov"); n != 1 {
		t.Errorf("heading appears %d times", n)
	}
}

func TestSuggestion_AddCreatesClaudeMD(t *testing.T) {
	_, h, id, root := suggestionServer(t, "lesson")
	if w := doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"add"}`); w.Code != 200 {
		t.Fatalf("add = %d %s", w.Code, w.Body.String())
	}
	claude := filepath.Join(root, "CLAUDE.md")
	b, err := os.ReadFile(claude)
	if err != nil || string(b) != "## Poučenia z flowov\n\n- lesson\n" {
		t.Errorf("CLAUDE.md = %q, %v", b, err)
	}
	if st, _ := os.Stat(claude); st.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want 0644", st.Mode().Perm())
	}
}

func TestSuggestion_DismissWritesNothing(t *testing.T) {
	_, h, id, root := suggestionServer(t, "lesson")
	claude := filepath.Join(root, "CLAUDE.md")
	orig := "# Project\n"
	if err := os.WriteFile(claude, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	w := doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"dismiss"}`)
	if w.Code != 200 {
		t.Fatalf("dismiss = %d %s", w.Code, w.Body.String())
	}
	if got := decodeFlow(t, w).Suggestion; got == nil || got.Status != "dismissed" {
		t.Errorf("suggestion = %+v", got)
	}
	if b, _ := os.ReadFile(claude); string(b) != orig {
		t.Errorf("CLAUDE.md = %q, want it untouched", b)
	}
}

func TestSuggestion_Refusals(t *testing.T) {
	_, h, id, root := suggestionServer(t, "lesson")
	if w := doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"x"}`); w.Code != 400 {
		t.Errorf("unknown action = %d, want 400", w.Code)
	}
	if w := doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"add"}`); w.Code != 200 {
		t.Fatalf("add = %d", w.Code)
	}
	w := doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"add"}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "flow nemá otvorený návrh") {
		t.Errorf("second add = %d %s, want 409", w.Code, w.Body.String())
	}
	b, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if n := strings.Count(string(b), "- lesson"); n != 1 {
		t.Errorf("lesson written %d times", n)
	}

	w = doFlow(h, "POST", "/api/flows", `{"title":"Plain","reason":"x","session_id":"s9","steps":["plan"]}`)
	plain := decodeFlow(t, w).ID
	if w = doFlow(h, "POST", "/api/flows/"+plain+"/suggestion", `{"action":"add"}`); w.Code != 409 {
		t.Errorf("flow without a suggestion = %d, want 409", w.Code)
	}
	if w = doFlow(h, "POST", "/api/flows/nope/suggestion", `{"action":"add"}`); w.Code != 404 {
		t.Errorf("unknown flow = %d, want 404", w.Code)
	}
}

func TestSuggestion_ConcurrentAddAppendsOnce(t *testing.T) {
	_, h, id, root := suggestionServer(t, "once only")
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"add"}`).Code
		}()
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == 200 {
			ok++
		} else if c != 409 {
			t.Errorf("code = %d", c)
		}
	}
	if ok != 1 {
		t.Errorf("%d requests succeeded, want 1", ok)
	}
	b, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if n := strings.Count(string(b), "- once only"); n != 1 {
		t.Errorf("lesson written %d times: %q", n, b)
	}
}

func TestSuggestion_WriteFailureLeavesItOpen(t *testing.T) {
	s, h, id, root := suggestionServer(t, "lesson")
	// A directory named CLAUDE.md cannot be read or written as a file.
	if err := os.Mkdir(filepath.Join(root, "CLAUDE.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := doFlow(h, "POST", "/api/flows/"+id+"/suggestion", `{"action":"add"}`)
	if w.Code != 500 {
		t.Fatalf("add = %d %s, want 500", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Zápis do CLAUDE.md zlyhal.") || strings.Contains(w.Body.String(), root) {
		t.Errorf("body = %s, want the short message without the path", w.Body.String())
	}
	f, err := s.flows.Get(id)
	if err != nil || f.Suggestion == nil || f.Suggestion.Status != "open" {
		t.Errorf("flow = %+v, %v; want the suggestion still open", f, err)
	}
}

func TestAppendLesson_KeepsItToOneSafeLine(t *testing.T) {
	root := t.TempDir()
	hostile := "line one\n## Injected heading\r\n\t- second\x00 bullet\x1b[31m " + strings.Repeat("ž", 400)
	if err := appendLesson(root, hostile); err != nil {
		t.Fatalf("appendLesson: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) != 3 || lines[0] != "## Poučenia z flowov" || lines[1] != "" {
		t.Fatalf("lines = %q", lines)
	}
	bullet := lines[2]
	if !strings.HasPrefix(bullet, "- line one ## Injected heading") {
		t.Errorf("bullet = %q", bullet)
	}
	if n := utf8.RuneCountInString(strings.TrimPrefix(bullet, "- ")); n != 300 {
		t.Errorf("text has %d runes, want 300", n)
	}
	for _, r := range bullet {
		if r < ' ' || r == 0x7f {
			t.Errorf("control character %q kept", r)
		}
	}
	if !utf8.ValidString(bullet) {
		t.Error("cut inside a rune")
	}
}

func TestAppendLesson_RejectsEmptyText(t *testing.T) {
	root := t.TempDir()
	if err := appendLesson(root, " \n\t "); err == nil {
		t.Fatal("empty text accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Errorf("CLAUDE.md was created: %v", err)
	}
}

func TestSuggestLesson_StoresTheFallbackFromDenialsAndSkipsForeignOnes(t *testing.T) {
	s, h := flowTestServer(t)
	w := doFlow(h, "POST", "/api/flows", `{"title":"Add search","reason":"x","session_id":"s1","steps":["plan"]}`)
	id := decodeFlow(t, w).ID
	doFlow(h, "POST", "/api/flows/"+id+"/close", "")
	for i := 0; i < 3; i++ {
		if _, err := s.db.SaveEvent(db.SaveEventInput{
			Type: "hook_denial", Text: "denial", Title: "denial",
			Refs: map[string]any{"session_id": "s1", "hook": "phase_guard", "agent_type": "kontrola", "reason": "no writes"},
		}); err != nil {
			t.Fatalf("SaveEvent: %v", err)
		}
	}

	s.suggestLesson(id, []string{"s1"})

	f, err := s.flows.Get(id)
	if err != nil || f.Suggestion == nil {
		t.Fatalf("flow = %+v, %v; want a suggestion", f, err)
	}
	if f.Suggestion.Text != "kontrola: no writes" || f.Suggestion.Status != "open" {
		t.Errorf("suggestion = %+v", f.Suggestion)
	}

	w = doFlow(h, "POST", "/api/flows", `{"title":"Other","reason":"x","session_id":"s2","steps":["plan"]}`)
	other := decodeFlow(t, w).ID
	s.suggestLesson(other, []string{"s2"})
	if f, _ = s.flows.Get(other); f.Suggestion != nil {
		t.Errorf("a flow whose sessions were not denied got %+v", f.Suggestion)
	}
}

func TestFlowDocumenter_StartsTheLessonInTheBackground(t *testing.T) {
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	got := make(chan []string, 1)
	d := &flowDocumenter{
		coord: orchestration.NewCoordinator(database), db: database,
		suggest: func(id string, sessions []string) { got <- append([]string{id}, sessions...) },
	}

	d.DocumentFlow(&flow.Flow{ID: "flow-x", Title: "X", PlanContent: "p", Sessions: []string{"s1", "s2"}})

	select {
	case v := <-got:
		if !reflect.DeepEqual(v, []string{"flow-x", "s1", "s2"}) {
			t.Errorf("suggest got %v", v)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the lesson was not started")
	}
}

func TestAppendLesson_FindsAHeadingWithTrailingSpacesOrCRLF(t *testing.T) {
	for name, heading := range map[string]string{"spaces": "## Poučenia z flowov  ", "crlf": "## Poučenia z flowov\r"} {
		root := t.TempDir()
		claude := filepath.Join(root, "CLAUDE.md")
		if err := os.WriteFile(claude, []byte("# P\n\n"+heading+"\n\n- old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := appendLesson(root, "new"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, _ := os.ReadFile(claude)
		if n := strings.Count(string(b), "Poučenia z flowov"); n != 1 {
			t.Errorf("%s: heading appears %d times: %q", name, n, b)
		}
		if !strings.Contains(string(b), "- old\n- new") {
			t.Errorf("%s: CLAUDE.md = %q, want the bullet under the existing heading", name, b)
		}
	}
}

func TestAppendLesson_ReplacesTheFileAtomicallyAndKeepsItsMode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "CLAUDE.md")
	const original = "# Project\n\nrules\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := os.Open(path) // the old file stays whole for a reader that holds it, as after a crash
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()

	if err := appendLesson(root, "lesson"); err != nil {
		t.Fatalf("appendLesson: %v", err)
	}
	if kept, _ := io.ReadAll(old); string(kept) != original {
		t.Errorf("the old file now reads %q: the write went into it instead of a temp file", kept)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v (%v), want 0600 kept", info, err)
	}
	if b, _ := os.ReadFile(path); !strings.HasSuffix(string(b), "- lesson\n") {
		t.Errorf("CLAUDE.md = %q, want the lesson", b)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Errorf("directory holds %d entries, want only CLAUDE.md (no temp file left)", len(entries))
	}
}

func TestAppendLesson_WritesThroughASymlinkedClaudeMD(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	target := filepath.Join(shared, "RULES.md")
	if err := os.WriteFile(target, []byte("# Shared\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "CLAUDE.md")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := appendLesson(root, "lesson"); err != nil {
		t.Fatalf("appendLesson: %v", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("CLAUDE.md is no longer a symlink: %v %v", info, err)
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), "- lesson") || !strings.HasPrefix(string(b), "# Shared") {
		t.Errorf("target = %q, want the lesson appended to the file the link points at", b)
	}
}
