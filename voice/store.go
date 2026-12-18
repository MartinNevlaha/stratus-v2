// Package voice keeps the sentences the user spoke into the window, in memory and for a few
// minutes, so a UserPromptSubmit hook can tell that a prompt arrived by voice, and reads
// Claude's answers to them from the session transcript. Nothing is persisted.
package voice

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	// BriefInstruction is added to the context of a prompt that was spoken.
	BriefInstruction = "Táto správa prišla hlasom. Odpovedz krátko, v celých vetách, bez kódu, tabuliek, zoznamov a ciest k súborom, aby sa to dalo počúvať. Keď sa pýta, čo robia agenti, použi nástroj agents_status."

	sentenceTTL = 10 * time.Minute
	// replyTTL bounds the answer being read while its turn runs (a long task answers late);
	// it only matters when the session dies without a Stop or SessionEnd.
	replyTTL        = 2 * time.Hour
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

	// tailMu guards transcripts and tails and is held while a transcript is read; MatchPrompt
	// never takes it, so the prompt hook does not wait for a read.
	tailMu      sync.Mutex
	transcripts map[string]string // each session's transcript path, checked by the caller
	tails       map[string]*Tail  // sessions with a sentence waiting for its answer
}

// Tail reads a session's transcript for the answers to the sentences spoken to it. It exists
// while a sentence of the session waits for its answer; one poller reads it.
type Tail struct {
	store     *Store
	sessionID string
	path      string // the transcript being read; "" while unknown
	pos       int64  // where the next read starts: after the last complete line read
	reader    *Reader
	watched   bool // a poller has it
}

// NewStore creates a store that reads the time from now.
func NewStore(now func() time.Time) *Store {
	return &Store{now: now, bySession: map[string][]Sentence{}, transcripts: map[string]string{}, tails: map[string]*Tail{}}
}

// Add records a spoken sentence. It drops the sentences older than ten minutes and keeps
// at most 50 per session, the newest. The session's tail waits for the sentence's answer
// after the transcript's size now.
func (s *Store) Add(sessionID, terminalID, text string) Sentence {
	s.mu.Lock()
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
	s.mu.Unlock()

	s.expectAnswer(sentence)
	return sentence
}

// expectAnswer makes the session's tail wait for the sentence's answer, from the size the
// session's transcript has now, so an earlier message with the same text is never taken for
// the sentence. Without a known transcript it is looked for by time.
func (s *Store) expectAnswer(sentence Sentence) {
	s.tailMu.Lock()
	defer s.tailMu.Unlock()
	path := s.transcripts[sentence.SessionID]
	from := int64(-1)
	if path != "" {
		if st, err := os.Stat(path); err == nil {
			from = st.Size()
		}
	}
	t := s.tails[sentence.SessionID]
	if t == nil {
		t = &Tail{store: s, sessionID: sentence.SessionID, path: path, pos: max(from, 0), reader: NewReader()}
		s.tails[sentence.SessionID] = t
	}
	t.reader.Expect(sentence, from)
}

// SetTranscript remembers the session's transcript. The caller has checked that the path may
// be read as a session transcript.
func (s *Store) SetTranscript(sessionID, path string) {
	s.tailMu.Lock()
	defer s.tailMu.Unlock()
	s.transcripts[sessionID] = path
}

// WatchReplies returns the session's tail for its poller, or nil when no sentence of the
// session waits for its answer or a poller has the tail already.
func (s *Store) WatchReplies(sessionID string) *Tail {
	s.tailMu.Lock()
	defer s.tailMu.Unlock()
	t := s.tails[sessionID]
	if t == nil || t.watched {
		return nil
	}
	t.watched = true
	return t
}

// EndTurn tells the session's tail that the session's turn ended (a Stop hook).
func (s *Store) EndTurn(sessionID string) {
	s.tailMu.Lock()
	defer s.tailMu.Unlock()
	if t := s.tails[sessionID]; t != nil {
		t.reader.EndTurn(s.now())
	}
}

// EndSession forgets the session's transcript and stops reading it for answers.
func (s *Store) EndSession(sessionID string) {
	s.tailMu.Lock()
	defer s.tailMu.Unlock()
	delete(s.transcripts, sessionID)
	delete(s.tails, sessionID)
}

// Poll reads the complete lines written to the session's transcript since the last poll and
// returns the answer texts in them. open is false once the tail is done: every sentence's
// answer ended, the sentences expired or the session ended; the poller stops then.
func (t *Tail) Poll() (replies []Reply, open bool, err error) {
	s := t.store
	s.tailMu.Lock()
	defer s.tailMu.Unlock()
	if s.tails[t.sessionID] != t {
		return nil, false, nil
	}
	if path := s.transcripts[t.sessionID]; path != t.path {
		t.path, t.pos = path, 0
		t.reader.Restart()
	}
	now := s.now()
	if t.path != "" {
		replies, err = t.read(now)
	}
	t.reader.Expire(now)
	if !t.reader.Open() {
		delete(s.tails, t.sessionID)
		return replies, false, err
	}
	return replies, true, err
}

// read feeds the reader the complete lines after pos; a line still being written is read
// at a later poll. A read that finds no new line is quiet.
func (t *Tail) read(now time.Time) ([]Reply, error) {
	f, err := os.Open(t.path)
	if err != nil {
		return nil, fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()
	if _, err := f.Seek(t.pos, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek transcript: %w", err)
	}
	var replies []Reply
	quiet := true
	br := bufio.NewReader(f)
	for {
		line, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return replies, fmt.Errorf("read transcript: %w", err)
		}
		replies = append(replies, t.reader.Line(t.pos, line)...)
		t.pos += int64(len(line))
		quiet = false
	}
	if quiet {
		t.reader.Quiet(now)
	}
	return replies, nil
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
