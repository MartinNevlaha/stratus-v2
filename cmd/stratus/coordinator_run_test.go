package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseCoordinatorRunArgs(t *testing.T) {
	id, argv, err := parseCoordinatorRunArgs([]string{"--flow", "f1", "--", "claude", "--agent", "koordinator", "plan text"})
	if err != nil || id != "f1" || !reflect.DeepEqual(argv, []string{"claude", "--agent", "koordinator", "plan text"}) {
		t.Errorf("got %q %v %v", id, argv, err)
	}
	for name, args := range map[string][]string{
		"no flow":    {"--", "claude"},
		"no command": {"--flow", "f1", "--"},
		"no args":    nil,
		"bad flag":   {"--nope", "x"},
	} {
		if _, _, err := parseCoordinatorRunArgs(args); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// fakeServer answers the three routes coordinator-run uses and records the ready posts.
type fakeServer struct {
	*httptest.Server
	flowStatus  int
	flowTree    string
	setup       []string
	readyStatus int
	ready       []map[string]string
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{flowStatus: http.StatusOK, readyStatus: http.StatusOK}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/flows/{id}", func(w http.ResponseWriter, r *http.Request) {
		if f.flowStatus != http.StatusOK {
			http.Error(w, `{"error":"flow not found"}`, f.flowStatus)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": r.PathValue("id"), "worktree": f.flowTree})
	})
	mux.HandleFunc("GET /api/config/worktree", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"setup_commands": f.setup})
	})
	mux.HandleFunc("POST /api/flows/{id}/coordinator/ready", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["flow"] = r.PathValue("id")
		f.ready = append(f.ready, body)
		w.WriteHeader(f.readyStatus)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func gitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "t@example.com"},
		{"config", "user.name", "Test"},
		{"config", "commit.gpgsign", "false"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "README.md"}, {"commit", "-q", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return root
}

// harness is a coordinatorRun whose chdir and exec are recorded, not performed.
type harness struct {
	run      coordinatorRun
	out      *bytes.Buffer
	chdirTo  string
	execArgv []string
}

func newHarness(f *fakeServer, root string) *harness {
	h := &harness{out: &bytes.Buffer{}}
	h.run = coordinatorRun{
		base:   f.URL,
		root:   root,
		client: f.Client(),
		out:    h.out,
		chdir:  func(dir string) error { h.chdirTo = dir; return nil },
		exec:   func(argv []string) error { h.execArgv = argv; return nil },
	}
	return h
}

