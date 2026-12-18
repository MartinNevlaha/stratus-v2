package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/voice"
)

const (
	maxSpeechRunes   = 1000 // the most the speech endpoint on the H200 accepts
	maxSentenceRunes = 2000 // the longest sentence the user speaks into a terminal
	maxSpeechReqBody = 256 << 10
	maxSpeechAudio   = 20 << 20
	speechTimeout    = 60 * time.Second
	// voicePollInterval is how often the transcript of a session with a spoken sentence is
	// read for its answer.
	voicePollInterval = time.Second
)

// speechSettings returns the speech settings as they are now, read while no config save runs.
func (s *Server) speechSettings() config.VoiceConfig {
	var voice config.VoiceConfig
	if s.cfg == nil {
		return voice
	}
	_ = config.WithWriteLock(func() error {
		voice = s.cfg.Voice
		return nil
	})
	return voice
}

// POST /api/voice/speech — reads text aloud through the configured OpenAI-compatible
// speech endpoint. Body: {"text"}. Answers the endpoint's audio bytes and content type; the
// key stays on the server and appears in no answer.
func (s *Server) handleVoiceSpeech(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSpeechReqBody)
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		jsonErr(w, http.StatusBadRequest, "text is required")
		return
	}
	if utf8.RuneCountInString(in.Text) > maxSpeechRunes {
		jsonErr(w, http.StatusBadRequest, fmt.Sprintf("text is longer than %d characters", maxSpeechRunes))
		return
	}
	voice := s.speechSettings()
	if voice.TTSEndpoint == "" || voice.TTSModel == "" || voice.TTSVoice == "" {
		jsonErr(w, http.StatusServiceUnavailable, "Hlas nie je nastavený.")
		return
	}

	audio, contentType, status, err := s.postSpeech(r.Context(), voice, in.Text)
	if err != nil {
		log.Printf("voice: %v", err)
		// The error text of a failed request names the URL, never the key; it still is not
		// passed on, since the endpoint's own words are of no use to the user.
		jsonErr(w, http.StatusBadGateway, "Hlas sa nepodarilo vytvoriť.")
		return
	}
	if status != http.StatusOK {
		jsonErr(w, http.StatusBadGateway, fmt.Sprintf("Hlas sa nepodarilo vytvoriť (%d).", status))
		return
	}
	if contentType == "" {
		contentType = "audio/wav"
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(audio)
}

var errSpeechTooLarge = errors.New("speech audio exceeds the size limit")

// postSpeech asks the endpoint for wav audio of text. It returns the audio, its content type
// and the endpoint's status; the audio is only read when the status is 200.
func (s *Server) postSpeech(ctx context.Context, voice config.VoiceConfig, text string) ([]byte, string, int, error) {
	payload, err := json.Marshal(map[string]string{
		"model":           voice.TTSModel,
		"voice":           voice.TTSVoice,
		"input":           text,
		"response_format": "wav",
	})
	if err != nil {
		return nil, "", 0, fmt.Errorf("encode speech request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(voice.TTSEndpoint, "/")+"/v1/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return nil, "", 0, fmt.Errorf("build speech request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	key, err := voice.TTSKey()
	if err != nil {
		return nil, "", 0, fmt.Errorf("speech key: %w", err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := (&http.Client{Timeout: speechTimeout}).Do(req)
	if err != nil {
		return nil, "", 0, fmt.Errorf("speech request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", resp.StatusCode, nil
	}
	audio, err := io.ReadAll(io.LimitReader(resp.Body, maxSpeechAudio+1))
	if err != nil {
		return nil, "", 0, fmt.Errorf("read speech audio: %w", err)
	}
	if len(audio) > maxSpeechAudio {
		return nil, "", 0, errSpeechTooLarge
	}
	return audio, resp.Header.Get("Content-Type"), resp.StatusCode, nil
}

// POST /api/voice/sentences — records a sentence the user spoke, so the hook can tell the
// prompt it becomes. Body: {"session_id","terminal_id","text"}. Answers 201 {"id"}.
func (s *Server) handleVoiceSentence(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID  string `json:"session_id"`
		TerminalID string `json:"terminal_id"`
		Text       string `json:"text"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSpeechReqBody)
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.SessionID == "" {
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		jsonErr(w, http.StatusBadRequest, "text is required")
		return
	}
	if utf8.RuneCountInString(in.Text) > maxSentenceRunes {
		jsonErr(w, http.StatusBadRequest, fmt.Sprintf("text is longer than %d characters", maxSentenceRunes))
		return
	}
	sentence := s.voice.Add(in.SessionID, in.TerminalID, in.Text)
	if tail := s.voice.WatchReplies(in.SessionID); tail != nil {
		go s.pollVoiceReplies(tail)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"id": sentence.ID})
}

// pollVoiceReplies reads the session's transcript every voicePollInterval and broadcasts
// each answer text to a spoken sentence as voice_reply, until the tail is done.
func (s *Server) pollVoiceReplies(tail *voice.Tail) {
	every := s.voicePollEvery
	if every == 0 {
		every = voicePollInterval
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	logged := false
	for range ticker.C {
		replies, open, err := tail.Poll()
		if err != nil && !logged {
			// Logged once per tail: the transcript is read every second.
			log.Printf("voice: read answers to spoken sentences: %v", err)
			logged = true
		}
		for _, r := range replies {
			s.hub.BroadcastJSON("voice_reply", map[string]string{
				"session_id":  r.Sentence.SessionID,
				"terminal_id": r.Sentence.TerminalID,
				"sentence_id": r.Sentence.ID,
				"text":        r.Text,
			})
		}
		if !open {
			return
		}
	}
}

// POST /api/voice/prompt — tells the UserPromptSubmit hook whether a prompt is a sentence the
// user spoke; a sentence matches one prompt. Body: {"session_id","prompt"}. Answers {"voice"}.
func (s *Server) handleVoicePrompt(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID string `json:"session_id"`
		Prompt    string `json:"prompt"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSpeechReqBody)
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if in.SessionID == "" {
		jsonErr(w, http.StatusBadRequest, "session_id is required")
		return
	}
	json200(w, map[string]bool{"voice": s.voice.MatchPrompt(in.SessionID, in.Prompt)})
}
