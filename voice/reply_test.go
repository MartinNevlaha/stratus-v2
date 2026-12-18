package voice

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var spokenAt = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func spoken(text string) Sentence {
	return Sentence{ID: "v1", SessionID: "s1", TerminalID: "t1", Text: text, At: spokenAt}
}

// fixtureLines returns the lines of testdata/name, each with its newline.
func fixtureLines(t *testing.T, name string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.SplitAfter(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
}

// feed gives the reader the lines from offset from, each at its byte offset, and returns the
// texts of the replies.
func feed(r *Reader, from int64, lines [][]byte) []string {
	var texts []string
	off := from
	for _, line := range lines {
		for _, reply := range r.Line(off, line) {
			if reply.Sentence.ID != "v1" || reply.Sentence.TerminalID != "t1" {
				texts = append(texts, "wrong sentence: "+reply.Sentence.ID)
			}
			texts = append(texts, reply.Text)
		}
		off += int64(len(line))
	}
	return texts
}

func readFixture(t *testing.T, name string) []string {
	t.Helper()
	r := NewReader()
	r.Expect(spoken("Čo robia agenti?"), 0)
	return feed(r, 0, fixtureLines(t, name))
}

func TestReader_TextAfterSentenceUntilToolCall(t *testing.T) {
	got := readFixture(t, "tool_call_first.jsonl")
	want := []string{"Agenti pracujú: implementácia úlohy 3 beží štyri minúty."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q: the tool call before any text is skipped, the second one ends the reply", got, want)
	}
}

func TestReader_EndsAtNextUserMessage(t *testing.T) {
	got := readFixture(t, "next_user_message.jsonl")
	want := []string{"Pozriem sa na to a dám vedieť."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q: a task notification ends the reply", got, want)
	}
}

func TestReader_IgnoresToolResultUserLines(t *testing.T) {
	got := readFixture(t, "tool_results.jsonl")
	want := []string{"Prvá časť.", "Druhá časť."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q: user lines with only tool results do not end the reply", got, want)
	}
}

func TestReader_StartsAtRecordedOffset(t *testing.T) {
	lines := fixtureLines(t, "same_text_earlier.jsonl")
	// The sentence was spoken when the transcript held the old question and its answer.
	from := int64(len(lines[0]) + len(lines[1]))

	r := NewReader()
	r.Expect(spoken("Čo robia agenti?"), from)
	got := feed(r, 0, lines)
	if want := []string{"Nová odpoveď."}; !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q: the same question before the recorded offset is not the sentence", got, want)
	}
}

func TestReader_UnknownOffsetMatchesByTime(t *testing.T) {
	r := NewReader()
	r.Expect(spoken("Čo robia agenti?"), -1)
	got := feed(r, 0, fixtureLines(t, "same_text_earlier.jsonl"))
	if want := []string{"Nová odpoveď."}; !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q: only a user line written at or after the sentence matches", got, want)
	}
}

const (
	lineQuestion = `{"type":"user","timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":"Ahoj"}}` + "\n"
	lineFirst    = `{"type":"assistant","message":{"id":"msg_1","role":"assistant","content":[{"type":"text","text":"Prvá."}]}}` + "\n"
	lineSecond   = `{"type":"assistant","message":{"id":"msg_1","role":"assistant","content":[{"type":"text","text":"Druhá."}]}}` + "\n"
	lineLate     = `{"type":"assistant","message":{"id":"msg_2","role":"assistant","content":[{"type":"text","text":"Neskoro."}]}}` + "\n"
)

func lines(ls ...string) [][]byte {
	out := make([][]byte, len(ls))
	for i, l := range ls {
		out[i] = []byte(l)
	}
	return out
}

