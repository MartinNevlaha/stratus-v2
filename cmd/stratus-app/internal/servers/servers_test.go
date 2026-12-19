package servers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// makeRoot creates a project directory holding a .stratus.json and returns
// its symlink-resolved path.
func makeRoot(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shop")
	writeFile(t, filepath.Join(dir, ".stratus.json"), `{"port":41777}`, 0o644)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve %s: %v", dir, err)
	}
	return resolved
}

// rewriteConfig saves port into root's .stratus.json with a newer mtime, the
// way a server that moved to another port changes it.
func rewriteConfig(t *testing.T, root string, port int) {
	t.Helper()
	path := filepath.Join(root, ".stratus.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat .stratus.json: %v", err)
	}
	writeFile(t, path, fmt.Sprintf(`{"port":%d}`, port), 0o644)
	// Two writes can land in one mtime tick; move it forward explicitly.
	later := fi.ModTime().Add(time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatalf("chtimes .stratus.json: %v", err)
	}
}

// writeFile creates path, and its parent directories, with mode.
func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Errorf("stat %s: %v", path, err)
		return
	}
	if got := fi.Mode().Perm(); got != want {
		t.Errorf("%s has mode %o, want %o", path, got, want)
	}
}

// serveHealth runs a fake server whose GET /api/health answers with health();
// nil means the server is not up yet (503).
func serveHealth(t *testing.T, health func() *Health) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		h := health()
		if h == nil {
			http.Error(w, "not up yet", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func portOf(srv *httptest.Server) int {
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

// portRun fakes `stratus port`, answering with the current value of port.
func portRun(port *atomic.Int64) func(context.Context, string, ...string) (string, error) {
	return func(_ context.Context, _ string, args ...string) (string, error) {
		if !slices.Equal(args, []string{"port"}) {
			return "", fmt.Errorf("unexpected stratus %q", args)
		}
		return strconv.FormatInt(port.Load(), 10), nil
	}
}

// newManager returns a Manager whose `stratus port` answers with port and
// whose Spawn fails the test; tests that expect a start replace Spawn.
func newManager(t *testing.T, port *atomic.Int64) *Manager {
	t.Helper()
	home := t.TempDir()
	return &Manager{
		Stratus: "/opt/stratus/stratus",
		Home:    home,
		LogDir:  filepath.Join(home, ".stratus", "app", "logs"),
		Env: func() []string {
			return []string{"CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "PATH=/usr/bin", "HOME=" + home, "PWD=/elsewhere"}
		},
		Run: portRun(port),
		Spawn: func(cmd *exec.Cmd) error {
			t.Errorf("unexpected start of %q", cmd.Args)
			return errors.New("unexpected start")
		},
	}
}

func TestFindStratus_PrefersBinaryNextToApp(t *testing.T) {
	base := t.TempDir()
	appExe := filepath.Join(base, "app", "stratus-app")
	next := filepath.Join(base, "app", "stratus")
	onPath := filepath.Join(base, "bin", "stratus")
	home := filepath.Join(base, "home")
	for _, p := range []string{appExe, next, onPath, filepath.Join(home, "go", "bin", "stratus")} {
		writeFile(t, p, "#!/bin/sh\n", 0o755)
	}
	lookPath := func(string) (string, error) { return onPath, nil }

	got, err := FindStratus(appExe, lookPath, home)
	if err != nil {
		t.Fatalf("FindStratus: %v", err)
	}
	if got != next {
		t.Errorf("FindStratus = %q, want %q", got, next)
	}
}

func TestFindStratus_UsesPathWhenNotNextToApp(t *testing.T) {
	base := t.TempDir()
	appExe := filepath.Join(base, "app", "stratus-app")
	writeFile(t, appExe, "#!/bin/sh\n", 0o755)
	writeFile(t, filepath.Join(base, "app", "stratus"), "not a program", 0o644)
	home := filepath.Join(base, "home")
	writeFile(t, filepath.Join(home, "go", "bin", "stratus"), "#!/bin/sh\n", 0o755)
	onPath := filepath.Join(base, "bin", "stratus")
	var looked []string
	lookPath := func(name string) (string, error) {
		looked = append(looked, name)
		return onPath, nil
	}

	got, err := FindStratus(appExe, lookPath, home)
	if err != nil {
		t.Fatalf("FindStratus: %v", err)
	}
	if got != onPath {
		t.Errorf("FindStratus = %q, want %q", got, onPath)
	}
	if want := []string{"stratus"}; !slices.Equal(looked, want) {
		t.Errorf("looked up %q, want %q", looked, want)
	}
}

func TestFindStratus_FallsBackToGoBin(t *testing.T) {
	base := t.TempDir()
	appExe := filepath.Join(base, "app", "stratus-app")
	writeFile(t, appExe, "#!/bin/sh\n", 0o755)
	home := filepath.Join(base, "home")
	goBin := filepath.Join(home, "go", "bin", "stratus")
	writeFile(t, goBin, "#!/bin/sh\n", 0o755)
	lookPath := func(string) (string, error) { return "", exec.ErrNotFound }

	got, err := FindStratus(appExe, lookPath, home)
	if err != nil {
		t.Fatalf("FindStratus: %v", err)
	}
	if got != goBin {
		t.Errorf("FindStratus = %q, want %q", got, goBin)
	}
}

func TestFindStratus_NotFoundFails(t *testing.T) {
	base := t.TempDir()
	appExe := filepath.Join(base, "app", "stratus-app")
	writeFile(t, appExe, "#!/bin/sh\n", 0o755)
	lookPath := func(string) (string, error) { return "", exec.ErrNotFound }

	if got, err := FindStratus(appExe, lookPath, filepath.Join(base, "home")); err == nil {
		t.Errorf("FindStratus = %q, want an error", got)
	}
}

func TestServerEnv_DropsClaudeVarsAndAddsToolDirs(t *testing.T) {
	base := []string{"CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "STRATUS_PORT=1", "PATH=/usr/bin", "HOME=/h"}

	env := ServerEnv(base, "/opt/s/stratus", "/h", "/work")

	var paths []string
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "CLAUDE") || name == "STRATUS_PORT" {
			t.Errorf("env keeps %s", kv)
		}
		if name == "PATH" {
			paths = append(paths, value)
		}
	}
	if want := []string{"/opt/s:/h/.local/bin:/h/go/bin:/usr/bin"}; !slices.Equal(paths, want) {
		t.Errorf("PATH = %q, want %q", paths, want)
	}
	if !slices.Contains(env, "HOME=/h") {
		t.Errorf("env %q lost HOME=/h", env)
	}
}

func TestServerEnv_ReplacesPWDWithDir(t *testing.T) {
	env := ServerEnv([]string{"PWD=/elsewhere", "PATH=/usr/bin", "HOME=/h"}, "/opt/s/stratus", "/h", "/work")

	var pwds []string
	for _, kv := range env {
		if strings.HasPrefix(kv, "PWD=") {
			pwds = append(pwds, kv)
		}
	}
	if want := []string{"PWD=/work"}; !slices.Equal(pwds, want) {
		t.Errorf("PWD entries = %q, want %q", pwds, want)
	}
}

func TestServerEnv_KeepsToolDirsAlreadyOnPath(t *testing.T) {
	env := ServerEnv([]string{"PATH=/usr/bin:/h/go/bin"}, "/h/go/bin/stratus", "/h", "/work")

	if want := []string{"PATH=/h/.local/bin:/usr/bin:/h/go/bin", "PWD=/work"}; !slices.Equal(env, want) {
		t.Errorf("ServerEnv = %q, want %q", env, want)
	}
}

func TestLogPath_NamesProjectAndHashesRoot(t *testing.T) {
	// printf '%s' /home/u/shop | sha256sum → 3060a1e0…; /srv/shop → e7c7ea0b…
	cases := map[string]string{
		"/home/u/shop": "/logs/shop-3060a1e0.log",
		"/srv/shop":    "/logs/shop-e7c7ea0b.log",
	}
	for root, want := range cases {
		if got := LogPath("/logs", root); got != want {
			t.Errorf("LogPath(/logs, %s) = %q, want %q", root, got, want)
		}
	}
}

func TestPort_CachesUntilStratusJSONChanges(t *testing.T) {
	root := makeRoot(t)
	var calls [][]string
	answer := "41999"
	m := &Manager{Run: func(_ context.Context, dir string, args ...string) (string, error) {
		calls = append(calls, append([]string{dir}, args...))
		return answer, nil
	}}

	for i := range 2 {
		port, err := m.Port(t.Context(), root)
		if err != nil {
			t.Fatalf("Port #%d: %v", i+1, err)
		}
		if port != 41999 {
			t.Errorf("Port #%d = %d, want 41999", i+1, port)
		}
	}
	if want := [][]string{{root, "port"}}; !slices.EqualFunc(calls, want, slices.Equal[[]string]) {
		t.Fatalf("stratus ran as %q, want %q", calls, want)
	}

	answer = "42000"
	rewriteConfig(t, root, 42000)
	port, err := m.Port(t.Context(), root)
	if err != nil {
		t.Fatalf("Port after the change: %v", err)
	}
	if port != 42000 {
		t.Errorf("Port after the change = %d, want 42000", port)
	}
	if len(calls) != 2 {
		t.Errorf("stratus ran %d times, want 2", len(calls))
	}
}

func TestPort_DefaultRunUsesServerEnvInRoot(t *testing.T) {
	root := makeRoot(t)
	bin := filepath.Join(t.TempDir(), "stratus")
	writeFile(t, bin, "#!/bin/sh\n"+
		`[ -z "$CLAUDECODE" ] && [ -z "$STRATUS_PORT" ] || { echo "leaked env" >&2; exit 1; }`+"\n"+
		`[ "$(pwd -P)" = "`+root+`" ] || { echo "ran in $(pwd -P)" >&2; exit 1; }`+"\n"+
		`[ "$PWD" = "`+root+`" ] || { echo "PWD is $PWD" >&2; exit 1; }`+"\n"+
		`[ "$*" = port ] || { echo "ran with $*" >&2; exit 1; }`+"\n"+
		"echo 43210\n", 0o755)
	m := &Manager{Stratus: bin, Home: t.TempDir(), Env: func() []string {
		return []string{"CLAUDECODE=1", "STRATUS_PORT=1", "PATH=/usr/bin:/bin", "PWD=/elsewhere"}
	}}

	port, err := m.Port(t.Context(), root)
	if err != nil {
		t.Fatalf("Port: %v", err)
	}
	if port != 43210 {
		t.Errorf("Port = %d, want 43210", port)
	}
}

func TestPort_DefaultRunErrorIncludesStderr(t *testing.T) {
	root := makeRoot(t)
	bin := filepath.Join(t.TempDir(), "stratus")
	writeFile(t, bin, "#!/bin/sh\necho 'cannot read config' >&2\nexit 3\n", 0o755)
	m := &Manager{Stratus: bin, Home: t.TempDir(), Env: func() []string { return []string{"PATH=/usr/bin:/bin"} }}

	_, err := m.Port(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "cannot read config") {
		t.Errorf("Port error = %v, want it to include stratus's stderr", err)
	}
}

func TestProbe_RejectsAnotherProjectsServer(t *testing.T) {
	root := makeRoot(t)
	srv := serveHealth(t, func() *Health {
		return &Health{Status: "ok", Version: "0.27.0", ProjectRoot: "/other", PID: 7}
	})
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := &Manager{Run: portRun(&port)}

	if h, ok := m.Probe(t.Context(), root); ok {
		t.Errorf("Probe = %+v, true; want false for another project's server", h)
	}
}

func TestProbe_AcceptsLegacyServerWithoutRoot(t *testing.T) {
	root := makeRoot(t)
	// v0.26.0 reports neither version, project_root nor pid.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"ok","ts":"2026-12-17T09:00:00Z"}`)
	}))
	t.Cleanup(srv.Close)
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := &Manager{Run: portRun(&port)}

	h, ok := m.Probe(t.Context(), root)
	if !ok {
		t.Fatalf("Probe = %+v, false; want true for a v0.26.0 server", h)
	}
	if h.Version != "" {
		t.Errorf("Version = %q, want empty", h.Version)
	}
}

