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

func putVerifyConfig(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handlePutVerifyConfig(w, httptest.NewRequest(http.MethodPut, "/api/config/verify", strings.NewReader(body)))
	return w
}

func getVerifyConfig(s *Server) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleGetVerifyConfig(w, httptest.NewRequest(http.MethodGet, "/api/config/verify", nil))
	return w
}

func TestVerifyConfig_PutValidatesAndSaves(t *testing.T) {
	s := newConfigTestServer(t)
	if w := getVerifyConfig(s); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"command":"","timeout_seconds":0}` {
		t.Fatalf("get default = %d %s", w.Code, w.Body.String())
	}
	for name, c := range map[string]struct{ body, msg string }{
		"301 chars":      {`{"command":"` + strings.Repeat("a", 301) + `"}`, "command must be"},
		"newline":        {`{"command":"a\nb"}`, "single line"},
		"limit 9":        {`{"command":"make","timeout_seconds":9}`, "timeout_seconds must be"},
		"limit 1801":     {`{"command":"make","timeout_seconds":1801}`, "timeout_seconds must be"},
		"command absent": {`{"timeout_seconds":60}`, "command is required"},
		"command null":   {`{"command":null}`, "command is required"},
		"invalid json":   {`{`, "invalid body"},
	} {
		w := putVerifyConfig(s, c.body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), c.msg) {
			t.Errorf("%s = %d %s, want 400 containing %q", name, w.Code, w.Body.String(), c.msg)
		}
		if s.cfg.Verify.Command != "" || s.cfg.Verify.TimeoutSeconds != 0 {
			t.Fatalf("%s changed the verify config to %+v", name, s.cfg.Verify)
		}
	}

	w := putVerifyConfig(s, `{"command":"go test ./...","timeout_seconds":120}`)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"command":"go test ./...","timeout_seconds":120}` {
		t.Fatalf("put = %d %s", w.Code, w.Body.String())
	}
	if got := getVerifyConfig(s); strings.TrimSpace(got.Body.String()) != `{"command":"go test ./...","timeout_seconds":120}` {
		t.Errorf("get after put = %s", got.Body.String())
	}
	saved, err := os.ReadFile(filepath.Join(s.projectRoot, ".stratus.json"))
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	var onDisk config.Config
	if err := json.Unmarshal(saved, &onDisk); err != nil || onDisk.Verify.Command != "go test ./..." || onDisk.Verify.TimeoutSeconds != 120 {
		t.Errorf("saved verify = %+v (%v)", onDisk.Verify, err)
	}
	if w := putVerifyConfig(s, `{"command":""}`); w.Code != http.StatusOK || s.cfg.Verify.Command != "" || s.cfg.Verify.TimeoutSeconds != 0 {
		t.Errorf("clear = %d %s, in memory %+v", w.Code, w.Body.String(), s.cfg.Verify)
	}
}

func putCostConfig(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handlePutCostConfig(w, httptest.NewRequest(http.MethodPut, "/api/config/cost", strings.NewReader(body)))
	return w
}

func getCostConfig(s *Server) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleGetCostConfig(w, httptest.NewRequest(http.MethodGet, "/api/config/cost", nil))
	return w
}

func TestCostConfig_PutRejectsOutOfRange(t *testing.T) {
	s := newConfigTestServer(t)
	const off = `{"session_usd":0,"flow_usd":0,"five_hour_percent":0}`
	if w := getCostConfig(s); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != off {
		t.Fatalf("get default = %d %s", w.Code, w.Body.String())
	}
	for name, c := range map[string]struct{ body, msg string }{
		"session -1":       {`{"session_usd":-1,"flow_usd":0,"five_hour_percent":0}`, "session_usd"},
		"session 10001":    {`{"session_usd":10001,"flow_usd":0,"five_hour_percent":0}`, "session_usd"},
		"flow -0.5":        {`{"session_usd":0,"flow_usd":-0.5,"five_hour_percent":0}`, "flow_usd"},
		"flow 10000.01":    {`{"session_usd":0,"flow_usd":10000.01,"five_hour_percent":0}`, "flow_usd"},
		"percent -1":       {`{"session_usd":0,"flow_usd":0,"five_hour_percent":-1}`, "five_hour_percent"},
		"percent 101":      {`{"session_usd":0,"flow_usd":0,"five_hour_percent":101}`, "five_hour_percent"},
		"percent 82.5":     {`{"session_usd":0,"flow_usd":0,"five_hour_percent":82.5}`, "invalid body"},
		"session absent":   {`{"flow_usd":0,"five_hour_percent":0}`, "session_usd is required"},
		"flow null":        {`{"session_usd":0,"flow_usd":null,"five_hour_percent":0}`, "flow_usd is required"},
		"percent absent":   {`{"session_usd":0,"flow_usd":0}`, "five_hour_percent is required"},
		"invalid json":     {`{`, "invalid body"},
		"session a string": {`{"session_usd":"10","flow_usd":0,"five_hour_percent":0}`, "invalid body"},
	} {
		w := putCostConfig(s, c.body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), c.msg) {
			t.Errorf("%s = %d %s, want 400 containing %q", name, w.Code, w.Body.String(), c.msg)
		}
		if s.cfg.Cost != (config.CostConfig{}) {
			t.Fatalf("%s changed the cost config to %+v", name, s.cfg.Cost)
		}
	}

	const body = `{"session_usd":7.5,"flow_usd":30,"five_hour_percent":80}`
	if w := putCostConfig(s, body); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != body {
		t.Fatalf("put = %d %s", w.Code, w.Body.String())
	}
	if got := getCostConfig(s); strings.TrimSpace(got.Body.String()) != body {
		t.Errorf("get after put = %s", got.Body.String())
	}
	saved, err := os.ReadFile(filepath.Join(s.projectRoot, ".stratus.json"))
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	var onDisk config.Config
	if err := json.Unmarshal(saved, &onDisk); err != nil || onDisk.Cost != (config.CostConfig{SessionUSD: 7.5, FlowUSD: 30, FiveHourPercent: 80}) {
		t.Errorf("saved cost = %+v (%v)", onDisk.Cost, err)
	}
	if w := putCostConfig(s, off); w.Code != http.StatusOK || s.cfg.Cost != (config.CostConfig{}) {
		t.Errorf("switch off = %d %s, in memory %+v", w.Code, w.Body.String(), s.cfg.Cost)
	}
}
