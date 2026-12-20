package terminal

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	// maxSocketPath keeps holder socket paths below the Unix socket path limit
	// (107 bytes on Linux, 103 on macOS).
	maxSocketPath = 100
	// probeTimeout bounds the dial and the hello of a socket found in the
	// folder, so a stuck holder cannot hold up the server.
	probeTimeout = time.Second
	// startTimeout is how long Create waits for a new holder's socket.
	startTimeout = 3 * time.Second
	// dialInterval is how often Create dials a holder that is starting.
	dialInterval = 20 * time.Millisecond
	// lockName is the file in the folder that the manager holds a flock on.
	lockName = "server.lock"
	// terminalIDVar tells the programs in a terminal, such as Claude Code's
	// hooks, which terminal they run in.
	terminalIDVar = "STRATUS_TERMINAL_ID"
)

// ErrNotFound means that no terminal has the id.
var ErrNotFound = errors.New("terminal not found")

// Manager runs the terminals of one project. Each terminal is a holder process
// (`stratus pty-host`, see RunHost) with its socket in the manager's folder, so
// its shell outlives the server, and the next server attaches to it again.
type Manager struct {
	dir  string
	lock *os.File // holds the folder's flock until Disconnect
	// hostCmd returns the command that runs the holder of id on socket, with
	// command in place of the shell when it is not empty.
	hostCmd func(socket, id string, command []string) *exec.Cmd

	mu       sync.RWMutex
	sessions map[string]*Session
	// onExit is the callback that OnExit sets; mu guards it too.
	onExit   func(id string)
	createMu sync.Mutex // one Create at a time, so a socket path has one starter
	claimMu  sync.Mutex // makes "pick a detached session + attach" atomic in Adopt
	// disconnecting is set by Disconnect: a connection that ends from then on
	// ends no session.
	disconnecting atomic.Bool
}

// NewManager returns the manager of the terminals whose holder sockets are in
// dir. It makes dir a private folder and takes its lock, which fails while
// another manager holds it, so a second server for the project cannot take the
// terminals over. It then removes sockets nobody listens on, registers every
// live holder that speaks protocol v1 as a detached session, as its sidecar
// describes it, and removes the sidecars of holders that are gone. It never
// ends a holder.
func NewManager(dir string) (*Manager, error) {
	if n := len(SocketPath(dir, "x")); n > maxSocketPath {
		return nil, fmt.Errorf("terminal folder %s: socket paths of %d bytes, the limit is %d", dir, n, maxSocketPath)
	}
	if err := privateDir(dir); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("terminal manager: locate the stratus binary: %w", err)
	}
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	scoped := scopeAvailable()
	m := &Manager{
		dir:  dir,
		lock: lock,
		hostCmd: func(socket, id string, command []string) *exec.Cmd {
			return holderCommand(exe, scoped, socket, id, command)
		},
		sessions: make(map[string]*Session),
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		_ = lock.Close() // closing releases the lock
		return nil, fmt.Errorf("read terminal folder: %w", err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".sock") {
			continue
		}
		sock := filepath.Join(dir, e.Name())
		s, err := probe(sock)
		if err != nil {
			log.Printf("terminal: leaving %s alone: %v", sock, err)
			continue
		}
		if s != nil {
			m.add(s, readInfo(sock, s.id))
		}
	}
	removeOrphanSidecars(dir, entries)
	return m, nil
}

// privateDir creates dir with mode 0700, or accepts an existing dir only if it
// is a folder of this user, and then makes it 0700.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create terminal folder: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("check terminal folder: %w", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("terminal folder %s must be a folder owned by user %d", dir, os.Getuid())
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("make terminal folder private: %w", err)
		}
	}
	return nil
}

// lockDir takes an exclusive flock on the lock file in dir and returns the open
// file, which holds the lock until it is closed. Holders do not inherit it: Go
// opens files close-on-exec, and start passes a holder no other file.
func lockDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open terminal folder lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close() // the lock was not taken
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another Stratus server is already running for this project: terminal folder %s is in use", dir)
		}
		return nil, fmt.Errorf("lock terminal folder %s: %w", dir, err)
	}
	return f, nil
}

