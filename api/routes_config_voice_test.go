package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
	s.cfg.Voice.TTSEndpoint, s.cfg.Voice.TTSAPIKey = "https://speech.example.com", "tts-key"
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

func TestVoiceConfig_PutTrimsTrailingSlash(t *testing.T) {
	s := newConfigTestServer(t)

	w := putVoiceConfig(s, voiceBody(t, func(b map[string]any) {
		section(b, "stt")["endpoint"] = "http://127.0.0.1:8011/"
		section(b, "tts")["endpoint"] = "https://speech.example.com/v1//"
	}))

	if w.Code != http.StatusOK {
		t.Fatalf("put = %d %s", w.Code, w.Body.String())
	}
	var got voiceSettings
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.STT.Endpoint != "http://127.0.0.1:8011" || got.TTS.Endpoint != "https://speech.example.com/v1" {
		t.Errorf("answer endpoints %q and %q, want them without the trailing slash", got.STT.Endpoint, got.TTS.Endpoint)
	}
	if s.cfg.STT.Endpoint != "http://127.0.0.1:8011" || s.cfg.Voice.TTSEndpoint != "https://speech.example.com/v1" {
		t.Errorf("stored endpoints %q and %q, want them without the trailing slash", s.cfg.STT.Endpoint, s.cfg.Voice.TTSEndpoint)
	}
}

// A stored key belongs to its endpoint's server: a PUT that moves the endpoint to another
// scheme, host or port without a new key drops it, so the old provider's token never goes to
// the new host. A path-only change keeps it.
func TestVoiceConfig_PutDropsKeyWhenHostChanges(t *testing.T) {
	newKey := "new-tts-key"
	cases := []struct {
		name                   string
		stt, tts               string
		ttsKey                 *string
		wantSTTKey, wantTTSKey string
	}{
		{"same host, trailing slash and another path keep", "http://localhost:8011/", "https://speech.example.com/v2", nil, "stt-key", "tts-key"},
		{"host in other case keeps", "http://LOCALHOST:8011", "https://Speech.Example.com", nil, "stt-key", "tts-key"},
		{"other port drops", "http://localhost:8012", "https://speech.example.com", nil, "", "tts-key"},
		{"other scheme drops", "https://localhost:8011", "https://speech.example.com", nil, "", "tts-key"},
		{"other host drops", "http://localhost:8011", "https://other.example.com", nil, "stt-key", ""},
		{"other host with a new key sets it", "http://localhost:8011", "https://other.example.com", &newKey, "stt-key", newKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newConfigTestServer(t)
			s.cfg.STT.Endpoint, s.cfg.STT.APIKey = "http://localhost:8011", "stt-key"
			s.cfg.Voice.TTSEndpoint, s.cfg.Voice.TTSAPIKey = "https://speech.example.com", "tts-key"

			w := putVoiceConfig(s, voiceBody(t, func(b map[string]any) {
				section(b, "stt")["endpoint"] = tc.stt
				section(b, "tts")["endpoint"] = tc.tts
				if tc.ttsKey != nil {
					section(b, "tts")["api_key"] = *tc.ttsKey
				}
			}))

			if w.Code != http.StatusOK {
				t.Fatalf("put = %d %s", w.Code, w.Body.String())
			}
			if s.cfg.STT.APIKey != tc.wantSTTKey || s.cfg.Voice.TTSAPIKey != tc.wantTTSKey {
				t.Errorf("in memory stt key %q tts key %q, want %q and %q",
					s.cfg.STT.APIKey, s.cfg.Voice.TTSAPIKey, tc.wantSTTKey, tc.wantTTSKey)
			}
			raw, err := os.ReadFile(filepath.Join(s.projectRoot, ".stratus.json"))
			if err != nil {
				t.Fatalf("read saved config: %v", err)
			}
			var onDisk config.Config
			if err := json.Unmarshal(raw, &onDisk); err != nil {
				t.Fatalf("decode saved config: %v", err)
			}
			if onDisk.STT.APIKey != tc.wantSTTKey || onDisk.Voice.TTSAPIKey != tc.wantTTSKey {
				t.Errorf("on disk stt key %q tts key %q, want %q and %q",
					onDisk.STT.APIKey, onDisk.Voice.TTSAPIKey, tc.wantSTTKey, tc.wantTTSKey)
			}
			var got voiceSettings
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.STT.HasKey != (tc.wantSTTKey != "") || got.TTS.HasKey != (tc.wantTTSKey != "") {
				t.Errorf("answer has_key stt %t tts %t, want %t and %t", got.STT.HasKey, got.TTS.HasKey, tc.wantSTTKey != "", tc.wantTTSKey != "")
			}
		})
	}
}

