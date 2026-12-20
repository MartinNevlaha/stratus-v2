package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// TranscriptStep is one visible action of a subagent: a tool call or a text message.
type TranscriptStep struct {
	Kind    string `json:"kind"` // tool | text
	Name    string `json:"name,omitempty"`
	Summary string `json:"summary,omitempty"`
	Text    string `json:"text,omitempty"`
}

// TranscriptUsage sums the token usage reported across a transcript.
type TranscriptUsage struct {
	InputTokens         int `json:"input_tokens"`
	OutputTokens        int `json:"output_tokens"`
	CacheReadTokens     int `json:"cache_read_tokens"`
	CacheCreationTokens int `json:"cache_creation_tokens"`
}

var agentIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

const (
	maxTranscriptBytes = 8 << 20
	maxStepText        = 400
	maxStepSummary     = 200
)

// subagentTranscriptPath derives where Claude Code keeps a subagent's own transcript:
// <session transcript without .jsonl>/subagents/agent-<id>.jsonl. It returns "" for an
// empty session path or an id that is not a plain token.
func subagentTranscriptPath(sessionTranscript, agentID string) string {
	if sessionTranscript == "" || !agentIDRe.MatchString(agentID) {
		return ""
	}
	base := strings.TrimSuffix(sessionTranscript, ".jsonl")
	return filepath.Join(base, "subagents", "agent-"+agentID+".jsonl")
}

// add sums o into u.
func (u *TranscriptUsage) add(o TranscriptUsage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadTokens += o.CacheReadTokens
	u.CacheCreationTokens += o.CacheCreationTokens
}

// assistantMarker is in every assistant line; lines without it are skipped before parsing.
var assistantMarker = []byte(`"assistant"`)

// readAgentTranscript parses an agent or session JSONL transcript. The steps are the visible
// actions in its last maxTranscriptBytes, the last `limit` of them (all when limit <= 0).
// The usage is summed over the whole file, streamed line by line, each message once: Claude
// Code writes one response as several lines that repeat its usage, so the last line of a
// message id counts, and a line without an id counts on its own. Unparseable lines are skipped.
func readAgentTranscript(path string, limit int) ([]TranscriptStep, TranscriptUsage, error) {
	steps, usage, _, err := readTranscript(path, limit)
	return steps, usage, err
}

// readTranscript is readAgentTranscript that also counts the lines of type assistant, in the
// same pass, so that a caller can tell a transcript without such lines from one whose usage
// it could not read.
func readTranscript(path string, limit int) (steps []TranscriptStep, usage TranscriptUsage, assistantLines int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, TranscriptUsage{}, 0, fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()
	var stepsFrom int64 // lines that start before this offset give usage but no steps
	if st, err := f.Stat(); err == nil && st.Size() > maxTranscriptBytes {
		stepsFrom = st.Size() - maxTranscriptBytes
	}

	tally := transcriptTally{byID: map[string]TranscriptUsage{}, steps: []TranscriptStep{}}
	r := bufio.NewReaderSize(f, 64<<10)
	var buf []byte
	var offset int64
	for {
		line, n, err := readTranscriptLine(r, buf)
		start := offset
		offset += n
		// An over-long line (nil) is skipped unparsed, so one huge Read or Write payload does not
		// end the read. An assistant line that long loses its usage only if no other line of
		// the same message repeats it.
		if line != nil {
			buf = line
			tally.addLine(line, start >= stepsFrom)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, TranscriptUsage{}, 0, fmt.Errorf("read transcript: %w", err)
		}
	}

	usage = tally.usage
	for _, u := range tally.byID {
		usage.add(u)
	}
	steps = tally.steps
	if limit > 0 && len(steps) > limit {
		steps = steps[len(steps)-limit:]
	}
	return steps, usage, tally.assistantLines, nil
}

// readTranscriptLine reads the next line of r into buf's storage, without its line ending; n is
// how many bytes the line takes in the file. A line longer than maxTranscriptBytes is read to
// its end but not kept: line is nil. err is io.EOF after the last line.
func readTranscriptLine(r *bufio.Reader, buf []byte) (line []byte, n int64, err error) {
	line = buf[:0]
	tooLong := false
	for {
		chunk, err := r.ReadSlice('\n')
		n += int64(len(chunk))
		if !tooLong && len(line)+len(chunk) > maxTranscriptBytes+1 {
			tooLong, line = true, line[:0]
		}
		if !tooLong {
			line = append(line, chunk...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if tooLong {
			return nil, n, err
		}
		line = bytes.TrimSuffix(line, []byte("\n"))
		return bytes.TrimSuffix(line, []byte("\r")), n, err
	}
}

// transcriptTally collects the usage and steps of a transcript, one line at a time.
type transcriptTally struct {
	usage TranscriptUsage            // lines without a message id
	byID  map[string]TranscriptUsage // the last line of each message id
	steps []TranscriptStep

	assistantLines int // lines of type assistant, with or without usage
}

// addLine counts the usage of one assistant line and, when withSteps, its visible actions.
func (t *transcriptTally) addLine(raw []byte, withSteps bool) {
	if !bytes.Contains(raw, assistantMarker) {
		return
	}
	var line struct {
		Type    string `json:"type"`
		Message struct {
			ID    string `json:"id"`
			Usage struct {
				Input         int `json:"input_tokens"`
				Output        int `json:"output_tokens"`
				CacheRead     int `json:"cache_read_input_tokens"`
				CacheCreation int `json:"cache_creation_input_tokens"`
			} `json:"usage"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &line) != nil || line.Type != "assistant" {
		return
	}
	t.assistantLines++
	mu := line.Message.Usage
	u := TranscriptUsage{InputTokens: mu.Input, OutputTokens: mu.Output, CacheReadTokens: mu.CacheRead, CacheCreationTokens: mu.CacheCreation}
	if id := line.Message.ID; id != "" {
		t.byID[id] = u
	} else {
		t.usage.add(u)
	}
	if !withSteps {
		return
	}

	var blocks []struct {
		Type  string         `json:"type"`
		Text  string         `json:"text"`
		Name  string         `json:"name"`
		Input map[string]any `json:"input"`
	}
	if json.Unmarshal(line.Message.Content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if text := strings.TrimSpace(b.Text); text != "" {
				t.steps = append(t.steps, TranscriptStep{Kind: "text", Text: clip(text, maxStepText)})
			}
		case "tool_use":
			t.steps = append(t.steps, TranscriptStep{Kind: "tool", Name: b.Name, Summary: clip(toolInputSummary(b.Input), maxStepSummary)})
		}
	}
}

func toolInputSummary(in map[string]any) string {
	for _, key := range []string{"file_path", "notebook_path", "command", "pattern", "path", "query", "url", "message", "description"} {
		if v, _ := in[key].(string); v != "" {
			return v
		}
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
