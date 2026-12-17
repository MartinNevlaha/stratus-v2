package terminal

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const (
	// defaultHelloTimeout is how long a new connection has to send its hello.
	defaultHelloTimeout = 10 * time.Second
	// shellOutputGrace is how long the holder waits, after the shell exited,
	// for the shell's last output: until no other process holds the terminal.
	shellOutputGrace = 2 * time.Second
	// exitFrameTimeout bounds the exit frame's write, so a client that stopped
	// reading cannot keep the holder from ending.
	exitFrameTimeout = 5 * time.Second
)

// HostOptions configures RunHost.
type HostOptions struct {
	Socket  string // the socket's folder is created with mode 0700 when missing
	ID      string
	Shell   string   // "" means $SHELL, else /bin/bash
	Command []string // runs in place of the shell when not empty

	helloTimeout time.Duration // tests shorten it; 0 means defaultHelloTimeout
}

// host is the state of one holder process.
type host struct {
	id           string
	pid          int
	startedAt    time.Time
	cmd          *exec.Cmd
	ptmx         *os.File
	log          *log.Logger
	helloTimeout time.Duration

	// mu orders scrollback writes with the frames that carry them: the replay
	// snapshot and its frame, and each output chunk and its frame, happen
	// under mu, so a client gets the replay before any output and no byte in
	// both. The exit frame is written under mu too, after the last output.
	mu  sync.Mutex
	buf scrollback

	// connMu guards the fields below. It is never held during I/O, so a client
	// that stopped reading cannot keep a new connection from taking over.
	// Lock order: mu before connMu.
	connMu       sync.Mutex
	conns        map[*hostConn]struct{} // every open connection
	client       *hostConn              // the connection whose hello was accepted last
	attached     *hostConn              // the client, while it is attached
	lastDetached time.Time              // when the last attach ended; zero if none has
	ended        bool                   // the shell is gone; no new clients
}

// hostConn is one connection to the holder.
type hostConn struct {
	conn net.Conn
	wmu  sync.Mutex // one frame at a time
}

func (c *hostConn) send(typ byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return writeFrame(c.conn, typ, payload)
}

// abort closes the connection at once, failing any read or write in progress.
// Closing twice is harmless, so its error is not reported.
func (c *hostConn) abort() {
	_ = c.conn.Close()
}

// reject sends an error frame and closes the connection. The frame is best
// effort: the connection closes either way, and the caller logs the reason.
func (c *hostConn) reject(message string) {
	_ = c.send(frameError, mustMarshal(errorMsg{Message: message}))
	c.abort()
}

// RunHost runs a terminal's holder: it starts the shell, or opts.Command in its
// place, on a PTY, keeps its scrollback and serves protocol v1 on a Unix
// socket, one client at a time.
// It returns nil once the shell has exited, by itself or after a kill frame,
// and the socket and the log are removed. It never ends because no client is
// attached.
func RunHost(opts HostOptions) error {
	if !ValidSessionID(opts.ID) {
		return fmt.Errorf("pty-host: invalid session id %q", opts.ID)
	}
	if opts.Socket == "" {
		return errors.New("pty-host: no socket path")
	}
	shell := opts.Shell
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/bash"
	}
	program, args := shell, []string(nil)
	if len(opts.Command) > 0 {
		program, args = opts.Command[0], opts.Command[1:]
	}

	if err := os.MkdirAll(filepath.Dir(opts.Socket), 0o700); err != nil {
		return fmt.Errorf("pty-host: create socket folder: %w", err)
	}
	// Listen fails when the path exists, so a live holder's socket and log
	// are never touched. Closing ln removes the socket.
	ln, err := net.Listen("unix", opts.Socket)
	if err != nil {
		return fmt.Errorf("pty-host: listen: %w", err)
	}
	if err := os.Chmod(opts.Socket, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("pty-host: make socket private: %w", err)
	}
	// The log holds the holder's own diagnostics only, never terminal input
	// or output: those can hold secrets.
	logPath := strings.TrimSuffix(opts.Socket, ".sock") + ".log"
	logFile, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("pty-host: open log: %w", err)
	}
	logger := log.New(logFile, "", log.LstdFlags)

	cmd := exec.Command(program, args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	ptmx, err := pty.Start(cmd)
	if err != nil {
		_ = ln.Close()
		_ = logFile.Close()
		_ = os.Remove(logPath)
		return fmt.Errorf("pty-host: start %s: %w", program, err)
	}
	h := &host{
		id:           opts.ID,
		pid:          cmd.Process.Pid,
		startedAt:    time.Now().UTC(),
		cmd:          cmd,
		ptmx:         ptmx,
		log:          logger,
		helloTimeout: opts.helloTimeout,
		conns:        make(map[*hostConn]struct{}),
	}
	if h.helloTimeout == 0 {
		h.helloTimeout = defaultHelloTimeout
	}
	logger.Printf("terminal %s: %s started, pid %d", h.id, program, h.pid)

	pumped := make(chan struct{})
	go func() {
		h.pump()
		close(pumped)
	}()
	go h.accept(ln)

	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			logger.Printf("wait for shell: %v", err)
		}
	}
	code := exitCode(cmd.ProcessState)
	logger.Printf("shell exited with code %d", code)
	select {
	case <-pumped:
	case <-time.After(shellOutputGrace):
		logger.Printf("another process still holds the terminal; ending without its output")
	}

	// This order makes an exit frame mean that the id is free: the log goes
	// while the socket still holds the id, then the socket, and only then exit.
	client, conns := h.stop()
	if err := os.Remove(logPath); err != nil {
		logger.Printf("remove log: %v", err)
	}
	if err := ln.Close(); err != nil {
		logger.Printf("close socket: %v", err)
	}
	h.sendExit(client, code)
	for _, c := range conns {
		c.abort()
	}
	if err := ptmx.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		logger.Printf("close pty: %v", err)
	}
	// The log file is already removed; nothing is left to report a failure to.
	_ = logFile.Close()
	return nil
}

