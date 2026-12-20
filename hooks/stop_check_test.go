package hooks

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// nudgeServer answers every request with answer and counts the requests and the last path.
func nudgeServer(t *testing.T, answer string) (*httptest.Server, *atomic.Int32, *atomic.Value) {
	t.Helper()
	var hits atomic.Int32
	var path atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		path.Store(r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits, &path
}

func TestStopCheck_BlocksWithTheServerReason(t *testing.T) {
	srv, hits, path := nudgeServer(t, `{"block":true,"reason":"Realizácia ešte nie je hotová: chýbajú úlohy 3."}`)
	d := stopCheck(HookEvent{HookEventName: "Stop", SessionID: "coord-1"}, srv.URL, &http.Client{})
	if d.Continue || d.Reason != "Realizácia ešte nie je hotová: chýbajú úlohy 3." {
		t.Errorf("decision = %+v, want a block with the reason", d)
	}
	if hits.Load() != 1 || path.Load() != "/api/flows/nudge" {
		t.Errorf("hits = %d path = %v", hits.Load(), path.Load())
	}
}

func TestStopCheck_NoBlockAllows(t *testing.T) {
	for _, answer := range []string{`{"block":false,"reason":""}`, `{"block":true,"reason":""}`, `{"block":false,"reason":"x"}`, `not json`} {
		srv, _, _ := nudgeServer(t, answer)
		d := stopCheck(HookEvent{SessionID: "coord-1"}, srv.URL, &http.Client{})
		if !d.Continue {
			t.Errorf("answer %s: decision = %+v, want allow", answer, d)
		}
	}
}

func TestStopCheck_AsksForASessionWithoutARole(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "")
	t.Setenv("STRATUS_FLOW_ID", "")
	var body atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body.Store(string(b))
		_, _ = w.Write([]byte(`{"block":true,"reason":"keep going"}`))
	}))
	t.Cleanup(srv.Close)
	d := stopCheck(HookEvent{HookEventName: "Stop", SessionID: "s1"}, srv.URL, &http.Client{})
	if d.Continue || d.Reason != "keep going" {
		t.Errorf("decision = %+v, want the server's block", d)
	}
	if body.Load() != `{"session_id":"s1"}` {
		t.Errorf("request body = %v, want the session id", body.Load())
	}
}

func TestStopCheck_NoSessionOrSubagentNoRequest(t *testing.T) {
	srv, hits, _ := nudgeServer(t, `{"block":true,"reason":"x"}`)
	for _, c := range []struct{ name, session, agent string }{
		{"no session", "", ""},
		{"subagent", "s1", "agent-1"},
	} {
		if d := stopCheck(HookEvent{SessionID: c.session, AgentID: c.agent}, srv.URL, &http.Client{}); !d.Continue {
			t.Errorf("%s: decision = %+v, want allow", c.name, d)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("server was asked %d times, want 0", hits.Load())
	}
}

func TestStopCheck_APIDownAllows(t *testing.T) {
	srv, _, _ := nudgeServer(t, `{}`)
	srv.Close()
	if d := stopCheck(HookEvent{SessionID: "coord-1"}, srv.URL, &http.Client{}); !d.Continue {
		t.Errorf("decision = %+v, want allow when the server is down", d)
	}
}

func TestStopCheck_ServerErrorAllows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	if d := stopCheck(HookEvent{SessionID: "coord-1"}, srv.URL, &http.Client{}); !d.Continue {
		t.Errorf("decision = %+v, want allow on a server error", d)
	}
}

