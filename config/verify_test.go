package config

import (
	"strings"
	"testing"
)

func TestValidateVerifyConfig(t *testing.T) {
	for _, ok := range []VerifyConfig{
		{Command: "go test ./...", TimeoutSeconds: 0},
		{Command: "", TimeoutSeconds: 0},
		{Command: "make check", TimeoutSeconds: MinVerifyTimeout},
		{Command: "make check", TimeoutSeconds: MaxVerifyTimeout},
		{Command: strings.Repeat("a", MaxVerifyCommandRunes)},
		{Command: strings.Repeat("š", MaxVerifyCommandRunes)}, // counted in characters, not bytes
	} {
		if err := ValidateVerifyConfig(ok); err != nil {
			t.Errorf("ValidateVerifyConfig(%+v) = %v, want ok", ok, err)
		}
	}
	for name, bad := range map[string]VerifyConfig{
		"301 characters": {Command: strings.Repeat("a", MaxVerifyCommandRunes+1)},
		"line break":     {Command: "a\nb"},
		"carriage ret":   {Command: "a\rb"},
		"limit 9":        {Command: "make check", TimeoutSeconds: MinVerifyTimeout - 1},
		"limit 1801":     {Command: "make check", TimeoutSeconds: MaxVerifyTimeout + 1},
		"negative limit": {Command: "make check", TimeoutSeconds: -1},
	} {
		if err := ValidateVerifyConfig(bad); err == nil {
			t.Errorf("%s: ValidateVerifyConfig(%+v) = nil, want an error", name, bad)
		}
	}
}

func TestLoad_VerifyDefaultIsOff(t *testing.T) {
	if got := Default().Verify; got.Command != "" {
		t.Errorf("Default().Verify = %+v, want no command", got)
	}
	cfg := loadWithJSON(t, `{"verify":{"command":"make check","timeout_seconds":60}}`)
	if got := cfg.Verify; got.Command != "make check" || got.TimeoutSeconds != 60 {
		t.Errorf("loaded verify = %+v", got)
	}
}
