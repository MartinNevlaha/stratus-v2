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

// Protocol v1 between the server and a `stratus pty-host` holder, over the
// holder's Unix socket. A running holder never takes a new version, so every
// later server must keep speaking v1 (spec §6.3, §8).
//
// A frame is one type byte, a 4-byte big-endian payload length and the
// payload, at most maxFramePayload bytes. A longer length is a protocol error
// and closes the connection. Unknown frame types are ignored by both sides.

// ProtocolVersion is the holder protocol version this package speaks.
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
