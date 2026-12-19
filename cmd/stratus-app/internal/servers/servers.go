// Package servers finds the stratus binary and looks after each project's
// Stratus server: it reads the project's port, checks that the server on it
// serves that project, starts a missing server detached, restarts servers onto
// a newly installed binary, and stops a server together with its terminals.
package servers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Health is the answer of GET /api/health. Servers from v0.26.0 leave
// Version, ProjectRoot and PID empty.
type Health struct {
	Status      string `json:"status"`
	Version     string `json:"version"`
	ProjectRoot string `json:"project_root"`
	PID         int    `json:"pid"`
}

// ErrRestartUnsupported is returned by Restart when the server has no restart
// endpoint (v0.26.0).
var ErrRestartUnsupported = errors.New("server too old to restart from the app")

const pollInterval = 250 * time.Millisecond

var defaultClient = &http.Client{Timeout: 2 * time.Second}

// Manager finds, probes, starts and restarts project servers. Zero values of
// Env, Client, the timeouts, Run and Spawn mean the defaults noted beside
// them. A Manager must not be copied after first use.
type Manager struct {
	Stratus        string          // the stratus binary
	Home           string          // the user's home directory
	LogDir         string          // <home>/.stratus/app/logs
	Env            func() []string // base environment; nil means os.Environ()
	Client         *http.Client    // nil: 2 s timeout
	StartTimeout   time.Duration   // 0: 20 s
	RestartTimeout time.Duration   // 0: 30 s
	StopTimeout    time.Duration   // 0: 10 s
	// Run runs Stratus with args in dir and returns its trimmed stdout; nil
	// runs m.Stratus with ServerEnv.
	Run func(ctx context.Context, dir string, args ...string) (string, error)
	// Spawn starts a server; nil means cmd.Start.
	Spawn func(cmd *exec.Cmd) error
	// Kill sends sig to the process pid; nil means syscall.Kill.
	Kill func(pid int, sig syscall.Signal) error

	mu     sync.Mutex
	ports  map[string]cachedPort  // by root
	starts map[string]*sync.Mutex // by root: one start at a time
}

type cachedPort struct {
	mtime time.Time // of the root's .stratus.json when the port was read
	port  int
}

// FindStratus returns the stratus binary next to the app, else the one on
// PATH, else <home>/go/bin/stratus.
func FindStratus(appExe string, lookPath func(string) (string, error), home string) (string, error) {
	next := filepath.Join(filepath.Dir(appExe), "stratus")
	if isExecutable(next) {
		return next, nil
	}
	if p, err := lookPath("stratus"); err == nil {
		return p, nil
	}
	goBin := filepath.Join(home, "go", "bin", "stratus")
	if isExecutable(goBin) {
		return goBin, nil
	}
	return "", fmt.Errorf("find stratus: not at %s, on PATH or at %s", next, goBin)
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// ServerEnv is the environment to run Stratus with in dir: base without the
// CLAUDE* variables of the session the app may run in, without STRATUS_PORT
// (which would override every project's port) and without its PWD (replaced by
// dir, where the process runs; none when dir is empty), and with the
// directory of stratusBin, <home>/.local/bin and <home>/go/bin put in front of
// PATH when missing; an app started from the desktop menu lacks them.
func ServerEnv(base []string, stratusBin, home, dir string) []string {
	env := make([]string, 0, len(base)+1)
	path := ""
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(name, "CLAUDE"), name == "STRATUS_PORT", name == "PWD":
		case name == "PATH":
			path = value
		default:
			env = append(env, kv)
		}
	}
	dirs := filepath.SplitList(path)
	var front []string
	for _, dir := range []string{filepath.Dir(stratusBin), filepath.Join(home, ".local", "bin"), filepath.Join(home, "go", "bin")} {
		if !slices.Contains(dirs, dir) && !slices.Contains(front, dir) {
			front = append(front, dir)
		}
	}
	env = append(env, "PATH="+strings.Join(append(front, dirs...), string(os.PathListSeparator)))
	if dir != "" {
		env = append(env, "PWD="+dir)
	}
	return env
}

// LogPath is where the output of root's server goes: the project's name plus
// a short hash of root, so that two projects with one name keep apart.
func LogPath(logDir, root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(logDir, fmt.Sprintf("%s-%x.log", filepath.Base(root), sum[:4]))
}

