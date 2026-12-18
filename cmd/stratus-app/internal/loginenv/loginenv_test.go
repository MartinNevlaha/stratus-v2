package loginenv

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeShell writes an executable #!/bin/sh script that ignores its arguments.
func fakeShell(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake shell: %v", err)
	}
	return path
}

func TestResolve_ReturnsEnvAfterMarker(t *testing.T) {
	sh := fakeShell(t, `printf 'motd junk\n__STRATUS_APP_ENV__A=1\0PATH=/x\0\0noequals\0'`)

	got, err := Resolve(context.Background(), sh, []string{"PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if want := []string{"A=1", "PATH=/x"}; !slices.Equal(got, want) {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
}

func TestResolve_DropsTextAfterTheLastEntry(t *testing.T) {
	// env -0 ends every entry with NUL; what a logout script prints after it is no entry.
	sh := fakeShell(t, `printf '__STRATUS_APP_ENV__PATH=/x\0A=1\0logout: bye TERM=dumb\n'`)

	got, err := Resolve(context.Background(), sh, []string{"PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if want := []string{"PATH=/x", "A=1"}; !slices.Equal(got, want) {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
}

func TestResolve_MissingMarker(t *testing.T) {
	sh := fakeShell(t, `printf 'A=1\0PATH=/x\0'`)

	if got, err := Resolve(context.Background(), sh, nil); err == nil {
		t.Errorf("Resolve = %q, want an error", got)
	}
}

func TestResolve_ShellFails(t *testing.T) {
	sh := fakeShell(t, `printf '__STRATUS_APP_ENV__PATH=/x\0'; exit 3`)

	if got, err := Resolve(context.Background(), sh, nil); err == nil {
		t.Errorf("Resolve = %q, want an error", got)
	}
}

func TestResolve_NoPath(t *testing.T) {
	sh := fakeShell(t, `printf '__STRATUS_APP_ENV__A=1\0'`)

	if got, err := Resolve(context.Background(), sh, nil); err == nil {
		t.Errorf("Resolve = %q, want an error", got)
	}
}

func TestResolve_Timeout(t *testing.T) {
	sh := fakeShell(t, `sleep 5`)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := Resolve(ctx, sh, nil)
	if err == nil {
		t.Fatal("Resolve returned no error for a shell that outlives the context")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Resolve took %s, want under 2s", took)
	}
}

func TestResolve_RealBash(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no /bin/bash")
	}
	// A temporary HOME keeps the developer's own rc files out of the test.
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "STRATUS_PROBE=yes"}

	got, err := Resolve(context.Background(), "/bin/bash", env)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !slices.Contains(got, "STRATUS_PROBE=yes") {
		t.Errorf("Resolve = %q, want it to contain STRATUS_PROBE=yes", got)
	}
}

func TestResolve_SucceedsWhenRcLeavesJobHoldingStdout(t *testing.T) {
	// A background job from an rc file keeps stdout open after the shell exits 0.
	sh := fakeShell(t, `sleep 2 & printf '__STRATUS_APP_ENV__PATH=/x\0'`)

	got, err := Resolve(context.Background(), sh, []string{"PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if want := []string{"PATH=/x"}; !slices.Equal(got, want) {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
}

func TestResolve_TimeoutKillsShellChildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	sh := fakeShell(t, `sleep 30 &
echo $! > "$STRATUS_PID_FILE"
wait`)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	if _, err := Resolve(ctx, sh, []string{"PATH=/usr/bin:/bin", "STRATUS_PID_FILE=" + pidFile}); err == nil {
		t.Fatal("Resolve returned no error for a shell that outlives the context")
	}

	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("parse pid %q: %v", raw, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	// A killed orphan stays a zombie until it is reaped, so poll.
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) != syscall.ESRCH {
		if time.Now().After(deadline) {
			t.Fatalf("child %d of the shell is still alive after Resolve timed out", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
