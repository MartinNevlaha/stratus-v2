package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"nhooyr.io/websocket"
	"nhooyr.io/websocket/wsjson"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/terminal"
)

// TestTerminal_SurvivesServerRestart runs the real binary: a terminal's shell
// keeps running while `stratus serve` restarts, and the new server attaches to
// it again with its scrollback. Set STRATUS_E2E_BINARY to a built binary.
func TestTerminal_SurvivesServerRestart(t *testing.T) {
	bin := os.Getenv("STRATUS_E2E_BINARY")
	if bin == "" {
		t.Skip("STRATUS_E2E_BINARY is not set")
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".stratus.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A short data folder keeps the terminal socket paths under their limit.
	data, err := os.MkdirTemp("", "stratus-e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(data) })
	// serve starts the machine's shared STT container through docker; a docker
	// that fails keeps the test away from the real one.
	fakeBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeBin, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	port := freeTCPPort(t)
	env := append(os.Environ(),
		"STRATUS_PORT="+port,
		"STRATUS_DATA_DIR="+data,
		"SHELL=/bin/sh",
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	ptyDir := filepath.Join(config.Config{DataDir: data, ProjectRoot: project}.ProjectDataDir(), "pty")

	logPath := filepath.Join(t.TempDir(), "serve.log")
	logFile, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var servers []*exec.Cmd
	t.Cleanup(func() {
		for _, cmd := range servers {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		// End the terminal if the test stopped before its shell did.
		if m, err := terminal.NewManager(ptyDir); err == nil {
			if s, ok := m.Get("t-e2e"); ok {
				_ = s.Close()
			}
			m.Disconnect()
		}
		logFile.Close()
		if t.Failed() {
			out, _ := os.ReadFile(logPath)
			t.Logf("server log:\n%s", out)
		}
	})
	command := func() *exec.Cmd {
		cmd := exec.Command(bin, "serve")
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = project, env, logFile, logFile
		return cmd
	}
	serve := func() *exec.Cmd {
		t.Helper()
		cmd := command()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, cmd)
		waitForHealth(t, port)
		return cmd
	}
	stop := func(cmd *exec.Cmd) {
		t.Helper()
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := waitExit(cmd, 10*time.Second); err != nil {
			t.Fatalf("server after SIGTERM: %v", err)
		}
	}

	first := serve()
	c1 := dialTerminalWS(t, port)
	sendTerminal(t, c1, "create", map[string]string{"id": "t-e2e"})
	if status := createStatus(t, c1); status != "ok" {
		t.Fatalf("create status = %q, want ok", status)
	}
	sendTerminal(t, c1, "input", map[string]string{"id": "t-e2e", "data": "i=0; while :; do i=$((i+1)); echo tick-$i; sleep 0.2; done\n"})
	seen := readOutputUntil(t, c1, func(s string) bool { return strings.Contains(s, "tick-3\r\n") })

	// A second server in the same project fails on the port before it says
	// hello to the holder, so the first one keeps the terminal.
	second := command()
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	servers = append(servers, second)
	if err := waitExit(second, 20*time.Second); second.ProcessState == nil || second.ProcessState.ExitCode() != 1 {
		t.Fatalf("a second server in the same project: %v, want exit status 1", err)
	}
	last := maxTick(seen)
	readOutputUntil(t, c1, func(s string) bool { return maxTick(s) > last+1 })

	stop(first)
	// The terminal outlives the server, so the browser must not hear that it
	// ended: its WebSocket just closes.
	for {
		var msg terminalMsg
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := wsjson.Read(ctx, c1, &msg)
		cancel()
		if err != nil {
			break
		}
		if msg.Type == "exit" {
			t.Fatal("the stopped server told the browser that the terminal ended")
		}
	}
	c1.CloseNow()
	serve()

	c2 := dialTerminalWS(t, port)
	sendTerminal(t, c2, "create", map[string]string{"id": "t-e2e"})
	if status := createStatus(t, c2); status != "attached" {
		t.Fatalf("create status after the restart = %q, want attached", status)
	}
	replay := nextOutput(t, c2) // the scrollback comes first
	if !strings.Contains(replay, "tick-3\r\n") {
		t.Fatalf("replay after the restart does not contain tick-3: %q", replay)
	}
	last = maxTick(replay)
	readOutputUntil(t, c2, func(s string) bool { return maxTick(s) > last })

	sendTerminal(t, c2, "input", map[string]string{"id": "t-e2e", "data": "\x03"})
	time.Sleep(300 * time.Millisecond) // Ctrl-C flushes the terminal's pending input
	sendTerminal(t, c2, "input", map[string]string{"id": "t-e2e", "data": "exit\n"})
	readUntilExit(t, c2)
	stop(servers[len(servers)-1])
	// The folder's lock file stays; the holder's files must be gone.
	for _, pattern := range []string{"*.sock", "*.log"} {
		if left, _ := filepath.Glob(filepath.Join(ptyDir, pattern)); len(left) != 0 {
			t.Errorf("holder files left after the shell exited: %v", left)
		}
	}
}

// TestServe_SecondServerFailsAndKeepsPort runs the real binary the way projects
// usually run it, with the port in .stratus.json and no STRATUS_PORT: a second
// server in the project falls back to the next port, fails on the terminal
// folder's lock, and leaves the first server's port in .stratus.json.
func TestServe_SecondServerFailsAndKeepsPort(t *testing.T) {
	bin := os.Getenv("STRATUS_E2E_BINARY")
	if bin == "" {
		t.Skip("STRATUS_E2E_BINARY is not set")
	}
	port := freeTCPPort(t)
	project := t.TempDir()
	cfgPath := filepath.Join(project, ".stratus.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port": `+port+"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A short data folder keeps the terminal socket paths under their limit.
	data, err := os.MkdirTemp("", "stratus-e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(data) })
	// A docker that fails keeps serve away from the machine's STT container.
	fakeBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeBin, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "STRATUS_PORT=") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"STRATUS_DATA_DIR="+data,
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)

	logs := t.TempDir()
	var servers []*exec.Cmd
	t.Cleanup(func() {
		for _, cmd := range servers {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
	})
	start := func(name string) *exec.Cmd {
		t.Helper()
		out, err := os.Create(filepath.Join(logs, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { out.Close() })
		cmd := exec.Command(bin, "serve")
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = project, env, out, out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, cmd)
		return cmd
	}

	first := start("first.log")
	waitForHealth(t, port)
	second := start("second.log")
	if err := waitExit(second, 20*time.Second); second.ProcessState == nil || second.ProcessState.ExitCode() != 1 {
		t.Fatalf("second server: %v, want exit status 1", err)
	}
	out, _ := os.ReadFile(filepath.Join(logs, "second.log"))
	if !strings.Contains(string(out), "another Stratus server is already running for this project") {
		t.Errorf("the second server's output lacks the in-use error:\n%s", out)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("decode .stratus.json: %v", err)
	}
	if strconv.Itoa(cfg.Port) != port {
		t.Errorf(".stratus.json holds port %d after the second server, want %s; its output:\n%s", cfg.Port, port, out)
	}
	waitForHealth(t, port) // the first server still answers on its port

	if err := first.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := waitExit(first, 10*time.Second); err != nil {
		t.Fatalf("first server after SIGTERM: %v", err)
	}
}

func freeTCPPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

func waitForHealth(t *testing.T, port string) {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := client.Get("http://127.0.0.1:" + port + "/api/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server not up on port %s: %v", port, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitExit waits for cmd to exit, and kills it after timeout.
func waitExit(cmd *exec.Cmd, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		return fmt.Errorf("still running after %v", timeout)
	}
}

type terminalMsg struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func dialTerminalWS(t *testing.T, port string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+port+"/api/terminal/ws", nil)
	if err != nil {
		t.Fatalf("open the terminal WebSocket: %v", err)
	}
	c.SetReadLimit(1 << 20)
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func sendTerminal(t *testing.T, c *websocket.Conn, typ string, data any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, c, map[string]any{"type": typ, "data": data}); err != nil {
		t.Fatalf("send %s: %v", typ, err)
	}
}

func readTerminal(t *testing.T, c *websocket.Conn) terminalMsg {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var msg terminalMsg
	if err := wsjson.Read(ctx, c, &msg); err != nil {
		t.Fatalf("read from the terminal WebSocket: %v", err)
	}
	return msg
}

func createStatus(t *testing.T, c *websocket.Conn) string {
	t.Helper()
	msg := readTerminal(t, c)
	var created struct{ ID, Status string }
	if msg.Type != "create" || json.Unmarshal(msg.Data, &created) != nil {
		t.Fatalf("got %s %s, want the create reply", msg.Type, msg.Data)
	}
	return created.Status
}

func nextOutput(t *testing.T, c *websocket.Conn) string {
	t.Helper()
	msg := readTerminal(t, c)
	var out string
	if msg.Type != "output" || json.Unmarshal(msg.Data, &out) != nil {
		t.Fatalf("got %s %s, want output", msg.Type, msg.Data)
	}
	return out
}

// readOutputUntil reads output until done accepts all of it, and returns it.
func readOutputUntil(t *testing.T, c *websocket.Conn, done func(string) bool) string {
	t.Helper()
	var all strings.Builder
	for !done(all.String()) {
		all.WriteString(nextOutput(t, c))
	}
	return all.String()
}

func readUntilExit(t *testing.T, c *websocket.Conn) {
	t.Helper()
	for {
		if msg := readTerminal(t, c); msg.Type == "exit" {
			return
		}
	}
}

var tickLine = regexp.MustCompile(`tick-(\d+)\r\n`)

// maxTick returns the highest tick number among the complete lines of s.
func maxTick(s string) int {
	high := 0
	for _, m := range tickLine.FindAllStringSubmatch(s, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > high {
			high = n
		}
	}
	return high
}
