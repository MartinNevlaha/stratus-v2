package api

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/config"
)

// voiceSettings is the answer of GET and PUT /api/config/voice. It tells whether a key is
// stored and never contains one.
type voiceSettings struct {
	STT struct {
		Endpoint string `json:"endpoint"`
		Model    string `json:"model"`
		Language string `json:"language"`
		HasKey   bool   `json:"has_key"`
	} `json:"stt"`
	TTS struct {
		Endpoint string `json:"endpoint"`
		Model    string `json:"model"`
		Voice    string `json:"voice"`
		HasKey   bool   `json:"has_key"`
	} `json:"tts"`
	SilenceMS int `json:"silence_ms"`
}

func voiceSettingsOf(stt config.STTConfig, voice config.VoiceConfig) voiceSettings {
	var out voiceSettings
	out.STT.Endpoint, out.STT.Model, out.STT.Language = stt.Endpoint, stt.Model, stt.Language
	out.STT.HasKey = stt.APIKey != "" || stt.APIKeyFile != ""
	out.TTS.Endpoint, out.TTS.Model, out.TTS.Voice = voice.TTSEndpoint, voice.TTSModel, voice.TTSVoice
	out.TTS.HasKey = voice.TTSAPIKey != "" || voice.TTSAPIKeyFile != ""
	out.SilenceMS = voice.SilenceMS
	return out
}

// GET /api/config/voice — returns the transcription and speech settings; keys only as has_key.
func (s *Server) handleGetVoiceConfig(w http.ResponseWriter, r *http.Request) {
	var out voiceSettings
	_ = config.WithWriteLock(func() error { // read while no config save is running
		out = voiceSettingsOf(s.cfg.STT, s.cfg.Voice)
		return nil
	})
	json200(w, out)
}

// PUT /api/config/voice — replaces the transcription and speech settings.
// Body: {"stt":{"endpoint","model","language","api_key"?},"tts":{"endpoint","model","voice","api_key"?},"silence_ms"}.
// A key is write-only: absent keeps the stored one while its endpoint stays on the same
// scheme, host and port (another server drops it), "" clears it, any other value replaces it.
// A stored key file (api_key_file in .stratus.json) follows the same rules as the stored key.
// A trailing "/" of an endpoint is trimmed, since the proxies append "/v1/...".
// A model the shared local container must now serve is installed there in the background.
func (s *Server) handlePutVoiceConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		STT struct {
			Endpoint string  `json:"endpoint"`
			Model    string  `json:"model"`
			Language string  `json:"language"`
			APIKey   *string `json:"api_key"` // a pointer tells an absent key from ""
		} `json:"stt"`
		TTS struct {
			Endpoint string  `json:"endpoint"`
			Model    string  `json:"model"`
			Voice    string  `json:"voice"`
			APIKey   *string `json:"api_key"`
		} `json:"tts"`
		SilenceMS int `json:"silence_ms"`
	}
	if err := decodeBody(r, &in); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	in.STT.Endpoint = strings.TrimRight(in.STT.Endpoint, "/")
	in.TTS.Endpoint = strings.TrimRight(in.TTS.Endpoint, "/")
	stt := config.STTConfig{Endpoint: in.STT.Endpoint, Model: in.STT.Model, Language: in.STT.Language}
	if in.STT.APIKey != nil {
		stt.APIKey = *in.STT.APIKey
	}
	voice := config.VoiceConfig{TTSEndpoint: in.TTS.Endpoint, TTSModel: in.TTS.Model, TTSVoice: in.TTS.Voice, SilenceMS: in.SilenceMS}
	if in.TTS.APIKey != nil {
		voice.TTSAPIKey = *in.TTS.APIKey
	}
	if err := config.ValidateVoiceSettings(stt, voice); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}

	var out voiceSettings
	var install []string // models the shared local container must now serve
	err := config.WithWriteLock(func() error {
		if in.STT.APIKey == nil && sameServer(stt.Endpoint, s.cfg.STT.Endpoint) {
			stt.APIKey, stt.APIKeyFile = s.cfg.STT.APIKey, s.cfg.STT.APIKeyFile
		}
		if in.TTS.APIKey == nil && sameServer(voice.TTSEndpoint, s.cfg.Voice.TTSEndpoint) {
			voice.TTSAPIKey, voice.TTSAPIKeyFile = s.cfg.Voice.TTSAPIKey, s.cfg.Voice.TTSAPIKeyFile
		}
		prevSTT, prevVoice := s.cfg.STT, s.cfg.Voice
		s.cfg.STT, s.cfg.Voice = stt, voice
		if err := s.cfg.SaveLocked(filepath.Join(s.projectRoot, ".stratus.json")); err != nil {
			s.cfg.STT, s.cfg.Voice = prevSTT, prevVoice
			return err
		}
		out = voiceSettingsOf(stt, voice)
		if newLocalModel(prevSTT.Endpoint, prevSTT.Model, stt.Endpoint, stt.Model) {
			install = append(install, stt.Model)
		}
		if newLocalModel(prevVoice.TTSEndpoint, prevVoice.TTSModel, voice.TTSEndpoint, voice.TTSModel) {
			install = append(install, voice.TTSModel)
		}
		return nil
	})
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "save config: "+err.Error())
		return
	}

	if s.modelInstall != nil {
		for _, model := range install {
			s.modelInstall(model)
		}
	}
	json200(w, out)
}

// newLocalModel reports whether an endpoint saved with model points at the shared local
// container while it did not before or served another model there; the container downloads
// a model only when asked to install it.
func newLocalModel(prevEndpoint, prevModel, endpoint, model string) bool {
	return config.PointsAtLocalSTT(endpoint) && (model != prevModel || !config.PointsAtLocalSTT(prevEndpoint))
}

// sameServer reports whether two endpoints have the same scheme, host and port, so a stored
// key never follows its endpoint to another server.
func sameServer(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}
