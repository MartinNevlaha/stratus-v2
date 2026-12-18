package hooks

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// AgentActivity reports subagent lifecycle (SubagentStart/SubagentStop) and tool calls
// (PostToolUse inside a subagent) to the Stratus API, so the dashboard can show agents
// of normal workflows, the state of the Claude session itself (running, waiting,
// permission mode, StopFailure) for the session list, and the Superpowers skills and
// files a flow follows. Best-effort side effects: it always allows.
func AgentActivity(event HookEvent) Decision {
	client := &http.Client{Timeout: time.Second}
	if payload, ok := buildAgentEvent(event); ok {
		postJSON(client, "/api/workflow-agents/events", payload)
	}
	if payload, ok := sessionEvent(event, os.Getenv("STRATUS_TERMINAL_ID")); ok {
		postJSON(client, "/api/claude-sessions/events", payload)
	}
	// AskUserQuestion is asked through its own wait (PreToolUse); a permission card would duplicate it.
	if event.HookEventName == "PermissionRequest" && event.SessionID != "" && event.ToolName != "AskUserQuestion" {
		// detail is cut for the card; the server finds release commands in the full command,
		// judging its branches where it runs (cwd).
		payload := map[string]any{
			"session_id": event.SessionID, "agent_id": event.AgentID, "terminal_id": os.Getenv("STRATUS_TERMINAL_ID"),
			"tool_name": event.ToolName, "detail": toolSummary(event), "cwd": event.Cwd,
		}
		if command, _ := event.ToolInput["command"].(string); len(command) <= maxPermissionCommand {
			payload["command"] = command
		}
		postJSON(client, "/api/waits/permissions", payload)
	}
	if payload, ok := flowObservation(event); ok {
		postJSON(client, "/api/flows/observe", payload)
	}
	return Decision{Continue: true}
}

// postJSON posts payload to the local Stratus API; failures are ignored (hooks fail open).
func postJSON(client *http.Client, path string, payload map[string]any) {
	body, _ := json.Marshal(payload)
	resp, err := client.Post("http://localhost:"+getPort()+path, "application/json", bytes.NewReader(body))
	if err == nil {
		resp.Body.Close()
	}
}

// sessionEvent maps a hook event to the claude-sessions API payload; ok is false for
// events that do not change the session's state (and for events without a session id).
func sessionEvent(event HookEvent, terminalID string) (map[string]any, bool) {
	if event.SessionID == "" {
		return nil, false
	}
	p := map[string]any{"session_id": event.SessionID, "terminal_id": terminalID}
	if event.PermissionMode != "" {
		p["permission_mode"] = event.PermissionMode
	}
	switch event.HookEventName {
	case "SessionStart":
		p["event"] = "session_start"
		if event.Model != "" {
			p["model"] = event.Model
		}
	case "PostModelSwitch":
		if event.ToModel == "" {
			return nil, false
		}
		p["event"] = "model_switch"
		p["model"] = event.ToModel
	case "UserPromptSubmit":
		p["event"] = "prompt"
	case "PreToolUse":
		w, ok := waitingEvent(event)
		if !ok {
			return nil, false
		}
		p["event"] = "waiting"
		p["waiting_type"] = w["notification_type"]
		p["message"] = w["message"]
	case "PostToolUse", "PostToolUseFailure":
		p["tool_name"] = event.ToolName
		p["event"] = "tool" // a failed call also ends a wait; its free-text error is not forwarded
	case "Notification":
		if !notificationMeansWaiting(event.NotificationType) {
			return nil, false
		}
		p["event"] = "waiting"
		p["waiting_type"] = event.NotificationType
		if event.NotificationType == "" {
			p["waiting_type"] = "notification"
		}
		p["message"] = event.Message
	case "Stop":
		p["event"] = "stop"
	case "StopFailure":
		p["event"] = "stop_failure"
		p["error"] = event.Error
	case "SessionEnd":
		p["event"] = "session_end"
	case "SubagentStart":
		p["event"] = "subagent_start"
	case "SubagentStop":
		p["event"] = "subagent_stop" // closes the subagent's waits; the session state does not change
	default:
		return nil, false
	}
	if event.AgentID != "" {
		p["agent_id"] = event.AgentID
	} else if event.Effort.Level != "" {
		// The main thread's effort level; in an agent's context the level is the agent's.
		p["effort"] = event.Effort.Level
	}
	// A session started by Stratus for a role (lead, coordinator, ...) says which; a
	// coordinator also names the flow it carries out, so the server can join the session to it.
	if role := os.Getenv("STRATUS_ROLE"); role != "" {
		p["role"] = role
	}
	if flowID := os.Getenv("STRATUS_FLOW_ID"); flowID != "" {
		p["flow_id"] = flowID
	}
	// The session's transcript is where the server reads its usage on stop and at the end.
	if event.TranscriptPath != "" {
		p["transcript_path"] = event.TranscriptPath
	}
	// The hook runs with the session's environment, so it sees what overrides the model or effort.
	if overrides := sessionOverrides(); len(overrides) > 0 {
		p["overrides"] = overrides
	}
	return p, true
}