// exitCode is the shell's exit status as a shell's $? shows it: the exit code,
// or 128 plus the signal number when a signal ended it.
func exitCode(state *os.ProcessState) int {
	if state == nil {
		return -1
	}
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return state.ExitCode()
}

// pump is the only reader of the PTY. It returns once nothing holds the
// terminal's other end any more, or the PTY is closed.
func (h *host) pump() {
	b := make([]byte, 4096)
	for {
		n, err := h.ptmx.Read(b)
		if n > 0 {
			h.output(b[:n])
		}
		if err != nil {
			return
		}
	}
}

// output records p in the scrollback and sends it to the attached client.
// Output produced while no client is attached only goes into the scrollback.
func (h *host) output(p []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.buf.write(p)
	h.connMu.Lock()
	c := h.attached
	h.connMu.Unlock()
	if c == nil {
		return
	}
	if err := c.send(frameOutput, p); err != nil {
		h.log.Printf("send output: %v", err)
		h.release(c)
	}
}

func (h *host) accept(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// Errors such as running out of file descriptors pass: retry, so
			// the terminal stays reachable.
			h.log.Printf("accept: %v", err)
			time.Sleep(time.Second)
			continue
		}
		go h.serve(conn)
	}
}

// serve runs one connection: the hello, then the client's frames.
func (h *host) serve(conn net.Conn) {
	c := &hostConn{conn: conn}
	if !h.track(c) {
		c.abort()
		return
	}
	defer h.release(c)

	if err := conn.SetReadDeadline(time.Now().Add(h.helloTimeout)); err != nil {
		h.log.Printf("set hello deadline: %v", err)
		return
	}
	typ, payload, err := readFrame(conn)
	if err != nil {
		h.log.Printf("connection closed before hello: %v", err)
		if errors.Is(err, errFrameTooLarge) {
			c.reject("frame payload exceeds 1 MiB")
		}
		return
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		h.log.Printf("clear hello deadline: %v", err)
		return
	}
	if typ != frameHello {
		h.log.Printf("protocol error: first frame 0x%02x is not hello", typ)
		c.reject("the first frame must be hello")
		return
	}
	if !h.hello(c, payload) {
		return
	}

	for {
		typ, payload, err := readFrame(conn)
		if err != nil {
			if errors.Is(err, errFrameTooLarge) {
				h.log.Printf("protocol error: %v", err)
				c.reject("frame payload exceeds 1 MiB")
				return
			}
			h.log.Printf("connection closed: %v", err)
			return
		}
		if !h.isClient(c) {
			continue // replaced; abort ends this loop
		}
		switch typ {
		case frameAttach:
			h.attach(c)
		case frameDetach:
			h.detach(c)
		case frameInput:
			if _, err := h.ptmx.Write(payload); err != nil {
				h.log.Printf("write input: %v", err)
			}
		case frameResize:
			var size resizeMsg
			if err := json.Unmarshal(payload, &size); err != nil {
				h.log.Printf("protocol error: resize: %v", err)
				continue
			}
			if err := pty.Setsize(h.ptmx, &pty.Winsize{Rows: size.Rows, Cols: size.Cols}); err != nil {
				h.log.Printf("resize: %v", err)
			}
		case frameKill:
			h.kill()
		}
		// Other frame types, known or not, are ignored.
	}
}

// track registers c, unless the holder is ending.
func (h *host) track(c *hostConn) bool {
	h.connMu.Lock()
	defer h.connMu.Unlock()
	if h.ended {
		return false
	}
	h.conns[c] = struct{}{}
	return true
}

