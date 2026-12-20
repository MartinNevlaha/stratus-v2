package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The transcript format of Claude Code is not a documented contract. These tests pin what
// Stratus reads from it: a synthetic sample of version 2.1.353 (every value invented) and,
// on request, the newest transcript on this machine.

const transcriptSample = "testdata/transcript-2.1.353.jsonl"

func TestReadUsage_Fixture_2_1_353(t *testing.T) {
	steps, usage, err := readAgentTranscript(transcriptSample, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Counted per message id, the last line of an id wins (msg_x1 is written twice):
	//   msg_x1: input 100 + cache read 0   + cache creation 500, output 40
	//   msg_x2: input 10  + cache read 600 + cache creation 50,  output 80
	//   msg_x3: input 20  + cache read 650 + cache creation 30,  output 120
	//   msg_x4: input 5   + cache read 700 + cache creation 0,   output 60
	if usage.InputTokens != 135 || usage.CacheReadTokens != 1950 || usage.CacheCreationTokens != 580 || usage.OutputTokens != 300 {
		t.Errorf("usage = %+v, want input 135, cache read 1950, cache creation 580, output 300", usage)
	}
	if in := usage.InputTokens + usage.CacheReadTokens + usage.CacheCreationTokens; in != 2665 {
		t.Errorf("tokens in = %d, want 2665", in)
	}
	if len(steps) == 0 {
		t.Error("no steps read from the sample: the text and tool_use blocks are not recognised")
	}
}

func TestReadUsage_AssistantLinesWithoutUsageAreFlagged(t *testing.T) {
	s, _ := newTerminalsServer(t, t.TempDir())
	s.userHome = t.TempDir()
	dir := filepath.Join(s.userHome, ".claude", "projects", "-p-shop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "broken.jsonl")
	// Assistant lines that carry no usage, as if Claude Code renamed the field.
	lines := `{"type":"user","message":{"role":"user","content":"x"}}` + "\n" +
		`{"type":"assistant","message":{"id":"msg_x1","role":"assistant","content":[{"type":"text","text":"x"}],"tokens":{"in":5}}}` + "\n"
	if err := os.WriteFile(broken, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(dir, "good.jsonl")
	if err := os.WriteFile(good, mustRead(t, transcriptSample), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	for _, id := range []string{"broken", "good"} {
		postSessionEvent(s, `{"event":"session_start","session_id":"`+id+`"}`)
	}
	postSessionEvent(s, `{"event":"stop","session_id":"good","transcript_path":"`+good+`"}`)
	if n := getSessionCheck(t, s).UsageUnreadable; n != 0 {
		t.Fatalf("usage_unreadable = %d after a readable transcript, want 0", n)
	}
	postSessionEvent(s, `{"event":"stop","session_id":"broken","transcript_path":"`+broken+`"}`)
	if n := getSessionCheck(t, s).UsageUnreadable; n != 1 {
		t.Fatalf("usage_unreadable = %d after a transcript without usage, want 1", n)
	}

	// Logged once per session, however often it is read again.
	postSessionEvent(s, `{"event":"session_end","session_id":"other","transcript_path":"`+broken+`"}`)
	for i := 0; i < 2; i++ {
		s.usageReadsMu.Lock()
		delete(s.usageReads, "broken") // lift the one-read-a-minute limit
		s.usageReadsMu.Unlock()
		postSessionEvent(s, `{"event":"stop","session_id":"broken","transcript_path":"`+broken+`"}`)
	}
	if got := strings.Count(logged.String(), "usage of session broken"); got != 1 {
		t.Errorf("log lines about session broken = %d, want 1:\n%s", got, logged.String())
	}

	// A later read that yields tokens clears the session.
	if err := os.WriteFile(broken, mustRead(t, transcriptSample), 0o600); err != nil {
		t.Fatal(err)
	}
	s.usageReadsMu.Lock()
	delete(s.usageReads, "broken")
	s.usageReadsMu.Unlock()
	postSessionEvent(s, `{"event":"stop","session_id":"broken","transcript_path":"`+broken+`"}`)
	if n := getSessionCheck(t, s).UsageUnreadable; n != 0 {
		t.Errorf("usage_unreadable = %d after the transcript became readable, want 0", n)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestTranscriptContract_Live reads the newest real transcript of this machine and expects
// tokens and a model from it. It runs only on request (make check-transcript), and prints
// counts, the model and the Claude Code version, never text of the session.
func TestTranscriptContract_Live(t *testing.T) {
	if os.Getenv("STRATUS_LIVE_TRANSCRIPT") != "1" {
		t.Skip("set STRATUS_LIVE_TRANSCRIPT=1 (make check-transcript) to read the newest local transcript")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home directory: %v", err)
	}
	paths, err := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
	if err != nil {
		t.Fatalf("list transcripts: %v", err)
	}
	var newest string
	var newestTime time.Time
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || st.ModTime().Before(time.Now().Add(-7*24*time.Hour)) || !st.ModTime().After(newestTime) {
			continue
		}
		if lineCount(t, p) >= 20 {
			newest, newestTime = p, st.ModTime()
		}
	}
	if newest == "" {
		t.Skip("no transcript with 20 lines or more changed in the last 7 days")
	}

	_, usage, err := readAgentTranscript(newest, 0)
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	version, model := transcriptVersionAndModel(t, newest)
	in := usage.InputTokens + usage.CacheReadTokens + usage.CacheCreationTokens
	t.Logf("live transcript: tokens_in=%d tokens_out=%d model=%s version=%s", in, usage.OutputTokens, model, version)
	if in <= 0 || usage.OutputTokens <= 0 || model == "" {
		t.Fatalf("transcript format changed? version %s", version)
	}
}

func lineCount(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		_, err := r.ReadSlice('\n')
		if err == nil || err == bufio.ErrBufferFull {
			if err == nil {
				n++
			}
			if n >= 20 {
				return n
			}
			continue
		}
		return n
	}
}

// transcriptVersionAndModel returns the Claude Code version of the last line that has one and
// the model of the last assistant line that names one.
func transcriptVersionAndModel(t *testing.T, path string) (version, model string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, _, err := readTranscriptLine(r, nil)
		if line != nil && bytes.Contains(line, []byte(`"version"`)) {
			var l struct {
				Type    string `json:"type"`
				Version string `json:"version"`
				Message struct {
					Model string `json:"model"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &l) == nil {
				if l.Version != "" {
					version = l.Version
				}
				if l.Type == "assistant" && l.Message.Model != "" && l.Message.Model != "<synthetic>" {
					model = l.Message.Model
				}
			}
		}
		if err != nil {
			return version, model
		}
	}
}
