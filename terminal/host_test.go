package terminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// testHost is a RunHost running in the background of a test.
type testHost struct {
	sock string
	done chan struct{} // closed when RunHost has returned
	err  error         // RunHost's result, set before done is closed
}

// shortTempDir returns a new folder with a short path, so socket paths in it
// stay below the Unix socket path limit.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ptyhost")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// startHost runs RunHost with /bin/sh on a socket in a folder that does not
// exist yet.
func startHost(t *testing.T) *testHost {
	t.Helper()
	return startHostAt(t, SocketPath(filepath.Join(shortTempDir(t), "pty"), "t1"))
}

// startHostAt runs RunHost with /bin/sh on sock.
func startHostAt(t *testing.T, sock string) *testHost {
	t.Helper()
	return startHostWith(t, HostOptions{Socket: sock, ID: "t1", Shell: "/bin/sh"})
}

// startHostWith runs RunHost with opts and kills the holder when the test ends.
func startHostWith(t *testing.T, opts HostOptions) *testHost {
	t.Helper()
	h := &testHost{sock: opts.Socket, done: make(chan struct{})}
	go func() {
		h.err = RunHost(opts)
		close(h.done)
	}()
	t.Cleanup(func() { h.stop(t) })
	return h
}

// stop kills the holder unless it has already ended.
func (h *testHost) stop(t *testing.T) {
	select {
	case <-h.done:
		return
	default:
	}
	if c, err := net.Dial("unix", h.sock); err == nil {
		defer c.Close()
		_ = writeFrame(c, frameHello, []byte(`{"version":1}`))
		_ = writeFrame(c, frameKill, nil)
	}
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		t.Error("holder still running after kill")
	}
}

// wait returns RunHost's result.
func (h *testHost) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-h.done:
		return h.err
	case <-time.After(5 * time.Second):
		t.Fatal("RunHost did not return")
		return nil
	}
}

