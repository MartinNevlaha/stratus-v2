package api

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHandleHealth_ReportsVersionRootAndPID(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}

	s := &Server{version: "0.26.0", projectRoot: link}
	w := httptest.NewRecorder()
	s.handleHealth(w, httptest.NewRequest(http.MethodGet, "/api/health", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var got struct {
		Status      string `json:"status"`
		TS          string `json:"ts"`
		Version     string `json:"version"`
		ProjectRoot string `json:"project_root"`
		PID         int    `json:"pid"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Status != "ok" || got.TS == "" {
		t.Errorf("status/ts = %q/%q", got.Status, got.TS)
	}
	if got.Version != "0.26.0" {
		t.Errorf("version = %q, want 0.26.0", got.Version)
	}
	if got.ProjectRoot != want {
		t.Errorf("project_root = %q, want %q", got.ProjectRoot, want)
	}
	if got.PID != os.Getpid() {
		t.Errorf("pid = %d, want %d", got.PID, os.Getpid())
	}
}

// restartFixture is a server whose refresh and re-exec are fakes that record
// their calls.
type restartFixture struct {
	s        *Server
	mu       sync.Mutex
	calls    []string
	refBin   string
	refDir   string
	execBin  string
	refErr   error
	execDone chan struct{}
}

func newRestartFixture(t *testing.T) *restartFixture {
	t.Helper()
	f := &restartFixture{execDone: make(chan struct{}, 4)}
	f.s = &Server{hub: NewHub(), projectRoot: t.TempDir()}
	f.s.runRefresh = func(bin, dir string) ([]byte, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, "refresh")
		f.refBin, f.refDir = bin, dir
		return []byte("refresh output"), f.refErr
	}
	f.s.reexec = func(bin string) error {
		f.mu.Lock()
		f.calls = append(f.calls, "reexec")
		f.execBin = bin
		f.mu.Unlock()
		f.execDone <- struct{}{}
		return nil
	}
	return f
}

func postRestart(s *Server) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleRestart(w, httptest.NewRequest(http.MethodPost, "/api/system/restart", nil))
	return w
}

func TestHandleRestart_RefreshesThenReexecsSameBinary(t *testing.T) {
	f := newRestartFixture(t)

	w := postRestart(f.s)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", w.Code)
	}

	select {
	case <-f.execDone:
	case <-time.After(5 * time.Second):
		t.Fatal("reexec was not called")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("Executable: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 2 || f.calls[0] != "refresh" || f.calls[1] != "reexec" {
		t.Errorf("calls = %v, want [refresh reexec]", f.calls)
	}
	if f.refBin != exe || f.execBin != exe {
		t.Errorf("bins = %q / %q, want %q", f.refBin, f.execBin, exe)
	}
	if f.refDir != f.s.projectRoot {
		t.Errorf("refresh dir = %q, want %q", f.refDir, f.s.projectRoot)
	}
}

// lockedBuffer is a bytes.Buffer safe for the log writes of other goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestHandleRestart_LogsRefreshOutput(t *testing.T) {
	f := newRestartFixture(t)
	kept := "Kept 1 files you changed; delete them yourself if you no longer need them:\n  .claude/rules/workflow-governance.md\n"
	f.s.runRefresh = func(bin, dir string) ([]byte, error) { return []byte(kept), nil }
	logs := &lockedBuffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	if w := postRestart(f.s); w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", w.Code)
	}
	select {
	case <-f.execDone:
	case <-time.After(5 * time.Second):
		t.Fatal("reexec was not called")
	}
	if got := logs.String(); !strings.Contains(got, ".claude/rules/workflow-governance.md") || !strings.Contains(got, "Kept 1 files") {
		t.Fatalf("server log lacks the refresh output: %q", got)
	}
}

func TestHandleRestart_ConflictWhileUpdating(t *testing.T) {
	f := newRestartFixture(t)
	f.s.updateMu.Lock()
	defer f.s.updateMu.Unlock()

	w := postRestart(f.s)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["error"] != "update or restart already in progress" {
		t.Errorf("error = %q", body["error"])
	}
}

func TestHandleRestart_RefreshFailureSkipsReexec(t *testing.T) {
	f := newRestartFixture(t)
	f.refErr = os.ErrPermission
	ch := listenHub(f.s.hub)

	if w := postRestart(f.s); w.Code != http.StatusAccepted {
		t.Fatalf("first status = %d, want 202", w.Code)
	}

	select {
	case m := <-ch:
		if m.Type != "update_failed" {
			t.Fatalf("broadcast type = %q, want update_failed", m.Type)
		}
		p, ok := m.Payload.(map[string]string)
		if !ok || p["error"] == "" {
			t.Errorf("payload = %#v, want an error message", m.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no update_failed broadcast")
	}

	// updateMu is released just after the broadcast; a second POST must be
	// accepted once the goroutine has finished.
	deadline := time.Now().Add(5 * time.Second)
	for {
		w := postRestart(f.s)
		if w.Code == http.StatusAccepted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second POST status = %d, want 202", w.Code)
		}
		time.Sleep(10 * time.Millisecond)
	}

	select {
	case <-f.execDone:
		t.Error("reexec was called after a failed refresh")
	case <-time.After(100 * time.Millisecond):
	}
}
