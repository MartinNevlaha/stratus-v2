package voice

import (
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
