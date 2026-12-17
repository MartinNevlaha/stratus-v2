package terminal

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sync"
	"time"
)

const (
	// attachTimeout is how long Attach waits for the holder's replay.
	attachTimeout = 3 * time.Second
	// closeTimeout bounds Close's exchange with the holder.
	closeTimeout = 5 * time.Second
)

// Session is a terminal as the server sees it: a connection to the terminal's
// holder process, speaking protocol v1 (see ProtocolVersion).
type Session struct {
	id   string
	sock string // the holder's socket
	pid  int    // the shell's PID, from the hello reply
	conn net.Conn
	done chan struct{} // closed once the session has ended (see Exited)
	info Info          // what Manager.List reports; set before the manager shares the session

	// wmu sends one frame at a time on conn. Attach and detach hold it while
	// they change the subscription, so their frames go out in that order.
	// Lock order: wmu before mu.
	wmu sync.Mutex

	mu           sync.Mutex // guards the fields below
	sub          func([]byte)
	replaced     func()        // sub's AttachNotify callback, run when another attach replaces sub
	gen          uint64        // counts Attach calls; a detach acts only for the latest
	pending      []chan []byte // Attach calls waiting for their replay, oldest first
	lastDetached time.Time     // when the last subscriber left, or the shell started
	exited       bool          // an exit frame arrived: the shell is gone
}

// openSession says hello on conn, a new connection to the holder at sock, and
// returns the detached session the hello reply describes. The holder makes conn
// its client, which ends the connection of its previous client.
func openSession(conn net.Conn, sock string, timeout time.Duration) (*Session, error) {
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, fmt.Errorf("set hello deadline: %w", err)
	}
	reply, err := hello(conn)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, fmt.Errorf("clear hello deadline: %w", err)
	}
	s := &Session{
		id:           reply.ID,
		sock:         sock,
		pid:          reply.PID,
		conn:         conn,
		done:         make(chan struct{}),
		lastDetached: reply.StartedAt,
	}
	if reply.LastDetachedAt != nil {
		s.lastDetached = *reply.LastDetachedAt
	}
	return s, nil
}

// hello sends hello on conn and returns the holder's reply, which must be for
// protocol version 1.
func hello(conn net.Conn) (helloReplyMsg, error) {
	var reply helloReplyMsg
	if err := writeFrame(conn, frameHello, mustMarshal(helloMsg{Version: ProtocolVersion})); err != nil {
		return reply, fmt.Errorf("send hello: %w", err)
	}
	typ, payload, err := readFrame(conn)
	if err != nil {
		return reply, fmt.Errorf("read hello reply: %w", err)
	}
	switch typ {
	case frameHelloReply:
	case frameError:
		return reply, fmt.Errorf("holder refused hello: %s", payload)
	default:
		return reply, fmt.Errorf("holder answered hello with frame 0x%02x", typ)
	}
	if err := json.Unmarshal(payload, &reply); err != nil {
		return reply, fmt.Errorf("decode hello reply: %w", err)
	}
	if reply.Version != ProtocolVersion {
		return reply, fmt.Errorf("holder speaks protocol version %d, not %d", reply.Version, ProtocolVersion)
	}
	return reply, nil
}

// read handles the holder's frames until the connection ends, then calls
// forget and closes done, unless the connection ended while the manager
// disconnects (disconnecting reports true): that shell keeps running for the
// next server, so the session does not end. It reads whether a subscriber is
// attached or not: a holder whose client stops reading stalls the shell.
func (s *Session) read(disconnecting func() bool, forget func()) {
	ended := true
	defer func() {
		_ = s.conn.Close() // closing twice is harmless
		if ended {
			forget()
			close(s.done)
		}
	}()
	for {
		typ, payload, err := readFrame(s.conn)
		if err != nil {
			// The end of the connection does not prove that the shell is gone:
			// another client may have taken the holder over.
			ended = !disconnecting()
			return
		}
		switch typ {
		case frameOutput:
			s.mu.Lock()
			// Output that arrives before the replay of a pending attach is in
			// that replay.
			if s.sub != nil && len(s.pending) == 0 {
				s.sub(payload)
			}
			s.mu.Unlock()
		case frameReplay:
			s.mu.Lock()
			if len(s.pending) > 0 {
				s.pending[0] <- payload
				s.pending = s.pending[1:]
			}
			s.mu.Unlock()
		case frameExit:
			s.mu.Lock()
			s.exited = true
			s.mu.Unlock()
			return
		case frameError:
			log.Printf("terminal %s: holder error: %s", s.id, payload)
		}
		// Other frame types are ignored.
	}
}

// disconnect closes the connection to the holder without a kill frame.
func (s *Session) disconnect() {
	_ = s.conn.Close() // the reader sees the end; closing twice is harmless
}