// NewerVersion reports whether the installed version x.y.z is newer than the
// running one. A server that reports no version (v0.26.0) is older; an
// installed or running version that is not x.y.z (with an optional leading v)
// is never older.
func NewerVersion(installed, running string) bool {
	inst, ok := parseVersion(installed)
	if !ok {
		return false
	}
	if running == "" {
		return true
	}
	run, ok := parseVersion(running)
	return ok && slices.Compare(inst[:], run[:]) > 0
}

func parseVersion(s string) ([3]uint64, bool) {
	var v [3]uint64
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != len(v) {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// Port returns the port of root's server, as `stratus port` run in root
// prints it. The answer is kept until root's .stratus.json changes its mtime.
func (m *Manager) Port(ctx context.Context, root string) (int, error) {
	var mtime time.Time // zero while .stratus.json is missing
	if fi, err := os.Stat(filepath.Join(root, ".stratus.json")); err == nil {
		mtime = fi.ModTime()
	}
	m.mu.Lock()
	cached, ok := m.ports[root]
	m.mu.Unlock()
	if ok && cached.mtime.Equal(mtime) {
		return cached.port, nil
	}

	out, err := m.run(ctx, root, "port")
	if err != nil {
		return 0, fmt.Errorf("read the port of %s: %w", root, err)
	}
	port, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("read the port of %s: unexpected output %q", root, out)
	}
	m.mu.Lock()
	if m.ports == nil {
		m.ports = make(map[string]cachedPort)
	}
	m.ports[root] = cachedPort{mtime: mtime, port: port}
	m.mu.Unlock()
	return port, nil
}

// Probe asks the server on root's port for its health. It is ok when the
// server serves root (its project_root equals root with symlinks resolved) or
// reports no root (v0.26.0). The server of another project yields its health
// and false.
func (m *Manager) Probe(ctx context.Context, root string) (Health, bool) {
	port, err := m.Port(ctx, root)
	if err != nil {
		return Health{}, false
	}
	return m.probePort(ctx, root, port)
}

func (m *Manager) probePort(ctx context.Context, root string, port int) (Health, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/health", port), nil)
	if err != nil {
		return Health{}, false
	}
	resp, err := m.client().Do(req)
	if err != nil {
		return Health{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Health{}, false
	}
	var h Health
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
		return Health{}, false
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved // the server reports its root with symlinks resolved
	}
	return h, h.Status == "ok" && (h.ProjectRoot == "" || h.ProjectRoot == root)
}

// Ensure returns the port of root's server, starting the server first when
// none answers. The server runs detached in its own session, so it outlives
// the app unless Stop stops it; its output is appended to LogPath(m.LogDir, root).
// Concurrent calls for one root start at most one server.
func (m *Manager) Ensure(ctx context.Context, root string) (int, error) {
	lock := m.startLock(root)
	lock.Lock()
	defer lock.Unlock()

	port, err := m.Port(ctx, root)
	if err != nil {
		return 0, err
	}
	if _, ok := m.probePort(ctx, root, port); ok {
		return port, nil
	}
	// The probe also fails once ctx has ended; a caller that is gone must not
	// start a server, least of all beside a healthy one.
	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("ensure the server of %s: %w", root, err)
	}

	logPath := LogPath(m.LogDir, root)
	if err := m.startServer(root, logPath); err != nil {
		return 0, err
	}
	timeout := m.startTimeout()
	err = waitUntil(ctx, timeout, func(ctx context.Context) bool {
		// The server may move to another port and save it to .stratus.json.
		p, err := m.Port(ctx, root)
		if err != nil {
			return false
		}
		if _, ok := m.probePort(ctx, root, p); !ok {
			return false
		}
		port = p
		return true
	})
	switch {
	case errors.Is(err, errWaitTimedOut):
		return 0, fmt.Errorf("server did not start within %s; see %s", timeout, logPath)
	case err != nil:
		return 0, fmt.Errorf("wait for the server of %s: %w", root, err)
	}
	return port, nil
}

