package hooks

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// verifyTailBytes is how much of the end of a verify command's output the hook keeps.
const verifyTailBytes = 2000

// verifyWaitDelay is how long the hook waits for the output pipes to close once the command's
// own process is gone: a background process it started may hold them open.
const verifyWaitDelay = time.Second

// verifyResult is the outcome of one run of the verify command.
type verifyResult struct {
	OK       bool
	ExitCode int
	TimedOut bool
	Tail     string
}

// tailWriter keeps the last max bytes written to it.
type tailWriter struct {
	buf []byte
	max int
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if len(w.buf) > 2*w.max {
		w.buf = append(w.buf[:0], w.buf[len(w.buf)-w.max:]...)
	}
	return len(p), nil
}

func (w *tailWriter) String() string {
	b := w.buf
	if len(b) > w.max {
		b = b[len(b)-w.max:]
	}
	return strings.ToValidUTF8(string(b), "")
}

// runVerify runs command with sh -c in dir, its own process group, and kills the whole group
// when limit passes. Standard output and error are joined; only their end is kept. started is
// false when the shell could not be started (the command did not run).
func runVerify(command, dir string, limit time.Duration) (res verifyResult, started bool) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out := &tailWriter{max: verifyTailBytes}
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = verifyWaitDelay

	err := cmd.Run()
	res.Tail = out.String()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut, res.ExitCode = true, -1
		return res, true
	}
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay): // the command passed, a leftover held the pipes
		res.OK = true
		return res, true
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitCode()
		return res, true
	}
	return res, false
}
