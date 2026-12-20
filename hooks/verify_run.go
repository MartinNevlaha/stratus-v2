package hooks

import (
	"context"
	"errors"
	"os/exec"
	"os/signal"
	"strings"
	"sync/atomic"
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
	// Interrupted is true when the hook was told to end (SIGTERM, SIGINT, SIGHUP) while the
	// command ran: the group was killed and the run is neither a pass nor a failure.
	Interrupted bool
	Tail        string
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
// when limit passes, when the hook is told to end, and once the shell has exited (a process it
// left in the background does not outlive the run). Standard output and error are joined; only
// their end is kept. started is false when the shell could not be started (the command did not
// run).
func runVerify(command, dir string, limit time.Duration) (res verifyResult, started bool) {
	sigCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer stopSignals()
	ctx, cancel := context.WithTimeout(sigCtx, limit)
	defer cancel()
	out := &tailWriter{max: verifyTailBytes}
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Cancel runs only while the shell still runs, so what it saw is why the run was cut short.
	var cut atomic.Int32
	const (
		cutTimeout = iota + 1
		cutSignal
	)
	cmd.Cancel = func() error {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cut.Store(cutTimeout)
		} else {
			cut.Store(cutSignal)
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = verifyWaitDelay

	err := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // leftovers of the shell; ESRCH when none
	}
	res.Tail = out.String()
	switch cut.Load() {
	case cutTimeout:
		res.TimedOut, res.ExitCode = true, -1
		return res, true
	case cutSignal:
		res.Interrupted, res.ExitCode = true, -1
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