func TestProbe_RejectsAnswerWithoutStatusOK(t *testing.T) {
	root := makeRoot(t)
	// Some other local service with a health route of its own.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"healthy":true}`)
	}))
	t.Cleanup(srv.Close)
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := &Manager{Run: portRun(&port)}

	if h, ok := m.Probe(t.Context(), root); ok {
		t.Errorf("Probe = %+v, true; want false for an answer that is not Stratus's", h)
	}
}

func TestProbe_AcceptsOwnServerThroughSymlink(t *testing.T) {
	root := makeRoot(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	srv := serveHealth(t, func() *Health {
		return &Health{Status: "ok", Version: "0.27.0", ProjectRoot: root, PID: 7}
	})
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := &Manager{Run: portRun(&port)}

	h, ok := m.Probe(t.Context(), link)
	if !ok {
		t.Fatalf("Probe(%s) = %+v, false; want true for the server of %s", link, h, root)
	}
	if h.Version != "0.27.0" || h.PID != 7 {
		t.Errorf("Probe = %+v, want version 0.27.0 and pid 7", h)
	}
}

func TestEnsure_StartsDetachedServerAndWaitsForHealth(t *testing.T) {
	root := makeRoot(t)
	down := serveHealth(t, func() *Health { return nil })
	var port atomic.Int64
	port.Store(int64(portOf(down)))
	m := newManager(t, &port)
	wantLog := LogPath(m.LogDir, root)

	spawns, upPort := 0, 0
	var logFile *os.File
	m.Spawn = func(cmd *exec.Cmd) error {
		spawns++
		if want := []string{m.Stratus, "serve"}; !slices.Equal(cmd.Args, want) {
			t.Errorf("Args = %q, want %q", cmd.Args, want)
		}
		if cmd.Path != m.Stratus {
			t.Errorf("Path = %q, want %q", cmd.Path, m.Stratus)
		}
		if cmd.Dir != root {
			t.Errorf("Dir = %q, want %q", cmd.Dir, root)
		}
		if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
			t.Errorf("SysProcAttr = %+v, want Setsid so the server outlives the app", cmd.SysProcAttr)
		}
		for _, kv := range cmd.Env {
			if strings.HasPrefix(kv, "CLAUDECODE=") {
				t.Errorf("Env keeps %s", kv)
			}
		}
		if want := ServerEnv(m.Env(), m.Stratus, m.Home, root); !slices.Equal(cmd.Env, want) {
			t.Errorf("Env = %q, want %q", cmd.Env, want)
		}
		if cmd.Stdin != nil {
			t.Errorf("Stdin = %v, want none", cmd.Stdin)
		}
		if f, ok := cmd.Stdout.(*os.File); !ok || f.Name() != wantLog {
			t.Errorf("Stdout = %v, want the log %s", cmd.Stdout, wantLog)
		} else {
			logFile = f
		}
		if cmd.Stderr != cmd.Stdout {
			t.Errorf("Stderr = %v, want the log as well", cmd.Stderr)
		}

		// The server comes up on another port and saves it to .stratus.json.
		up := serveHealth(t, func() *Health {
			return &Health{Status: "ok", Version: "0.27.0", ProjectRoot: root, PID: 4242}
		})
		upPort = portOf(up)
		port.Store(int64(upPort))
		rewriteConfig(t, root, upPort)
		return nil
	}

	got, err := m.Ensure(t.Context(), root)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if spawns != 1 {
		t.Errorf("started %d servers, want 1", spawns)
	}
	if got != upPort {
		t.Errorf("Ensure = %d, want the new server's port %d", got, upPort)
	}
	assertMode(t, m.LogDir, 0o700)
	assertMode(t, wantLog, 0o600)
	if logFile != nil {
		if _, err := logFile.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("the app's copy of the log is still open (Stat error %v)", err)
		}
	}
}