// dial connects to the holder, retrying while it starts.
func (h *testHost) dial(t *testing.T) net.Conn {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		c, err := net.Dial("unix", h.sock)
		if err == nil {
			t.Cleanup(func() { c.Close() })
			return c
		}
		select {
		case <-h.done:
			t.Fatalf("RunHost returned %v", h.err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial holder: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hostLog is where the holder of sock writes its log.
func hostLog(sock string) string {
	return strings.TrimSuffix(sock, ".sock") + ".log"
}

// testHelloReply is the hello reply with the field names of the wire format.
type testHelloReply struct {
	Version        int     `json:"version"`
	ID             string  `json:"id"`
	PID            int     `json:"pid"`
	StartedAt      string  `json:"started_at"`
	LastDetachedAt *string `json:"last_detached_at"`
}

func sendFrame(t *testing.T, c net.Conn, typ byte, payload string) {
	t.Helper()
	if err := writeFrame(c, typ, []byte(payload)); err != nil {
		t.Fatalf("send frame 0x%02x: %v", typ, err)
	}
}

func tryNextFrame(c net.Conn) (byte, []byte, error) {
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	return readFrame(c)
}

func nextFrame(t *testing.T, c net.Conn) (byte, []byte) {
	t.Helper()
	typ, payload, err := tryNextFrame(c)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	return typ, payload
}

// hostHello says hello with version 1 and returns the holder's reply.
func hostHello(t *testing.T, c net.Conn) testHelloReply {
	t.Helper()
	sendFrame(t, c, frameHello, `{"version":1}`)
	typ, payload := nextFrame(t, c)
	if typ != frameHelloReply {
		t.Fatalf("got frame 0x%02x %q, want the hello reply", typ, payload)
	}
	var r testHelloReply
	if err := json.Unmarshal(payload, &r); err != nil {
		t.Fatalf("decode hello reply %q: %v", payload, err)
	}
	return r
}

// hostAttach attaches c and returns the replay, which must be the next frame.
func hostAttach(t *testing.T, c net.Conn) string {
	t.Helper()
	sendFrame(t, c, frameAttach, "")
	typ, payload := nextFrame(t, c)
	if typ != frameReplay {
		t.Fatalf("got frame 0x%02x %q, want the replay", typ, payload)
	}
	return string(payload)
}

// readOutput collects output frames until done accepts everything read so far.
func readOutput(t *testing.T, c net.Conn, done func(string) bool) string {
	t.Helper()
	var out strings.Builder
	for !done(out.String()) {
		typ, payload := nextFrame(t, c)
		switch typ {
		case frameOutput:
			out.Write(payload)
		case frameError, frameExit:
			t.Fatalf("got frame 0x%02x %q while reading output %q", typ, payload, out.String())
		}
	}
	return out.String()
}

// printed reports whether the shell printed word: once in the terminal's echo
// of the command line and once more as the command's output.
func printed(word string) func(string) bool {
	return func(s string) bool { return strings.Count(s, word) >= 2 }
}

// exitCodeOf decodes an exit frame's payload.
func exitCodeOf(t *testing.T, payload []byte) int {
	t.Helper()
	var e struct {
		Code *int `json:"code"`
	}
	if err := json.Unmarshal(payload, &e); err != nil || e.Code == nil {
		t.Fatalf("exit payload %q: %v", payload, err)
	}
	return *e.Code
}

// assertRejected expects an error frame with a message, then EOF.
func assertRejected(t *testing.T, c net.Conn) {
	t.Helper()
	typ, payload := nextFrame(t, c)
	if typ != frameError {
		t.Fatalf("got frame 0x%02x %q, want an error", typ, payload)
	}
	var e struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(payload, &e); err != nil || e.Message == "" {
		t.Fatalf("error payload %q: %v", payload, err)
	}
	if _, _, err := tryNextFrame(c); !errors.Is(err, io.EOF) {
		t.Fatalf("after the error frame: %v, want EOF", err)
	}
}

// assertGone fails unless every path is missing.
func assertGone(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still exists (stat: %v)", p, err)
		}
	}
}

func TestRunHost_EchoesInputAndReplaysScrollback(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	r := hostHello(t, c)
	if r.Version != ProtocolVersion || r.ID != "t1" || r.PID <= 0 {
		t.Fatalf("hello reply = %+v", r)
	}
	if _, err := time.Parse(time.RFC3339Nano, r.StartedAt); err != nil {
		t.Fatalf("started_at %q: %v", r.StartedAt, err)
	}
	if r.LastDetachedAt != nil {
		t.Fatalf("last_detached_at = %q before any attach, want it omitted", *r.LastDetachedAt)
	}
	hostAttach(t, c)
	sendFrame(t, c, frameInput, "echo marker-1\n")
	readOutput(t, c, printed("marker-1"))
	sendFrame(t, c, frameDetach, "")
	c.Close()

	c2 := h.dial(t)
	hostHello(t, c2)
	if replay := hostAttach(t, c2); !strings.Contains(replay, "marker-1") {
		t.Fatalf("replay %q does not contain marker-1", replay)
	}

	// The log holds the holder's own diagnostics, never terminal content.
	logData, err := os.ReadFile(hostLog(h.sock))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(logData, []byte("marker-1")) {
		t.Fatalf("log holds terminal content:\n%s", logData)
	}
}

func TestRunHost_DetachedOutputOnlyReachesScrollback(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	hostAttach(t, c)
	sendFrame(t, c, frameDetach, "")
	sendFrame(t, c, frameInput, "echo while-detached\n")
	time.Sleep(300 * time.Millisecond)

	// hostAttach fails if an output frame arrived while detached.
	replay := hostAttach(t, c)
	if !strings.Contains(replay, "while-detached") {
		t.Fatalf("replay %q does not contain the output produced while detached", replay)
	}
}

// checkContiguous fails when the numbered lines L<n> of one attach's replay
// and output skip or repeat a number. The first and last line may be cut.
func checkContiguous(t *testing.T, data string) {
	t.Helper()
	lines := strings.Split(data, "\r\n")
	if len(lines) < 3 {
		return
	}
	prev := -1
	for _, l := range lines[1 : len(lines)-1] {
		if !strings.HasPrefix(l, "L") {
			continue // the echoed command line or a prompt
		}
		n, err := strconv.Atoi(l[1:])
		if err != nil {
			t.Fatalf("garbled line %q", l)
		}
		if prev >= 0 && n != prev+1 {
			t.Fatalf("L%d follows L%d", n, prev)
		}
		prev = n
	}
}

func TestRunHost_ReattachDuringOutputLosesAndRepeatsNothing(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	hostAttach(t, c)
	sendFrame(t, c, frameInput, "i=0; while [ $i -lt 60000 ]; do echo L$i; i=$((i+1)); done; echo DONE-$((1+1))\n")

	rng := rand.New(rand.NewSource(1))
	for done := false; !done; {
		var data strings.Builder
		if rng.Intn(2) == 0 {
			// Detach and attach again on the same connection. Output frames
			// sent before the holder saw the detach may still come first.
			sendFrame(t, c, frameDetach, "")
			time.Sleep(time.Duration(rng.Intn(5)) * time.Millisecond)
			sendFrame(t, c, frameAttach, "")
			for {
				typ, payload := nextFrame(t, c)
				if typ == frameReplay {
					data.Write(payload)
					break
				}
				if typ != frameOutput {
					t.Fatalf("got frame 0x%02x before the replay", typ)
				}
			}
		} else {
			// A new connection takes over; hostAttach needs the replay first.
			c = h.dial(t)
			hostHello(t, c)
			data.WriteString(hostAttach(t, c))
		}
		for i := rng.Intn(40); i > 0 && !strings.Contains(data.String(), "DONE-2"); i-- {
			typ, payload := nextFrame(t, c)
			if typ != frameOutput {
				t.Fatalf("got frame 0x%02x while attached", typ)
			}
			data.Write(payload)
		}
		checkContiguous(t, data.String())
		done = strings.Contains(data.String(), "DONE-2")
	}
}

func TestRunHost_NewConnectionReplacesOld(t *testing.T) {
	h := startHost(t)
	c1 := h.dial(t)
	hostHello(t, c1)
	hostAttach(t, c1)

	c2 := h.dial(t)
	r := hostHello(t, c2)
	if r.LastDetachedAt != nil {
		t.Fatalf("last_detached_at = %q while another client was attached, want it omitted", *r.LastDetachedAt)
	}
	for {
		typ, payload, err := tryNextFrame(c1)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				t.Fatalf("first connection: %v, want EOF", err)
			}
			break
		}
		if typ != frameOutput {
			t.Fatalf("first connection got frame 0x%02x %q before EOF", typ, payload)
		}
	}
	hostAttach(t, c2) // the new connection is the client now
}