// detachedSince returns when the session's last subscriber left, or when its
// shell started if it never had one. It reports false while a subscriber is
// attached.
func (s *Session) detachedSince() (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastDetached, s.sub == nil
}

// Write sends input to the terminal, in frames of at most 1 MiB.
func (s *Session) Write(data []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	for len(data) > 0 {
		n := min(len(data), maxFramePayload)
		if err := writeFrame(s.conn, frameInput, data[:n]); err != nil {
			return fmt.Errorf("terminal %s: send input: %w", s.id, err)
		}
		data = data[n:]
	}
	return nil
}

// Attach makes sub the subscriber of the terminal's output and returns the
// scrollback, which the holder sends in reply. Output produced after the
// scrollback goes to sub, with no gap or duplicate, until detach is called or
// another Attach replaces sub. Attach waits up to attachTimeout for the
// scrollback; without it, it returns none.
func (s *Session) Attach(sub func([]byte)) (replay []byte, detach func()) {
	return s.AttachNotify(sub, nil)
}

// AttachNotify is Attach, and it tells sub when another attach takes the
// terminal from it: when a later Attach or AttachNotify replaces sub while sub
// is attached, replaced runs once, in a goroutine of its own. A detach or the
// end of the terminal does not run it.
func (s *Session) AttachNotify(sub func([]byte), replaced func()) (replay []byte, detach func()) {
	ch := make(chan []byte, 1)
	s.wmu.Lock()
	s.mu.Lock()
	s.gen++
	gen := s.gen
	var tell func() // the callback of the subscriber that sub replaces
	if s.sub != nil {
		tell = s.replaced
	}
	s.sub, s.replaced = sub, replaced
	s.pending = append(s.pending, ch)
	s.mu.Unlock()
	err := writeFrame(s.conn, frameAttach, nil)
	s.wmu.Unlock()
	if tell != nil {
		go tell()
	}

	detach = func() {
		s.wmu.Lock()
		defer s.wmu.Unlock()
		s.mu.Lock()
		if s.gen != gen || s.sub == nil {
			s.mu.Unlock()
			return
		}
		s.sub, s.replaced = nil, nil
		s.lastDetached = time.Now()
		s.mu.Unlock()
		// A failed write means that the connection is gone, which detaches too.
		_ = writeFrame(s.conn, frameDetach, nil)
	}
	if err != nil {
		return nil, detach
	}
	select {
	case replay = <-ch:
	case <-s.done:
	case <-time.After(attachTimeout):
		log.Printf("terminal %s: no scrollback from the holder after %v", s.id, attachTimeout)
	}
	return replay, detach
}

// Exited returns a channel closed once the session has ended, after its last
// output: the shell exited, or the connection to the holder was lost. When
// Disconnect closes the connection, the shell keeps running for the next
// server, and the channel stays open.
func (s *Session) Exited() <-chan struct{} {
	return s.done
}

// Resize resizes the terminal.
func (s *Session) Resize(rows, cols uint16) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if err := writeFrame(s.conn, frameResize, mustMarshal(resizeMsg{Rows: rows, Cols: cols})); err != nil {
		return fmt.Errorf("terminal %s: resize: %w", s.id, err)
	}
	return nil
}

// Done returns a channel closed when the session ends; it is the same as Exited.
func (s *Session) Done() <-chan struct{} {
	return s.done
}

// PID returns the PID of the terminal's shell.
func (s *Session) PID() int {
	return s.pid
}

// Close ends the terminal: it kills the shell and waits until the holder
// confirms. The kill goes over a new connection, as protocol v1 says, because
// on the session's own connection it would wait behind an input write that
// blocks. The new connection takes the holder over, which ends the session's.
func (s *Session) Close() error {
	s.mu.Lock()
	exited := s.exited
	s.mu.Unlock()
	if exited {
		return nil // the holder is gone, and its id may belong to a new one
	}
	conn, err := net.DialTimeout("unix", s.sock, closeTimeout)
	if err != nil {
		return fmt.Errorf("close terminal %s: %w", s.id, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(closeTimeout)); err != nil {
		return fmt.Errorf("close terminal %s: set deadline: %w", s.id, err)
	}
	reply, err := hello(conn)
	if err != nil {
		return fmt.Errorf("close terminal %s: %w", s.id, err)
	}
	if reply.PID != s.pid {
		return fmt.Errorf("close terminal %s: its socket belongs to another shell now (pid %d, not %d)", s.id, reply.PID, s.pid)
	}
	if err := writeFrame(conn, frameKill, nil); err != nil {
		return fmt.Errorf("close terminal %s: send kill: %w", s.id, err)
	}
	for {
		typ, _, err := readFrame(conn)
		if err != nil {
			return fmt.Errorf("close terminal %s: wait for the holder's exit: %w", s.id, err)
		}
		if typ == frameExit {
			return nil
		}
	}
}