// The local container downloads a model only when asked, so a PUT that changes the model of an
// endpoint pointing at it, or moves an endpoint onto it, installs that model. A remote endpoint,
// an unchanged model or a rejected PUT installs nothing.
func TestVoiceConfig_PutInstallsChangedLocalModels(t *testing.T) {
	const local, remote = "http://localhost:8011", "https://speech.example.com"
	cases := []struct {
		name               string
		prevSTT, prevTTS   string // stored endpoints before the PUT
		stt, tts           string // endpoints in the PUT
		sttModel, ttsModel string // models in the PUT
		badBody            bool
		want               []string
	}{
		{"unchanged models", local, local, local, local, "whisper", "piper", false, nil},
		{"changed local transcription model", local, local, local, local, "whisper-2", "piper", false, []string{"whisper-2"}},
		{"changed local speech model", local, local, local, "http://127.0.0.1:8011", "whisper", "piper-2", false, []string{"piper-2"}},
		{"both changed", local, local, local, local, "whisper-2", "piper-2", false, []string{"whisper-2", "piper-2"}},
		{"changed remote models", remote, remote, remote, remote, "whisper-2", "piper-2", false, nil},
		{"speech endpoint became local", local, remote, local, local, "whisper", "piper", false, []string{"piper"}},
		{"transcription endpoint became local", remote, remote, local, remote, "whisper", "piper", false, []string{"whisper"}},
		{"rejected put", local, local, local, local, "whisper-2", "piper-2", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newConfigTestServer(t)
			s.cfg.STT.Endpoint, s.cfg.STT.Model = tc.prevSTT, "whisper"
			s.cfg.Voice.TTSEndpoint, s.cfg.Voice.TTSModel = tc.prevTTS, "piper"
			var installed []string
			s.SetModelInstaller(func(model string) { installed = append(installed, model) })

			w := putVoiceConfig(s, voiceBody(t, func(b map[string]any) {
				section(b, "stt")["endpoint"], section(b, "stt")["model"] = tc.stt, tc.sttModel
				section(b, "tts")["endpoint"], section(b, "tts")["model"] = tc.tts, tc.ttsModel
				if tc.badBody {
					b["silence_ms"] = 1
				}
			}))

			if wantCode := map[bool]int{false: http.StatusOK, true: http.StatusBadRequest}[tc.badBody]; w.Code != wantCode {
				t.Fatalf("put = %d %s, want %d", w.Code, w.Body.String(), wantCode)
			}
			if !slices.Equal(installed, tc.want) {
				t.Errorf("installed %v, want %v", installed, tc.want)
			}
		})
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
	var gotPath, gotAuth, gotModel, gotLanguage string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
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
		// The trailing slash is trimmed on save, so the proxy does not ask for //v1/...
		stt["endpoint"], stt["model"], stt["language"], stt["api_key"] = upstream.URL+"/", "live-model", "cs", "stt-key"
	}))))
	if put.Code != http.StatusOK {
		t.Fatalf("PUT /api/config/voice = %d %s", put.Code, put.Body.String())
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, sttRequest(t))

	if gotPath != "/v1/audio/transcriptions" {
		t.Errorf("upstream path = %q, want /v1/audio/transcriptions", gotPath)
	}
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