func TestRunHost_ShellExitSendsExitAndCleansUp(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	hostAttach(t, c)
	sendFrame(t, c, frameInput, "exit 3\n")

	for {
		typ, payload := nextFrame(t, c)
		if typ == frameOutput {
			continue
		}
		if typ != frameExit {
			t.Fatalf("got frame 0x%02x %q, want exit", typ, payload)
		}
		if code := exitCodeOf(t, payload); code != 3 {
			t.Fatalf("exit code = %d, want 3", code)
		}
		break
	}
	if err := h.wait(t); err != nil {
		t.Fatalf("RunHost = %v, want nil", err)
	}
	assertGone(t, h.sock, hostLog(h.sock))
}

func TestRunHost_KillEndsShell(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	r := hostHello(t, c)
	sendFrame(t, c, frameKill, "")

	typ, payload := nextFrame(t, c)
	if typ != frameExit {
		t.Fatalf("got frame 0x%02x %q, want exit", typ, payload)
	}
	if code, want := exitCodeOf(t, payload), 128+int(syscall.SIGKILL); code != want {
		t.Fatalf("exit code = %d, want %d", code, want)
	}
	if err := h.wait(t); err != nil {
		t.Fatalf("RunHost = %v, want nil", err)
	}
	if err := syscall.Kill(r.PID, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("shell %d: kill(pid, 0) = %v, want ESRCH", r.PID, err)
	}
	assertGone(t, h.sock, hostLog(h.sock))
}

func TestRunHost_ExitFrameMeansTheIDIsFree(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	sendFrame(t, c, frameInput, "exit 0\n")
	for {
		typ, payload := nextFrame(t, c)
		if typ == frameExit {
			break
		}
		if typ != frameOutput {
			t.Fatalf("got frame 0x%02x %q, want exit", typ, payload)
		}
	}

	// On receiving exit, the log and the socket are already gone,
	assertGone(t, hostLog(h.sock), h.sock)
	// and a new holder for the id can start on the same socket at once.
	hostHello(t, startHostAt(t, h.sock).dial(t))
	if err := h.wait(t); err != nil {
		t.Fatalf("RunHost = %v, want nil", err)
	}
}

