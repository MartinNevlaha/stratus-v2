package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	root := s.projectRoot
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	json200(w, map[string]any{
		"status":       "ok",
		"ts":           time.Now().UTC().Format(time.RFC3339),
		"version":      s.version,
		"project_root": root,
		"pid":          os.Getpid(),
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	govStats, _ := s.db.GovernanceStats()
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	json200(w, map[string]any{
		"governance":   govStats,
		"ws_clients":   s.hub.ClientCount(),
		"vexor_ok":     s.vexor.Available(),
		"memory_mb":    memStats.Alloc / 1024 / 1024,
	})
}

func (s *Server) handleDashboardState(w http.ResponseWriter, r *http.Request) {
	// Aggregate: active workflows, recent events, retrieval status
	workflows, _ := s.coordinator.ListActive()
	if workflows == nil {
		workflows = []*orchestration.WorkflowState{}
	}

	flows := []*flow.Flow{}
	if s.flows != nil {
		running, err := s.flows.List("running", 200)
		if err != nil {
			log.Printf("dashboard: list running flows: %v", err)
		}
		flows = blankedFlows(running)
	}

	recentEvents, _ := s.db.SearchEvents(searchEventsDefaults())
	govStats, _ := s.db.GovernanceStats()

	json200(w, map[string]any{
		"workflows":       workflows,
		"flows":           flows,
		"waits":           s.openWaits(),
		"recent_events":   nilSlice(recentEvents),
		"governance":      govStats,
		"vexor_available": s.vexor.Available(),
		"ws_clients":      s.hub.ClientCount(),
		"ts":              time.Now().UTC().Format(time.RFC3339),
	})
}

// sttSettings returns the transcription settings as they are now, read while no
// config save runs, so a change in Settings applies to the next request.
func (s *Server) sttSettings() config.STTConfig {
	if s.cfg == nil {
		return config.STTConfig{Endpoint: s.sttEndpoint, Model: s.sttModel}
	}
	var stt config.STTConfig
	_ = config.WithWriteLock(func() error {
		stt = s.cfg.STT
		return nil
	})
	return stt
}

func (s *Server) handleSTTTranscribe(w http.ResponseWriter, r *http.Request) {
	stt := s.sttSettings()
	if stt.Endpoint == "" {
		jsonErr(w, http.StatusServiceUnavailable, "STT not configured")
		return
	}
	// Read before the request: a key file that cannot be read is not the endpoint being down.
	key, err := stt.Key()
	if err != nil {
		log.Printf("stt: %v", err)
		jsonErr(w, http.StatusInternalServerError, "read transcription key failed")
		return
	}

	// Parse the incoming multipart to extract the audio file, then rebuild
	// it with the correct model name from config (speaches requires the exact
	// HuggingFace model ID, not the generic "whisper-1" from the frontend).
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid multipart: "+err.Error())
		return
	}
	audioFile, audioHeader, err := r.FormFile("file")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "missing audio file: "+err.Error())
		return
	}
	defer audioFile.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", audioHeader.Filename)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := io.Copy(fw, audioFile); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = mw.WriteField("model", stt.Model)
	// Whisper's auto-detection often confuses Slovak with Czech.
	if stt.Language != "" {
		_ = mw.WriteField("language", stt.Language)
	}
	mw.Close()

	resp, err := s.postSTT(r.Context(), stt.Endpoint, key, buf.Bytes(), mw.FormDataContentType())
	// The container is shared by every stratus on the machine and may be gone;
	// start it again and resend rather than lose the recording. A timeout means
	// speaches is up but slow, so resending would only double the wait.
	var netErr net.Error
	if err != nil && !(errors.As(err, &netErr) && netErr.Timeout()) && s.recoverSTT(r.Context(), stt.Endpoint) {
		resp, err = s.postSTT(r.Context(), stt.Endpoint, key, buf.Bytes(), mw.FormDataContentType())
	}
	if err != nil {
		jsonErr(w, http.StatusBadGateway, "STT endpoint unavailable: "+err.Error())
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	copyBody(w, resp.Body)
}

func (s *Server) postSTT(ctx context.Context, endpoint, key string, body []byte, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		endpoint+"/v1/audio/transcriptions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Timeout: 60 * time.Second}
	return client.Do(req)
}

// sttRecoverWait bounds how long a transcription waits for a restarted STT
// container to report healthy.
var sttRecoverWait = 30 * time.Second

// recoverSTT starts the STT container when the health check of endpoint fails
// and waits for it. It reports whether the endpoint is healthy afterwards.
func (s *Server) recoverSTT(ctx context.Context, endpoint string) bool {
	if s.sttStart == nil {
		return false
	}
	s.sttStartMu.Lock()
	defer s.sttStartMu.Unlock()
	if s.sttHealthy(endpoint) { // a concurrent request already brought it back
		return true
	}
	if !s.sttStart() {
		return false
	}
	deadline := time.Now().Add(sttRecoverWait)
	for time.Now().Before(deadline) {
		if s.sttHealthy(endpoint) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
	return false
}

func (s *Server) sttHealthy(endpoint string) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(endpoint + "/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s *Server) handleSTTStatus(w http.ResponseWriter, r *http.Request) {
	stt := s.sttSettings()
	available := false
	if stt.Endpoint != "" {
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Get(stt.Endpoint + "/health")
		if err == nil {
			resp.Body.Close()
			available = resp.StatusCode == http.StatusOK
		}
	}
	json200(w, map[string]any{"available": available, "endpoint": stt.Endpoint, "model": stt.Model})
}
