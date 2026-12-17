package config

import (
	"strings"
	"testing"
)

func TestLoad_ReleaseDefaultHasNoDeployCommands(t *testing.T) {
	if got := Default().Release.DeployCommands; len(got) != 0 {
		t.Errorf("Default().Release.DeployCommands = %v, want none", got)
	}
	cfg := loadWithJSON(t, `{"release":{"deploy_commands":["make release"]}}`)
	if got := cfg.Release.DeployCommands; len(got) != 1 || got[0] != "make release" {
		t.Errorf("loaded deploy_commands = %v, want [make release]", got)
	}
}

func TestValidateReleaseConfig_Bounds(t *testing.T) {
	twenty := make([]string, 20)
	for i := range twenty {
		twenty[i] = "make release"
	}
	for name, ok := range map[string][]string{
		"none":         nil,
		"empty list":   {},
		"twenty":       twenty,
		"200 runes":    {strings.Repeat("ž", 200)},
		"padded":       {"  make release  "},
		"with options": {"kubectl apply -f deploy/"},
	} {
		if err := ValidateReleaseConfig(ReleaseConfig{DeployCommands: ok}); err != nil {
			t.Errorf("%s: unexpected error %v", name, err)
		}
	}
	for name, bad := range map[string][]string{
		"21 entries":  append(append([]string{}, twenty...), "x"),
		"201 runes":   {strings.Repeat("a", 201)},
		"blank":       {"   "},
		"empty":       {""},
		"newline":     {"make\nrelease"},
		"trailing lf": {"make release\n"},
		"cr":          {"make\rrelease"},
	} {
		if err := ValidateReleaseConfig(ReleaseConfig{DeployCommands: bad}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
