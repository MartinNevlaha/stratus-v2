package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/vexor"
)

// validVoiceBody is a PUT /api/config/voice body that passes validation; tests change one value.
const validVoiceBody = `{
	"stt": {"endpoint": "http://localhost:8011", "model": "matoog/whisper-large-v3-turbo-sk-ct2", "language": "sk"},
	"tts": {"endpoint": "https://speech.example.com", "model": "speaches-ai/piper-sk_SK-lili-medium", "voice": "lili"},
	"silence_ms": 800
}`

func voiceBody(t *testing.T, edit func(body map[string]any)) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(validVoiceBody), &body); err != nil {
		t.Fatal(err)
	}
	edit(body)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func section(body map[string]any, name string) map[string]any { return body[name].(map[string]any) }

func putVoiceConfig(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handlePutVoiceConfig(w, httptest.NewRequest(http.MethodPut, "/api/config/voice", strings.NewReader(body)))
	return w
}

func getVoiceConfig(s *Server) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleGetVoiceConfig(w, httptest.NewRequest(http.MethodGet, "/api/config/voice", nil))
	return w
}

func TestVoiceConfig_GetHidesKeys(t *testing.T) {
	s := newConfigTestServer(t)
	s.cfg.STT.APIKey = "stt-secret-key"
	s.cfg.Voice.TTSAPIKey = "tts-secret-key"

	w := getVoiceConfig(s)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if n := strings.Count(body, `"has_key":true`); n != 2 {
		t.Errorf("body has %d \"has_key\":true, want 2: %s", n, body)
	}
	if strings.Contains(body, "secret") {
		t.Errorf("body leaks a key: %s", body)
	}
	var got struct {
		STT       struct{ Endpoint, Model, Language string } `json:"stt"`
		TTS       struct{ Endpoint, Model, Voice string }    `json:"tts"`
		SilenceMS int                                        `json:"silence_ms"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.STT.Endpoint != "http://localhost:8011" || got.STT.Language != "sk" || got.TTS.Voice != "lili" ||
		got.TTS.Model != "speaches-ai/piper-sk_SK-lili-medium" || got.SilenceMS != 800 {
		t.Errorf("settings = %+v, want the defaults", got)
	}
}

func TestVoiceConfig_PutValidates(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		name  string
		field string
		edit  func(body map[string]any)
	}{
		{"stt endpoint not a URL", "stt.endpoint", func(b map[string]any) { section(b, "stt")["endpoint"] = "localhost:8011" }},
		{"stt endpoint relative", "stt.endpoint", func(b map[string]any) { section(b, "stt")["endpoint"] = "/v1" }},
		{"stt endpoint ftp", "stt.endpoint", func(b map[string]any) { section(b, "stt")["endpoint"] = "ftp://host" }},
		{"stt endpoint empty", "stt.endpoint", func(b map[string]any) { section(b, "stt")["endpoint"] = "" }},
		{"tts endpoint over 300", "tts.endpoint", func(b map[string]any) { section(b, "tts")["endpoint"] = "http://h/" + long(292) }},
		{"stt model empty", "stt.model", func(b map[string]any) { section(b, "stt")["model"] = "" }},
		{"tts model blank", "tts.model", func(b map[string]any) { section(b, "tts")["model"] = "  " }},
		{"tts model over 200", "tts.model", func(b map[string]any) { section(b, "tts")["model"] = long(201) }},
		{"stt model newline", "stt.model", func(b map[string]any) { section(b, "stt")["model"] = "a\nb" }},
		{"tts voice empty", "tts.voice", func(b map[string]any) { section(b, "tts")["voice"] = "" }},
		{"tts voice over 200", "tts.voice", func(b map[string]any) { section(b, "tts")["voice"] = long(201) }},
		{"tts voice newline", "tts.voice", func(b map[string]any) { section(b, "tts")["voice"] = "li\rli" }},
		{"language upper", "stt.language", func(b map[string]any) { section(b, "stt")["language"] = "SK" }},
		{"language three letters", "stt.language", func(b map[string]any) { section(b, "stt")["language"] = "slk" }},
		{"language one letter", "stt.language", func(b map[string]any) { section(b, "stt")["language"] = "s" }},
		{"silence 299", "silence_ms", func(b map[string]any) { b["silence_ms"] = 299 }},
		{"silence 3001", "silence_ms", func(b map[string]any) { b["silence_ms"] = 3001 }},
		{"silence missing", "silence_ms", func(b map[string]any) { delete(b, "silence_ms") }},
		{"stt key over 500", "stt.api_key", func(b map[string]any) { section(b, "stt")["api_key"] = long(501) }},
		{"tts key over 500", "tts.api_key", func(b map[string]any) { section(b, "tts")["api_key"] = long(501) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newConfigTestServer(t)
			before := *s.cfg

			w := putVoiceConfig(s, voiceBody(t, tc.edit))

			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400, body = %s", w.Code, w.Body.String())
			}
			var resp map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || !strings.Contains(resp["error"], tc.field) {
				t.Errorf("error = %q (%v), want a message naming %s", resp["error"], err, tc.field)
			}
			if s.cfg.STT != before.STT || s.cfg.Voice != before.Voice {
				t.Errorf("rejected PUT changed the config: stt %+v voice %+v", s.cfg.STT, s.cfg.Voice)
			}
			if _, err := os.Stat(filepath.Join(s.projectRoot, ".stratus.json")); !os.IsNotExist(err) {
				t.Errorf("rejected PUT wrote .stratus.json (stat err %v)", err)
			}
		})
	}

	s := newConfigTestServer(t)
	for name, body := range map[string]string{
		"language auto-detect": voiceBody(t, func(b map[string]any) { section(b, "stt")["language"] = "" }),
		"silence 300":          voiceBody(t, func(b map[string]any) { b["silence_ms"] = 300 }),
		"silence 3000":         voiceBody(t, func(b map[string]any) { b["silence_ms"] = 3000 }),
		"key of 500":           voiceBody(t, func(b map[string]any) { section(b, "tts")["api_key"] = long(500) }),
	} {
		if w := putVoiceConfig(s, body); w.Code != http.StatusOK {
			t.Errorf("%s = %d %s, want 200", name, w.Code, w.Body.String())
		}
	}
	if w := putVoiceConfig(s, `{`); w.Code != http.StatusBadRequest {
		t.Errorf("invalid json = %d, want 400", w.Code)
	}
}

func TestVoiceConfig_PutKeepsAbsentKeysAndClearsEmpty(t *testing.T) {
	s := newConfigTestServer(t)
	s.cfg.STT.APIKey = "stt-key"
	s.cfg.Voice.TTSAPIKey = "tts-key"
	path := filepath.Join(s.projectRoot, ".stratus.json")
	onDisk := func() config.Config {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read saved config: %v", err)
		}
		var c config.Config
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatalf("decode saved config: %v", err)
		}
		return c
	}

	w := putVoiceConfig(s, voiceBody(t, func(b map[string]any) { b["silence_ms"] = 1200 }))
	if w.Code != http.StatusOK {
		t.Fatalf("put without keys = %d %s", w.Code, w.Body.String())
	}
	if strings.Count(w.Body.String(), `"has_key":true`) != 2 || strings.Contains(w.Body.String(), "-key") {
		t.Errorf("answer = %s, want both has_key true and no key", w.Body.String())
	}
	if s.cfg.STT.APIKey != "stt-key" || s.cfg.Voice.TTSAPIKey != "tts-key" || s.cfg.Voice.SilenceMS != 1200 {
		t.Errorf("in memory stt key %q tts key %q silence %d, want both keys kept and 1200",
			s.cfg.STT.APIKey, s.cfg.Voice.TTSAPIKey, s.cfg.Voice.SilenceMS)
	}
	if c := onDisk(); c.STT.APIKey != "stt-key" || c.Voice.TTSAPIKey != "tts-key" || c.Voice.SilenceMS != 1200 ||
		c.Voice.TTSEndpoint != "https://speech.example.com" {
		t.Errorf("on disk stt %+v voice %+v, want the keys kept and the new values", c.STT, c.Voice)
	}

	w = putVoiceConfig(s, voiceBody(t, func(b map[string]any) {
		section(b, "stt")["api_key"] = ""
		section(b, "tts")["api_key"] = "new-tts-key"
	}))
	if w.Code != http.StatusOK {
		t.Fatalf("put with keys = %d %s", w.Code, w.Body.String())
	}
	if strings.Count(w.Body.String(), `"has_key":true`) != 1 || strings.Count(w.Body.String(), `"has_key":false`) != 1 {
		t.Errorf("answer = %s, want stt has_key false and tts has_key true", w.Body.String())
	}
	if s.cfg.STT.APIKey != "" || s.cfg.Voice.TTSAPIKey != "new-tts-key" {
		t.Errorf("in memory stt key %q tts key %q, want cleared and new-tts-key", s.cfg.STT.APIKey, s.cfg.Voice.TTSAPIKey)
	}
	if c := onDisk(); c.STT.APIKey != "" || c.Voice.TTSAPIKey != "new-tts-key" {
		t.Errorf("on disk stt key %q tts key %q, want cleared and new-tts-key", c.STT.APIKey, c.Voice.TTSAPIKey)
	}
}

// newRoutedVoiceServer builds the full server handler; its STT endpoint refuses connections
// until a PUT changes it, so no test reaches a real STT endpoint.
func newRoutedVoiceServer(t *testing.T) http.Handler {
	t.Helper()
	database := setupTestDB(t)
	t.Cleanup(func() { database.Close() })
	root := t.TempDir()
	cfg := config.Default()
	cfg.ProjectRoot = root
	cfg.DataDir = root
	cfg.STT.Endpoint = "http://" + freeAddr(t)
	static := fstest.MapFS{"index.html": {Data: []byte(testIndexHTML)}}
	srv := NewServer(database, orchestration.NewCoordinator(database), vexor.New("stratus-no-vexor", "", 1, 1),
		NewHub(), newTestTerminal(t), root, cfg.STT.Endpoint, cfg.STT.Model, static, "test", "test", nil, &cfg)
	return srv.Handler()
}

func TestSTTProxy_UsesLiveConfigAndKey(t *testing.T) {
	var gotAuth, gotModel, gotLanguage string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("upstream parse multipart: %v", err)
		}
		gotModel, gotLanguage = r.FormValue("model"), r.FormValue("language")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"ahoj"}`))
	}))
	t.Cleanup(upstream.Close)
	h := newRoutedVoiceServer(t)

	put := httptest.NewRecorder()
	h.ServeHTTP(put, httptest.NewRequest(http.MethodPut, "/api/config/voice", strings.NewReader(voiceBody(t, func(b map[string]any) {
		stt := section(b, "stt")
		stt["endpoint"], stt["model"], stt["language"], stt["api_key"] = upstream.URL, "live-model", "cs", "stt-key"
	}))))
	if put.Code != http.StatusOK {
		t.Fatalf("PUT /api/config/voice = %d %s", put.Code, put.Body.String())
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, sttRequest(t))

	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ahoj") {
		t.Fatalf("transcribe = %d %s, want the upstream's transcription", w.Code, w.Body.String())
	}
	if gotAuth != "Bearer stt-key" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer stt-key")
	}
	if gotModel != "live-model" || gotLanguage != "cs" {
		t.Errorf("model %q language %q, want live-model and cs", gotModel, gotLanguage)
	}
}
