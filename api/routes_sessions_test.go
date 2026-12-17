package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newSessionsServer(t *testing.T) *Server {
	t.Helper()
	return &Server{db: setupTestDB(t), hub: NewHub()}
}

func postSessionEvent(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/claude-sessions/events", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.handleSessionEvent(w, req)
	return w
}

func TestHandleSessionEvent_RejectsUnknownEvent(t *testing.T) {
	s := newSessionsServer(t)
	if w := postSessionEvent(s, `{"event":"bogus","session_id":"s1"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_RequiresSessionID(t *testing.T) {
	s := newSessionsServer(t)
	if w := postSessionEvent(s, `{"event":"prompt"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_RejectsLongSessionID(t *testing.T) {
	s := newSessionsServer(t)
	body := `{"event":"prompt","session_id":"` + strings.Repeat("x", 201) + `"}`
	if w := postSessionEvent(s, body); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_RejectsOversizedBody(t *testing.T) {
	s := newSessionsServer(t)
	body := `{"event":"prompt","session_id":"s1","message":"` + strings.Repeat("x", 70<<10) + `"}`
	if w := postSessionEvent(s, body); w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
}

func TestHandleSessionEvent_BroadcastsOnlyOnChange(t *testing.T) {
	s := newSessionsServer(t)
	ch := listenHub(s.hub)
	const body = `{"event":"waiting","session_id":"s1","waiting_type":"permission_prompt","message":"m"}`

	first := postSessionEvent(s, body)
	second := postSessionEvent(s, body)
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("codes = %d, %d", first.Code, second.Code)
	}
	if got := strings.TrimSpace(second.Body.String()); got != `{"changed":false}` {
		t.Errorf("second body = %s", got)
	}

	var msgs []Message
	for done := false; !done; {
		select {
		case m := <-ch:
			msgs = append(msgs, m)
		default:
			done = true
		}
	}
	if len(msgs) != 1 || msgs[0].Type != "session_state" {
		t.Fatalf("messages = %+v, want exactly one session_state", msgs)
	}
	raw, _ := json.Marshal(msgs[0].Payload)
	var data struct {
		SessionID string `json:"session_id"`
		State     string `json:"state"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.SessionID != "s1" || data.State != "waiting" {
		t.Errorf("data = %+v", data)
	}
}

func TestHandleListClaudeSessions_ReturnsStoredSessions(t *testing.T) {
	s := newSessionsServer(t)
	postSessionEvent(s, `{"event":"prompt","session_id":"s1"}`)

	w := httptest.NewRecorder()
	s.handleListClaudeSessions(w, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	var out struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			State     string `json:"state"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 1 || out.Sessions[0].State != "working" {
		t.Fatalf("sessions = %+v", out.Sessions)
	}
}

func TestHandleListClaudeSessions_EmptyIsArray(t *testing.T) {
	s := newSessionsServer(t)
	w := httptest.NewRecorder()
	s.handleListClaudeSessions(w, httptest.NewRequest(http.MethodGet, "/api/claude-sessions", nil))
	if got := strings.TrimSpace(w.Body.String()); got != `{"sessions":[]}` {
		t.Fatalf("body = %s", got)
	}
}