func TestReader_EndsAtEndOfTurnAfterQuietRead(t *testing.T) {
	r := NewReader()
	r.Expect(spoken("Ahoj"), 0)
	if got := feed(r, 0, lines(lineQuestion, lineFirst)); len(got) != 1 {
		t.Fatalf("replies = %q, want one", got)
	}
	r.Quiet(spokenAt.Add(time.Minute))
	if !r.Open() {
		t.Fatal("a quiet read without the end of the turn ended the reply")
	}

	end := spokenAt.Add(2 * time.Minute)
	r.EndTurn(end)
	r.Quiet(end.Add(500 * time.Millisecond))
	if !r.Open() {
		t.Fatal("the reply ended less than a second after the end of the turn")
	}
	// Claude Code may write the turn's last line just after its Stop hook.
	if got := feed(r, 1000, lines(lineSecond)); !reflect.DeepEqual(got, []string{"Druhá."}) {
		t.Fatalf("replies after the end of the turn = %q, want the late text", got)
	}
	r.Quiet(end.Add(time.Second))
	if r.Open() {
		t.Fatal("the reply did not end at a quiet read a second after the end of the turn")
	}
	if got := feed(r, 2000, lines(lineLate)); len(got) != 0 {
		t.Errorf("replies after the reply ended = %q, want none", got)
	}
}

func TestReader_ReturnsEachTextOnce(t *testing.T) {
	r := NewReader()
	r.Expect(spoken("Ahoj"), 0)
	if got := feed(r, 0, lines(lineQuestion, lineFirst)); !reflect.DeepEqual(got, []string{"Prvá."}) {
		t.Fatalf("replies = %q, want the first text", got)
	}
	// The session moved to another transcript that repeats the conversation.
	r.Restart()
	got := feed(r, 0, lines(lineQuestion, lineFirst, lineSecond))
	if want := []string{"Druhá."}; !reflect.DeepEqual(got, want) {
		t.Errorf("replies after the restart = %q, want %q: a text of the same message and block is returned once", got, want)
	}
}

func TestReader_ExpiresAfterTenMinutes(t *testing.T) {
	r := NewReader()
	r.Expect(spoken("Ahoj"), 0)
	r.Expect(Sentence{ID: "v2", SessionID: "s1", Text: "Svet", At: spokenAt.Add(time.Minute)}, 0)
	feed(r, 0, lines(lineQuestion))
	r.EndTurn(spokenAt.Add(2 * time.Minute)) // the answer to "Ahoj" ends with its turn

	r.Expire(spokenAt.Add(10 * time.Minute))
	if !r.Open() {
		t.Fatal("sentences expired at ten minutes")
	}
	r.Expire(spokenAt.Add(10*time.Minute + time.Second))
	if !r.Open() {
		t.Fatal("the younger sentence expired with the older one")
	}
	r.Expire(spokenAt.Add(11*time.Minute + time.Second))
	if r.Open() {
		t.Error("a sentence older than ten minutes still waits for its reply")
	}
}

func TestReader_ReplyOfARunningTurnOutlivesTenMinutes(t *testing.T) {
	// "Run the tests and tell me the result": twelve minutes of tool calls, then the answer.
	r := NewReader()
	r.Expect(spoken("Ahoj"), 0)
	feed(r, 0, lines(lineQuestion))

	r.Expire(spokenAt.Add(12 * time.Minute))
	if !r.Open() {
		t.Fatal("the answer of a turn still running was dropped after ten minutes")
	}
	if got := feed(r, int64(len(lineQuestion)), lines(lineFirst)); !reflect.DeepEqual(got, []string{"Prvá."}) {
		t.Errorf("replies = %q, want the late answer", got)
	}

	r.Expire(spokenAt.Add(replyTTL + time.Second))
	if r.Open() {
		t.Error("an answer whose turn never ends is still read after replyTTL")
	}
}

func TestReader_ReadsReplyToQueuedSentence(t *testing.T) {
	got := readFixture(t, "queued_sentence.jsonl")
	want := []string{"Agenti práve spúšťajú testy balíka api."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q: a sentence typed while Claude works is absorbed as a queued command", got, want)
	}
}

func TestReader_QueuedTypedCommandEndsReply(t *testing.T) {
	r := NewReader()
	r.Expect(spoken("Čo robia agenti?"), 0)
	if got := feed(r, 0, fixtureLines(t, "queued_command.jsonl")); len(got) != 0 {
		t.Errorf("replies = %q, want none: the answer to a command typed mid-turn is not the sentence's answer", got)
	}
	if r.Open() {
		t.Error("the reply is still open after a typed command was absorbed")
	}
}

func TestReader_SkillExpansionAndImageDoNotEndReply(t *testing.T) {
	got := readFixture(t, "skill_first.jsonl")
	want := []string{"Agenti pracujú na úlohe tri."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q: a skill's expansion and an image placeholder are not user messages", got, want)
	}
}