func TestRunHost_KeepsShellWithoutClient(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	hostAttach(t, c)
	c.Close()

	time.Sleep(time.Second)
	select {
	case <-h.done:
		t.Fatalf("RunHost returned %v after its only client left", h.err)
	default:
	}

	c2 := h.dial(t)
	if r := hostHello(t, c2); r.LastDetachedAt == nil {
		t.Fatal("last_detached_at omitted after the attached client left")
	}
	hostAttach(t, c2)
	sendFrame(t, c2, frameInput, "echo still-here\n")
	readOutput(t, c2, printed("still-here"))
}

func TestRunHost_SocketIsPrivate(t *testing.T) {
	h := startHost(t)
	hostHello(t, h.dial(t)) // the holder is up

	dir, err := os.Stat(filepath.Dir(h.sock))
	if err != nil {
		t.Fatal(err)
	}
	if got := dir.Mode().Perm(); got != 0o700 {
		t.Errorf("socket folder mode = %o, want 700", got)
	}
	sock, err := os.Stat(h.sock)
	if err != nil {
		t.Fatal(err)
	}
	if sock.Mode()&os.ModeSocket == 0 {
		t.Errorf("%s is not a socket", h.sock)
	}
	if got := sock.Mode().Perm(); got != 0o600 {
		t.Errorf("socket mode = %o, want 600", got)
	}
	logInfo, err := os.Stat(hostLog(h.sock))
	if err != nil {
		t.Fatalf("log next to the socket: %v", err)
	}
	if got := logInfo.Mode().Perm(); got != 0o600 {
		t.Errorf("log mode = %o, want 600", got)
	}
}

