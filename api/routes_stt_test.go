package api

import (
	"bytes"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
)

// sttUpstream records the multipart form fields the proxy forwards to speaches.
func sttUpstream(t *testing.T) (*httptest.Server, *map[string]string) {
	t.Helper()
	fields := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("upstream parse multipart: %v", err)
		}
		for k, v := range r.MultipartForm.Value {
			fields[k] = v[0]
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"ahoj"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &fields
}

func sttRequest(t *testing.T) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "audio.webm")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("fake audio"))
	_ = mw.WriteField("model", "whisper-1")
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/stt/transcribe", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestSTTTranscribe_SendsConfiguredLanguage(t *testing.T) {
	upstream, fields := sttUpstream(t)
	cfg := config.Default()
	cfg.STT.Endpoint, cfg.STT.Model = upstream.URL, "Systran/faster-whisper-large-v3"
	s := &Server{cfg: &cfg}

	w := httptest.NewRecorder()
	s.handleSTTTranscribe(w, sttRequest(t))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if got := (*fields)["language"]; got != "sk" {
		t.Errorf("language = %q, want %q", got, "sk")
	}
	if got := (*fields)["model"]; got != "Systran/faster-whisper-large-v3" {
		t.Errorf("model = %q", got)
	}
}

func TestSTTTranscribe_EmptyLanguageOmitsField(t *testing.T) {
	upstream, fields := sttUpstream(t)
	cfg := config.Default()
	cfg.STT.Endpoint, cfg.STT.Model, cfg.STT.Language = upstream.URL, "m", ""
	s := &Server{cfg: &cfg}

	w := httptest.NewRecorder()
	s.handleSTTTranscribe(w, sttRequest(t))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if _, ok := (*fields)["language"]; ok {
		t.Errorf("language field sent, want auto-detect (no field)")
	}
}

// freeAddr returns a loopback address nothing listens on, so a dial is refused.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

// serveSpeachesOn starts a fake speaches (health + transcription) on addr.
func serveSpeachesOn(t *testing.T, addr string) {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen %s: %v", addr, err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"ahoj"}`))
	}))
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
}

// Another stratus instance used to stop the shared container on exit, leaving
// every other instance with a dead :8011 until it was restarted by hand.
func TestSTTTranscribe_UpstreamDown_StartsContainerAndRetries(t *testing.T) {
	addr := freeAddr(t)
	cfg := config.Default()
	cfg.STT.Endpoint, cfg.STT.Model = "http://"+addr, "m"
	starts := 0
	s := &Server{cfg: &cfg}
	s.SetSTTStarter(func() bool {
		starts++
		serveSpeachesOn(t, addr)
		return true
	})

	w := httptest.NewRecorder()
	s.handleSTTTranscribe(w, sttRequest(t))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ahoj") {
		t.Errorf("body = %s, want the transcription", w.Body.String())
	}
	if starts != 1 {
		t.Errorf("starter called %d times, want 1", starts)
	}
}

func TestSTTTranscribe_StarterCannotRecover_Returns502(t *testing.T) {
	old := sttRecoverWait
	sttRecoverWait = 300 * time.Millisecond
	t.Cleanup(func() { sttRecoverWait = old })

	cfg := config.Default()
	cfg.STT.Endpoint, cfg.STT.Model = "http://"+freeAddr(t), "m"
	starts := 0
	s := &Server{cfg: &cfg}
	s.SetSTTStarter(func() bool { starts++; return true })

	w := httptest.NewRecorder()
	s.handleSTTTranscribe(w, sttRequest(t))

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body = %s", w.Code, w.Body.String())
	}
	if starts != 1 {
		t.Errorf("starter called %d times, want 1", starts)
	}
}

// An endpoint that is not the local container (or a machine without docker) has nothing to
// start: the transcription fails at once instead of waiting for a container that never comes.
func TestSTTTranscribe_NothingToStart_FailsWithoutWaiting(t *testing.T) {
	cfg := config.Default()
	cfg.STT.Endpoint, cfg.STT.Model = "http://"+freeAddr(t), "m"
	starts := 0
	s := &Server{cfg: &cfg}
	s.SetSTTStarter(func() bool { starts++; return false })

	began := time.Now()
	w := httptest.NewRecorder()
	s.handleSTTTranscribe(w, sttRequest(t))

	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body = %s", w.Code, w.Body.String())
	}
	if starts != 1 {
		t.Errorf("starter called %d times, want 1", starts)
	}
	if waited := time.Since(began); waited > 5*time.Second {
		t.Errorf("waited %s for a container that was not started", waited)
	}
}
