package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// heldAPI holds every inbox wait until the test answers it and answers everything else at once.
type heldAPI struct {
	*httptest.Server
	held      chan heldWait
	abandoned chan string // session key of a wait whose request the client closed
}

type heldWait struct {
	key    string
	answer chan string
}

func newHeldAPI(t *testing.T) *heldAPI {
	t.Helper()
	a := &heldAPI{held: make(chan heldWait, 8), abandoned: make(chan string, 8)}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server notices a client that left only once the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		if !strings.HasSuffix(r.URL.Path, "/inbox/wait") {
			_, _ = io.WriteString(w, `{"messages":[],"peers":[]}`)
			return
		}
		wait := heldWait{key: strings.Split(r.URL.Path, "/")[3], answer: make(chan string, 1)}
		a.held <- wait
		select {
		case body := <-wait.answer:
			_, _ = io.WriteString(w, body)
		case <-r.Context().Done():
			a.abandoned <- wait.key
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(a.Close)
	return a
}

// session is Serve running over pipes, as over stdin and stdout.
type session struct {
	t      *testing.T
	in     *io.PipeWriter
	lines  chan string // closed at the end of the output
	served chan error
}

func serve(t *testing.T, s *Server) *session {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s.reader, s.writer = bufio.NewReader(inR), outW
	c := &session{t: t, in: inW, lines: make(chan string, 32), served: make(chan error, 1)}
	go func() {
		err := s.Serve()
		_ = outW.Close()
		c.served <- err
	}()
	go func() {
		defer close(c.lines)
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			c.lines <- sc.Text()
		}
	}()
	t.Cleanup(func() { _ = inW.Close() })
	return c
}

func heldServer(t *testing.T) (*heldAPI, *Server) {
	t.Helper()
	api := newHeldAPI(t)
	s := &Server{tools: map[string]Tool{}}
	RegisterToolsForRuntime(s, api.URL, api.Client(), RuntimeOptions{Runtime: "opencode"})
	return api, s
}

func (c *session) write(line string) {
	c.t.Helper()
	// A server that does not read while a call runs must fail the test, not hang it.
	done := make(chan error, 1)
	go func() {
		_, err := io.WriteString(c.in, line+"\n")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			c.t.Fatalf("write %s: %v", line, err)
		}
	case <-time.After(2 * time.Second):
		c.t.Fatalf("the server did not read %s", line)
	}
}

func (c *session) wait(id int, key string) {
	c.t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": "message_wait", "arguments": map[string]any{"session_id": key}}})
	c.write(string(raw))
}

func (c *session) ping(id int) {
	c.t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "ping"})
	c.write(string(raw))
}

// next reads the next response; its id must be want.
func (c *session) next(want int) map[string]any {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.t.Fatalf("output ended, want the answer to %d", want)
		}
		var resp map[string]any
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			c.t.Fatalf("response %q: %v", line, err)
		}
		if resp["id"] != float64(want) {
			c.t.Fatalf("answer to %v, want to %d: %s", resp["id"], want, line)
		}
		return resp
	case <-time.After(2 * time.Second):
		c.t.Fatalf("no answer to %d", want)
		return nil
	}
}

// end closes the input and fails the test when Serve does not return or writes anything more.
func (c *session) end() {
	c.t.Helper()
	_ = c.in.Close()
	select {
	case err := <-c.served:
		if err != nil {
			c.t.Fatalf("Serve: %v", err)
		}
	case <-time.After(2 * time.Second):
		c.t.Fatal("Serve did not return at the end of input")
	}
	for line := range c.lines {
		c.t.Errorf("unexpected response: %s", line)
	}
}

func (a *heldAPI) nextHeld(t *testing.T) heldWait {
	t.Helper()
	select {
	case w := <-a.held:
		return w
	case <-time.After(2 * time.Second):
		t.Fatal("no wait reached the API")
		return heldWait{}
	}
}

func (a *heldAPI) nextAbandoned(t *testing.T) string {
	t.Helper()
	select {
	case key := <-a.abandoned:
		return key
	case <-time.After(2 * time.Second):
		t.Fatal("no wait was given up")
		return ""
	}
}

const timedOut = `{"messages":[],"timed_out":true}`

// OpenCode sessions share one mcp-serve: a held message_wait must not hold the others up.
func TestServe_AnswersOtherCallsWhileWaitIsHeld(t *testing.T) {
	api, s := heldServer(t)
	c := serve(t, s)

	c.wait(1, "ses_a")
	held := api.nextHeld(t)
	c.write(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"peers_list","arguments":{"session_id":"ses_b"}}}`)
	c.next(2)
	held.answer <- timedOut

	result := c.next(1)["result"].(map[string]any)
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if result["isError"] != nil || !strings.Contains(text, `"timed_out":true`) {
		t.Errorf("wait result = %v", result)
	}
	c.end()
}

func TestServe_AnswersSeveralWaits(t *testing.T) {
	api, s := heldServer(t)
	c := serve(t, s)

	c.wait(1, "ses_a")
	first := api.nextHeld(t)
	c.wait(2, "ses_b")
	second := api.nextHeld(t)

	second.answer <- timedOut
	c.next(2)
	first.answer <- timedOut
	c.next(1)
	c.end()
}

// An abandoned wait must end: it would take the next message to nobody.
func TestServe_CancelledWaitClosesItsRequestAndSendsNoAnswer(t *testing.T) {
	api, s := heldServer(t)
	c := serve(t, s)

	c.wait(1, "ses_a")
	api.nextHeld(t)
	c.wait(2, "ses_b")
	other := api.nextHeld(t)
	// An id nobody waits under, and the string "1", which is another id than 1.
	c.write(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`)
	c.write(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"1"}}`)
	c.write(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1,"reason":"Esc"}}`)

	if key := api.nextAbandoned(t); key != "opencode:ses_a" {
		t.Fatalf("given up: %s, want the wait of ses_a", key)
	}
	c.ping(3)
	c.next(3)
	other.answer <- timedOut
	c.next(2)
	c.end()
}

func TestServe_EndOfInputEndsHeldWaits(t *testing.T) {
	api, s := heldServer(t)
	c := serve(t, s)

	c.wait(1, "ses_a")
	api.nextHeld(t)
	c.end()

	if key := api.nextAbandoned(t); key != "opencode:ses_a" {
		t.Errorf("given up: %s", key)
	}
}

// Serve returns only when no blocking call runs any more, so nothing is written after it.
func TestServe_ReturnsAfterTheBlockingCallsEnded(t *testing.T) {
	var ended atomic.Bool
	s := &Server{tools: map[string]Tool{}}
	s.Register(Tool{Name: "hold", Blocking: func(ctx context.Context, _ map[string]any) (any, error) {
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond) // long enough for a Serve that does not wait to return first
		ended.Store(true)
		return "late", nil
	}})
	c := serve(t, s)

	c.write(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"hold","arguments":{}}}`)
	c.end()

	if !ended.Load() {
		t.Error("Serve returned while the call still ran")
	}
}