// release forgets c, which counts as a detach if it was attached, and closes it.
func (h *host) release(c *hostConn) {
	h.connMu.Lock()
	delete(h.conns, c)
	if h.attached == c {
		h.attached = nil
		h.lastDetached = time.Now().UTC()
	}
	if h.client == c {
		h.client = nil
	}
	h.connMu.Unlock()
	c.abort()
}

func (h *host) isClient(c *hostConn) bool {
	h.connMu.Lock()
	defer h.connMu.Unlock()
	return h.client == c
}

// hello answers c's hello and makes c the client, closing the previous client.
// It reports whether c is the client now.
func (h *host) hello(c *hostConn, payload []byte) bool {
	var msg helloMsg
	if err := json.Unmarshal(payload, &msg); err != nil {
		h.log.Printf("protocol error: hello: %v", err)
		c.reject("invalid hello")
		return false
	}
	if msg.Version < 1 {
		h.log.Printf("protocol error: hello with version %d", msg.Version)
		c.reject(fmt.Sprintf("protocol version %d is not supported; this holder speaks version %d", msg.Version, ProtocolVersion))
		return false
	}

	// The reply describes the holder as this connection found it.
	h.connMu.Lock()
	reply := helloReplyMsg{Version: ProtocolVersion, ID: h.id, PID: h.pid, StartedAt: h.startedAt}
	if h.attached == nil && !h.lastDetached.IsZero() {
		at := h.lastDetached
		reply.LastDetachedAt = &at
	}
	h.connMu.Unlock()
	if err := c.send(frameHelloReply, mustMarshal(reply)); err != nil {
		h.log.Printf("send hello reply: %v", err)
		return false
	}

	h.connMu.Lock()
	if h.ended {
		h.connMu.Unlock()
		return false
	}
	old := h.client
	h.client = c
	if h.attached != nil {
		h.attached = nil
		h.lastDetached = time.Now().UTC()
	}
	h.connMu.Unlock()
	if old != nil {
		h.log.Printf("client replaced by a new connection")
		old.abort()
	}
	h.log.Printf("client connected, protocol version %d", msg.Version)
	return true
}

// attach sends c the replay and, from then on, the output.
func (h *host) attach(c *hostConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.connMu.Lock()
	if h.client != c {
		h.connMu.Unlock()
		return
	}
	h.attached = c
	h.connMu.Unlock()
	if err := c.send(frameReplay, h.buf.bytes()); err != nil {
		h.log.Printf("send replay: %v", err)
		h.release(c)
	}
}

func (h *host) detach(c *hostConn) {
	h.connMu.Lock()
	defer h.connMu.Unlock()
	if h.attached == c {
		h.attached = nil
		h.lastDetached = time.Now().UTC()
	}
}

// kill ends the shell like Session.Close: it kills the shell and closes the PTY.
// RunHost then ends as for any shell exit.
func (h *host) kill() {
	h.log.Printf("kill received")
	if err := h.cmd.Process.Kill(); err != nil {
		h.log.Printf("kill shell: %v", err)
	}
	if err := h.ptmx.Close(); err != nil {
		h.log.Printf("close pty: %v", err)
	}
}

// stop makes the holder take no new client. It returns the client and every
// open connection, the client included.
func (h *host) stop() (client *hostConn, conns []*hostConn) {
	h.connMu.Lock()
	defer h.connMu.Unlock()
	h.ended = true
	client = h.client
	h.client, h.attached = nil, nil
	for c := range h.conns {
		conns = append(conns, c)
	}
	return client, conns
}

// sendExit sends client the exit frame, after the last output frame.
func (h *host) sendExit(client *hostConn, code int) {
	if client == nil {
		return
	}
	// A deadline also fails an output write blocked on a client that stopped
	// reading, which frees mu.
	if err := client.conn.SetWriteDeadline(time.Now().Add(exitFrameTimeout)); err != nil {
		h.log.Printf("set exit deadline: %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := client.send(frameExit, mustMarshal(exitMsg{Code: code})); err != nil {
		h.log.Printf("send exit: %v", err)
	}
}

// scrollbackCap is how much recent PTY output is kept for replay on reattach.
const scrollbackCap = 256 << 10

// scrollback keeps the newest scrollbackCap bytes of PTY output.
type scrollback struct {
	data []byte
}

func (sb *scrollback) write(p []byte) {
	sb.data = append(sb.data, p...)
	if over := len(sb.data) - scrollbackCap; over > 0 {
		sb.data = append(sb.data[:0], sb.data[over:]...)
	}
}

func (sb *scrollback) bytes() []byte {
	return append([]byte(nil), sb.data...)
}
