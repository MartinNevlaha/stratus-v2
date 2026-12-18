package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func postSpeech(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleVoiceSpeech(w, httptest.NewRequest(http.MethodPost, "/api/voice/speech", strings.NewReader(body)))
	return w
}

func speechServer(t *testing.T, upstream string) *Server {
	t.Helper()
	s := newConfigTestServer(t)
	s.cfg.Voice.TTSEndpoint = upstream
	s.cfg.Voice.TTSModel = "speaches-ai/piper-sk_SK-lili-medium"
	s.cfg.Voice.TTSVoice = "lili"
	s.cfg.Voice.TTSAPIKey = "k"
	return s
}

func TestVoiceSpeech_ProxiesWithKey(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody map[string]any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFFwavbytes"))
	}))
	defer up.Close()
	s := speechServer(t, up.URL+"/") // a hand-edited trailing slash must not double up

	w := postSpeech(s, `{"text":"Ahoj svet"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "audio/wav" {
		t.Errorf("content type = %q, want audio/wav", ct)
	}
	if w.Body.String() != "RIFFwavbytes" {
		t.Errorf("body = %q, want the upstream bytes", w.Body.String())
	}
	if gotPath != "/v1/audio/speech" {
		t.Errorf("upstream path = %q", gotPath)
	}
	if gotAuth != "Bearer k" {
		t.Errorf("Authorization = %q, want Bearer k", gotAuth)
	}
	want := map[string]any{"model": "speaches-ai/piper-sk_SK-lili-medium", "voice": "lili", "input": "Ahoj svet", "response_format": "wav"}
	for k, v := range want {
		if gotBody[k] != v {
			t.Errorf("upstream %s = %v, want %v", k, gotBody[k], v)
		}
	}
}

func TestVoiceSpeech_NoKeyOmitsAuthorization(t *testing.T) {
	var hasAuth bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, hasAuth = r.Header["Authorization"]
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("x"))
	}))
	defer up.Close()
	s := speechServer(t, up.URL)
	s.cfg.Voice.TTSAPIKey = ""

	if w := postSpeech(s, `{"text":"a"}`); w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if hasAuth {
		t.Error("an Authorization header was sent without a key")
	}
}

func TestVoiceSpeech_Bounds(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream must not be called for a rejected request")
	}))
	defer up.Close()

	t.Run("empty and whitespace text", func(t *testing.T) {
		s := speechServer(t, up.URL)
		for _, body := range []string{`{"text":""}`, `{"text":"  \n\t"}`, `{}`} {
			if w := postSpeech(s, body); w.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", body, w.Code)
			}
		}
	})
	t.Run("invalid body", func(t *testing.T) {
		if w := postSpeech(speechServer(t, up.URL), `nope`); w.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", w.Code)
		}
	})
	t.Run("too long counts runes", func(t *testing.T) {
		s := speechServer(t, up.URL)
		if w := postSpeech(s, `{"text":"`+strings.Repeat("ž", 2001)+`"}`); w.Code != http.StatusBadRequest {
			t.Errorf("2001 runes: expected 400, got %d", w.Code)
		}
	})
	t.Run("not configured", func(t *testing.T) {
		for name, edit := range map[string]func(s *Server){
			"endpoint": func(s *Server) { s.cfg.Voice.TTSEndpoint = "" },
			"model":    func(s *Server) { s.cfg.Voice.TTSModel = "" },
			"voice":    func(s *Server) { s.cfg.Voice.TTSVoice = "" },
		} {
			s := speechServer(t, up.URL)
			edit(s)
			w := postSpeech(s, `{"text":"Ahoj"}`)
			if w.Code != http.StatusServiceUnavailable {
				t.Errorf("%s empty: expected 503, got %d", name, w.Code)
			}
			if !strings.Contains(w.Body.String(), "Hlas nie je nastavený.") {
				t.Errorf("%s empty: body %q lacks the message", name, w.Body.String())
			}
		}
	})
}

func TestVoiceSpeech_AcceptsExactly2000Runes(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("x"))
	}))
	defer up.Close()
	s := speechServer(t, up.URL)
	if w := postSpeech(s, `{"text":"`+strings.Repeat("ž", 2000)+`"}`); w.Code != http.StatusOK {
		t.Errorf("2000 runes: expected 200, got %d (%s)", w.Code, w.Body.String())
	}
}

func TestVoiceSpeech_UpstreamError(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A misbehaving server may echo the credential back; it must not reach the client.
		http.Error(w, "bad credential "+r.Header.Get("Authorization"), http.StatusInternalServerError)
	}))
	defer up.Close()
	s := speechServer(t, up.URL)
	s.cfg.Voice.TTSAPIKey = "sekret-key-123"

	w := postSpeech(s, `{"text":"Ahoj"}`)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "Hlas sa nepodarilo vytvoriť (500).") {
		t.Errorf("body %q lacks the upstream status message", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sekret-key-123") {
		t.Errorf("the key leaked into the body: %s", w.Body.String())
	}
}

func TestVoiceSpeech_UnreachableUpstreamKeepsKeyOut(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := up.URL
	up.Close() // nothing listens any more
	s := speechServer(t, url)
	s.cfg.Voice.TTSAPIKey = "sekret-key-123"

	w := postSpeech(s, `{"text":"Ahoj"}`)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "sekret-key-123") {
		t.Errorf("the key leaked into the body: %s", w.Body.String())
	}
}

func TestVoiceSpeech_OversizedAudioIsRejected(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		chunk := make([]byte, 1<<20)
		for i := 0; i < 21; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer up.Close()

	w := postSpeech(speechServer(t, up.URL), `{"text":"Ahoj"}`)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for audio over 20 MiB, got %d", w.Code)
	}
}

func TestVoiceSpeech_KeyFromFile(t *testing.T) {
	var gotAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFF"))
	}))
	defer up.Close()
	s := speechServer(t, up.URL)
	s.cfg.Voice.TTSAPIKey = ""
	s.cfg.Voice.TTSAPIKeyFile = filepath.Join(t.TempDir(), "tts.key")
	if err := os.WriteFile(s.cfg.Voice.TTSAPIKeyFile, []byte("file-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if w := postSpeech(s, `{"text":"Ahoj"}`); w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", w.Code, w.Body.String())
	}
	if gotAuth != "Bearer file-key" {
		t.Errorf("Authorization = %q, want Bearer file-key", gotAuth)
	}
}

func TestVoiceSpeech_MissingKeyFileFailsWithoutCalling(t *testing.T) {
	called := false
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer up.Close()
	s := speechServer(t, up.URL)
	s.cfg.Voice.TTSAPIKey = ""
	s.cfg.Voice.TTSAPIKeyFile = filepath.Join(t.TempDir(), "missing.key")

	if w := postSpeech(s, `{"text":"Ahoj"}`); w.Code != http.StatusBadGateway {
		t.Errorf("expected 502, got %d (%s)", w.Code, w.Body.String())
	}
	if called {
		t.Error("the speech endpoint was called without its key")
	}
}
