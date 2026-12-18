package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/voice"
)

func voiceTestServer(t *testing.T) *Server {
	t.Helper()
	s := newConfigTestServer(t)
	s.voice = voice.NewStore(time.Now)
	return s
}

func postVoiceSentence(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleVoiceSentence(w, httptest.NewRequest(http.MethodPost, "/api/voice/sentences", strings.NewReader(body)))
	return w
}

func postVoicePrompt(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleVoicePrompt(w, httptest.NewRequest(http.MethodPost, "/api/voice/prompt", strings.NewReader(body)))
	return w
}

func TestVoiceSentences_RecordsAndPromptMatchesOnce(t *testing.T) {
	s := voiceTestServer(t)

	w := postVoiceSentence(s, `{"session_id":"s1","terminal_id":"t1","text":"Čo robia agenti?"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("sentence: expected 201, got %d (%s)", w.Code, w.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("sentence answer = %q (%v), want an id", w.Body.String(), err)
	}

	for i, want := range []bool{true, false} {
		w = postVoicePrompt(s, `{"session_id":"s1","prompt":" Čo robia  agenti? "}`)
		if w.Code != http.StatusOK {
			t.Fatalf("prompt %d: expected 200, got %d (%s)", i, w.Code, w.Body.String())
		}
		var out struct {
			Voice bool `json:"voice"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out.Voice != want {
			t.Errorf("prompt %d: voice = %v, want %v", i, out.Voice, want)
		}
	}
}

func TestVoiceSentences_Bounds(t *testing.T) {
	s := voiceTestServer(t)
	for name, body := range map[string]string{
		"missing session": `{"terminal_id":"t1","text":"Ahoj"}`,
		"empty text":      `{"session_id":"s1","terminal_id":"t1","text":"  "}`,
		"too long":        `{"session_id":"s1","terminal_id":"t1","text":"` + strings.Repeat("á", 2001) + `"}`,
		"not json":        `nope`,
	} {
		if w := postVoiceSentence(s, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d (%s)", name, w.Code, w.Body.String())
		}
	}
	if w := postVoiceSentence(s, `{"session_id":"s1","text":"`+strings.Repeat("á", 2000)+`"}`); w.Code != http.StatusCreated {
		t.Errorf("2000 characters: expected 201, got %d", w.Code)
	}
}

func TestVoicePrompt_Bounds(t *testing.T) {
	s := voiceTestServer(t)
	for name, body := range map[string]string{
		"missing session": `{"prompt":"Ahoj"}`,
		"not json":        `nope`,
	} {
		if w := postVoicePrompt(s, body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d (%s)", name, w.Code, w.Body.String())
		}
	}
}
