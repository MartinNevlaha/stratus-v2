package hooks

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func askEvent() HookEvent {
	return HookEvent{
		HookEventName: "PreToolUse", SessionID: "s1", ToolName: "AskUserQuestion", AgentID: "a1",
		ToolInput: map[string]any{"questions": []any{map[string]any{
			"question": "Which one?", "header": "Pick",
			"options": []any{map[string]any{"label": "A", "description": "first", "preview": "p"}, map[string]any{"label": "B"}},
		}}},
	}
}

// waitsServer fakes the Task 6 routes. open is the body of POST /api/waits/questions' answer,
// await the answer of the GET.
func waitsServer(t *testing.T, open, await string, posted *map[string]any, calls *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			atomic.AddInt32(calls, 1)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/waits/questions":
			raw, _ := io.ReadAll(r.Body)
			if posted != nil {
				_ = json.Unmarshal(raw, posted)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(open))
		case r.Method == http.MethodGet && r.URL.Path == "/api/waits/w1/await":
			_, _ = w.Write([]byte(await))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAskQuestion_AnswersFromWindow(t *testing.T) {
	var posted map[string]any
	srv := waitsServer(t, `{"id":"w1","hold":true,"wait_seconds":5}`,
		`{"answers":{"Which one?":"B"},"released":false}`, &posted, nil)
	ev := askEvent()

	got := askQuestion(ev, srv.URL, "term-1", &http.Client{})

	if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" {
		t.Fatalf("decision = %+v, want a PreToolUse allow", got)
	}
	want := map[string]any{
		"questions": ev.ToolInput["questions"],
		"answers":   map[string]any{"Which one?": "B"},
	}
	if !reflect.DeepEqual(got.PreToolUse.UpdatedInput, want) {
		t.Errorf("updatedInput = %v, want %v", got.PreToolUse.UpdatedInput, want)
	}
	if posted["session_id"] != "s1" || posted["agent_id"] != "a1" || posted["terminal_id"] != "term-1" {
		t.Errorf("open body = %v, want session, agent and terminal ids", posted)
	}
	if !reflect.DeepEqual(posted["questions"], ev.ToolInput["questions"]) {
		t.Errorf("open body questions = %v, want the original questions", posted["questions"])
	}
}

func TestAskQuestion_NoHoldAllows(t *testing.T) {
	var calls int32
	srv := waitsServer(t, `{"id":"w1","hold":false,"wait_seconds":0}`, `{"answers":{"x":"y"}}`, nil, &calls)
	got := askQuestion(askEvent(), srv.URL, "", &http.Client{})
	if !got.Continue || got.PreToolUse != nil {
		t.Errorf("decision = %+v, want a plain allow", got)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("api calls = %d, want only the open call", n)
	}
}

func TestAskQuestion_ReleasedAllows(t *testing.T) {
	srv := waitsServer(t, `{"id":"w1","hold":true,"wait_seconds":5}`, `{"answers":null,"released":true}`, nil, nil)
	got := askQuestion(askEvent(), srv.URL, "", &http.Client{})
	if !got.Continue || got.PreToolUse != nil {
		t.Errorf("decision = %+v, want a plain allow", got)
	}
}

func TestAskQuestion_ServerDownAllows(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close() // a closed port
	start := time.Now()
	got := askQuestion(askEvent(), base, "", &http.Client{})
	if !got.Continue || got.PreToolUse != nil {
		t.Errorf("decision = %+v, want a plain allow", got)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v, want under 3s", d)
	}
}

func TestAskQuestion_AnswersAlreadySetAllows(t *testing.T) {
	var calls int32
	srv := waitsServer(t, `{"id":"w1","hold":true,"wait_seconds":5}`, `{"answers":{"a":"b"}}`, nil, &calls)
	ev := askEvent()
	ev.ToolInput["answers"] = map[string]any{"Which one?": "A"}
	got := askQuestion(ev, srv.URL, "", &http.Client{})
	if !got.Continue || got.PreToolUse != nil {
		t.Errorf("decision = %+v, want a plain allow", got)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("api calls = %d, want none", n)
	}
}

func TestAskQuestion_NoQuestionsAllows(t *testing.T) {
	var calls int32
	srv := waitsServer(t, `{"id":"w1","hold":true,"wait_seconds":5}`, `{}`, nil, &calls)
	ev := askEvent()
	delete(ev.ToolInput, "questions")
	if got := askQuestion(ev, srv.URL, "", &http.Client{}); !got.Continue || atomic.LoadInt32(&calls) != 0 {
		t.Errorf("decision = %+v, calls %d, want a plain allow without api calls", got, calls)
	}
}
