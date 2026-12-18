package voice

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// turnEndGrace is how long after the end of a turn the reply being read is kept open: Claude
// Code may write the turn's last lines just after its Stop hook.
const turnEndGrace = time.Second

// Reply is one text of Claude's answer to a spoken sentence, ready to be read aloud.
type Reply struct {
	Sentence Sentence
	Text     string
}

// Reader finds Claude's answers to spoken sentences in the lines of a session transcript.
// The answer to a sentence is the assistant text after the user message equal to it; tool
// calls before any text are skipped, and the answer ends at the first tool call after some
// text, at the next user message with text, or at the end of the turn. Progress reports
// between later steps are therefore never read. A Reader is not safe for concurrent use.
type Reader struct {
	waiting []expected // spoken sentences not found in the transcript yet, oldest first
	current *Sentence  // the sentence whose answer is being read
	hadText bool       // the answer being read has had text
	turnEnd time.Time  // when the turn of the answer being read ended; zero while it runs

	blocks map[string]int  // content blocks read so far, by message id
	sent   map[string]bool // message id and block index of each text returned
}

type expected struct {
	sentence Sentence
	from     int64 // the transcript size when the sentence was spoken; -1 when unknown
}

// transcriptLine is the part of a Claude Code transcript line the reader uses.
type transcriptLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Message   struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// NewReader returns a reader that waits for no sentence.
func NewReader() *Reader {
	return &Reader{blocks: map[string]int{}, sent: map[string]bool{}}
}

// Expect makes the reader look for the sentence's answer. from is the transcript size when
// the sentence was spoken: a user message that starts before it is not the sentence. When the
// size is unknown (-1), only a user message written at or after the sentence's time matches.
// At most the 50 newest sentences wait.
func (r *Reader) Expect(s Sentence, from int64) {
	r.waiting = append(r.waiting, expected{sentence: s, from: from})
	if len(r.waiting) > maxPerSession {
		r.waiting = r.waiting[len(r.waiting)-maxPerSession:]
	}
}

// Line reads one transcript line that starts at byte offset and returns the texts of answers
// it holds. Lines that are not JSON, and line types other than user and assistant, are skipped.
func (r *Reader) Line(offset int64, line []byte) []Reply {
	var l transcriptLine
	if err := json.Unmarshal(line, &l); err != nil {
		return nil
	}
	switch l.Type {
	case "user":
		r.userMessage(offset, l)
	case "assistant":
		return r.assistantMessage(l)
	}
	return nil
}

// userMessage ends the answer being read when the line has text (a typed prompt, a task
// notification, a message from another agent) and starts the answer of the sentence it is.
// A line with only tool results has no text and changes nothing.
func (r *Reader) userMessage(offset int64, l transcriptLine) {
	var parts []string
	for _, b := range contentBlocks(l.Message.Content) {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	if len(parts) == 0 {
		return
	}
	r.endAnswer()
	text := normalize(strings.Join(parts, " "))
	at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	for i, e := range r.waiting {
		if normalize(e.sentence.Text) != text {
			continue
		}
		if e.from >= 0 && offset < e.from {
			continue // an older message with the same text
		}
		if e.from < 0 && (at.IsZero() || at.Before(e.sentence.At)) {
			continue
		}
		sentence := e.sentence
		r.current = &sentence
		r.waiting = slices.Delete(r.waiting, i, i+1)
		return
	}
}

// assistantMessage returns the speakable texts of the answer being read in the line, and ends
// the answer at a tool call after some text. Each text is returned once, by message id and
// block index.
func (r *Reader) assistantMessage(l transcriptLine) []Reply {
	var replies []Reply
	id := l.Message.ID
	for _, b := range contentBlocks(l.Message.Content) {
		key := fmt.Sprintf("%s#%d", id, r.blocks[id])
		r.blocks[id]++
		if r.current == nil {
			continue
		}
		switch {
		case b.Type == "text" && strings.TrimSpace(b.Text) != "":
			r.hadText = true
			if r.sent[key] {
				continue
			}
			r.sent[key] = true
			if text := Speakable(b.Text); text != "" {
				replies = append(replies, Reply{Sentence: *r.current, Text: text})
			}
		case strings.HasSuffix(b.Type, "tool_use") && r.hadText:
			r.endAnswer()
		}
	}
	return replies
}

// contentBlocks returns a message's content: a string is one text block.
func contentBlocks(content json.RawMessage) []contentBlock {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return []contentBlock{{Type: "text", Text: text}}
	}
	var blocks []contentBlock
	_ = json.Unmarshal(content, &blocks)
	return blocks
}

// EndTurn tells the reader that the session's turn ended at the given time (a Stop hook).
// The answer being read ends at the first quiet read turnEndGrace later.
func (r *Reader) EndTurn(at time.Time) {
	if r.current != nil {
		r.turnEnd = at
	}
}

// Quiet tells the reader that a read of the transcript at now found no new line.
func (r *Reader) Quiet(now time.Time) {
	if r.current != nil && !r.turnEnd.IsZero() && now.Sub(r.turnEnd) >= turnEndGrace {
		r.endAnswer()
	}
}

// Expire drops the sentences spoken more than ten minutes before now, the one whose answer
// is being read included.
func (r *Reader) Expire(now time.Time) {
	r.waiting = slices.DeleteFunc(r.waiting, func(e expected) bool {
		return now.Sub(e.sentence.At) > sentenceTTL
	})
	if r.current != nil && now.Sub(r.current.At) > sentenceTTL {
		r.endAnswer()
	}
}

// Restart prepares the reader for another transcript of the session, read from its start:
// the sentences, the one being answered too, are looked for again by time, and the texts
// already returned are not returned again.
func (r *Reader) Restart() {
	if r.current != nil {
		r.waiting = append([]expected{{sentence: *r.current}}, r.waiting...)
		r.endAnswer()
	}
	for i := range r.waiting {
		r.waiting[i].from = -1
	}
	r.blocks = map[string]int{}
}

// Open reports whether a sentence still waits for its answer or has it being read.
func (r *Reader) Open() bool {
	return r.current != nil || len(r.waiting) > 0
}

func (r *Reader) endAnswer() {
	r.current = nil
	r.hadText = false
	r.turnEnd = time.Time{}
}