func TestEnsure_ReturnsRunningServerWithoutStarting(t *testing.T) {
	root := makeRoot(t)
	srv := serveHealth(t, func() *Health {
		return &Health{Status: "ok", Version: "0.27.0", ProjectRoot: root}
	})
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port) // its Spawn fails the test

	got, err := m.Ensure(t.Context(), root)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got != portOf(srv) {
		t.Errorf("Ensure = %d, want %d", got, portOf(srv))
	}
}

func TestEnsure_PortFailureStartsNothing(t *testing.T) {
	root := makeRoot(t)
	var port atomic.Int64
	m := newManager(t, &port) // its Spawn fails the test
	m.Run = func(context.Context, string, ...string) (string, error) {
		return "", errors.New("stratus port: exit status 1: unknown command: port")
	}

	_, err := m.Ensure(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "unknown command: port") {
		t.Errorf("Ensure error = %v, want the failure of stratus port", err)
	}
}

func TestEnsure_AppendsServerOutputToTheLog(t *testing.T) {
	root := makeRoot(t)
	var up atomic.Bool
	srv := serveHealth(t, func() *Health {
		if !up.Load() {
			return nil
		}
		return &Health{Status: "ok", ProjectRoot: root}
	})
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port)
	logPath := LogPath(m.LogDir, root)
	writeFile(t, logPath, "earlier run\n", 0o600)
	m.Spawn = func(cmd *exec.Cmd) error {
		fmt.Fprintln(cmd.Stdout, "this run")
		fmt.Fprintln(cmd.Stderr, "this run's errors")
		up.Store(true)
		return nil
	}

	if _, err := m.Ensure(t.Context(), root); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if want := "earlier run\nthis run\nthis run's errors\n"; string(data) != want {
		t.Errorf("log = %q, want %q", data, want)
	}
}