// overridingVars change the model or effort a session or its agents run with, whatever the
// command line or the roles table asked for.
var overridingVars = []string{
	"CLAUDE_CODE_SUBAGENT_MODEL",
	"CLAUDE_CODE_SUBAGENT_MODEL_FORCE",
	"CLAUDE_CODE_EFFORT_LEVEL",
	"CLAUDE_CODE_SUBAGENT_EFFORT",
	"ANTHROPIC_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
	"ANTHROPIC_DEFAULT_FABLE_MODEL",
}

// sessionOverrides returns NAME=value for each overriding variable set to a non-empty value,
// in overridingVars order.
func sessionOverrides() []string {
	var out []string
	for _, name := range overridingVars {
		if value := os.Getenv(name); value != "" {
			out = append(out, name+"="+value)
		}
	}
	return out
}

// buildAgentEvent maps a hook event to the API payload; ok is false for events that
// carry nothing to record (main-agent tool calls other than Agent, other hook kinds).
func buildAgentEvent(event HookEvent) (map[string]any, bool) {
	if event.SessionID == "" {
		return nil, false
	}
	if p, ok := waitingEvent(event); ok {
		return p, true
	}
	if event.AgentID == "" {
		return agentResultEvent(event)
	}
	p := map[string]any{
		"session_id": event.SessionID,
		"agent_id":   event.AgentID,
		"agent_type": event.AgentType,
	}
	switch event.HookEventName {
	case "SubagentStart":
		p["event"] = "start"
		p["transcript_path"] = event.TranscriptPath
	case "SubagentStop":
		p["event"] = "stop"
		msg := event.LastAssistantMessage
		if msg == "" {
			msg = finalAgentMessage(event.AgentTranscriptPath)
		}
		p["last_assistant_message"] = msg
		p["agent_transcript_path"] = event.AgentTranscriptPath
	case "PostToolUse":
		if event.ToolName == handbackTool {
			return nil, false // the report delivery itself is not work worth counting
		}
		p["event"] = "tool"
		p["tool_name"] = event.ToolName
		p["files"] = touchedPaths(event)
		p["summary"] = toolSummary(event)
	default:
		return nil, false
	}
	// The level the agent itself runs at: its own tool calls and its stop report it.
	if event.Effort.Level != "" && event.HookEventName != "SubagentStart" {
		p["effort"] = event.Effort.Level
	}
	return p, true
}