// probe checks the holder socket sock. A socket nobody listens on is removed
// with its log, and probe returns nil, nil. A holder that speaks protocol v1
// comes back as a detached session. On an error the socket and its holder are
// left as they are; probe never sends a kill.
func probe(sock string) (*Session, error) {
	conn, err := net.DialTimeout("unix", sock, probeTimeout)
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
		for _, p := range []string{sock, holderFile(sock, ".log")} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("remove stale %s: %w", p, err)
			}
		}
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("dial holder: %w", err)
	}
	s, err := openSession(conn, sock, probeTimeout)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return s, nil
}

// holderFile is the path of the holder file with extension ext next to sock.
func holderFile(sock, ext string) string {
	return strings.TrimSuffix(sock, ".sock") + ext
}

// add registers s, which info describes, and reads its connection until it
// ends. When the terminal ends, which Disconnect never makes it do, it leaves
// the list, its sidecar is removed and the OnExit callback runs.
func (m *Manager) add(s *Session, info Info) {
	s.info = info
	m.mu.Lock()
	m.sessions[s.id] = s
	m.mu.Unlock()
	go s.read(m.disconnecting.Load, func() {
		m.mu.Lock()
		current := m.sessions[s.id] == s
		if current {
			delete(m.sessions, s.id)
			// Under mu: a new terminal with the id cannot have written its sidecar yet.
			removeSidecar(s.sock)
		}
		onExit := m.onExit
		m.mu.Unlock()
		if current && onExit != nil {
			onExit(s.id)
		}
	})
}

// Create starts a terminal with the user's shell: CreateWith without options.
func (m *Manager) Create(id string) (*Session, error) {
	return m.CreateWith(id, CreateOptions{})
}

// CreateWith starts terminal id, a new holder process that runs opts.Command
// or else the user's shell, after writing the terminal's sidecar, so a server
// that starts later lists it the same way. A socket left at id's path is
// probed first, as NewManager does: a dead one is removed, and a live holder
// that speaks protocol v1 is taken over instead, as its sidecar describes it.
func (m *Manager) CreateWith(id string, opts CreateOptions) (*Session, error) {
	if !ValidSessionID(id) {
		return nil, fmt.Errorf("create terminal: invalid id %q", id)
	}
	m.createMu.Lock()
	defer m.createMu.Unlock()
	if _, ok := m.Get(id); ok {
		return nil, fmt.Errorf("create terminal %s: it already exists", id)
	}
	sock := SocketPath(m.dir, id)
	s, err := probe(sock)
	if err != nil {
		return nil, fmt.Errorf("create terminal %s: %w", id, err)
	}
	if s != nil {
		m.add(s, readInfo(sock, s.id))
		return s, nil
	}

	info := Info{
		ID:             id,
		Kind:           cmp.Or(opts.Kind, KindShell),
		Label:          cmp.Or(opts.Label, defaultLabel),
		PermissionMode: opts.PermissionMode,
		FlowID:         opts.FlowID,
		Model:          opts.Model,
		Effort:         opts.Effort,
		SessionName:    opts.SessionName,
		NoBypass:       opts.NoBypass,
		CreatedAt:      time.Now().UTC(),
	}
	if err := writeSidecar(sock, info); err != nil {
		return nil, fmt.Errorf("create terminal %s: %w", id, err)
	}
	if s, err = m.start(sock, id, opts); err != nil {
		removeSidecar(sock)
		return nil, fmt.Errorf("create terminal %s: %w", id, err)
	}
	m.add(s, info)
	return s, nil
}

