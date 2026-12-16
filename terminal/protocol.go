package terminal

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"
)

// ProtocolVersion is the version of the protocol between the server and a
// terminal's holder process (`stratus pty-host`) on the holder's Unix socket.
// A running holder never changes, so every later server must speak v1 while
// holders started by older binaries can be alive (spec §6.3, §8). This
// comment is the v1 contract.
//
// # Frames
//
// A frame is one type byte, a 4-byte big-endian payload length and the
// payload, at most 1 MiB (exactly 1 MiB is allowed); a sender splits larger
// data. After the handshake each side ignores frame types it does not know.
// Unknown JSON fields are ignored.
//
//	0x01 hello        server → holder  {"version":1}
//	0x02 hello reply  holder → server  {"version":1,"id":"…","pid":123,"started_at":"…","last_detached_at":"…"}
//	0x03 attach       server → holder  empty
//	0x04 detach       server → holder  empty
//	0x05 input        server → holder  raw bytes for the PTY
//	0x06 resize       server → holder  {"rows":24,"cols":80}
//	0x07 replay       holder → server  the scrollback, at most the last 256 KiB
//	0x08 output       holder → server  raw PTY output
//	0x09 exit         holder → server  {"code":0}
//	0x0A kill         server → holder  empty
//	0x0B error        holder → server  {"message":"…"}
//
// pid is the shell's PID. started_at (when the shell started) and
// last_detached_at are RFC 3339 times in UTC.
//
// # Handshake
//
// The first frame must be hello, within 10 seconds; a connection without a
// complete first frame by then is closed. Any other first frame, known or
// unknown, and a hello that does not decode or has a version below 1, get an
// error frame and the connection closes. Such a connection never affects the
// current client.
//
// A hello with version 1 or higher gets a hello reply with version 1. The
// reply describes the holder as the connection found it: last_detached_at is
// when the last attach ended, omitted if none has yet or if another client is
// attached at that moment. Right after writing the reply, the holder makes the
// connection its client and closes the previous client without notice, which
// counts as that client's detach. So the end of a connection, EOF or a reset,
// does not prove that the shell is gone; only an exit frame does. The
// takeover does not wait for the client to read the reply: a client that then
// finds it cannot speak version 1 has still replaced the previous client. A
// second hello on a connection is ignored.
//
// # The client
//
// Only the current client is heard; frames from a replaced connection are
// ignored. A client's frames are handled in order. Input, resize and kill work
// attached or not.
//
// Every attach, also one sent while attached, gets one replay frame (possibly
// empty) with the scrollback at that moment. Output frames follow, carrying
// exactly the bytes produced after it, until a detach, a takeover or a close.
// Output produced while detached only goes into the scrollback. Output frames
// the holder sent before it read a detach arrive after the client sent it, so
// a client that detaches and attaches again on one connection must drop the
// output frames that arrive before the replay; the replay supersedes them.
//
// Flow control: the holder never drops output for an attached client. A
// client that stops reading stalls the PTY, and with it the shell and every
// program in the terminal, until it reads again or its connection closes. A
// detach stops further output frames but not one already being written, and
// nothing confirms it, so the server must keep reading its connection,
// detached or not, or close it.
//
// Resize sets the PTY size; rows and cols are uint16, passed through, 0
// included. A resize payload that does not decode is ignored.
//
// An input write blocks while the shell does not read and the PTY's input
// buffer is full, and the client's later frames wait behind it, kill
// included. To kill then, send hello and kill on a new connection.
//
// A frame longer than 1 MiB gets an error frame, and the connection closes
// without its payload being read. The holder sends error frames only right
// before it closes a connection. When it closes a connection with client data
// still unread, the client reads the frames sent before and then may get a
// reset instead of EOF (Linux does this).
//
// # End
//
// The holder ends when the shell exits or on kill, never because no client is
// attached. Kill sends SIGKILL to the shell and closes the PTY. As the shell
// dies, the kernel sends SIGHUP to the terminal's foreground process group
// and to stopped jobs. Running background jobs are not ended, neither by kill
// nor by the holder's exit; they only lose the terminal when its master side
// closes.
//
// After the shell has exited, the holder waits up to 2 seconds for its last
// output. Then it takes no new client, removes its log, closes its socket,
// which frees the path, sends exit to the current client, attached or not,
// and closes every connection and the PTY. Other connections get no exit
// frame, even one whose hello reply was written then. An exit frame means that
// the id's socket path is free and its log is gone: a new holder for the id
// can start at once. code is the shell's exit status, or 128 plus the signal
// number when a signal ended the shell (kill gives 137), or -1 if unknown.
// The exit frame's write gives up after 5 seconds if the client is not reading.
//
// # Files
//
// The socket's folder is created with mode 0700 when it is missing; the
// socket has mode 0600. When the socket path exists, the holder fails and
// touches neither it nor the log. The log is the socket path with .log in
// place of .sock, mode 0600, truncated at start. It holds only the holder's
// own diagnostics, never terminal input or output.
const ProtocolVersion = 1