// startServer spawns `stratus serve` in root, detached, with no stdin and
// stdout and stderr appended to logPath.
func (m *Manager) startServer(root, logPath string) error {
	if err := os.MkdirAll(m.LogDir, 0o700); err != nil {
		return fmt.Errorf("create log dir %s: %w", m.LogDir, err)
	}
	logFile, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open server log %s: %w", logPath, err)
	}
	defer logFile.Close() // the server holds its own copy

	cmd := exec.Command(m.Stratus, "serve")
	cmd.Dir = root
	cmd.Env = ServerEnv(m.env(), m.Stratus, m.Home, root)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// Descriptors the window's C libraries (GTK, WebKit, Mesa) opened without
	// close-on-exec would otherwise leak into the server and its terminals;
	// Go closes only close-on-exec descriptors in the child.
	if err := unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC); err != nil {
		log.Printf("servers: mark inherited descriptors close-on-exec: %v", err)
	}
	spawn := m.Spawn
	if spawn == nil {
		spawn = (*exec.Cmd).Start
	}
	if err := spawn(cmd); err != nil {
		return fmt.Errorf("start stratus serve in %s: %w", root, err)
	}
	go cmd.Wait() // reap the server should it exit while the app runs
	return nil
}

func (m *Manager) startLock(root string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.starts == nil {
		m.starts = make(map[string]*sync.Mutex)
	}
	lock := m.starts[root]
	if lock == nil {
		lock = new(sync.Mutex)
		m.starts[root] = lock
	}
	return lock
}

// InstalledVersion returns the version of m.Stratus: "stratus v0.27.0" →
// "0.27.0".
func (m *Manager) InstalledVersion(ctx context.Context) (string, error) {
	out, err := m.run(ctx, "", "version")
	if err != nil {
		return "", fmt.Errorf("read the installed stratus version: %w", err)
	}
	v, ok := strings.CutPrefix(strings.TrimSpace(out), "stratus v")
	if !ok || v == "" {
		return "", fmt.Errorf("read the installed stratus version: unexpected output %q", out)
	}
	return v, nil
}

