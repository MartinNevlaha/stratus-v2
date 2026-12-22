package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const (
	liveTailBytes = 256 << 10
	liveSteps     = 8
	// An agent whose transcript did not grow for liveQuietAfter is quiet. A running step writes
	// nothing until it ends, so it gets liveQuietInStep.
	liveQuietAfter  = 3 * time.Minute
	liveQuietInStep = time.Hour
	// handbackToolName delivers an agent's final report; it is no step of its work.
	handbackToolName = "SubagentHandback"
)

// AgentLive is what a running agent does now, read from the end of its transcript.
type AgentLive struct {
	Steps     []TranscriptStep `json:"steps"`             // the last liveSteps, oldest first
	Current   *TranscriptStep  `json:"current,omitempty"` // the newest tool call without a result; nil while it thinks
	Quiet     bool             `json:"quiet"`
	LastWrite time.Time        `json:"last_write"`
}

// readAgentLive reads the last liveTailBytes of an agent's transcript. Claude Code writes a tool
// call when it starts and its result when it ends, so a call without a result is still running.
// Lines it cannot parse (the one being written, one cut by the tail) are skipped. root is cut
// from the front of the paths in the summaries.
func readAgentLive(path, root string, now time.Time) (AgentLive, error) {
	f, err := os.Open(path)
	if err != nil {
		return AgentLive{}, fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return AgentLive{}, fmt.Errorf("stat transcript: %w", err)
	}
	tail, err := io.ReadAll(io.NewSectionReader(f, max(0, st.Size()-liveTailBytes), liveTailBytes))
	if err != nil {
		return AgentLive{}, fmt.Errorf("read transcript: %w", err)
	}

	type call struct {
		id   string
		step TranscriptStep
	}
	steps, calls, answered := []TranscriptStep{}, []call{}, map[string]bool{}
	for _, raw := range bytes.Split(tail, []byte("\n")) {
		var line struct {
			Type    string `json:"type"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(raw, &line) != nil || (line.Type != "assistant" && line.Type != "user") {
			continue
		}
		var blocks []struct {
			Type      string         `json:"type"`
			Text      string         `json:"text"`
			ID        string         `json:"id"`
			Name      string         `json:"name"`
			Input     map[string]any `json:"input"`
			ToolUseID string         `json:"tool_use_id"`
		}
		if json.Unmarshal(line.Message.Content, &blocks) != nil {
			continue // a user prompt is a plain string
		}
		for _, b := range blocks {
			switch {
			case b.Type == "tool_result":
				answered[b.ToolUseID] = true
			case line.Type == "assistant" && b.Type == "text" && strings.TrimSpace(b.Text) != "":
				steps = append(steps, TranscriptStep{Kind: "text", Text: clip(strings.TrimSpace(b.Text), maxStepText)})
			case b.Type == "tool_use" && b.Name != handbackToolName:
				summary := toolInputSummary(b.Input)
				if root != "" {
					summary = strings.TrimPrefix(summary, strings.TrimSuffix(root, "/")+"/")
				}
				step := TranscriptStep{Kind: "tool", Name: b.Name, Summary: clip(summary, maxStepSummary)}
				steps = append(steps, step)
				calls = append(calls, call{b.ID, step})
			}
		}
	}

	live := AgentLive{Steps: steps[max(0, len(steps)-liveSteps):], LastWrite: st.ModTime()}
	quietAfter := liveQuietAfter
	for _, c := range calls {
		if !answered[c.id] {
			live.Current, quietAfter = &c.step, liveQuietInStep
		}
	}
	live.Quiet = now.Sub(live.LastWrite) > quietAfter
	return live, nil
}
