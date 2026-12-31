package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeOpenCode puts an opencode on PATH that logs its arguments; its service answers status.
func fakeOpenCode(t *testing.T, status, session string) (calls func() []string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$*" >> '` + log + `'
case "$*" in
"service status") echo '` + status + `' ;;
"api get /api/session/"*) [ -n '` + session + `' ] || exit 1; echo '` + session + `' ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	return func() []string {
		raw, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
}

func TestLoadOpenCodeSession_LoadsFolderOfSession(t *testing.T) {
	calls := fakeOpenCode(t, "http://127.0.0.1:1", `{"data":{"id":"ses_a","location":{"directory":"/home/u/môj obchod"}}}`)
	if err := loadOpenCodeSession(context.Background(), "ses_a"); err != nil {
		t.Fatal(err)
	}
	want := []string{"service status", "api get /api/session/ses_a",
		"api get /api/location?location%5Bdirectory%5D=%2Fhome%2Fu%2Fm%C3%B4j+obchod"}
	if got := calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestLoadOpenCodeSession_NeverStartsTheService(t *testing.T) {
	calls := fakeOpenCode(t, "stopped", "")
	if err := loadOpenCodeSession(context.Background(), "ses_a"); err == nil {
		t.Error("no error without a running service")
	}
	if got := calls(); len(got) != 1 || got[0] != "service status" { // `opencode api` would start one
		t.Errorf("calls = %q, want only the status", got)
	}
}

func TestLoadOpenCodeSession_UnknownSession(t *testing.T) {
	for name, session := range map[string]string{"refused": "", "no folder": `{"data":{}}`, "no JSON": "x"} {
		t.Run(name, func(t *testing.T) {
			calls := fakeOpenCode(t, "http://127.0.0.1:1", session)
			if err := loadOpenCodeSession(context.Background(), "ses_a/../b"); err == nil {
				t.Error("no error for a session OpenCode does not have")
			}
			if got := calls(); len(got) != 2 || got[1] != "api get /api/session/ses_a%2F..%2Fb" {
				t.Errorf("calls = %q", got)
			}
		})
	}
}