// Restart asks root's server to restart onto the installed binary and waits
// until it reports version want. It fails at once for an empty want and,
// without asking anything, when root's own server does not answer on root's
// port, so another project's server is never restarted. A server without the
// restart endpoint (v0.26.0) yields ErrRestartUnsupported.
func (m *Manager) Restart(ctx context.Context, root, want string) error {
	if want == "" {
		return fmt.Errorf("restart the server of %s: no version to wait for", root)
	}
	port, err := m.Port(ctx, root)
	if err != nil {
		return err
	}
	if _, ok := m.probePort(ctx, root, port); !ok {
		return fmt.Errorf("restart the server of %s: no server of the project answers on port %d", root, port)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/system/restart", port), nil)
	if err != nil {
		return fmt.Errorf("build the restart request for %s: %w", root, err)
	}
	resp, err := m.client().Do(req)
	if err != nil {
		return fmt.Errorf("ask the server of %s to restart: %w", root, err)
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusAccepted, http.StatusConflict: // restarting now, or already updating or restarting
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return fmt.Errorf("restart the server of %s: %w", root, ErrRestartUnsupported)
	default:
		return fmt.Errorf("restart the server of %s: unexpected status %s", root, resp.Status)
	}

	timeout := m.restartTimeout()
	err = waitUntil(ctx, timeout, func(ctx context.Context) bool {
		h, ok := m.Probe(ctx, root) // fails while the server is down
		return ok && h.Version == want
	})
	switch {
	case errors.Is(err, errWaitTimedOut):
		return fmt.Errorf("server of %s did not come back on version %s within %s", root, want, timeout)
	case err != nil:
		return fmt.Errorf("wait for the server of %s to restart: %w", root, err)
	}
	return nil
}

// Stop closes the terminals of root's server, then sends the server SIGTERM
// and waits until it no longer answers. It does nothing when no server of root
// answers on root's port, so another project's server is never stopped. A
// terminal that cannot be closed is named in the error, but the server is
// still stopped; a server that reports no pid (v0.26.0) is left alone. A
// start of root's server in progress (Ensure) is waited for first, so the
// server it starts is stopped too.
func (m *Manager) Stop(ctx context.Context, root string) error {
	lock := m.startLock(root)
	lock.Lock()
	defer lock.Unlock()

	port, err := m.Port(ctx, root)
	if err != nil {
		return err
	}
	h, ok := m.probePort(ctx, root, port)
	if !ok {
		return nil
	}
	if h.PID <= 0 {
		return fmt.Errorf("stop the server of %s: it reports no pid", root)
	}

	// The server leaves its terminals running when it exits, so they are
	// closed first.
	termErr := m.closeTerminals(ctx, root, port)

	kill := m.Kill
	if kill == nil {
		kill = syscall.Kill
	}
	if err := kill(h.PID, syscall.SIGTERM); err != nil {
		return errors.Join(termErr, fmt.Errorf("signal the server of %s (pid %d): %w", root, h.PID, err))
	}
	timeout := m.stopTimeout()
	err = waitUntil(ctx, timeout, func(ctx context.Context) bool {
		_, ok := m.probePort(ctx, root, port)
		return !ok
	})
	switch {
	case errors.Is(err, errWaitTimedOut):
		err = fmt.Errorf("server of %s did not stop within %s", root, timeout)
	case err != nil:
		err = fmt.Errorf("wait for the server of %s to stop: %w", root, err)
	}
	return errors.Join(termErr, err)
}

// closeTerminals closes every terminal of the server on port. A terminal that
// is already gone (404) is not an error.
func (m *Manager) closeTerminals(ctx context.Context, root string, port int) error {
	base := fmt.Sprintf("http://127.0.0.1:%d/api/terminals", port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base, nil)
	if err != nil {
		return fmt.Errorf("build the terminal list request for %s: %w", root, err)
	}
	resp, err := m.client().Do(req)
	if err != nil {
		return fmt.Errorf("list the terminals of %s: %w", root, err)
	}
	var list struct {
		Terminals []struct {
			ID string `json:"id"`
		} `json:"terminals"`
	}
	err = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("list the terminals of %s: unexpected status %s", root, resp.Status)
	}
	if err != nil {
		return fmt.Errorf("read the terminals of %s: %w", root, err)
	}

	var errs []error
	for _, t := range list.Terminals {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, base+"/"+url.PathEscape(t.ID), nil)
		if err != nil {
			errs = append(errs, fmt.Errorf("close terminal %s of %s: %w", t.ID, root, err))
			continue
		}
		resp, err := m.client().Do(req)
		if err != nil {
			errs = append(errs, fmt.Errorf("close terminal %s of %s: %w", t.ID, root, err))
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
			errs = append(errs, fmt.Errorf("close terminal %s of %s: unexpected status %s", t.ID, root, resp.Status))
		}
	}
	return errors.Join(errs...)
}

// errWaitTimedOut ends a waitUntil that ran out of time.
var errWaitTimedOut = errors.New("timed out")

// waitUntil calls check at once and then every pollInterval until it returns
// true. It returns errWaitTimedOut after timeout, or ctx's error when ctx ends
// first. check gets a context that ends with the wait.
func waitUntil(ctx context.Context, timeout time.Duration, check func(context.Context) bool) error {
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errWaitTimedOut)
	defer cancel()
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for !check(ctx) {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-tick.C:
		}
	}
	return nil
}

func (m *Manager) run(ctx context.Context, dir string, args ...string) (string, error) {
	if m.Run != nil {
		return m.Run(ctx, dir, args...)
	}
	cmd := exec.CommandContext(ctx, m.Stratus, args...)
	cmd.Dir = dir
	cmd.Env = ServerEnv(m.env(), m.Stratus, m.Home, dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("stratus %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("stratus %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (m *Manager) env() []string {
	if m.Env == nil {
		return os.Environ()
	}
	return m.Env()
}

func (m *Manager) client() *http.Client {
	if m.Client != nil {
		return m.Client
	}
	return defaultClient
}

func (m *Manager) startTimeout() time.Duration {
	if m.StartTimeout > 0 {
		return m.StartTimeout
	}
	return 20 * time.Second
}

func (m *Manager) stopTimeout() time.Duration {
	if m.StopTimeout > 0 {
		return m.StopTimeout
	}
	return 10 * time.Second
}

func (m *Manager) restartTimeout() time.Duration {
	if m.RestartTimeout > 0 {
		return m.RestartTimeout
	}
	return 30 * time.Second
}
