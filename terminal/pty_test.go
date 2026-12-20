package terminal

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestMain runs this test binary as a terminal's holder when a test manager
// starts one (see newTestManager), and the tests otherwise.
func TestMain(m *testing.M) {
	if os.Getenv("STRATUS_TEST_PTY_HOST") == "1" {
		flags := flag.NewFlagSet("pty-host", flag.ContinueOnError)
		socket := flags.String("socket", "", "path of the terminal's Unix socket")
		id := flags.String("id", "", "terminal session ID")
		if err := flags.Parse(os.Args[1:]); err != nil {
			os.Exit(2)
		}
		if err := RunHost(HostOptions{Socket: *socket, ID: *id, Command: flags.Args()}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// newTestManager returns a manager over a new folder whose holders are this
// test binary running RunHost with /bin/sh, or with the terminal's command.
// Every holder in the folder is ended when the test ends.
func newTestManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(filepath.Join(shortTempDir(t), "pty"))
	if err != nil {
		t.Fatal(err)
	}
	m.hostCmd = func(socket, id string, command []string) *exec.Cmd {
		args := []string{"--socket", socket, "--id", id}
		if len(command) > 0 {
			args = append(append(args, "--"), command...)
		}
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = append(os.Environ(), "STRATUS_TEST_PTY_HOST=1", "SHELL=/bin/sh")
		return cmd
	}
	t.Cleanup(func() { endHolders(t, m.dir) })
	return m
}

// endHolders kills every holder with a socket in dir and waits until its
// socket is gone.
func endHolders(t *testing.T, dir string) {
	socks, err := filepath.Glob(filepath.Join(dir, "*.sock"))
	if err != nil {
		t.Errorf("list holder sockets: %v", err)
		return
	}
	for _, sock := range socks {
		c, err := net.Dial("unix", sock)
		if err != nil {
			continue // nobody listens: no holder to end
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_ = writeFrame(c, frameHello, []byte(`{"version":1}`))
		_ = writeFrame(c, frameKill, nil)
		for {
			if typ, _, err := readFrame(c); err != nil || typ == frameExit {
				break
			}
		}
		c.Close()
		deadline := time.Now().Add(5 * time.Second)
		for _, err := os.Stat(sock); err == nil; _, err = os.Stat(sock) {
			if time.Now().After(deadline) {
				t.Errorf("holder %s still running after kill", sock)
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// recorder collects the output a subscriber receives.
type recorder struct {
	mu  sync.Mutex
	out strings.Builder
}

func (r *recorder) write(p []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.out.Write(p)
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.String()
}

func waitDone(t *testing.T, s *Session) {
	t.Helper()
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("terminal %s did not end", s.id)
	}
}

// leaveDeadSocket leaves a socket file at sock that nobody listens on, as a
// holder that was killed does.
func leaveDeadSocket(t *testing.T, sock string) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("dead socket: %v", err)
	}
}

// fakeHolder listens on sock and runs serve on the first connection.
func fakeHolder(t *testing.T, sock string, serve func(net.Conn)) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		serve(c)
	}()
}

// procStat holds fields of /proc/<pid>/stat.
type procStat struct {
	ppid, session int
}

func readProcStat(t *testing.T, pid int) procStat {
	t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	// After the command name in parentheses: state ppid pgrp session …
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	ppid, err1 := strconv.Atoi(fields[1])
	session, err2 := strconv.Atoi(fields[3])
	if err1 != nil || err2 != nil {
		t.Fatalf("parse /proc/%d/stat %q", pid, data)
	}
	return procStat{ppid: ppid, session: session}
}

func TestScrollback_TruncatesToCap(t *testing.T) {
	var sb scrollback
	chunk := []byte(strings.Repeat("x", 1000))
	for i := 0; i < 400; i++ {
		sb.write(chunk)
	}
	if got := len(sb.bytes()); got != scrollbackCap {
		t.Fatalf("len = %d, want %d", got, scrollbackCap)
	}
}

func TestScrollback_KeepsNewestBytes(t *testing.T) {
	var sb scrollback
	sb.write([]byte(strings.Repeat("a", scrollbackCap)))
	sb.write([]byte("tail"))
	got := string(sb.bytes())
	if !strings.HasSuffix(got, "tail") || len(got) != scrollbackCap {
		t.Fatalf("unexpected buffer: len=%d suffix=%q", len(got), got[len(got)-4:])
	}
}

func TestManager_Attach_ReplaysBufferedOutput(t *testing.T) {
	m := newTestManager(t)
	sess, err := m.Create("a")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	if err := sess.Write([]byte("echo replay-marker\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		replay, detach := sess.Attach(func([]byte) {})
		detach()
		return strings.Contains(string(replay), "replay-marker")
	})
}

func TestManager_Attach_DeliversLiveOutputAfterReplay(t *testing.T) {
	m := newTestManager(t)
	sess, err := m.Create("a")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	got := make(chan string, 64)
	_, detach := sess.Attach(func(b []byte) { got <- string(b) })
	defer detach()

	if err := sess.Write([]byte("echo live-marker\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	var all string
	for !strings.Contains(all, "live-marker") {
		select {
		case s := <-got:
			all += s
		case <-deadline:
			t.Fatalf("no live output, got %q", all)
		}
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestManager_Adopt_PicksDetachedSession(t *testing.T) {
	m := newTestManager(t)
	sess, err := m.Create("a")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	var got *Session
	if !m.Adopt(func(s *Session) { got = s }) {
		t.Fatal("Adopt found nothing")
	}
	if got != sess {
		t.Fatal("Adopt returned a different session")
	}
}

func TestManager_Adopt_SkipsAttachedSession(t *testing.T) {
	m := newTestManager(t)
	sess, err := m.Create("a")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	_, detach := sess.Attach(func([]byte) {})
	defer detach()

	if m.Adopt(func(*Session) { t.Fatal("attached session was adopted") }) {
		t.Fatal("Adopt should find nothing")
	}
}

func TestManager_Adopt_ClaimsEachSessionOnce(t *testing.T) {
	m := newTestManager(t)
	sess, err := m.Create("a")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	attach := func(s *Session) { s.Attach(func([]byte) {}) }
	if !m.Adopt(attach) {
		t.Fatal("first Adopt found nothing")
	}
	if m.Adopt(attach) {
		t.Fatal("second Adopt claimed the same session")
	}
}

func TestManager_ReattachesAfterRestart(t *testing.T) {
	m1 := newTestManager(t)
	s1, err := m1.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	var before recorder
	s1.Attach(before.write)
	if err := s1.Write([]byte("echo before-restart\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return printed("before-restart")(before.String()) })
	pid := s1.PID()

	m1.Disconnect()

	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	s2, ok := m2.Get("t1")
	if !ok {
		t.Fatal("the new manager did not find terminal t1")
	}
	var after recorder
	replay, _ := s2.Attach(after.write)
	if !strings.Contains(string(replay), "before-restart") {
		t.Fatalf("replay %q does not contain before-restart", replay)
	}
	if s2.PID() != pid {
		t.Fatalf("PID = %d after the restart, want %d", s2.PID(), pid)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("shell %d: kill(pid, 0) = %v, want it alive", pid, err)
	}

	if err := s2.Write([]byte("echo after-restart\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return printed("after-restart")(after.String()) })

	if err := s2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitDone(t, s2)
}

func TestNewManager_RefusesDirInUse(t *testing.T) {
	m1 := newTestManager(t)
	s1, err := m1.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	var out recorder
	s1.Attach(out.write)

	if m, err := NewManager(m1.dir); err == nil {
		m.Disconnect()
		t.Fatal("NewManager accepted a folder that another manager holds")
	} else if !strings.Contains(err.Error(), "already running") || !strings.Contains(err.Error(), m1.dir) {
		t.Fatalf("NewManager = %v, want an error that another server runs for %s", err, m1.dir)
	}
	// The refused manager said no hello: m1 still has the terminal.
	if err := s1.Write([]byte("echo still-mine\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return printed("still-mine")(out.String()) })

	m1.Disconnect()
	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatalf("NewManager after Disconnect: %v", err)
	}
	defer m2.Disconnect()
	if s2, ok := m2.Get("t1"); !ok || s2.PID() != s1.PID() {
		t.Fatal("the next manager did not get terminal t1")
	}
}

func TestNewManager_RemovesStaleSocket(t *testing.T) {
	dir := shortTempDir(t)
	sock := SocketPath(dir, "t1")
	leaveDeadSocket(t, sock)
	if err := os.WriteFile(hostLog(sock), []byte("log of a dead holder\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	assertGone(t, sock, hostLog(sock))
	if _, ok := m.Get("t1"); ok {
		t.Fatal("a dead holder was registered")
	}
}

func TestNewManager_LeavesUnknownHostAlone(t *testing.T) {
	dir := shortTempDir(t)
	sock := SocketPath(dir, "t1")
	frames := make(chan []byte, 1)
	fakeHolder(t, sock, func(c net.Conn) {
		if typ, _, err := readFrame(c); err != nil || typ != frameHello {
			t.Errorf("fake holder: first frame 0x%02x (%v), want hello", typ, err)
		}
		if err := writeFrame(c, frameHelloReply, []byte(`{"version":2,"id":"t1"}`)); err != nil {
			t.Errorf("fake holder: %v", err)
		}
		var types []byte
		for {
			typ, _, err := readFrame(c)
			if err != nil {
				break
			}
			types = append(types, typ)
		}
		frames <- types
	})

	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("t1"); ok {
		t.Fatal("a holder of protocol version 2 was registered")
	}
	select {
	case types := <-frames:
		if bytes.IndexByte(types, frameKill) >= 0 {
			t.Fatalf("the fake holder got a kill frame (frames % x)", types)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("NewManager kept the connection to the unknown holder open")
	}
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("the unknown holder's socket: %v, want it left alone", err)
	}
}

func TestManager_CreateRejectsInvalidID(t *testing.T) {
	m := newTestManager(t)
	for _, id := range []string{"", "a/b", "../t1", "a b", strings.Repeat("x", 65)} {
		if s, err := m.Create(id); err == nil {
			s.Close()
			t.Errorf("Create(%q) succeeded", id)
		}
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != lockName {
			t.Fatalf("holder files for invalid ids: %v", entries)
		}
	}
}

func TestNewManager_RejectsTooLongDir(t *testing.T) {
	base := shortTempDir(t)
	// A socket name is "/" + 16 hex digits + ".sock": 22 bytes.
	fits := filepath.Join(base, strings.Repeat("d", 100-22-len(base)-1))
	if n := len(SocketPath(fits, "x")); n != 100 {
		t.Fatalf("setup: socket path of %d bytes, want 100", n)
	}
	if _, err := NewManager(fits); err != nil {
		t.Fatalf("NewManager with 100-byte socket paths: %v", err)
	}

	tooLong := fits + "d"
	if _, err := NewManager(tooLong); err == nil {
		t.Fatal("NewManager accepted a folder whose socket paths exceed 100 bytes")
	}
	if _, err := os.Stat(tooLong); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the rejected folder was created (stat: %v)", err)
	}
}

func TestManager_CloseEndsHost(t *testing.T) {
	m := newTestManager(t)
	s, err := m.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	pid := s.PID()
	sock := SocketPath(m.dir, "t1")

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitDone(t, s)
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("shell %d: kill(pid, 0) = %v, want ESRCH", pid, err)
	}
	assertGone(t, sock, hostLog(sock))
	if _, ok := m.Get("t1"); ok {
		t.Fatal("the closed terminal is still registered")
	}
}

func TestManager_AdoptPicksMostRecentlyDetached(t *testing.T) {
	m := newTestManager(t)
	create := func(id string) *Session {
		t.Helper()
		s, err := m.Create(id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := create("a"), create("b")
	_, detachA := a.Attach(func([]byte) {})
	detachA()
	_, detachB := b.Attach(func([]byte) {})
	detachB()
	create("c") // never attached: it counts with its start, the newest time

	detaches := map[string]func(){}
	adoptAll := func(m *Manager) string {
		var order []string
		for {
			var id string
			if !m.Adopt(func(s *Session) {
				_, detaches[s.id] = s.Attach(func([]byte) {})
				id = s.id
			}) {
				return strings.Join(order, ",")
			}
			order = append(order, id)
		}
	}
	if got := adoptAll(m); got != "c,b,a" {
		t.Fatalf("Adopt order = %s, want c,b,a", got)
	}

	// After a restart the times come from the holders' hello replies.
	for _, id := range []string{"c", "a", "b"} {
		detaches[id]()
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // the holders handle the detach frames
	m.Disconnect()
	m2, err := NewManager(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := adoptAll(m2); got != "b,a,c" {
		t.Fatalf("Adopt order after a restart = %s, want b,a,c", got)
	}
}

func TestManager_CreateReplacesStaleSocket(t *testing.T) {
	m := newTestManager(t)
	leaveDeadSocket(t, SocketPath(m.dir, "t1"))

	s, err := m.Create("t1")
	if err != nil {
		t.Fatalf("Create over a dead socket: %v", err)
	}
	var out recorder
	s.Attach(out.write)
	if err := s.Write([]byte("echo fresh-holder\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return printed("fresh-holder")(out.String()) })
}

func TestNewManager_MakesDirPrivate(t *testing.T) {
	base := shortTempDir(t)
	missing := filepath.Join(base, "missing")
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{missing, open} {
		if _, err := NewManager(dir); err != nil {
			t.Fatalf("NewManager(%s): %v", dir, err)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("%s: mode %o, want 700", dir, got)
		}
	}
}

func TestNewManager_RefusesNonDirectory(t *testing.T) {
	base := shortTempDir(t)
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(shortTempDir(t), link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{file, link} {
		if _, err := NewManager(dir); err == nil {
			t.Errorf("NewManager(%s) accepted it", dir)
		}
	}
}

func TestManager_StartsHolderDetached(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	m := newTestManager(t)
	s, err := m.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	holder := readProcStat(t, s.PID()).ppid
	if got := readProcStat(t, holder).session; got != holder {
		t.Errorf("holder %d is in session %d, want a session of its own", holder, got)
	}
	// No pipe: the holder would die of SIGPIPE writing to it once the server is gone.
	for fd, want := range map[int]string{0: os.DevNull, 1: os.DevNull} {
		if got, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%d", holder, fd)); err != nil || got != want {
			t.Errorf("holder fd %d = %q (%v), want %s", fd, got, err, want)
		}
	}
	if got, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/2", holder)); err != nil || !strings.HasPrefix(got, m.dir+"/") {
		t.Errorf("holder stderr = %q (%v), want a file in %s", got, err, m.dir)
	}
	// The file goes once the holder has answered hello.
	if left, _ := filepath.Glob(filepath.Join(m.dir, "*.err")); len(left) != 0 {
		t.Errorf("stderr files left after the hello: %v", left)
	}
}

func TestManager_CreateReportsHolderStderr(t *testing.T) {
	m := newTestManager(t)
	for _, tc := range []struct{ name, script, want string }{
		{"holder exits", `echo holder-says-no >&2; exit 1`, "holder-says-no"},
		{"socket never answers", `echo "holder-hangs pid=$$" >&2; exec sleep 30`, "holder-hangs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.hostCmd = func(string, string, []string) *exec.Cmd { return exec.Command("/bin/sh", "-c", tc.script) }
			_, err := m.Create("t1")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Create = %v, want an error with the holder's stderr %q", err, tc.want)
			}
			if pid := regexp.MustCompile(`pid=(\d+)`).FindStringSubmatch(err.Error()); pid != nil {
				n, _ := strconv.Atoi(pid[1])
				waitFor(t, func() bool { return errors.Is(syscall.Kill(n, 0), syscall.ESRCH) })
			}
			if left, _ := filepath.Glob(filepath.Join(m.dir, "*.err")); len(left) != 0 {
				t.Errorf("stderr files left: %v", left)
			}
			if left, _ := filepath.Glob(filepath.Join(m.dir, "*.json")); len(left) != 0 {
				t.Errorf("sidecars left: %v", left)
			}
			if _, ok := m.Get("t1"); ok {
				t.Error("a terminal that did not start is registered")
			}
		})
	}
}

func TestSession_ReattachDropsOutputBeforeReplay(t *testing.T) {
	dir := shortTempDir(t)
	fakeHolder(t, SocketPath(dir, "f1"), func(c net.Conn) {
		expect := func(want byte) {
			if typ, _, err := readFrame(c); err != nil || typ != want {
				t.Errorf("fake holder: got frame 0x%02x (%v), want 0x%02x", typ, err, want)
			}
		}
		send := func(typ byte, payload string) {
			if err := writeFrame(c, typ, []byte(payload)); err != nil {
				t.Errorf("fake holder: %v", err)
			}
		}
		expect(frameHello)
		send(frameHelloReply, `{"version":1,"id":"f1","started_at":"2026-12-16T00:00:00Z"}`)
		expect(frameAttach)
		send(frameReplay, "first-replay")
		send(frameOutput, "first-live")
		expect(frameDetach)
		expect(frameAttach)
		// Output the holder sent before it read the detach comes after the new attach.
		send(frameOutput, "stale")
		send(frameReplay, "second-replay")
		send(frameOutput, "second-live")
		_, _, _ = readFrame(c) // until the session goes
	})
	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect()
	s, ok := m.Get("f1")
	if !ok {
		t.Fatal("the fake holder was not registered")
	}

	var first, second recorder
	replay, detach := s.Attach(first.write)
	if string(replay) != "first-replay" {
		t.Fatalf("first replay = %q", replay)
	}
	waitFor(t, func() bool { return first.String() == "first-live" })
	detach()
	if replay, _ = s.Attach(second.write); string(replay) != "second-replay" {
		t.Fatalf("second replay = %q", replay)
	}
	waitFor(t, func() bool { return strings.Contains(second.String(), "second-live") })
	if got := second.String(); got != "second-live" {
		t.Fatalf("second subscriber got %q, want only the output after its replay", got)
	}
	if got := first.String(); got != "first-live" {
		t.Fatalf("first subscriber got %q after it detached", got)
	}
}

func TestManager_ExitWhileDetachedFreesID(t *testing.T) {
	m := newTestManager(t)
	s, err := m.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write([]byte("exit\n")); err != nil { // never attached
		t.Fatal(err)
	}
	waitDone(t, s)
	if _, ok := m.Get("t1"); ok {
		t.Fatal("the ended terminal is still registered")
	}

	// The exit frame means that the id is free: it can be created again at once.
	s2, err := m.Create("t1")
	if err != nil {
		t.Fatalf("create t1 again: %v", err)
	}
	if s2.PID() == s.PID() {
		t.Fatal("the new terminal has the old shell")
	}
	// Closing the ended session leaves the new terminal alone.
	if err := s.Close(); err != nil {
		t.Fatalf("Close of the ended session: %v", err)
	}
	select {
	case <-s2.Done():
		t.Fatal("closing the ended session ended the new terminal")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestSession_CloseLeavesAnotherShellAlone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	m := newTestManager(t)
	s1, err := m.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	// The holder dies without cleaning up, and a new one takes the id's path.
	holder := readProcStat(t, s1.PID()).ppid
	if err := syscall.Kill(holder, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitDone(t, s1)
	// The end of the session's connection can come before the kernel releases
	// the dead holder's listener; once the manager has reaped it, all is gone.
	waitFor(t, func() bool { return syscall.Kill(holder, 0) == syscall.ESRCH })
	s2, err := m.Create("t1")
	if err != nil {
		t.Fatal(err)
	}

	if err := s1.Close(); err == nil {
		t.Fatal("Close of the old session succeeded on the new holder")
	}
	time.Sleep(300 * time.Millisecond)
	if err := syscall.Kill(s2.PID(), 0); err != nil {
		t.Fatalf("the new shell %d: kill(pid, 0) = %v, want it alive", s2.PID(), err)
	}
}

func TestSession_CloseWhileInputBlocked(t *testing.T) {
	m := newTestManager(t)
	s, err := m.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	var out recorder
	s.Attach(out.write)
	if err := s.Write([]byte("sleep 30\n")); err != nil { // the shell stops reading input
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	// Lines nobody reads fill the terminal's input, so the holder's write of
	// them blocks, and so do the frames after it on this connection.
	if err := s.Write(bytes.Repeat([]byte("x\n"), 1<<19)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)

	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close waited behind the blocked input")
	}
	waitDone(t, s)
}

func TestManagerWrite_UnknownTerminalIsAnError(t *testing.T) {
	m := newTestManager(t)
	if err := m.Write("nope", []byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Write(nope) = %v, want ErrNotFound", err)
	}
}
