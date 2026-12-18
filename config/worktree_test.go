package config

import (
	"strings"
	"testing"
)

func TestLoad_WorktreeDefaultHasNoSetupCommands(t *testing.T) {
	if got := Default().Worktree.SetupCommands; len(got) != 0 {
		t.Errorf("Default().Worktree.SetupCommands = %v, want none", got)
	}
	cfg := loadWithJSON(t, `{"worktree":{"setup_commands":["make deps"]}}`)
	if got := cfg.Worktree.SetupCommands; len(got) != 1 || got[0] != "make deps" {
		t.Errorf("loaded setup_commands = %v, want [make deps]", got)
	}
}

func TestValidateWorktreeConfig_Bounds(t *testing.T) {
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = "make deps"
	}
	for name, ok := range map[string][]string{
		"none":       nil,
		"empty list": {},
		"ten":        ten,
		"300 runes":  {strings.Repeat("ž", 300)},
		"padded":     {"  npm ci  "},
	} {
		if err := ValidateWorktreeConfig(WorktreeConfig{SetupCommands: ok}); err != nil {
			t.Errorf("%s: unexpected error %v", name, err)
		}
	}
	for name, bad := range map[string][]string{
		"11 entries":  append(append([]string{}, ten...), "x"),
		"301 runes":   {strings.Repeat("a", 301)},
		"blank":       {"   "},
		"empty":       {""},
		"newline":     {"npm\nci"},
		"trailing lf": {"npm ci\n"},
		"cr":          {"npm\rci"},
	} {
		if err := ValidateWorktreeConfig(WorktreeConfig{SetupCommands: bad}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
