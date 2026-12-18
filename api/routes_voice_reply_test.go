package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/voice"
)

// voiceReplyServer is a server whose ~/.claude/projects is a temp folder and whose voice
// replies are polled every few milliseconds.
func voiceReplyServer(t *testing.T, now func() time.Time) (*Server, chan Message) {
	t.Helper()
	s := newSessionsServer(t)
	s.userHome = t.TempDir()
	s.voice = voice.NewStore(now)
	s.voicePollEvery = 5 * time.Millisecond
	return s, listenHub(s.hub)
}

// projectTranscript writes a transcript of the session under the server's ~/.claude/projects.
func projectTranscript(t *testing.T, s *Server, name, content string) string {
	t.Helper()
	dir := filepath.Join(s.userHome, ".claude", "projects", "-p-shop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func appendToTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func voiceUserLine(at time.Time, text string) string {
	return `{"type":"user","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"role":"user","content":"` + text + `"}}`
}

func voiceTextLine(msgID, text string) string {
	return `{"type":"assistant","message":{"id":"` + msgID + `","role":"assistant","content":[{"type":"text","text":"` + text + `"}]}}`
}

func voiceToolLine(msgID string) string {
	return `{"type":"assistant","message":{"id":"` + msgID + `","role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{}}]}}`
}

// voiceReplies returns the voice_reply payloads among msgs.
func voiceReplies(msgs []Message) []map[string]string {
	var out []map[string]string
	for _, m := range msgs {
		if m.Type == "voice_reply" {
			p, _ := m.Payload.(map[string]string)
			out = append(out, p)
		}
	}
	return out
}

// waitVoiceReply returns the first voice_reply broadcast within two seconds.
func waitVoiceReply(t *testing.T, ch chan Message) map[string]string {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case m := <-ch:
			if r := voiceReplies([]Message{m}); len(r) == 1 {
				return r[0]
			}
		case <-timeout:
			t.Fatal("no voice_reply was broadcast")
		}
	}
}

func TestVoiceReply_Broadcasts(t *testing.T) {
	s, ch := voiceReplyServer(t, time.Now)
	const question = "Čo robia agenti?"
	path := projectTranscript(t, s, "s1",
		voiceUserLine(time.Now().Add(-time.Hour), question)+"\n"+voiceTextLine("msg_0", "Stará odpoveď.")+"\n")
	other := projectTranscript(t, s, "s2", "")

	w := postVoiceSentence(s, `{"session_id":"s1","terminal_id":"t1","text":"`+question+`"}`)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("sentence answer = %d %s", w.Code, w.Body.String())
	}
	postSessionEvent(s, `{"event":"prompt","session_id":"s1","transcript_path":"`+path+`"}`)
	postSessionEvent(s, `{"event":"prompt","session_id":"s2","transcript_path":"`+other+`"}`)

	now := time.Now()
	appendToTranscript(t, path, voiceUserLine(now, question),
		voiceTextLine("msg_1", "Agenti **pracujú** na úlohe `3`."), voiceToolLine("msg_1"),
		voiceTextLine("msg_2", "Toto je hlásenie o postupe."))
	// A session without sentences is never read.
	appendToTranscript(t, other, voiceUserLine(now, question), voiceTextLine("msg_9", "Iná relácia."))

	got := waitVoiceReply(t, ch)
	want := map[string]string{"session_id": "s1", "terminal_id": "t1", "sentence_id": created.ID, "text": "Agenti pracujú na úlohe 3."}
	if len(got) != len(want) {
		t.Fatalf("voice_reply = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("voice_reply[%s] = %q, want %q", k, got[k], v)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if more := voiceReplies(drainHub(ch)); len(more) != 0 {
		t.Errorf("more voice replies = %v, want none: the tool call ended the reply", more)
	}
}

func TestVoiceReply_KeepsSessionTranscriptOverAgentEvents(t *testing.T) {
	s, ch := voiceReplyServer(t, time.Now)
	path := projectTranscript(t, s, "s1", "")
	agentPath := projectTranscript(t, s, "agent-a1", "")
	postSessionEvent(s, `{"event":"prompt","session_id":"s1","transcript_path":"`+path+`"}`)
	postVoiceSentence(s, `{"session_id":"s1","terminal_id":"t1","text":"Ahoj"}`)
	// An event from the session's agent carries the agent's own transcript.
	postSessionEvent(s, `{"event":"tool","session_id":"s1","agent_id":"a1","tool_name":"Read","transcript_path":"`+agentPath+`"}`)

	appendToTranscript(t, path, voiceUserLine(time.Now(), "Ahoj"), voiceTextLine("msg_1", "Dobrý deň."), voiceToolLine("msg_1"))
	if got := waitVoiceReply(t, ch); got["text"] != "Dobrý deň." {
		t.Errorf("voice_reply text = %q, want the session's own answer", got["text"])
	}
}

// pollUntilDone runs the poller of the session's tail and reports when it returns.
func pollUntilDone(t *testing.T, s *Server, sessionID string) chan struct{} {
	t.Helper()
	tail := s.voice.WatchReplies(sessionID)
	if tail == nil {
		t.Fatal("no tail to poll")
	}
	done := make(chan struct{})
	go func() {
		s.pollVoiceReplies(tail)
		close(done)
	}()
	return done
}

func waitPollerDone(t *testing.T, done chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the poller still runs " + what)
	}
}

func TestVoiceReply_PollerStopsAtSessionEnd(t *testing.T) {
	s, _ := voiceReplyServer(t, time.Now)
	path := projectTranscript(t, s, "s1", "")
	postSessionEvent(s, `{"event":"prompt","session_id":"s1","transcript_path":"`+path+`"}`)
	s.voice.Add("s1", "t1", "Ahoj")
	done := pollUntilDone(t, s, "s1")

	postSessionEvent(s, `{"event":"session_end","session_id":"s1","transcript_path":"`+path+`"}`)
	waitPollerDone(t, done, "after session_end")
}

// lockedClock is a clock a test moves while a poller reads it.
type lockedClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *lockedClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *lockedClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestVoiceReply_PollerStopsAfterTurnEnds(t *testing.T) {
	clock := &lockedClock{t: time.Now()}
	s, ch := voiceReplyServer(t, clock.now)
	path := projectTranscript(t, s, "s1", "")
	postSessionEvent(s, `{"event":"prompt","session_id":"s1","transcript_path":"`+path+`"}`)
	s.voice.Add("s1", "t1", "Ahoj")
	done := pollUntilDone(t, s, "s1")

	appendToTranscript(t, path, voiceUserLine(clock.now().Add(time.Second), "Ahoj"), voiceTextLine("msg_1", "Dobrý deň."))
	if got := waitVoiceReply(t, ch); got["text"] != "Dobrý deň." {
		t.Fatalf("voice_reply text = %q", got["text"])
	}
	postSessionEvent(s, `{"event":"stop","session_id":"s1","transcript_path":"`+path+`"}`)
	clock.add(time.Second)
	waitPollerDone(t, done, "a second after the turn ended")
}