func TestEnsure_ConcurrentCallsStartOneServer(t *testing.T) {
	root := makeRoot(t)
	var up atomic.Bool
	srv := serveHealth(t, func() *Health {
		if !up.Load() {
			return nil
		}
		return &Health{Status: "ok", Version: "0.27.0", ProjectRoot: root}
	})
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port)
	var spawns atomic.Int32
	m.Spawn = func(*exec.Cmd) error {
		spawns.Add(1)
		time.Sleep(20 * time.Millisecond) // give a second start the chance to race in
		up.Store(true)
		return nil
	}

	const callers = 8
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			got, err := m.Ensure(t.Context(), root)
			if err == nil && got != portOf(srv) {
				err = fmt.Errorf("Ensure = %d, want %d", got, portOf(srv))
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if n := spawns.Load(); n != 1 {
		t.Errorf("started %d servers, want 1", n)
	}
}

func TestEnsure_DifferentRootsDoNotBlockEachOther(t *testing.T) {
	rootA, rootB := makeRoot(t), makeRoot(t)
	var upA, upB atomic.Bool
	health := func(root string, up *atomic.Bool) func() *Health {
		return func() *Health {
			if !up.Load() {
				return nil
			}
			return &Health{Status: "ok", ProjectRoot: root}
		}
	}
	ports := map[string]int{
		rootA: portOf(serveHealth(t, health(rootA, &upA))),
		rootB: portOf(serveHealth(t, health(rootB, &upB))),
	}
	var port atomic.Int64 // unused: Run below answers per root
	m := newManager(t, &port)
	m.Run = func(_ context.Context, dir string, _ ...string) (string, error) {
		return strconv.Itoa(ports[dir]), nil
	}
	aStarting, bStarted := make(chan struct{}), make(chan struct{})
	m.Spawn = func(cmd *exec.Cmd) error {
		switch cmd.Dir {
		case rootA:
			close(aStarting)
			// A's start finishes only once B's start went through.
			select {
			case <-bStarted:
			case <-time.After(5 * time.Second):
				return errors.New("B's start waited for A's")
			}
			upA.Store(true)
		case rootB:
			upB.Store(true)
			close(bStarted)
		}
		return nil
	}

	aDone := make(chan error, 1)
	go func() {
		_, err := m.Ensure(t.Context(), rootA)
		aDone <- err
	}()
	select {
	case <-aStarting:
	case err := <-aDone:
		t.Fatalf("Ensure(A) returned %v before starting A's server", err)
	case <-time.After(5 * time.Second):
		t.Fatal("A's server was never started")
	}
	if _, err := m.Ensure(t.Context(), rootB); err != nil {
		t.Errorf("Ensure(B): %v", err)
	}
	if err := <-aDone; err != nil {
		t.Errorf("Ensure(A): %v", err)
	}
}

