package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeSystemdRun puts a systemd-run script with the given body first on PATH.
func fakeSystemdRun(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestHolderCommand_WithoutScopeRunsHolderDirectly(t *testing.T) {
	got := holderCommand("/bin/stratus", false, "/s", "x", []string{"claude", "--model", "fable"}).Args
	want := []string{"/bin/stratus", "pty-host", "--socket", "/s", "--id", "x", "--", "claude", "--model", "fable"}
	if !slices.Equal(got, want) {
		t.Errorf("holderCommand without scope runs %q, want %q", got, want)
	}
}

func TestHolderCommand_WithScopePrefixesSystemdRun(t *testing.T) {
	got := holderCommand("/bin/stratus", true, "/s", "x", nil).Args
	want := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "-p", "OOMPolicy=continue",
		"--description=Stratus terminál x", "--", "/bin/stratus", "pty-host", "--socket", "/s", "--id", "x"}
	if !slices.Equal(got, want) {
		t.Errorf("holderCommand with scope runs %q, want %q", got, want)
	}
}

func TestProbeScope_HangingSystemdRunTimesOut(t *testing.T) {
	fakeSystemdRun(t, "exec sleep 10\n")
	start := time.Now()
	err := probeScope(200 * time.Millisecond)
	if err == nil {
		t.Fatal("probeScope with a hanging systemd-run = nil, want an error")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("probeScope took %v, want it to stop near its 200ms limit", d)
	}
}

func TestProbeScope_FailingSystemdRunIsAnError(t *testing.T) {
	fakeSystemdRun(t, "echo no bus >&2\nexit 1\n")
	err := probeScope(time.Second)
	if err == nil {
		t.Fatal("probeScope with a failing systemd-run = nil, want an error")
	}
	if !strings.Contains(err.Error(), "no bus") {
		t.Errorf("probeScope error %q does not carry systemd-run's output", err)
	}
}

func TestScope_RunsWithOOMPolicyContinue(t *testing.T) {
	if err := probeScope(2 * time.Second); err != nil {
		t.Skipf("systemd user scopes unavailable: %v", err)
	}
	script := `systemctl --user show -p OOMPolicy "$(basename "$(cut -d: -f3 /proc/self/cgroup)")"`
	args := append(slices.Clone(scopePrefix[1:]), "sh", "-c", script)
	out, err := exec.Command(scopePrefix[0], args...).CombinedOutput()
	if err != nil {
		t.Fatalf("run in a scope: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "OOMPolicy=continue") {
		t.Errorf("scope properties = %q, want OOMPolicy=continue", out)
	}
}

func TestProbeScope_MissingSystemdRunHasNoEmptyOutputSuffix(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := probeScope(time.Second)
	if err == nil {
		t.Fatal("probeScope without systemd-run on PATH returned nil")
	}
	msg := err.Error()
	if strings.HasSuffix(strings.TrimSpace(msg), ":") || strings.Contains(msg, ": )") || strings.HasSuffix(msg, ": ") {
		t.Errorf("probeScope error %q ends in an empty output part", msg)
	}
}
