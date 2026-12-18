package config

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"
)

// TestConfig_LanguageDefault verifies that the default language is "en".
func TestConfig_LanguageDefault(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := Default()
	if cfg.Language != "en" {
		t.Errorf("Default().Language = %q, want %q", cfg.Language, "en")
	}
}

// TestDefault_LLMMaxRetries verifies that the default LLM config has MaxRetries == 3.
func TestDefault_LLMMaxRetries(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := Default()
	if cfg.LLM.MaxRetries != 3 {
		t.Errorf("Default().LLM.MaxRetries = %d, want 3", cfg.LLM.MaxRetries)
	}
}

// TestValidLanguage_Enum verifies that only "sk" and "en" are accepted.
func TestValidLanguage_Enum(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"en", true},
		{"sk", true},
		{"de", false},
		{"", false},
		{"EN", false},
		{"SK", false},
		{"fr", false},
	}
	for _, tc := range cases {
		got := ValidLanguage(tc.input)
		if got != tc.want {
			t.Errorf("ValidLanguage(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestLoad_DevMode(t *testing.T) {
	os.Unsetenv("STRATUS_DEV")

	cases := []struct {
		name    string
		value   string
		set     bool
		wantDev bool
	}{
		{name: "unset", set: false, wantDev: false},
		{name: "empty string", value: "", set: true, wantDev: false},
		{name: "0", value: "0", set: true, wantDev: false},
		{name: "1", value: "1", set: true, wantDev: true},
		{name: "true", value: "true", set: true, wantDev: true},
		{name: "TRUE", value: "TRUE", set: true, wantDev: true},
		{name: "True", value: "True", set: true, wantDev: true},
		{name: "false", value: "false", set: true, wantDev: false},
		{name: "yes", value: "yes", set: true, wantDev: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tc.set {
				t.Setenv("STRATUS_DEV", tc.value)
			} else {
				os.Unsetenv("STRATUS_DEV")
			}

			cfg := Load()

			if cfg.DevMode != tc.wantDev {
				t.Errorf("DevMode = %v, want %v (STRATUS_DEV=%q set=%v)", cfg.DevMode, tc.wantDev, tc.value, tc.set)
			}
		})
	}
}

// TestLoad_IgnoresRemovedSections requires that a .stratus.json written for a build that
// still had Insight and managed teams loads: the sections of removed features are
// skipped, and the daily token budget under "evolution" is still honoured.
func TestLoad_IgnoresRemovedSections(t *testing.T) {
	cfg := loadWithJSON(t, `{
		"insight": {"enabled": true, "interval": 3600, "max_proposals": 5},
		"managed_team": {"enabled": true},
		"evolution": {"daily_token_budget": 2500000}
	}`)
	if cfg.DailyTokenBudget != 2500000 {
		t.Errorf("DailyTokenBudget = %d, want 2500000 from the legacy evolution key", cfg.DailyTokenBudget)
	}
}

func TestVexorConfig_IndexIntervalDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, n := range []int{0, -5} {
		got := VexorConfig{IndexIntervalMin: n}.IndexInterval()
		if got != 30*time.Minute {
			t.Errorf("IndexIntervalMin=%d: IndexInterval() = %v, want 30m", n, got)
		}
	}
	if got := (VexorConfig{IndexIntervalMin: 7}).IndexInterval(); got != 7*time.Minute {
		t.Errorf("IndexIntervalMin=7: IndexInterval() = %v, want 7m", got)
	}
	if got := Default().Vexor.IndexIntervalMin; got != 30 {
		t.Errorf("Default().Vexor.IndexIntervalMin = %d, want 30", got)
	}
}

func TestLoad_QuestionsDefault(t *testing.T) {
	if got := Default().Questions.WaitSeconds; got != 60 {
		t.Errorf("Default().Questions.WaitSeconds = %d, want 60", got)
	}
	if cfg := loadWithJSON(t, `{"language":"sk"}`); cfg.Questions.WaitSeconds != 60 {
		t.Errorf("without a questions key WaitSeconds = %d, want 60", cfg.Questions.WaitSeconds)
	}
	if cfg := loadWithJSON(t, `{"questions":{"wait_seconds":0}}`); cfg.Questions.WaitSeconds != 0 {
		t.Errorf("explicit 0 WaitSeconds = %d, want 0", cfg.Questions.WaitSeconds)
	}
	if cfg := loadWithJSON(t, `{"questions":{"wait_seconds":90}}`); cfg.Questions.WaitSeconds != 90 {
		t.Errorf("explicit 90 WaitSeconds = %d, want 90", cfg.Questions.WaitSeconds)
	}
}

func TestValidateQuestionsConfig_Bounds(t *testing.T) {
	for _, n := range []int{0, 1, 60, 600} {
		if err := ValidateQuestionsConfig(QuestionsConfig{WaitSeconds: n}); err != nil {
			t.Errorf("wait_seconds %d: unexpected error %v", n, err)
		}
	}
	for _, n := range []int{-1, 601} {
		if err := ValidateQuestionsConfig(QuestionsConfig{WaitSeconds: n}); err == nil {
			t.Errorf("wait_seconds %d: want an error", n)
		}
	}
}

// TestSave_KeepsTheReleaseKeyOfAnOlderVersion: the "release" section of a build that had rule 3
// loads, and saving the config leaves it as it was, so a .stratus.json kept in git does not change.
func TestSave_KeepsTheReleaseKeyOfAnOlderVersion(t *testing.T) {
	cfg := loadWithJSON(t, `{"release":{"deploy_commands":["make release"]}}`)
	if err := cfg.Save(".stratus.json"); err != nil {
		t.Fatalf("save: %v", err)
	}
	data, err := os.ReadFile(".stratus.json")
	if err != nil {
		t.Fatal(err)
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal(data, &sections); err != nil {
		t.Fatalf("saved config: %v", err)
	}
	var release any
	if err := json.Unmarshal(sections["release"], &release); err != nil {
		t.Fatalf("release section %q: %v", sections["release"], err)
	}
	want := map[string]any{"deploy_commands": []any{"make release"}}
	if !reflect.DeepEqual(release, want) {
		t.Errorf("release section = %v, want %v", release, want)
	}
}
