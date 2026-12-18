// Package loginenv reads the environment the user's login shell sets up.
//
// The window started from the desktop menu or autostart has the desktop
// session's environment, without what ~/.profile and ~/.bashrc add (go, nvm's
// node, brew). Servers the window starts, and the leads, hooks and MCP servers
// under them, need that environment.
package loginenv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const marker = "__STRATUS_APP_ENV__"

// Resolve runs shell as an interactive login shell with env and returns the
// environment it ends up with, as KEY=VALUE entries. It fails when the shell
// fails or outlives ctx, prints no marker, or the result has no PATH. A shell
// that exits 0 but leaves a background job holding its stdout open counts as
// successful: the output it printed is used.
func Resolve(ctx context.Context, shell string, env []string) ([]string, error) {
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", "printf %s "+marker+"; command env -0")
	cmd.Env = env
	// Nil Stdin reads from os.DevNull and nil Stderr is discarded.
	cmd.Stdin = nil
	cmd.Stderr = nil
	// An interactive shell must not take over the terminal the app may run in.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// On timeout kill the whole process group, not only the shell: the rc files'
	// children (an ssh-add askpass dialog, say) would otherwise survive.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A child of an rc file can hold stdout open after the shell is killed.
	cmd.WaitDelay = time.Second

	out, err := cmd.Output()
	// ErrWaitDelay: the shell itself succeeded, only a child kept stdout open.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return nil, fmt.Errorf("run %s -l -i: %w", shell, err)
	}
	_, after, found := bytes.Cut(out, []byte(marker))
	if !found {
		return nil, fmt.Errorf("run %s -l -i: no environment marker in its output", shell)
	}

	var result []string
	hasPath := false
	// Every entry env -0 prints ends with NUL; text after the last one (a logout script's
	// output, say) is not an entry.
	if i := bytes.LastIndexByte(after, 0); i >= 0 {
		after = after[:i]
	} else {
		after = nil
	}
	for _, entry := range strings.Split(string(after), "\x00") {
		name, _, ok := strings.Cut(entry, "=")
		if entry == "" || !ok {
			continue
		}
		hasPath = hasPath || name == "PATH"
		result = append(result, entry)
	}
	if !hasPath {
		return nil, fmt.Errorf("run %s -l -i: environment has no PATH", shell)
	}
	return result, nil
}
