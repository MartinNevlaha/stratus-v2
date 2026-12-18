package config

import "testing"

func TestDefault_VoiceSettings(t *testing.T) {
	want := VoiceConfig{
		TTSEndpoint: "http://localhost:8011",
		TTSModel:    "speaches-ai/piper-sk_SK-lili-medium",
		TTSVoice:    "lili",
		SilenceMS:   800,
	}
	if got := Default().Voice; got != want {
		t.Errorf("Default().Voice = %+v, want %+v", got, want)
	}
	if got := Default().STT.APIKey; got != "" {
		t.Errorf("Default().STT.APIKey = %q, want none", got)
	}
	cfg := loadWithJSON(t, `{"voice":{"tts_voice":"other"},"stt":{"api_key":"k"}}`)
	if cfg.Voice.TTSVoice != "other" || cfg.Voice.TTSModel != want.TTSModel || cfg.Voice.SilenceMS != 800 {
		t.Errorf("loaded voice = %+v, want tts_voice other and the other defaults", cfg.Voice)
	}
	if cfg.STT.APIKey != "k" {
		t.Errorf("loaded stt.api_key = %q, want k", cfg.STT.APIKey)
	}
}

func TestPointsAtLocalSTT(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"http://localhost:8011":  true,
		"http://127.0.0.1:8011/": true,
		"http://[::1]:8011":      true,
		"http://localhost:8000":  false,
		"http://10.0.0.5:8011":   false,
		"":                       false,
		"not a url":              false,
	} {
		if got := PointsAtLocalSTT(endpoint); got != want {
			t.Errorf("PointsAtLocalSTT(%q) = %t, want %t", endpoint, got, want)
		}
	}
}