func TestRunHost_TruncatesLogAtStart(t *testing.T) {
	sock := SocketPath(shortTempDir(t), "t1")
	// Longer than what the new holder writes, so overwriting is not enough.
	stale := strings.Repeat("-", 8192) + "entry of an earlier holder\n"
	if err := os.WriteFile(hostLog(sock), []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startHostAt(t, sock)
	hostHello(t, h.dial(t)) // the holder is up

	logData, err := os.ReadFile(hostLog(sock))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(logData, []byte("earlier holder")) {
		t.Fatalf("log was not truncated:\n%s", logData)
	}
}

func TestRunHost_IgnoresUnknownFrames(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	sendFrame(t, c, 0x7F, "from a later protocol")
	hostAttach(t, c) // the replay is the next frame: nothing answered the unknown frame
	sendFrame(t, c, 0x7F, "")
	sendFrame(t, c, frameInput, "echo after-unknown\n")
	readOutput(t, c, printed("after-unknown"))
}

func TestRunHost_ResizeSetsTerminalSize(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	hostAttach(t, c)
	sendFrame(t, c, frameResize, `{"rows":33,"cols":101}`)
	sendFrame(t, c, frameInput, "stty size\n")
	readOutput(t, c, func(s string) bool { return strings.Contains(s, "33 101") })
}

func TestRunHost_RejectsHelloBelowVersion1(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	sendFrame(t, c, frameHello, `{"version":0}`)

	typ, payload := nextFrame(t, c)
	if typ != frameError {
		t.Fatalf("got frame 0x%02x %q, want an error", typ, payload)
	}
	var e struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(payload, &e); err != nil || e.Message == "" {
		t.Fatalf("error payload %q: %v", payload, err)
	}
	if _, _, err := tryNextFrame(c); !errors.Is(err, io.EOF) {
		t.Fatalf("after the error frame: %v, want EOF", err)
	}
	// The holder keeps serving clients that speak version 1.
	hostHello(t, h.dial(t))
}

func TestRunHost_RejectsFirstFrameOtherThanHello(t *testing.T) {
	h := startHost(t)
	client := h.dial(t)
	hostHello(t, client)
	hostAttach(t, client)

	for _, typ := range []byte{frameAttach, 0x7F} { // known and unknown
		c := h.dial(t)
		sendFrame(t, c, typ, `{"version":1}`) // a valid hello payload, of the wrong type
		assertRejected(t, c)
	}
	// The rejected connections did not affect the client.
	sendFrame(t, client, frameInput, "echo still-the-client\n")
	readOutput(t, client, printed("still-the-client"))
}

func TestRunHost_RejectsOversizedFrame(t *testing.T) {
	h := startHost(t)
	c := h.dial(t)
	hostHello(t, c)
	// Only the header of a 1 MiB + 1 frame: the holder must not read its payload.
	if _, err := c.Write([]byte{frameInput, 0x00, 0x10, 0x00, 0x01}); err != nil {
		t.Fatal(err)
	}
	assertRejected(t, c)
	hostHello(t, h.dial(t)) // the holder keeps serving
}

func TestRunHost_ClosesConnectionWithoutHello(t *testing.T) {
	sock := SocketPath(filepath.Join(shortTempDir(t), "pty"), "t1")
	h := startHostWith(t, HostOptions{Socket: sock, ID: "t1", Shell: "/bin/sh", helloTimeout: 200 * time.Millisecond})
	c := h.dial(t)
	start := time.Now()
	if _, _, err := tryNextFrame(c); !errors.Is(err, io.EOF) {
		t.Fatalf("silent connection: %v, want EOF", err)
	}
	if d := time.Since(start); d < 100*time.Millisecond {
		t.Fatalf("closed after %v, before the hello deadline", d)
	}
	hostHello(t, h.dial(t)) // the holder keeps serving
}

func TestValidSessionID(t *testing.T) {
	for id, want := range map[string]bool{
		"t1":                     true,
		"terminal-1734351234567": true,
		"A.b_c-9":                true,
		strings.Repeat("a", 64):  true,
		"":                       false,
		strings.Repeat("a", 65):  false,
		"a/b":                    false,
		"a b":                    false,
		"a\n":                    false,
		"ä":                      false,
	} {
		if got := ValidSessionID(id); got != want {
			t.Errorf("ValidSessionID(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestSocketPath_IsShortAndStable(t *testing.T) {
	dir := "/home/u/.stratus/data/0123456789abcdef/pty"
	// sha256("abc") starts with ba7816bf8f01cfea.
	if got, want := SocketPath(dir, "abc"), dir+"/ba7816bf8f01cfea.sock"; got != want {
		t.Fatalf("SocketPath = %q, want %q", got, want)
	}
	if got := filepath.Base(SocketPath(dir, strings.Repeat("x", 64))); len(got) != len("0123456789abcdef.sock") {
		t.Fatalf("socket name %q for a 64-character id, want 16 hex characters and .sock", got)
	}
	if SocketPath(dir, "abd") == SocketPath(dir, "abc") {
		t.Fatal("different ids share a socket path")
	}
}

func TestFrameTypes_AreProtocolV1(t *testing.T) {
	for _, f := range []struct {
		name      string
		got, want byte
	}{
		{"hello", frameHello, 0x01},
		{"hello reply", frameHelloReply, 0x02},
		{"attach", frameAttach, 0x03},
		{"detach", frameDetach, 0x04},
		{"input", frameInput, 0x05},
		{"resize", frameResize, 0x06},
		{"replay", frameReplay, 0x07},
		{"output", frameOutput, 0x08},
		{"exit", frameExit, 0x09},
		{"kill", frameKill, 0x0A},
		{"error", frameError, 0x0B},
	} {
		if f.got != f.want {
			t.Errorf("%s frame = 0x%02x, want 0x%02x", f.name, f.got, f.want)
		}
	}
	if ProtocolVersion != 1 {
		t.Errorf("ProtocolVersion = %d, want 1", ProtocolVersion)
	}
}

func TestWriteFrame_Layout(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, frameInput, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	// One type byte, a 4-byte big-endian length, the payload.
	if want := []byte{0x05, 0, 0, 0, 2, 'h', 'i'}; !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("frame = % x, want % x", buf.Bytes(), want)
	}
	typ, payload, err := readFrame(&buf)
	if err != nil || typ != frameInput || string(payload) != "hi" {
		t.Fatalf("readFrame = 0x%02x %q %v", typ, payload, err)
	}
}

func TestReadFrame_RejectsOversizedPayload(t *testing.T) {
	header := []byte{frameOutput, 0x00, 0x10, 0x00, 0x01} // 1 MiB + 1
	if _, _, err := readFrame(bytes.NewReader(header)); !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("readFrame = %v, want errFrameTooLarge", err)
	}
	if err := writeFrame(io.Discard, frameOutput, make([]byte, 1<<20+1)); !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("writeFrame = %v, want errFrameTooLarge", err)
	}
	var buf bytes.Buffer
	if err := writeFrame(&buf, frameOutput, make([]byte, 1<<20)); err != nil {
		t.Fatalf("writeFrame of exactly 1 MiB: %v", err)
	}
	if _, payload, err := readFrame(&buf); err != nil || len(payload) != 1<<20 {
		t.Fatalf("readFrame of exactly 1 MiB: %d bytes, %v", len(payload), err)
	}
}