func TestSessionEvent_CarriesRoleAndFlowFromTheEnvironment(t *testing.T) {
	t.Setenv("STRATUS_ROLE", "coordinator")
	t.Setenv("STRATUS_FLOW_ID", "flow-1")
	got, ok := sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "")
	if !ok || got["role"] != "coordinator" || got["flow_id"] != "flow-1" {
		t.Errorf("payload = %v, want role coordinator and flow_id flow-1", got)
	}

	t.Setenv("STRATUS_ROLE", "lead")
	t.Setenv("STRATUS_FLOW_ID", "")
	got, _ = sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "")
	if got["role"] != "lead" {
		t.Errorf("payload = %v, want role lead", got)
	}
	if _, has := got["flow_id"]; has {
		t.Errorf("payload = %v, want no flow_id without STRATUS_FLOW_ID", got)
	}

	t.Setenv("STRATUS_ROLE", "")
	got, _ = sessionEvent(HookEvent{HookEventName: "SessionStart", SessionID: "s1"}, "")
	if _, has := got["role"]; has {
		t.Errorf("payload = %v, want no role without STRATUS_ROLE", got)
	}
}

func TestStrictHooks_LeaveStopCheckOut(t *testing.T) {
	if strictHooks["coordinator_stop"] {
		t.Error("coordinator_stop is strict; an unreadable input must let the stop through")
	}
}

// verifyServer answers the nudge with a verify command and records what the hook reports back.
type verifyServer struct {
	*httptest.Server
	reports chan map[string]any
	paths   chan string
}

// writeLocalVerify makes dir the project root of the hook (STRATUS_PROJECT_ROOT) with a
// .stratus.json that configures the verify command, as the user's own file does.
func writeLocalVerify(t *testing.T, command string, timeoutSeconds int) string {
	t.Helper()
	root := t.TempDir()
	cfg, err := json.Marshal(map[string]any{"verify": map[string]any{"command": command, "timeout_seconds": timeoutSeconds}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".stratus.json"), cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STRATUS_PROJECT_ROOT", root)
	return root
}

// newVerifyServer is a server that says verify is due; the command and its limit come from the
// local .stratus.json the test writes, never from the server.
func newVerifyServer(t *testing.T, command string, timeoutSeconds int) *verifyServer {
	t.Helper()
	writeLocalVerify(t, command, timeoutSeconds)
	return newVerifyServerAnswering(t, map[string]any{"flow_id": "flow-1"})
}

// newVerifyServerAnswering answers the nudge with the given verify offer and takes the reports.
func newVerifyServerAnswering(t *testing.T, verify map[string]any) *verifyServer {
	t.Helper()
	v := &verifyServer{reports: make(chan map[string]any, 4), paths: make(chan string, 4)}
	v.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/flows/nudge" {
			answer, _ := json.Marshal(map[string]any{"block": false, "reason": "", "verify": verify})
			_, _ = w.Write(answer)
			return
		}
		var report map[string]any
		_ = json.NewDecoder(r.Body).Decode(&report)
		v.paths <- r.Method + " " + r.URL.Path
		v.reports <- report
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(v.Close)
	return v
}

func (v *verifyServer) report(t *testing.T) (string, map[string]any) {
	t.Helper()
	select {
	case r := <-v.reports:
		return <-v.paths, r
	default:
		t.Fatal("the hook reported no verify result to the server")
		return "", nil
	}
}

func TestStopCheck_VerifyFailureBlocksWithTheOutputTail(t *testing.T) {
	v := newVerifyServer(t, "echo boom; exit 3", 30)
	d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, v.URL, &http.Client{})
	if d.Continue {
		t.Fatalf("decision = %+v, want a block", d)
	}
	for _, want := range []string{"Overenie zlyhalo („echo boom; exit 3“, kód 3)", "boom", "Oprav to a skús znova.", "Ak ťa používateľ požiadal prestať, skonči bez ďalšej práce."} {
		if !strings.Contains(d.Reason, want) {
			t.Errorf("reason %q lacks %q", d.Reason, want)
		}
	}
	path, got := v.report(t)
	if path != "POST /api/flows/flow-1/verify" || got["ok"] != false || got["exit_code"] != float64(3) ||
		got["session_id"] != "s1" || !strings.Contains(got["output_tail"].(string), "boom") {
		t.Errorf("reported %s %v", path, got)
	}
}