func TestSTTTranscribe_KeyFromFile(t *testing.T) {
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"ahoj"}`))
	}))
	t.Cleanup(upstream.Close)
	s := newConfigTestServer(t)
	s.cfg.STT.Endpoint = upstream.URL
	s.cfg.STT.APIKeyFile = filepath.Join(t.TempDir(), "stt.key")
	if err := os.WriteFile(s.cfg.STT.APIKeyFile, []byte("stt-file-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	s.handleSTTTranscribe(w, sttRequest(t))

	if w.Code != http.StatusOK || gotAuth != "Bearer stt-file-key" {
		t.Errorf("transcribe = %d %s, Authorization = %q; want 200 and Bearer stt-file-key", w.Code, w.Body.String(), gotAuth)
	}
}

func TestPutVoiceConfig_KeepsKeyFilesOnTheSameServer(t *testing.T) {
	s := newConfigTestServer(t)
	var body map[string]any
	if err := json.Unmarshal([]byte(validVoiceBody), &body); err != nil {
		t.Fatal(err)
	}
	s.cfg.STT.Endpoint = section(body, "stt")["endpoint"].(string)
	s.cfg.STT.APIKeyFile = "~/.config/sola-voice/stt.key"
	s.cfg.Voice.TTSEndpoint = section(body, "tts")["endpoint"].(string)
	s.cfg.Voice.TTSAPIKeyFile = "~/.config/sola-voice/tts.key"

	// The window sends no api_key when the user leaves the key alone.
	w := putVoiceConfig(s, voiceBody(t, func(b map[string]any) {
		delete(section(b, "stt"), "api_key")
		delete(section(b, "tts"), "api_key")
	}))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", w.Code, w.Body.String())
	}
	if s.cfg.STT.APIKeyFile != "~/.config/sola-voice/stt.key" || s.cfg.Voice.TTSAPIKeyFile != "~/.config/sola-voice/tts.key" {
		t.Errorf("key files after PUT = %q, %q", s.cfg.STT.APIKeyFile, s.cfg.Voice.TTSAPIKeyFile)
	}
	var got struct {
		STT struct {
			HasKey bool `json:"has_key"`
		} `json:"stt"`
		TTS struct {
			HasKey bool `json:"has_key"`
		} `json:"tts"`
	}
	if err := json.Unmarshal(getVoiceConfig(s).Body.Bytes(), &got); err != nil || !got.STT.HasKey || !got.TTS.HasKey {
		t.Errorf("GET has_key = %+v, %v; want both true", got, err)
	}
}

func TestSTTTranscribe_MissingKeyFileFailsWithoutCalling(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	t.Cleanup(upstream.Close)
	s := newConfigTestServer(t)
	s.cfg.STT.Endpoint = upstream.URL
	s.cfg.STT.APIKeyFile = filepath.Join(t.TempDir(), "missing.key")
	restarted := false
	s.sttStart = func() bool { restarted = true; return true }

	w := httptest.NewRecorder()
	s.handleSTTTranscribe(w, sttRequest(t))

	if w.Code != http.StatusInternalServerError || called || restarted {
		t.Errorf("transcribe = %d %s, endpoint called %v, STT restarted %v; want 500 and neither", w.Code, w.Body.String(), called, restarted)
	}
}

func TestPutVoiceConfig_ExplicitKeyOrAnotherServerDropsKeyFile(t *testing.T) {
	cases := []struct {
		name string
		edit func(stt map[string]any)
	}{
		{"an explicit key", func(stt map[string]any) { stt["api_key"] = "inline" }},
		{"another server", func(stt map[string]any) { delete(stt, "api_key"); stt["endpoint"] = "http://other.example.com:8013" }},
	}
	for _, c := range cases {
		s := newConfigTestServer(t)
		var body map[string]any
		if err := json.Unmarshal([]byte(validVoiceBody), &body); err != nil {
			t.Fatal(err)
		}
		s.cfg.STT.Endpoint = section(body, "stt")["endpoint"].(string)
		s.cfg.STT.APIKeyFile = "~/.config/sola-voice/stt.key"

		if w := putVoiceConfig(s, voiceBody(t, func(b map[string]any) { c.edit(section(b, "stt")) })); w.Code != http.StatusOK {
			t.Fatalf("%s: PUT = %d %s", c.name, w.Code, w.Body.String())
		}
		if s.cfg.STT.APIKeyFile != "" {
			t.Errorf("%s: key file after PUT = %q, want it dropped", c.name, s.cfg.STT.APIKeyFile)
		}
	}
}

func TestVoiceConfig_EmptyEndpointTurnsItOff(t *testing.T) {
	s := newConfigTestServer(t)
	w := putVoiceConfig(s, voiceBody(t, func(b map[string]any) {
		section(b, "stt")["endpoint"] = ""
		section(b, "tts")["endpoint"] = ""
	}))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT with empty endpoints = %d %s, want 200 (off)", w.Code, w.Body.String())
	}
	if s.cfg.STT.Endpoint != "" || s.cfg.Voice.TTSEndpoint != "" {
		t.Errorf("endpoints after PUT = %q, %q; want both off", s.cfg.STT.Endpoint, s.cfg.Voice.TTSEndpoint)
	}

	tr := httptest.NewRecorder()
	s.handleSTTTranscribe(tr, sttRequest(t))
	// The window tells "off" from a busy endpoint's own 503 by this text (frontend/src/lib/api.ts).
	if tr.Code != http.StatusServiceUnavailable || !strings.Contains(tr.Body.String(), `"STT not configured"`) {
		t.Errorf("transcribe while off = %d %s, want 503 STT not configured", tr.Code, tr.Body.String())
	}
	if sp := postSpeech(s, `{"text":"Ahoj"}`); sp.Code != http.StatusServiceUnavailable {
		t.Errorf("speech while off = %d, want 503", sp.Code)
	}
}