func TestEnsure_TimesOutNamingTheLog(t *testing.T) {
	root := makeRoot(t)
	down := serveHealth(t, func() *Health { return nil })
	var port atomic.Int64
	port.Store(int64(portOf(down)))
	m := newManager(t, &port)
	m.StartTimeout = 300 * time.Millisecond
	m.Spawn = func(*exec.Cmd) error { return nil }

	start := time.Now()
	_, err := m.Ensure(t.Context(), root)
	elapsed := time.Since(start)

	want := fmt.Sprintf("server did not start within 300ms; see %s", LogPath(m.LogDir, root))
	if err == nil || err.Error() != want {
		t.Fatalf("Ensure error = %v, want %q", err, want)
	}
	if elapsed < 300*time.Millisecond || elapsed > 5*time.Second {
		t.Errorf("Ensure gave up after %s, want about 300ms", elapsed)
	}
}

func TestEnsure_CanceledWaitIsNotATimeout(t *testing.T) {
	root := makeRoot(t)
	down := serveHealth(t, func() *Health { return nil })
	var port atomic.Int64
	port.Store(int64(portOf(down)))
	m := newManager(t, &port)
	ctx, cancel := context.WithCancel(t.Context())
	m.Spawn = func(*exec.Cmd) error {
		cancel() // e.g. the app quits while the server starts
		return nil
	}

	_, err := m.Ensure(ctx, root)
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "did not start") {
		t.Errorf("Ensure error = %v, want context.Canceled and no timeout", err)
	}
}

func TestEnsure_CanceledCallerStartsNothing(t *testing.T) {
	root := makeRoot(t)
	srv := serveHealth(t, func() *Health {
		return &Health{Status: "ok", Version: "0.27.0", ProjectRoot: root}
	})
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port) // its Spawn fails the test
	// Warm the port cache, so that Port answers without looking at ctx.
	if _, err := m.Port(t.Context(), root); err != nil {
		t.Fatalf("Port: %v", err)
	}
	// e.g. a request that ended while it waited for the start lock
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := m.Ensure(ctx, root)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Ensure error = %v, want context.Canceled", err)
	}
}

func TestInstalledVersion_ParsesVersionOutput(t *testing.T) {
	var gotArgs []string
	m := &Manager{Run: func(_ context.Context, _ string, args ...string) (string, error) {
		gotArgs = args
		return "stratus v0.27.0\n", nil
	}}

	v, err := m.InstalledVersion(t.Context())
	if err != nil {
		t.Fatalf("InstalledVersion: %v", err)
	}
	if v != "0.27.0" {
		t.Errorf("InstalledVersion = %q, want 0.27.0", v)
	}
	if want := []string{"version"}; !slices.Equal(gotArgs, want) {
		t.Errorf("stratus ran with %q, want %q", gotArgs, want)
	}
}