// Frame types.
const (
	frameHello      byte = 0x01 // server → holder: helloMsg
	frameHelloReply byte = 0x02 // holder → server: helloReplyMsg
	frameAttach     byte = 0x03 // server → holder: no payload
	frameDetach     byte = 0x04 // server → holder: no payload
	frameInput      byte = 0x05 // server → holder: raw bytes for the PTY
	frameResize     byte = 0x06 // server → holder: resizeMsg
	frameReplay     byte = 0x07 // holder → server: raw scrollback, the last 256 KiB
	frameOutput     byte = 0x08 // holder → server: raw PTY output
	frameExit       byte = 0x09 // holder → server: exitMsg
	frameKill       byte = 0x0A // server → holder: no payload
	frameError      byte = 0x0B // holder → server: errorMsg
)

// maxFramePayload is the largest payload a frame may carry.
const maxFramePayload = 1 << 20

var errFrameTooLarge = errors.New("frame payload exceeds 1 MiB")

type helloMsg struct {
	Version int `json:"version"`
}

type helloReplyMsg struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	// LastDetachedAt is omitted while a client is attached and when none ever was.
	LastDetachedAt *time.Time `json:"last_detached_at,omitempty"`
}

type resizeMsg struct {
	Rows uint16 `json:"rows"`
	Cols uint16 `json:"cols"`
}

type exitMsg struct {
	Code int `json:"code"`
}

type errorMsg struct {
	Message string `json:"message"`
}

// ValidSessionID reports whether id matches ^[A-Za-z0-9._-]{1,64}$.
func ValidSessionID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		switch c := id[i]; {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// SocketPath is the holder socket of session id in dir. The name is a hash of
// the id, so the path stays short whatever the id.
func SocketPath(dir, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".sock")
}

// writeFrame writes one frame with a single Write call.
func writeFrame(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > maxFramePayload {
		return fmt.Errorf("write frame 0x%02x: %w", typ, errFrameTooLarge)
	}
	buf := make([]byte, 5+len(payload))
	buf[0] = typ
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(payload)))
	copy(buf[5:], payload)
	if _, err := w.Write(buf); err != nil {
		return fmt.Errorf("write frame 0x%02x: %w", typ, err)
	}
	return nil
}

// readFrame reads one frame. At a frame boundary a closed connection yields an
// error that wraps io.EOF.
func readFrame(r io.Reader) (typ byte, payload []byte, err error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, fmt.Errorf("read frame header: %w", err)
	}
	n := binary.BigEndian.Uint32(header[1:])
	if n > maxFramePayload {
		return 0, nil, fmt.Errorf("read frame 0x%02x of %d bytes: %w", header[0], n, errFrameTooLarge)
	}
	payload = make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, fmt.Errorf("read frame 0x%02x payload: %w", header[0], err)
	}
	return header[0], payload, nil
}

// mustMarshal encodes a protocol message; their types always encode.
func mustMarshal(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("terminal: encode %T: %v", v, err))
	}
	return data
}
