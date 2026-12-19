package terminal

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// scopePrefix runs a command in its own transient user scope. OOMPolicy=continue
// keeps systemd from stopping the scope's other processes when the kernel
// kills one of them, so an OOM kill inside a terminal stays inside it.
var scopePrefix = []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "-p", "OOMPolicy=continue"}

// probeScope reports whether a scope can be started: it runs `true` in one
// within timeout. systemd-run is looked up on PATH.
func probeScope(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, scopePrefix[0], append(scopePrefix[1:len(scopePrefix):len(scopePrefix)], "true")...)
	cmd.WaitDelay = time.Second // do not wait on pipes a killed child's children still hold
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("probe systemd scope: no answer within %v: %w", timeout, ctx.Err())
		}
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("probe systemd scope: %w: %s", err, msg)
		}
		return fmt.Errorf("probe systemd scope: %w", err)
	}
	return nil
}

// scopeAvailable probes once per process; tests replace it.
var scopeAvailable = sync.OnceValue(func() bool {
	if runtime.GOOS != "linux" {
		return false // systemd user scopes exist only on Linux
	}
	if err := probeScope(2 * time.Second); err != nil {
		log.Printf("terminal: systemd user scopes unavailable (%v); terminals share the server's cgroup", err)
		return false
	}
	return true
})

// holderCommand returns the command that runs the holder of id on socket, with
// command after `--`. With scoped, systemd-run execs the holder in a scope of
// its own, so the pid stays the one the caller started.
func holderCommand(exe string, scoped bool, socket, id string, command []string) *exec.Cmd {
	var args []string
	if scoped {
		args = append(args, scopePrefix[1:]...)
		args = append(args, "--description=Stratus terminál "+id, "--", exe)
	}
	args = append(args, "pty-host", "--socket", socket, "--id", id)
	if len(command) > 0 {
		args = append(append(args, "--"), command...)
	}
	if scoped {
		return exec.Command(scopePrefix[0], args...)
	}
	return exec.Command(exe, args...)
}
