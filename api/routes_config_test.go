package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/config"
)

func newConfigTestServer(t *testing.T) *Server {
	t.Helper()
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	cfg := config.Default()
	return &Server{
		db:          database,
		cfg:         &cfg,
		projectRoot: t.TempDir(),
	}
}

// TestConfigLanguage_GetDefault verifies GET /api/config/language returns default "en".
func TestConfigLanguage_GetDefault(t *testing.T) {
	s := newConfigTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/config/language", nil)
	w := httptest.NewRecorder()
	s.handleGetLanguage(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body: %s)", w.Code, w.Body.String())
	}

	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if resp["language"] != "en" {
		t.Errorf("expected language %q, got %q", "en", resp["language"])
	}
}

// TestConfigLanguage_PutValid verifies PUT /api/config/language with "sk" returns the new value.
func TestConfigLanguage_PutValid(t *testing.T) {
	s := newConfigTestServer(t)

	body := map[string]string{"language": "sk"}
	payload, _ := json.Marshal(body)

	req := httptest.NewRequest(http.MethodPut, "/api/config/language", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handlePutLanguage(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body: %s)", w.Code, w.Body.String())
	}

	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if resp["language"] != "sk" {
		t.Errorf("expected language %q, got %q", "sk", resp["language"])
	}

	// Verify in-memory config was updated.
	if s.cfg.Language != "sk" {
		t.Errorf("cfg.Language not updated, got %q", s.cfg.Language)
	}
}

// TestConfigLanguage_PutInvalidReturns400 verifies PUT with unsupported language returns 400.
func TestConfigLanguage_PutInvalidReturns400(t *testing.T) {
	s := newConfigTestServer(t)

	cases := []struct {
		name string
		body string
	}{
		{"unsupported language", `{"language":"de"}`},
		{"empty language", `{"language":""}`},
		{"uppercase", `{"language":"EN"}`},
		{"missing key", `{}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/config/language", bytes.NewReader([]byte(tc.body)))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.handlePutLanguage(w, req)

			if w.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d (body: %s)", w.Code, w.Body.String())
			}

			var resp map[string]string
			if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if resp["error"] != "invalid language" {
				t.Errorf("expected error %q, got %q", "invalid language", resp["error"])
			}
		})
	}
}

func putQuestions(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/config/questions", bytes.NewReader([]byte(body)))
	w := httptest.NewRecorder()
	s.handlePutQuestionsConfig(w, req)
	return w
}

func TestHandleGetQuestionsConfig_Default(t *testing.T) {
	s := newConfigTestServer(t)
	w := httptest.NewRecorder()
	s.handleGetQuestionsConfig(w, httptest.NewRequest(http.MethodGet, "/api/config/questions", nil))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"wait_seconds":60}` {
		t.Fatalf("get = %d %s", w.Code, w.Body.String())
	}
}

func TestHandlePutQuestionsConfig_MissingWaitSecondsRejected(t *testing.T) {
	for _, bad := range []string{`{}`, `{"wait_seconds":null}`, `{"other":1}`} {
		s := newConfigTestServer(t)
		w := putQuestions(s, bad)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "wait_seconds is required") {
			t.Errorf("%s = %d %s, want 400 \"wait_seconds is required\"", bad, w.Code, w.Body.String())
		}
		if s.cfg.Questions.WaitSeconds != 60 {
			t.Errorf("%s changed wait_seconds to %d", bad, s.cfg.Questions.WaitSeconds)
		}
	}
}

func TestHandlePutQuestionsConfig_Bounds(t *testing.T) {
	for _, bad := range []string{`{"wait_seconds":-1}`, `{"wait_seconds":601}`, `{"wait_seconds":"x"}`, `{`} {
		s := newConfigTestServer(t)
		w := putQuestions(s, bad)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "error") {
			t.Errorf("%s = %d %s, want 400 with a message", bad, w.Code, w.Body.String())
		}
		if s.cfg.Questions.WaitSeconds != 60 {
			t.Errorf("%s changed wait_seconds to %d", bad, s.cfg.Questions.WaitSeconds)
		}
	}
	for _, n := range []int{0, 600} {
		s := newConfigTestServer(t)
		w := putQuestions(s, `{"wait_seconds":`+strconv.Itoa(n)+`}`)
		if w.Code != http.StatusOK {
			t.Fatalf("%d = %d %s, want 200", n, w.Code, w.Body.String())
		}
		if s.cfg.Questions.WaitSeconds != n {
			t.Errorf("in-memory wait_seconds = %d, want %d", s.cfg.Questions.WaitSeconds, n)
		}
		saved, err := os.ReadFile(filepath.Join(s.projectRoot, ".stratus.json"))
		if err != nil {
			t.Fatalf("read saved config: %v", err)
		}
		var onDisk config.Config
		if err := json.Unmarshal(saved, &onDisk); err != nil || onDisk.Questions.WaitSeconds != n {
			t.Errorf("saved wait_seconds = %d (%v), want %d", onDisk.Questions.WaitSeconds, err, n)
		}
	}
}