func TestInstalledVersion_RejectsUnexpectedOutput(t *testing.T) {
	m := &Manager{Run: func(context.Context, string, ...string) (string, error) {
		return "unknown command: version", nil
	}}

	if v, err := m.InstalledVersion(t.Context()); err == nil {
		t.Errorf("InstalledVersion = %q, want an error", v)
	}
}

// restartServer fakes the server of root: it runs version 0.26.0 and, once
// asked to restart (answered with status), is briefly down and then runs
// 0.27.0. It reports how many restarts were requested.
func restartServer(t *testing.T, root string, status int) (*httptest.Server, func() int) {
	t.Helper()
	var mu sync.Mutex
	restarts, probesSince := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/system/restart":
			restarts++
			w.WriteHeader(status)
		case r.Method == http.MethodGet && r.URL.Path == "/api/health":
			version := "0.26.0"
			if restarts > 0 {
				probesSince++
				switch {
				case probesSince == 1: // the old process is still refreshing
				case probesSince <= 3:
					http.Error(w, "restarting", http.StatusServiceUnavailable)
					return
				default:
					version = "0.27.0"
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(Health{Status: "ok", Version: version, ProjectRoot: root})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return restarts
	}
}

func TestRestart_WaitsForNewVersion(t *testing.T) {
	// 409: a restart (or update) already runs; it is waited for the same way.
	for _, status := range []int{http.StatusAccepted, http.StatusConflict} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			root := makeRoot(t)
			srv, restarts := restartServer(t, root, status)
			var port atomic.Int64
			port.Store(int64(portOf(srv)))
			m := newManager(t, &port)
			m.RestartTimeout = 5 * time.Second

			if err := m.Restart(t.Context(), root, "0.27.0"); err != nil {
				t.Fatalf("Restart: %v", err)
			}
			if n := restarts(); n != 1 {
				t.Errorf("asked for %d restarts, want 1", n)
			}
			if h, ok := m.Probe(t.Context(), root); !ok || h.Version != "0.27.0" {
				t.Errorf("after Restart Probe = %+v, %v; want version 0.27.0", h, ok)
			}
		})
	}
}

