package voice

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newTestStore() (*Store, *fakeClock) {
	c := &fakeClock{t: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)}
	return NewStore(c.now), c
}

func TestStore_MatchPromptNormalizesWhitespace(t *testing.T) {
	s, c := newTestStore()
	s.Add("s1", "t1", "Čo robia  agenti?")

	if s.MatchPrompt("s2", "Čo robia agenti?") {
		t.Error("another session's prompt matched")
	}
	if !s.MatchPrompt("s1", " Čo robia agenti? \n") {
		t.Error("prompt with other whitespace did not match")
	}

	s.Add("s1", "t1", "Starý text")
	c.t = c.t.Add(10*time.Minute + time.Second)
	if s.MatchPrompt("s1", "Starý text") {
		t.Error("a sentence older than 10 minutes matched")
	}
}

func TestStore_MatchPromptOnce(t *testing.T) {
	s, _ := newTestStore()
	s.Add("s1", "t1", "Ahoj")
	if !s.MatchPrompt("s1", "Ahoj") {
		t.Fatal("first match failed")
	}
	if s.MatchPrompt("s1", "Ahoj") {
		t.Error("the same sentence matched a second prompt")
	}
}

func TestStore_SpokenTwiceMatchesTwice(t *testing.T) {
	s, _ := newTestStore()
	s.Add("s1", "t1", "Ahoj")
	s.Add("s1", "t1", "Ahoj")
	if !s.MatchPrompt("s1", "Ahoj") || !s.MatchPrompt("s1", "Ahoj") {
		t.Error("two spoken sentences must match two prompts")
	}
	if s.MatchPrompt("s1", "Ahoj") {
		t.Error("a third prompt matched")
	}
}

func TestStore_AddReturnsSentence(t *testing.T) {
	s, c := newTestStore()
	a := s.Add("s1", "t1", "Ahoj")
	b := s.Add("s1", "t2", "Svet")
	if a.ID == "" || a.ID == b.ID {
		t.Errorf("ids = %q, %q, want distinct and non-empty", a.ID, b.ID)
	}
	if a.SessionID != "s1" || a.TerminalID != "t1" || a.Text != "Ahoj" || !a.At.Equal(c.t) {
		t.Errorf("sentence = %+v", a)
	}
}

func TestStore_KeepsFiftyPerSession(t *testing.T) {
	s, _ := newTestStore()
	for i := 0; i < 51; i++ {
		s.Add("s1", "t1", "veta "+string(rune('a'+i%26))+string(rune('A'+i/26)))
	}
	if s.MatchPrompt("s1", "veta aA") {
		t.Error("the oldest sentence survived the cap of 50")
	}
	if !s.MatchPrompt("s1", "veta bA") {
		t.Error("the second oldest sentence was dropped")
	}
}

func TestStore_EmptyPromptNeverMatches(t *testing.T) {
	s, _ := newTestStore()
	s.Add("s1", "t1", "  ")
	if s.MatchPrompt("s1", " ") {
		t.Error("blank prompt matched")
	}
}

func userAt(ts, text string) string {
	return `{"type":"user","timestamp":"` + ts + `","message":{"role":"user","content":"` + text + `"}}` + "\n"
}

func textOf(msgID, text string) string {
	return `{"type":"assistant","message":{"id":"` + msgID + `","role":"assistant","content":[{"type":"text","text":"` + text + `"}]}}`
}

func toolUseOf(msgID string) string {
	return `{"type":"assistant","message":{"id":"` + msgID + `","role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{}}]}}` + "\n"
}