// start runs a new holder for id on sock and says hello to it. The holder gets
// a session of its own and no stdin or stdout, so it outlives the server; its
// stderr goes to a private file, which explains a holder that does not come up.
// It runs opts.Command in place of the shell, with the environment holderEnv
// makes.
func (m *Manager) start(sock, id string, opts CreateOptions) (*Session, error) {
	errPath := holderFile(sock, ".err")
	errFile, err := os.OpenFile(errPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create the holder's stderr file: %w", err)
	}
	// The holder keeps its own descriptor; the name is only needed until then.
	defer func() {
		if err := os.Remove(errPath); err != nil {
			log.Printf("terminal %s: remove %s: %v", id, errPath, err)
		}
	}()
	cmd := m.hostCmd(sock, id, opts.Command)
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	// opts.Env comes last: exec keeps the last value of a repeated name.
	cmd.Env = append(holderEnv(base, id, opts.Unset), opts.Env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, errFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = errFile.Close() // the holder has its own copy; this one was never written
	if err != nil {
		return nil, fmt.Errorf("start holder: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		// The holder's end shows on its socket; Wait only reaps it.
		_ = cmd.Wait()
		close(exited)
	}()

	conn, err := dialHolder(sock, exited)
	if err == nil {
		var s *Session
		if s, err = openSession(conn, sock, startTimeout); err == nil {
			return s, nil
		}
		conn.Close()
	}
	// The holder did not come up: end it, so no shell is left that nobody reaches.
	_ = cmd.Process.Kill()
	if stderr, _ := os.ReadFile(errPath); len(bytes.TrimSpace(stderr)) > 0 {
		return nil, fmt.Errorf("%w; holder stderr: %s", err, bytes.TrimSpace(stderr))
	}
	return nil, err
}

// holderEnv returns base without the variables named in unset and without any
// STRATUS_TERMINAL_ID, and then STRATUS_TERMINAL_ID=id.
func holderEnv(base []string, id string, unset []string) []string {
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if name != terminalIDVar && !slices.Contains(unset, name) {
			env = append(env, kv)
		}
	}
	return append(env, terminalIDVar+"="+id)
}

// dialHolder dials the socket of a holder that is starting, every dialInterval
// for up to startTimeout, until it answers or the holder exits.
func dialHolder(sock string, exited <-chan struct{}) (net.Conn, error) {
	timeout := time.After(startTimeout)
	for {
		conn, err := net.Dial("unix", sock)
		if err == nil {
			return conn, nil
		}
		select {
		case <-exited:
			return nil, errors.New("the holder exited before its socket answered")
		case <-timeout:
			return nil, fmt.Errorf("no holder socket after %v: %w", startTimeout, err)
		case <-time.After(dialInterval):
		}
	}
}

// Disconnect closes the connection to every holder without a kill frame, so
// the terminals keep running for the next server, and then releases the
// folder's lock for that server. The sessions do not end: their shells live
// on, so Exited stays open and no browser is told that its terminal ended.
func (m *Manager) Disconnect() {
	m.disconnecting.Store(true) // before any connection closes
	m.mu.RLock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.RUnlock()
	for _, s := range sessions {
		s.disconnect()
	}
	_ = m.lock.Close() // closing releases the lock; a second Disconnect finds it closed
}

// Adopt hands the most recently detached live session to attach, which must
// attach to it before returning so no other Adopt can claim it. A terminal that
// was never attached counts with the time its shell started. It reports
// whether a session was found.
func (m *Manager) Adopt(attach func(*Session)) bool {
	m.claimMu.Lock()
	defer m.claimMu.Unlock()

	m.mu.RLock()
	var best *Session
	var bestAt time.Time
	for _, s := range m.sessions {
		if at, ok := s.detachedSince(); ok && (best == nil || at.After(bestAt)) {
			best, bestAt = s, at
		}
	}
	m.mu.RUnlock()
	if best == nil {
		return false
	}
	attach(best)
	return true
}

// Get returns a session by ID.
func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	return s, ok
}

// List returns the live terminals, the oldest first; terminals created at the
// same time come in the order of their ids.
func (m *Manager) List() []Info {
	m.mu.RLock()
	list := make([]Info, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s.info)
	}
	m.mu.RUnlock()
	slices.SortFunc(list, func(a, b Info) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return list
}

// LiveForFlow returns the coordinator terminal of flowID that has not exited.
func (m *Manager) LiveForFlow(flowID string) (Info, bool) {
	if flowID == "" {
		return Info{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.sessions {
		if s.info.Kind == KindCoordinator && s.info.FlowID == flowID {
			return s.info, true
		}
	}
	return Info{}, false
}

// Close ends terminal id as Session.Close does. It returns ErrNotFound when no
// terminal has the id.
func (m *Manager) Close(id string) error {
	s, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("close terminal %s: %w", id, ErrNotFound)
	}
	return s.Close()
}

// Write sends input to terminal id as Session.Write does. It returns ErrNotFound when no
// terminal has the id.
func (m *Manager) Write(id string, data []byte) error {
	s, ok := m.Get(id)
	if !ok {
		return fmt.Errorf("write to terminal %s: %w", id, ErrNotFound)
	}
	return s.Write(data)
}

// OnExit makes fn run with the id of each terminal that ends: its holder
// exited, by itself or after Close, or the connection to it was lost. fn runs
// once per terminal, on the goroutine that read the terminal, after the
// terminal has left List and before its Exited channel closes, so fn should
// not block. Disconnect leaves the terminals running, so it runs fn for none.
func (m *Manager) OnExit(fn func(id string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onExit = fn
}
