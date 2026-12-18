package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const (
	askOpenTimeout = 2 * time.Second
	// askAwaitSlack is added to the server's wait_seconds so the server answers (released
	// or timed out) before the client gives up.
	askAwaitSlack = 10 * time.Second
)

// AskQuestion holds an AskUserQuestion call for the dashboard window: it registers the
// questions with the Stratus API and, when the server keeps them (a dashboard is
// connected), waits for the answers and hands them to Claude Code as updated input so
// the terminal prompt never appears. Every failure allows the call unchanged.
func AskQuestion(event HookEvent) Decision {
	return askQuestion(event, "http://localhost:"+getPort(), os.Getenv("STRATUS_TERMINAL_ID"), &http.Client{})
}

// askQuestion talks to the API at base. client must have no Timeout: each request gets
// its own context, as the await outlasts any fixed client timeout.
func askQuestion(event HookEvent, base, terminalID string, client *http.Client) Decision {
	allow := Decision{Continue: true}
	questions, ok := event.ToolInput["questions"]
	if _, answered := event.ToolInput["answers"]; answered || !ok {
		return allow
	}

	body, err := json.Marshal(map[string]any{
		"session_id": event.SessionID, "agent_id": event.AgentID, "terminal_id": terminalID, "questions": questions,
	})
	if err != nil {
		return allow
	}
	var opened struct {
		ID          string `json:"id"`
		Hold        bool   `json:"hold"`
		WaitSeconds int    `json:"wait_seconds"`
	}
	if err := askDo(client, askOpenTimeout, http.MethodPost, base+"/api/waits/questions", body, &opened); err != nil {
		fmt.Fprintf(os.Stderr, "ask_question: open: %v\n", err)
		return allow
	}
	if !opened.Hold || opened.ID == "" {
		return allow
	}

	var awaited struct {
		Answers  map[string]any `json:"answers"`
		Released bool           `json:"released"`
	}
	timeout := time.Duration(opened.WaitSeconds)*time.Second + askAwaitSlack
	if err := askDo(client, timeout, http.MethodGet, base+"/api/waits/"+opened.ID+"/await", nil, &awaited); err != nil {
		fmt.Fprintf(os.Stderr, "ask_question: await: %v\n", err)
		return allow
	}
	if awaited.Released || len(awaited.Answers) == 0 {
		return allow
	}
	return Decision{Continue: true, PreToolUse: &PreToolUseOutput{
		PermissionDecision: "allow",
		UpdatedInput:       map[string]any{"questions": questions, "answers": awaited.Answers},
	}}
}

// maxErrorBody is the most of a non-2xx answer read for its JSON error.
const maxErrorBody = 4 << 10

// apiError is a non-2xx answer of the Stratus API; message is its JSON error, "" when it
// carried none.
type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	if e.message == "" {
		return fmt.Sprintf("status %d", e.status)
	}
	return fmt.Sprintf("status %d: %s", e.status, e.message)
}

// downReason is a strict hook's server-down text, followed by the server's error when it
// answered with one: a server that runs but fails says why.
func downReason(text string, err error) string {
	var ae *apiError
	if errors.As(err, &ae) && ae.message != "" {
		return text + " (" + ae.message + ")"
	}
	return text
}

// askDo sends one request with its own deadline and decodes a 2xx JSON answer into out. A
// non-2xx answer is an *apiError.
func askDo(client *http.Client, timeout time.Duration, method, url string, body []byte, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var answer struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, maxErrorBody)).Decode(&answer)
		return fmt.Errorf("%s %s: %w", method, url, &apiError{status: resp.StatusCode, message: answer.Error})
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", url, err)
	}
	return nil
}
