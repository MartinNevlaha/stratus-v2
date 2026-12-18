// Package voice keeps the sentences the user spoke into the window, in memory and for a few
// minutes, so a UserPromptSubmit hook can tell that a prompt arrived by voice. Nothing is
// persisted.
package voice

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

const (
	// BriefInstruction is added to the context of a prompt that was spoken.
	BriefInstruction = "Táto správa prišla hlasom. Odpovedz krátko, v celých vetách, bez kódu, tabuliek, zoznamov a ciest k súborom, aby sa to dalo počúvať. Keď sa pýta, čo robia agenti, použi nástroj agents_status."

	sentenceTTL     = 10 * time.Minute
	maxPerSession   = 50
	sentenceIDBytes = 8
)

// Sentence is one sentence the user spoke, sent to a terminal's Claude session.
type Sentence struct {
	ID         string
	SessionID  string
	TerminalID string
	Text       string
	At         time.Time
}

// Store holds the recent spoken sentences by session. It is safe for concurrent use.
type Store struct {
	now       func() time.Time
	mu        sync.Mutex
	bySession map[string][]Sentence
}

// NewStore creates a store that reads the time from now.
func NewStore(now func() time.Time) *Store {
	return &Store{now: now, bySession: map[string][]Sentence{}}
}

// Add records a spoken sentence. It drops the sentences older than ten minutes and keeps
// at most 50 per session, the newest.
func (s *Store) Add(sessionID, terminalID, text string) Sentence {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.now()
	s.pruneLocked(at)
	var raw [sentenceIDBytes]byte
	_, _ = rand.Read(raw[:])
	sentence := Sentence{ID: hex.EncodeToString(raw[:]), SessionID: sessionID, TerminalID: terminalID, Text: text, At: at}
	list := append(s.bySession[sessionID], sentence)
	if len(list) > maxPerSession {
		list = list[len(list)-maxPerSession:]
	}
	s.bySession[sessionID] = list
	return sentence
}

// MatchPrompt reports whether prompt is a sentence the session spoke in the last ten minutes,
// comparing with whitespace collapsed. A sentence matches one prompt: the oldest equal one is
// used up.
func (s *Store) MatchPrompt(sessionID, prompt string) bool {
	want := normalize(prompt)
	if want == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.now())
	list := s.bySession[sessionID]
	for i, sentence := range list {
		if normalize(sentence.Text) == want {
			s.bySession[sessionID] = append(list[:i:i], list[i+1:]...)
			return true
		}
	}
	return false
}

// pruneLocked drops the sentences older than the time to live; the caller holds the lock.
func (s *Store) pruneLocked(now time.Time) {
	for id, list := range s.bySession {
		kept := list[:0:0]
		for _, sentence := range list {
			if now.Sub(sentence.At) <= sentenceTTL {
				kept = append(kept, sentence)
			}
		}
		if len(kept) == 0 {
			delete(s.bySession, id)
		} else {
			s.bySession[id] = kept
		}
	}
}

func normalize(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