func TestCoordinatorRun_PreparesWorktreeThenExecs(t *testing.T) {
	root := gitRepo(t)
	if err := os.MkdirAll(filepath.Join(root, ".claude", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "agents", "koordinator.md"), []byte("agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFakeServer(t)
	f.setup = []string{"echo ready > setup-marker"}
	h := newHarness(f, root)
	claude := []string{"claude", "--agent", "koordinator", "prompt"}

	if code := h.run.run(context.Background(), "flow-1", claude); code != 0 {
		t.Fatalf("exit code = %d, output:\n%s", code, h.out)
	}

	dir := filepath.Join(root, ".stratus", "worktrees", "flow-1")
	lines := strings.Split(strings.TrimSpace(h.out.String()), "\n")
	want := []string{
		"Worktree: " + dir + " (vetva flow/flow-1)",
		"Skopírované nastavenia Claude Code: 1 súborov",
		"Príprava: echo ready > setup-marker",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("progress lines:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if _, err := os.Stat(filepath.Join(dir, "setup-marker")); err != nil {
		t.Errorf("setup command did not run in the worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude", "agents", "koordinator.md")); err != nil {
		t.Errorf("koordinator agent missing from the worktree: %v", err)
	}
	wantReady := []map[string]string{{"flow": "flow-1", "worktree": dir, "branch": "flow/flow-1"}}
	if !reflect.DeepEqual(f.ready, wantReady) {
		t.Errorf("ready posts = %v, want %v", f.ready, wantReady)
	}
	if h.chdirTo != dir || !reflect.DeepEqual(h.execArgv, claude) {
		t.Errorf("chdir %q exec %v, want %q %v", h.chdirTo, h.execArgv, dir, claude)
	}
}

func TestCoordinatorRun_FinishedSetupIsSkippedOnRelaunch(t *testing.T) {
	root := gitRepo(t)
	f := newFakeServer(t)
	f.setup = []string{"echo again >> setup-marker"}
	h := newHarness(f, root)
	if code := h.run.run(context.Background(), "flow-1", []string{"claude"}); code != 0 {
		t.Fatalf("first run exit code = %d\n%s", code, h.out)
	}

	h2 := newHarness(f, root)
	if code := h2.run.run(context.Background(), "flow-1", []string{"claude"}); code != 0 {
		t.Fatalf("second run exit code = %d\n%s", code, h2.out)
	}
	out := h2.out.String()
	if !strings.Contains(out, "Príprava preskočená: už bola dokončená.\n") || strings.Contains(out, "Príprava: echo") {
		t.Errorf("second run output:\n%s", out)
	}
	marker, err := os.ReadFile(filepath.Join(root, ".stratus", "worktrees", "flow-1", "setup-marker"))
	if err != nil || strings.Count(string(marker), "again") != 1 {
		t.Errorf("setup ran again on reuse: %q %v", marker, err)
	}
	if len(f.ready) != 2 {
		t.Errorf("ready posts = %d, want 2", len(f.ready))
	}
}

func TestCoordinatorRun_FailedSetupRunsAgainOnRelaunch(t *testing.T) {
	root := gitRepo(t)
	f := newFakeServer(t)
	f.setup = []string{"echo try >> setup-marker; exit 2"}
	h := newHarness(f, root)
	if code := h.run.run(context.Background(), "flow-1", []string{"claude"}); code != 0 {
		t.Fatalf("first run exit code = %d\n%s", code, h.out)
	}
	if !strings.Contains(h.out.String(), "zlyhala (2), pokračujem.") {
		t.Errorf("first run output:\n%s", h.out)
	}

	// The next launch runs the setup again, and once it succeeds the one after skips it.
	f.setup = []string{"echo try >> setup-marker"}
	h2 := newHarness(f, root)
	if code := h2.run.run(context.Background(), "flow-1", []string{"claude"}); code != 0 {
		t.Fatalf("second run exit code = %d\n%s", code, h2.out)
	}
	if !strings.Contains(h2.out.String(), "Príprava: echo try") || strings.Contains(h2.out.String(), "preskočená") {
		t.Errorf("second run output:\n%s", h2.out)
	}
	h3 := newHarness(f, root)
	if code := h3.run.run(context.Background(), "flow-1", []string{"claude"}); code != 0 {
		t.Fatalf("third run exit code = %d\n%s", code, h3.out)
	}
	if !strings.Contains(h3.out.String(), "Príprava preskočená: už bola dokončená.\n") {
		t.Errorf("third run output:\n%s", h3.out)
	}
	marker, err := os.ReadFile(filepath.Join(root, ".stratus", "worktrees", "flow-1", "setup-marker"))
	if err != nil || strings.Count(string(marker), "try") != 2 {
		t.Errorf("setup ran %d times, want 2 (%v)", strings.Count(string(marker), "try"), err)
	}
}

func TestCoordinatorRun_UsesFlowWorktree(t *testing.T) {
	root := gitRepo(t)
	other := filepath.Join(t.TempDir(), "wt")
	if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", "-b", "feature/x", other).CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	f := newFakeServer(t)
	f.flowTree = other
	h := newHarness(f, root)

	if code := h.run.run(context.Background(), "flow-1", []string{"claude"}); code != 0 {
		t.Fatalf("exit code = %d\n%s", code, h.out)
	}
	if !strings.HasPrefix(h.out.String(), "Worktree: "+other+" (vetva feature/x)\n") || h.chdirTo != other {
		t.Errorf("output %q chdir %q", h.out, h.chdirTo)
	}
}

func TestCoordinatorRun_PrepareFailureReportsAndDoesNotExec(t *testing.T) {
	f := newFakeServer(t)
	f.flowStatus = http.StatusNotFound
	h := newHarness(f, gitRepo(t))

	if code := h.run.run(context.Background(), "flow-1", []string{"claude"}); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	out := h.out.String()
	if !strings.HasPrefix(out, "Worktree sa nepodarilo pripraviť: ") || !strings.Contains(out, ". Koordinátor sa nespustí.\n") {
		t.Errorf("output = %q", out)
	}
	if h.execArgv != nil || h.chdirTo != "" {
		t.Errorf("claude was started: chdir %q exec %v", h.chdirTo, h.execArgv)
	}
	if len(f.ready) != 1 || f.ready[0]["error"] == "" || f.ready[0]["worktree"] != "" || f.ready[0]["flow"] != "flow-1" {
		t.Errorf("ready posts = %v, want one with an error", f.ready)
	}
}

func TestCoordinatorRun_MissingReadyRouteIsOneLineAndIgnored(t *testing.T) {
	f := newFakeServer(t)
	f.readyStatus = http.StatusNotFound
	h := newHarness(f, gitRepo(t))

	if code := h.run.run(context.Background(), "flow-1", []string{"claude"}); code != 0 {
		t.Fatalf("exit code = %d\n%s", code, h.out)
	}
	if n := strings.Count(h.out.String(), "Stav worktree sa nepodarilo odoslať serveru: HTTP 404\n"); n != 1 {
		t.Errorf("want one HTTP 404 line, got %d in:\n%s", n, h.out)
	}
	if !reflect.DeepEqual(h.execArgv, []string{"claude"}) {
		t.Errorf("claude was not started: %v", h.execArgv)
	}
}

func TestCoordinatorRun_ExecFailureExits1(t *testing.T) {
	f := newFakeServer(t)
	h := newHarness(f, gitRepo(t))
	h.run.exec = func([]string) error { return os.ErrNotExist }

	if code := h.run.run(context.Background(), "flow-1", []string{"claude"}); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(h.out.String(), "Koordinátora sa nepodarilo spustiť: ") {
		t.Errorf("output = %q", h.out)
	}
}

// TestCoordinatorRun_InterruptEndsOnlyTheSetupStep runs coordinator-run in a child process
// with its own process group and presses Ctrl+C there (SIGINT to that group) while a setup
// step hangs. The step ends, the next one runs, and the launch goes on to claude.
func TestCoordinatorRun_InterruptEndsOnlyTheSetupStep(t *testing.T) {
	if os.Getenv("STRATUS_TEST_COORDINATOR_RUN_CHILD") == "1" {
		f := newFakeServer(t)
		// The trap makes the step end within 0.1 s even when a sleep starts just after the signal.
		f.setup = []string{"trap 'exit 130' INT; echo started; while :; do sleep 0.1; done", "echo next"}
		h := newHarness(f, gitRepo(t))
		h.run.out = os.Stdout
		h.run.exec = func(argv []string) error { fmt.Println("EXEC", strings.Join(argv, " ")); return nil }
		fmt.Println("CODE", h.run.run(context.Background(), "flow-1", []string{"claude"}))
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestCoordinatorRun_InterruptEndsOnlyTheSetupStep$")
	cmd.Env = append(os.Environ(), "STRATUS_TEST_COORDINATOR_RUN_CHILD=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	killGroup := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	t.Cleanup(killGroup)
	timer := time.AfterFunc(20*time.Second, killGroup)
	defer timer.Stop()

	var out strings.Builder
	sc := bufio.NewScanner(stdout)
	started := false
	for !started && sc.Scan() {
		out.WriteString(sc.Text() + "\n")
		started = sc.Text() == "started"
	}
	if !started {
		t.Fatalf("the setup step never started:\n%s\nstderr:\n%s", out.String(), stderr.String())
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	for sc.Scan() {
		out.WriteString(sc.Text() + "\n")
	}
	waitErr := cmd.Wait()

	got := out.String()
	for _, want := range []string{"zlyhala (130), pokračujem.\n", "Príprava: echo next\nnext\n", "EXEC claude\nCODE 0\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q (wait: %v):\n%s\nstderr:\n%s", want, waitErr, got, stderr.String())
		}
	}
}

func TestEnterDir_SetsPWD(t *testing.T) {
	t.Chdir(t.TempDir()) // restored after the test
	t.Setenv("PWD", "/stale")
	dir := t.TempDir()

	if err := enterDir(dir); err != nil {
		t.Fatalf("enterDir: %v", err)
	}
	if got := os.Getenv("PWD"); got != dir {
		t.Errorf("PWD = %q, want %q", got, dir)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.EvalSymlinks(dir); wd != dir && wd != want {
		t.Errorf("working directory = %q, want %q", wd, dir)
	}
	if err := enterDir(filepath.Join(dir, "missing")); err == nil {
		t.Error("want an error for a missing directory")
	}
}