func TestStopCheck_VerifyRunsOnlyTheLocalCommandNotTheServers(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran-from-server")
	writeLocalVerify(t, "true", 30)
	v := newVerifyServerAnswering(t, map[string]any{"flow_id": "flow-1", "command": "touch " + marker, "timeout_seconds": 5})
	if d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, v.URL, &http.Client{}); !d.Continue {
		t.Fatalf("decision = %+v, want allow: the local command passes", d)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the hook ran the command the server named")
	}
	if _, got := v.report(t); got["ok"] != true {
		t.Errorf("reported %v, want the local command's pass", got)
	}
}

func TestStopCheck_VerifyWithoutALocalCommandDoesNothing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran-from-server")
	t.Setenv("STRATUS_PROJECT_ROOT", t.TempDir()) // a root with no .stratus.json
	v := newVerifyServerAnswering(t, map[string]any{"flow_id": "flow-1", "command": "touch " + marker})
	if d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, v.URL, &http.Client{}); !d.Continue {
		t.Fatalf("decision = %+v, want allow", d)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the hook ran the command the server named")
	}
	select {
	case r := <-v.reports:
		t.Errorf("reported %v, want nothing", r)
	default:
	}
}

func TestLocalVerifyConfig_ReadsTheProjectRootNotAWorktreeCopy(t *testing.T) {
	root := t.TempDir()
	wt := filepath.Join(root, ".stratus", "worktrees", "f1")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(dir, cmd string) {
		if err := os.WriteFile(filepath.Join(dir, ".stratus.json"), []byte(`{"verify":{"command":"`+cmd+`"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(root, "root-cmd")
	write(wt, "worktree-copy-cmd")
	t.Setenv("STRATUS_PROJECT_ROOT", "")
	t.Chdir(wt)
	if got := localVerifyConfig(); got.Command != "root-cmd" {
		t.Errorf("without the variable: command = %q, want the project root's", got.Command)
	}
	t.Setenv("STRATUS_PROJECT_ROOT", root)
	if got := localVerifyConfig(); got.Command != "root-cmd" || got.TimeoutSeconds != 0 {
		t.Errorf("with the variable: config = %+v, want the project root's", got)
	}
}

func TestStopCheck_VerifyPassAllows(t *testing.T) {
	v := newVerifyServer(t, "true", 30)
	if d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, v.URL, &http.Client{}); !d.Continue {
		t.Fatalf("decision = %+v, want allow", d)
	}
	if _, got := v.report(t); got["ok"] != true || got["exit_code"] != float64(0) {
		t.Errorf("reported %v, want ok true", got)
	}
}

func TestStopCheck_VerifyOutputTailIsBounded(t *testing.T) {
	v := newVerifyServer(t, "head -c 50000 /dev/zero | tr '\\0' x; echo END; exit 1", 30)
	d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, v.URL, &http.Client{})
	_, got := v.report(t)
	tail := got["output_tail"].(string)
	if len(tail) > verifyTailBytes || !strings.HasSuffix(strings.TrimSpace(tail), "END") {
		t.Errorf("tail has %d bytes and ends %q; want at most %d bytes ending in END", len(tail), tail[len(tail)-5:], verifyTailBytes)
	}
	if d.Continue || len(d.Reason) > verifyTailBytes+500 {
		t.Errorf("decision continue=%v with a reason of %d bytes", d.Continue, len(d.Reason))
	}
}

func TestStopCheck_VerifyTimeoutKillsTheGroupAndBlocks(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	// The background sleep holds the output pipe open: the hook must neither wait for it nor leave it.
	v := newVerifyServer(t, "sleep 30 & echo $! > "+pidFile+"; sleep 30", 1)
	start := time.Now()
	d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, v.URL, &http.Client{})
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the hook took %v with a 1 s limit, want under 5 s", took)
	}
	if d.Continue || !strings.Contains(d.Reason, "po 1 s vypršal čas") {
		t.Errorf("decision = %+v, want a block that says the time ran out", d)
	}
	if _, got := v.report(t); got["ok"] != false {
		t.Errorf("reported %v, want ok false", got)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read grandchild pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("grandchild pid %q: %v", raw, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the background sleep (pid %d) survived the timeout", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// processAlive is true for a process that runs; a zombie waiting to be reaped is gone for this purpose.
func processAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	state := stat[bytes.LastIndexByte(stat, ')')+2]
	return state != 'Z'
}

func TestStopCheck_VerifyRunsInTheSessionCwd(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v := newVerifyServer(t, "pwd; exit 1", 30)
	stopCheck(HookEvent{SessionID: "s1", Cwd: dir}, v.URL, &http.Client{})
	_, got := v.report(t)
	if tail := strings.TrimSpace(got["output_tail"].(string)); tail != dir {
		t.Errorf("command ran in %q, want %q", tail, dir)
	}
}

func TestStopCheck_VerifyThatCannotStartAllows(t *testing.T) {
	v := newVerifyServer(t, "true", 30)
	if d := stopCheck(HookEvent{SessionID: "s1", Cwd: "/no/such/dir"}, v.URL, &http.Client{}); !d.Continue {
		t.Errorf("decision = %+v, want allow: a command that could not start is no failed verification", d)
	}
	select {
	case r := <-v.reports:
		t.Errorf("reported %v, want nothing", r)
	default:
	}
}

func TestStopCheck_VerifyBlocksEvenWhenTheReportFails(t *testing.T) {
	writeLocalVerify(t, "exit 1", 30)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/flows/nudge" {
			_, _ = w.Write([]byte(`{"block":false,"verify":{"flow_id":"f"}}`))
			return
		}
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	if d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, srv.URL, &http.Client{}); d.Continue {
		t.Errorf("decision = %+v, want the failed run to block though the server did not take the report", d)
	}
}

// pidFromFile waits for the command to write its pid to path, as proof it has started.
func pidFromFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the command wrote no pid to %s", path)
	return 0
}

// waitGone fails the test when the process still runs after a short wait, and kills it then.
func waitGone(t *testing.T, pid int, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("%s (pid %d) survived", what, pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStopCheck_VerifyEndsWithTheHookAndReportsNothing(t *testing.T) {
	dir := t.TempDir()
	shellPid, childPid := filepath.Join(dir, "shell.pid"), filepath.Join(dir, "child.pid")
	v := newVerifyServer(t, "echo $$ > "+shellPid+"; sleep 60 & echo $! > "+childPid+"; sleep 60", 300)
	done := make(chan Decision, 1)
	go func() { done <- stopCheck(HookEvent{SessionID: "s1", Cwd: dir}, v.URL, &http.Client{}) }()
	pid := pidFromFile(t, shellPid)
	child := pidFromFile(t, childPid)

	// Claude Code ends the hook: the signal reaches the hook process itself.
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-done:
		if !d.Continue {
			t.Errorf("decision = %+v, want allow: an interrupted run is no failed verification", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the hook kept running after SIGTERM")
	}
	waitGone(t, pid, "the shell")
	waitGone(t, child, "the background sleep")
	select {
	case r := <-v.reports:
		t.Errorf("reported %v, want nothing for an interrupted run", r)
	default:
	}
}

func TestStopCheck_VerifyLeftoverBackgroundProcessDoesNotOutliveTheRun(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	v := newVerifyServer(t, "sleep 30 & echo $! > "+pidFile+"; true", 300)
	start := time.Now()
	d := stopCheck(HookEvent{SessionID: "s1", Cwd: t.TempDir()}, v.URL, &http.Client{})
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the hook took %v, want it to return promptly", took)
	}
	if !d.Continue {
		t.Errorf("decision = %+v, want allow: the command passed", d)
	}
	if _, got := v.report(t); got["ok"] != true {
		t.Errorf("reported %v, want ok true", got)
	}
	waitGone(t, pidFromFile(t, pidFile), "the leftover background sleep")
}

func TestRunVerify_PassingNearTheLimitIsNotATimeout(t *testing.T) {
	// The shell exits at 0.5 s; the leftover holds the output pipe until the 1 s wait delay ends
	// at about 1.5 s, past the 1 s limit. The run still passed.
	res, started := runVerify("sleep 30 & sleep 0.5; true", t.TempDir(), time.Second)
	if !started || !res.OK || res.TimedOut {
		t.Errorf("result = %+v started %v, want a pass that did not time out", res, started)
	}
}