// agentResultEvent maps the main thread's finished Agent (or Task) call to a "result"
// event: the agent the call ran, the model it resolved to and, for a foreground agent, the
// usage of its whole run. A background launch reports no usage; its transcript gives it at stop.
func agentResultEvent(event HookEvent) (map[string]any, bool) {
	if event.HookEventName != "PostToolUse" || (event.ToolName != "Agent" && event.ToolName != "Task") {
		return nil, false
	}
	var resp struct {
		Status        string `json:"status"`
		AgentID       string `json:"agentId"`
		ResolvedModel string `json:"resolvedModel"`
		Usage         *struct {
			Input         int `json:"input_tokens"`
			Output        int `json:"output_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(event.ToolResponse, &resp) != nil || resp.AgentID == "" {
		return nil, false
	}
	p := map[string]any{
		"event": "result", "session_id": event.SessionID, "tool_use_id": event.ToolUseID,
		"agent_id": resp.AgentID, "resolved_model": resp.ResolvedModel,
	}
	if u := resp.Usage; u != nil && resp.Status != "async_launched" {
		p["usage"] = map[string]int{"input": u.Input, "output": u.Output, "cache_creation": u.CacheCreation, "cache_read": u.CacheRead}
	}
	return p, true
}

const maxToolSummary = 160

// maxPermissionCommand is the longest Bash command a permission request carries in full;
// a longer one is left out, so the request stays well under the server's body limit.
const maxPermissionCommand = 64 << 10

// waitingEvent maps the moments Claude waits for the human to a "waiting" API event: a
// Notification (permission or idle prompt) or a PreToolUse of AskUserQuestion.
func waitingEvent(event HookEvent) (map[string]any, bool) {
	switch {
	case event.HookEventName == "Notification" && event.Message != "" && notificationMeansWaiting(event.NotificationType):
		return map[string]any{
			"event": "waiting", "session_id": event.SessionID,
			"message": event.Message, "notification_type": event.NotificationType,
		}, true
	case event.HookEventName == "PreToolUse" && event.ToolName == "AskUserQuestion":
		msg := "Claude is asking for your decision"
		if qs, ok := event.ToolInput["questions"].([]any); ok && len(qs) > 0 {
			if q, ok := qs[0].(map[string]any); ok {
				if text, _ := q["question"].(string); text != "" {
					msg = text
				}
			}
		}
		return map[string]any{
			"event": "waiting", "session_id": event.SessionID,
			"message": msg, "notification_type": "ask_user_question",
		}, true
	}
	return nil, false
}

// notificationMeansWaiting reports whether a Notification type asks the human for something.
// An empty type (older Claude Code) is treated as waiting; completion, auth and quota
// notices are not.
func notificationMeansWaiting(t string) bool {
	switch t {
	case "", "permission_prompt", "idle_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
		return true
	}
	return false
}

// toolSummary is a short human-readable description of what a tool call touched.
func toolSummary(event HookEvent) string {
	for _, key := range []string{"file_path", "notebook_path", "command", "pattern", "path", "query", "url", "summary"} {
		if v, _ := event.ToolInput[key].(string); v != "" {
			if len(v) > maxToolSummary {
				return v[:maxToolSummary]
			}
			return v
		}
	}
	return ""
}

// handbackTool is the pseudo tool a subagent uses to deliver its final report.
const handbackTool = "SubagentHandback"

// maxTranscriptScan bounds how much of a subagent transcript is read for its report.
const maxTranscriptScan = 4 << 20

// finalAgentMessage returns a subagent's final report from its JSONL transcript: the
// message of its last SubagentHandback call, else the text of its last assistant turn.
// Best-effort: any read or parse problem yields "".
func finalAgentMessage(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > maxTranscriptScan {
		if _, err := f.Seek(st.Size()-maxTranscriptScan, 0); err != nil {
			return ""
		}
	}

	var handback, lastText string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxTranscriptScan)
	for sc.Scan() {
		var line struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type  string         `json:"type"`
					Text  string         `json:"text"`
					Name  string         `json:"name"`
					Input map[string]any `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.Type != "assistant" {
			continue // also skips the partial first line after a tail seek
		}
		var text []string
		for _, c := range line.Message.Content {
			switch {
			case c.Type == "tool_use" && c.Name == handbackTool:
				if m, _ := c.Input["message"].(string); m != "" {
					handback = m
				}
			case c.Type == "text" && c.Text != "":
				text = append(text, c.Text)
			}
		}
		if len(text) > 0 {
			lastText = strings.Join(text, "\n")
		}
	}
	if handback != "" {
		return handback
	}
	return lastText
}

// touchedPaths lists the files a tool call wrote: Write/Edit/NotebookEdit inputs, or the
// redirect and tee targets of a Bash command.
func touchedPaths(event HookEvent) []string {
	if event.ToolName == "Bash" {
		cmd, _ := event.ToolInput["command"].(string)
		return bashWrittenPaths(cmd)
	}
	return watcherExtractPaths(event)
}

var (
	// redirectRe matches `>` and `>>` (optionally with a leading fd) and captures the target.
	// A target cannot start with `&`, so descriptor duplication such as 2>&1 never matches.
	redirectRe = regexp.MustCompile(`(?:^|\s)\d?>>?\s*("[^"]+"|'[^']+'|[^\s;&|<>()]+)`)
	teeRe      = regexp.MustCompile(`\btee\s+(?:-a\s+)?([^\s;&|<>()]+)`)
)

// bashWrittenPaths extracts files a shell command writes via redirection or tee. It is a
// heuristic for the dashboard's per-task file list and for flow observation, not a
// security boundary. Targets with spaces in quotes are skipped.
func bashWrittenPaths(command string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || p == "/dev/null" || strings.ContainsAny(p, "\"' ") || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, m := range redirectRe.FindAllStringSubmatch(command, -1) {
		add(m[1])
	}
	for _, m := range teeRe.FindAllStringSubmatch(command, -1) {
		add(m[1])
	}
	return out
}
