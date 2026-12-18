package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestVoiceKey_FromFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "stt.key")
	if err := os.WriteFile(path, []byte("  file-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		got  func() (string, error)
		want string
	}{
		{"file", STTConfig{APIKeyFile: path}.Key, "file-key"},
		{"home-relative file", STTConfig{APIKeyFile: "~/stt.key"}.Key, "file-key"},
		{"the inline key wins", STTConfig{APIKey: "inline", APIKeyFile: path}.Key, "inline"},
		{"no key", STTConfig{}.Key, ""},
		{"speech key file", VoiceConfig{TTSAPIKeyFile: path}.TTSKey, "file-key"},
	}
	for _, c := range cases {
		if got, err := c.got(); err != nil || got != c.want {
			t.Errorf("%s: key = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	if _, err := (STTConfig{APIKeyFile: filepath.Join(home, "missing.key")}).Key(); err == nil {
		t.Error("a missing key file should be an error")
	}
}

func TestValidateVoiceSettings_KeyFile(t *testing.T) {
	cases := []struct {
		file, wantErr string
	}{
		{"", ""},
		{"/home/me/.config/sola-voice/stt.key", ""},
		{"~/.config/sola-voice/stt.key", ""},
		{"relative/stt.key", "stt.api_key_file"},
		{"/a\nb", "stt.api_key_file"},
		{"/" + strings.Repeat("a", MaxVoiceEndpointRunes), "stt.api_key_file"},
	}
	for _, c := range cases {
		stt, voice := Default().STT, Default().Voice
		stt.APIKeyFile = c.file
		err := ValidateVoiceSettings(stt, voice)
		if (c.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("api_key_file %q: err = %v, want %q", c.file, err, c.wantErr)
		}
	}
	stt, voice := Default().STT, Default().Voice
	voice.TTSAPIKeyFile = "relative.key"
	if err := ValidateVoiceSettings(stt, voice); err == nil || !strings.Contains(err.Error(), "tts.api_key_file") {
		t.Errorf("relative tts key file: err = %v", err)
	}
}