func writeTranscript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s1.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func appendTranscript(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func poll(t *testing.T, tail *Tail) ([]string, bool) {
	t.Helper()
	replies, open, err := tail.Poll()
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	var texts []string
	for _, r := range replies {
		texts = append(texts, r.Text)
	}
	return texts, open
}

func TestTail_ReadsCompleteLinesFromSizeAtAdd(t *testing.T) {
	s, _ := newTestStore()
	path := writeTranscript(t, userAt("2026-12-18T09:50:00Z", "Čo robia agenti?")+textOf("msg_1", "Stará odpoveď.")+"\n")
	s.SetTranscript("s1", path)
	s.Add("s1", "t1", "Čo robia agenti?")

	tail := s.WatchReplies("s1")
	if tail == nil {
		t.Fatal("no tail to poll for a session with a sentence")
	}
	if s.WatchReplies("s1") != nil {
		t.Fatal("the tail was handed out to a second poller")
	}
	if texts, open := poll(t, tail); len(texts) != 0 || !open {
		t.Fatalf("first poll = %q, open %v; want nothing yet and open", texts, open)
	}

	// The new question, its first text, and a second text Claude Code has not finished writing.
	appendTranscript(t, path, userAt("2026-12-18T09:50:00Z", "Čo robia agenti?")+textOf("msg_2", "Nová odpoveď.")+"\n"+textOf("msg_2", "Ešte jedna veta."))
	if texts, open := poll(t, tail); !reflect.DeepEqual(texts, []string{"Nová odpoveď."}) || !open {
		t.Fatalf("second poll = %q, open %v; want the complete text only, still open", texts, open)
	}
	appendTranscript(t, path, "\n"+toolUseOf("msg_2"))
	if texts, open := poll(t, tail); !reflect.DeepEqual(texts, []string{"Ešte jedna veta."}) || open {
		t.Fatalf("third poll = %q, open %v; want the finished line and the reply ended", texts, open)
	}
	if s.WatchReplies("s1") != nil {
		t.Error("a tail is still there after every reply of the session ended")
	}
}

func TestTail_UnknownTranscriptMatchesByTime(t *testing.T) {
	s, _ := newTestStore()
	s.Add("s1", "t1", "Čo robia agenti?")
	tail := s.WatchReplies("s1")
	if texts, open := poll(t, tail); len(texts) != 0 || !open {
		t.Fatalf("poll without a transcript = %q, open %v; want nothing and open", texts, open)
	}

	path := writeTranscript(t, userAt("2026-12-18T09:50:00Z", "Čo robia agenti?")+textOf("msg_1", "Stará odpoveď.")+"\n"+
		userAt("2026-12-18T10:00:01.5Z", "Čo robia agenti?")+textOf("msg_2", "Nová odpoveď.")+"\n"+toolUseOf("msg_2"))
	s.SetTranscript("s1", path)
	if texts, open := poll(t, tail); !reflect.DeepEqual(texts, []string{"Nová odpoveď."}) || open {
		t.Fatalf("poll = %q, open %v; want only the answer to the question asked after the sentence", texts, open)
	}
}

func TestTail_EndTurnEndsReplyAfterQuietRead(t *testing.T) {
	s, c := newTestStore()
	path := writeTranscript(t, "")
	s.SetTranscript("s1", path)
	s.Add("s1", "t1", "Ahoj")
	tail := s.WatchReplies("s1")
	appendTranscript(t, path, userAt("2026-12-18T10:00:01Z", "Ahoj")+textOf("msg_1", "Hotovo.")+"\n")
	if texts, open := poll(t, tail); !reflect.DeepEqual(texts, []string{"Hotovo."}) || !open {
		t.Fatalf("poll = %q, open %v", texts, open)
	}

	s.EndTurn("s1")
	appendTranscript(t, path, textOf("msg_1", "A ešte toto.")+"\n")
	if texts, open := poll(t, tail); !reflect.DeepEqual(texts, []string{"A ešte toto."}) || !open {
		t.Fatalf("poll after the end of the turn = %q, open %v; want the late line, still open", texts, open)
	}
	if _, open := poll(t, tail); !open {
		t.Fatal("a quiet read right after the end of the turn ended the reply")
	}
	c.t = c.t.Add(time.Second)
	if _, open := poll(t, tail); open {
		t.Error("the reply did not end at a quiet read a second after the end of the turn")
	}
}

func TestTail_StopsAtSessionEndAndAfterTenMinutes(t *testing.T) {
	s, c := newTestStore()
	s.Add("s1", "t1", "Ahoj")
	old := s.WatchReplies("s1")
	s.EndSession("s1")
	if _, open := poll(t, old); open {
		t.Fatal("the tail is still polled after the session ended")
	}

	s.Add("s1", "t1", "Ahoj")
	tail := s.WatchReplies("s1")
	if tail == nil {
		t.Fatal("no new tail for a sentence spoken after the old tail stopped")
	}
	if _, open := poll(t, old); open {
		t.Error("the stopped tail polls the new one's sentences")
	}
	c.t = c.t.Add(10*time.Minute + time.Second)
	if _, open := poll(t, tail); open {
		t.Error("the tail is still polled ten minutes after the sentence")
	}
}
