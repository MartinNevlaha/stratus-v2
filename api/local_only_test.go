package api

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nhooyr.io/websocket"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// serveLocal runs the real server on a loopback port and returns host:port.
func serveLocal(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	s := &Server{hub: NewHub(), terminal: terminal.NewManager(), staticFiles: fstest.MapFS{}, cfg: &cfg}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String()
}

func TestServe_AnswersOnlyThisMachine(t *testing.T) {
	addr := serveLocal(t)
	_, port, _ := net.SplitHostPort(addr)

	tests := []struct {
		name, host, origin string
		want               int
	}{
		{"hook or MCP by IP", "127.0.0.1:" + port, "", http.StatusOK},
		{"hook or MCP by name", "localhost:" + port, "", http.StatusOK},
		{"IPv6 loopback", "[::1]:" + port, "", http.StatusOK},
		{"dashboard page", "localhost:" + port, "http://localhost:" + port, http.StatusOK},
		{"vite dev server", "localhost:" + port, "http://localhost:5173", http.StatusOK},
		{"hostname rebound to loopback", "evil.example:" + port, "", http.StatusForbidden},
		{"rebound page is its own origin", "evil.example:" + port, "http://evil.example:" + port, http.StatusForbidden},
		{"address of another machine", "192.168.1.10:" + port, "", http.StatusForbidden},
		{"website", "localhost:" + port, "https://evil.example", http.StatusForbidden},
		{"website with a lookalike name", "localhost:" + port, "https://localhost.evil.example", http.StatusForbidden},
		{"sandboxed frame", "localhost:" + port, "null", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/api/health", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = tt.host
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

// Browsers let any website open a WebSocket to localhost, and this one is a shell.
func TestServe_WebSocketsRefuseForeignPages(t *testing.T) {
	addr := serveLocal(t)

	for _, path := range []string{"/api/terminal/ws", "/api/ws"} {
		t.Run(strings.Trim(path, "/"), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			dial := func(origin string) (*websocket.Conn, *http.Response, error) {
				return websocket.Dial(ctx, "ws://"+addr+path, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
			}

			conn, resp, err := dial("https://evil.example")
			if err == nil {
				conn.CloseNow()
				t.Fatal("a foreign page got a connection")
			}
			if resp == nil || resp.StatusCode != http.StatusForbidden {
				t.Errorf("foreign page: response = %v, want 403", resp)
			}

			conn, _, err = dial("http://" + addr)
			if err != nil {
				t.Fatalf("the dashboard itself was refused: %v", err)
			}
			conn.CloseNow()
		})
	}
}

func TestListenAndServe_NotReachableFromNetwork(t *testing.T) {
	lan := lanIP(t)
	addr := freeAddr(t)
	_, portText, _ := net.SplitHostPort(addr)
	port, err := net.LookupPort("tcp", portText)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	s := &Server{hub: NewHub(), terminal: terminal.NewManager(), staticFiles: fstest.MapFS{}, cfg: &cfg}
	go func() { _ = s.ListenAndServe(port) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never came up on %s: %v", addr, err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if conn, err := net.DialTimeout("tcp", net.JoinHostPort(lan, portText), time.Second); err == nil {
		conn.Close()
		t.Errorf("reachable on the network address %s", lan)
	}
}

// lanIP returns an address other machines could use to reach this one.
func lanIP(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	t.Skip("this machine has no network address")
	return ""
}