func TestRestart_OldServerIsUnsupported(t *testing.T) {
	// v0.26.0 reports no project_root, so it counts as the project's own, and
	// has no restart endpoint: 404, or 405 from some routers.
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			root := makeRoot(t)
			var restarts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/api/system/restart" {
					restarts.Add(1)
					w.WriteHeader(status)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"status":"ok","ts":"2026-12-17T09:00:00Z"}`)
			}))
			t.Cleanup(srv.Close)
			var port atomic.Int64
			port.Store(int64(portOf(srv)))
			m := newManager(t, &port)
			m.RestartTimeout = 5 * time.Second

			err := m.Restart(t.Context(), root, "0.27.0")
			if !errors.Is(err, ErrRestartUnsupported) {
				t.Errorf("Restart error = %v, want ErrRestartUnsupported", err)
			}
			if n := restarts.Load(); n != 1 {
				t.Errorf("asked for %d restarts, want 1", n)
			}
		})
	}
}

func TestRestart_RefusesAnotherProjectsServer(t *testing.T) {
	root := makeRoot(t)
	srv, restarts := restartServer(t, "/other", http.StatusAccepted)
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port)
	m.RestartTimeout = 300 * time.Millisecond // a wrong implementation fails fast

	err := m.Restart(t.Context(), root, "0.27.0")
	if err == nil || !strings.Contains(err.Error(), root) || !strings.Contains(err.Error(), strconv.Itoa(portOf(srv))) {
		t.Errorf("Restart error = %v, want one naming %s and port %d", err, root, portOf(srv))
	}
	if n := restarts(); n != 0 {
		t.Errorf("asked another project's server for %d restarts, want 0", n)
	}
}

func TestRestart_EmptyWantFailsAtOnce(t *testing.T) {
	root := makeRoot(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Health{Status: "ok", Version: "0.26.0", ProjectRoot: root})
	}))
	t.Cleanup(srv.Close)
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port)
	m.RestartTimeout = 300 * time.Millisecond // a wrong implementation fails fast

	if err := m.Restart(t.Context(), root, ""); err == nil {
		t.Error("Restart with no version to wait for succeeded, want an error")
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("Restart sent %d requests, want none (no restart, no wait)", n)
	}
}

func TestRestart_UnexpectedStatusFails(t *testing.T) {
	root := makeRoot(t)
	srv, _ := restartServer(t, root, http.StatusInternalServerError)
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port)
	m.RestartTimeout = 5 * time.Second

	err := m.Restart(t.Context(), root, "0.27.0")
	if err == nil || errors.Is(err, ErrRestartUnsupported) || !strings.Contains(err.Error(), "500") {
		t.Errorf("Restart error = %v, want one naming status 500", err)
	}
}

func TestRestart_TimesOutNamingRootAndVersion(t *testing.T) {
	root := makeRoot(t)
	// Accepts the restart but keeps running the old version.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/system/restart" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Health{Status: "ok", Version: "0.26.0", ProjectRoot: root})
	}))
	t.Cleanup(srv.Close)
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port)
	m.RestartTimeout = 300 * time.Millisecond

	err := m.Restart(t.Context(), root, "0.27.0")
	if err == nil || !strings.Contains(err.Error(), root) || !strings.Contains(err.Error(), "0.27.0") {
		t.Errorf("Restart error = %v, want one naming %s and 0.27.0", err, root)
	}
}

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		installed, running string
		want               bool
	}{
		{"0.27.0", "0.26.0", true},
		{"0.26.0", "0.26.0", false},
		{"0.26.0", "0.27.0", false},
		{"0.26.10", "0.26.9", true},
		{"0.27.0", "", true}, // v0.26.0 reports no version
		{"x", "0.1.0", false},
		{"", "", false}, // installed version unknown
		{"1.0.0", "0.99.99", true},
		{"v0.27.0", "0.26.0", true},
		{"0.27.0", "v0.27.0", false},
		{"0.27.0", "dev", false}, // cannot tell: do not offer a restart
		{"0.27", "0.26.0", false},
	}
	for _, c := range cases {
		if got := NewerVersion(c.installed, c.running); got != c.want {
			t.Errorf("NewerVersion(%q, %q) = %v, want %v", c.installed, c.running, got, c.want)
		}
	}
}

func TestStartServer_DoesNotPassInheritedDescriptors(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	writeFile(t, marker, "x", 0o644)
	// syscall.Open, unlike os.Open, leaves close-on-exec off, the way the
	// window's C libraries open their descriptors.
	fd, err := syscall.Open(marker, syscall.O_RDONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", marker, err)
	}
	t.Cleanup(func() { syscall.Close(fd) })

	out := filepath.Join(t.TempDir(), "fd-target")
	m := newManager(t, new(atomic.Int64))
	m.Stratus = filepath.Join(t.TempDir(), "stratus")
	writeFile(t, m.Stratus, fmt.Sprintf("#!/bin/sh\nreadlink /proc/$$/fd/%d > %s 2>/dev/null; true\n", fd, out), 0o755)
	m.Spawn = func(cmd *exec.Cmd) error {
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Wait()
	}

	root := makeRoot(t)
	if err := m.startServer(root, filepath.Join(m.LogDir, "server.log")); err != nil {
		t.Fatalf("startServer: %v", err)
	}

	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the fake server's output: %v", err)
	}
	if strings.Contains(string(got), marker) {
		t.Errorf("the server inherited descriptor %d, which points to %s", fd, strings.TrimSpace(string(got)))
	}
}

func TestServerEnv_NoPWDWithoutDir(t *testing.T) {
	env := ServerEnv([]string{"PWD=/elsewhere", "PATH=/usr/bin", "HOME=/h"}, "/opt/s/stratus", "/h", "")

	for _, kv := range env {
		if strings.HasPrefix(kv, "PWD=") {
			t.Errorf("env has %q, want no PWD entry", kv)
		}
	}
}

// stopServer fakes a project's server for Stop: GET /api/health answers with
// health until stopped, GET /api/terminals lists terminals, and DELETE
// /api/terminals/{id} answers with deleteStatus[id] (204 when absent). Every
// call is recorded in order; kill marks the server stopped when it is told to.
type stopServer struct {
	mu           sync.Mutex
	health       Health
	terminals    []string
	deleteStatus map[string]int
	stopped      bool
	stopOnKill   bool
	calls        []string
}

func (f *stopServer) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/health":
			if f.stopped {
				http.Error(w, "down", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(f.health)
		case r.Method == http.MethodGet && r.URL.Path == "/api/terminals":
			f.calls = append(f.calls, "list")
			list := []map[string]string{}
			for _, id := range f.terminals {
				list = append(list, map[string]string{"id": id, "kind": "lead"})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"terminals": list})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/terminals/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/terminals/")
			f.calls = append(f.calls, "delete "+id)
			status, ok := f.deleteStatus[id]
			if !ok {
				status = http.StatusNoContent
			}
			w.WriteHeader(status)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *stopServer) kill(pid int, sig syscall.Signal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("kill %d %d", pid, sig))
	if f.stopOnKill {
		f.stopped = true
	}
	return nil
}

func (f *stopServer) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// stopManager returns a Manager pointed at srv whose Kill is f.kill.
func stopManager(t *testing.T, f *stopServer, srv *httptest.Server) *Manager {
	t.Helper()
	var port atomic.Int64
	port.Store(int64(portOf(srv)))
	m := newManager(t, &port)
	m.Kill = f.kill
	m.StopTimeout = 5 * time.Second
	return m
}

func TestStop_ClosesTerminalsThenSignalsAndWaits(t *testing.T) {
	root := makeRoot(t)
	f := &stopServer{health: Health{Status: "ok", ProjectRoot: root, PID: 4242}, terminals: []string{"t1", "t2"}, stopOnKill: true}
	m := stopManager(t, f, f.serve(t))

	if err := m.Stop(t.Context(), root); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	want := []string{"list", "delete t1", "delete t2", fmt.Sprintf("kill 4242 %d", syscall.SIGTERM)}
	if got := f.recorded(); !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestStop_NothingRunningIsNothingToStop(t *testing.T) {
	root := makeRoot(t)
	f := &stopServer{}
	srv := f.serve(t)
	m := stopManager(t, f, srv)
	srv.Close() // nothing listens on the project's port any more

	if err := m.Stop(t.Context(), root); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := f.recorded(); len(got) != 0 {
		t.Errorf("calls = %q, want none", got)
	}
}

func TestStop_LeavesAnotherProjectsServerAlone(t *testing.T) {
	root := makeRoot(t)
	f := &stopServer{health: Health{Status: "ok", ProjectRoot: "/somewhere/else", PID: 4242}, terminals: []string{"t1"}, stopOnKill: true}
	m := stopManager(t, f, f.serve(t))

	if err := m.Stop(t.Context(), root); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := f.recorded(); len(got) != 0 {
		t.Errorf("calls = %q, want none", got)
	}
}

func TestStop_ServerWithoutPIDFails(t *testing.T) {
	root := makeRoot(t)
	f := &stopServer{health: Health{Status: "ok", ProjectRoot: root}, terminals: []string{"t1"}, stopOnKill: true}
	m := stopManager(t, f, f.serve(t))

	err := m.Stop(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "no pid") {
		t.Fatalf("Stop = %v, want an error about no pid", err)
	}
	if got := f.recorded(); len(got) != 0 {
		t.Errorf("calls = %q, want none", got)
	}
}

func TestStop_TerminalThatCannotCloseStillStopsTheServer(t *testing.T) {
	root := makeRoot(t)
	f := &stopServer{
		health:       Health{Status: "ok", ProjectRoot: root, PID: 4242},
		terminals:    []string{"t1", "t2"},
		deleteStatus: map[string]int{"t1": http.StatusInternalServerError, "t2": http.StatusNotFound},
		stopOnKill:   true,
	}
	m := stopManager(t, f, f.serve(t))

	err := m.Stop(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "t1") || strings.Contains(err.Error(), "t2") {
		t.Errorf("Stop = %v, want an error naming t1 and not t2", err)
	}
	if got := f.recorded(); !slices.Contains(got, fmt.Sprintf("kill 4242 %d", syscall.SIGTERM)) {
		t.Errorf("calls = %q, want the server signaled", got)
	}
}

func TestStop_TimesOutNamingTheRoot(t *testing.T) {
	root := makeRoot(t)
	f := &stopServer{health: Health{Status: "ok", ProjectRoot: root, PID: 4242}} // ignores the signal
	m := stopManager(t, f, f.serve(t))
	m.StopTimeout = 600 * time.Millisecond

	err := m.Stop(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), root) || !strings.Contains(err.Error(), "did not stop") {
		t.Fatalf("Stop = %v, want an error naming %s that says it did not stop", err, root)
	}
}

func TestStop_WaitsForAStartInProgress(t *testing.T) {
	root := makeRoot(t)
	// The server is still starting: it does not answer yet.
	f := &stopServer{health: Health{Status: "ok", ProjectRoot: root, PID: 4242}, stopped: true, stopOnKill: true}
	m := stopManager(t, f, f.serve(t))

	start := m.startLock(root) // as Ensure holds it while it starts the server
	start.Lock()
	done := make(chan error, 1)
	go func() { done <- m.Stop(t.Context(), root) }()

	select {
	case err := <-done:
		start.Unlock()
		t.Fatalf("Stop returned %v while a start was in progress", err)
	case <-time.After(300 * time.Millisecond):
	}
	// The start finishes: the server answers and Ensure lets go.
	f.mu.Lock()
	f.stopped = false
	f.mu.Unlock()
	start.Unlock()

	if err := <-done; err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := f.recorded(); !slices.Contains(got, fmt.Sprintf("kill 4242 %d", syscall.SIGTERM)) {
		t.Errorf("calls = %q, want the started server signaled", got)
	}
}
