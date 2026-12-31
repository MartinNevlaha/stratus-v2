//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/api"
)

// TestOpenCodeE2E_MessageWakesIdleSession runs the built binary, the OpenCode of this machine
// and a fake model: a message of another session reaches an idle OpenCode session, also after
// `opencode serve` was restarted, and not after the session ended. HOME and every XDG folder
// are temporary and the fake provider is the only one configured, so the user's configuration
// is not read and no real model is called.
func TestOpenCodeE2E_MessageWakesIdleSession(t *testing.T) {
	model := &fakeModel{}
	f := newOpenCodeE2E(t, model)
	const session = "ses_stratuse2e0000000000000000000001"
	key := "opencode:" + session
	const sender = "claude-code:e2e-sender"
	f.api(t, "POST", "/api/peers", map[string]any{"session_key": sender, "runtime": "claude-code",
		"project": "shop", "project_root": f.project}, nil)

	f.run(t, session, "hello")
	first, ok := model.find("hello", "Stratus comms: you are")
	if !ok {
		t.Fatal("no request of the first prompt has the comms intro in its system text")
	}
	for _, want := range []string{"(opencode)", session} {
		if !strings.Contains(first.system, want) {
			t.Errorf("the intro lacks %q:\n%s", want, first.system)
		}
	}
	// OpenCode connected the MCP server and offers its tools to the model, in the catalog of
	// its `execute` tool.
	f.awaitMCP(t)
	for _, want := range []string{"message_send", "message_wait", "peers_list"} {
		if !strings.Contains(first.system, "tools.stratus."+want+"(") {
			t.Errorf("the model was not offered the tool %s of the MCP server stratus", want)
		}
	}
	peer := f.peer(t, key)
	if !peer.Active || peer.Runtime != "opencode" {
		t.Fatalf("peer after the first prompt = %+v, want an active OpenCode one", peer)
	}

	// send sends a message of the other session; no prompt follows it.
	send := func(body string) {
		t.Helper()
		f.api(t, "POST", "/api/messages", map[string]any{"from": sender, "to": peer.Handle, "body": body}, nil)
	}
	send("e2e-wake-first")
	model.await(t, 10*time.Second, "  | e2e-wake-first", "")

	// The restarted server loads the plugin with the first request for the project, here the
	// health of its MCP servers, and no prompt.
	f.restartOpenCode(t)
	f.awaitMCP(t)
	send("e2e-wake-restarted")
	woken := model.await(t, 10*time.Second, "  | e2e-wake-restarted", "")
	if !strings.Contains(woken.system, "Stratus comms: you are") {
		t.Errorf("the woken session has no intro after the restart; system text:\n%s", woken.system)
	}

	f.api(t, "POST", "/api/peers/"+key+"/end", nil, nil)
	send("e2e-after-end")
	time.Sleep(3 * time.Second) // the absence of a delivery can only be waited out
	if _, ok := model.find("e2e-after-end", ""); ok {
		t.Error("a message reached the model after the session ended")
	}
}

// TestOpenCodeE2E_WorktreeAndUnloadedProject uses the background service of OpenCode, as its
// terminal does: a session in a git worktree elsewhere gets messages, so does one that moves
// there, and one whose project OpenCode has unloaded, as it does after an hour without activity.
func TestOpenCodeE2E_WorktreeAndUnloadedProject(t *testing.T) {
	model := &fakeModel{}
	f := newOpenCodeE2E(t, model)
	f.password = "" // of `opencode serve`; the service has its own
	f.command(t, f.opencode, "service", "set", "port", freeE2EPort(t))
	f.command(t, f.opencode, "service", "start")
	t.Cleanup(func() { _ = f.process(f.opencode, "service", "stop").Run() })

	worktree := filepath.Join(f.dir, "elsewhere")
	f.command(t, "git", "-c", "user.name=u", "-c", "user.email=u@example.com", "commit", "-q", "--allow-empty", "-m", "x")
	f.command(t, "git", "worktree", "add", "-q", worktree) // has neither the plugin nor .stratus.json

	const sender = "claude-code:e2e-sender"
	f.api(t, "POST", "/api/peers", map[string]any{"session_key": sender, "runtime": "claude-code",
		"project": "shop", "project_root": f.project}, nil)
	const inMain, inWorktree = "ses_stratuse2e0000000000000000000011", "ses_stratuse2e0000000000000000000012"
	// prompt is what the user writes; it also starts the limit of automatic deliveries again.
	prompt := func(session, dir, text string) {
		t.Helper()
		cmd := f.process(f.opencode, "run", "--session", session, "--format", "json", text)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("opencode run: %v\n%s", err, out)
		}
	}
	unload := func(dir string) {
		t.Helper()
		f.command(t, f.opencode, "api", "delete", "/api/debug/location?"+url.Values{"location[directory]": {dir}}.Encode())
		time.Sleep(200 * time.Millisecond) // Stratus notices the end of the wait
	}
	// send fails unless the message reaches the model and the sender hears of no problem.
	send := func(session, body string) {
		t.Helper()
		var out struct {
			Note         string   `json:"note"`
			NotListening []string `json:"not_listening"`
		}
		f.api(t, "POST", "/api/messages", map[string]any{"from": sender,
			"to": f.peer(t, "opencode:"+session).Handle, "body": body}, &out)
		if out.Note != "" || len(out.NotListening) != 0 {
			t.Errorf("%s: the sender was told %q, not listening %v", body, out.Note, out.NotListening)
		}
		model.await(t, 10*time.Second, "  | "+body, "Stratus comms: you are")
	}

	prompt(inWorktree, worktree, "hello from the worktree")
	first, ok := model.find("hello from the worktree", "Stratus comms: you are")
	if !ok || !strings.Contains(first.system, "tools.stratus.message_send(") {
		t.Fatal("the session in the worktree has no comms intro or no message tools")
	}
	send(inWorktree, "e2e-worktree")
	unload(worktree)
	send(inWorktree, "e2e-worktree-unloaded")

	prompt(inMain, f.project, "hello from the main folder")
	unload(f.project)
	send(inMain, "e2e-main-unloaded")

	// The worktree is loaded already, so nothing but the move tells its plugin of the session.
	f.command(t, f.opencode, "api", "post", "/api/session/"+inMain+"/move", "--data", `{"directory":"`+worktree+`"}`)
	send(inMain, "e2e-moved")
	unload(f.project)
	send(inMain, "e2e-moved-old-folder-unloaded")

	// Without a service there is nothing to load, and Stratus does not start one.
	f.command(t, f.opencode, "service", "stop")
	var out struct {
		NotListening []string `json:"not_listening"`
	}
	handle := f.peer(t, "opencode:"+inMain).Handle
	time.Sleep(3 * time.Second) // a session counts as listening for a moment after its last wait
	f.api(t, "POST", "/api/messages", map[string]any{"from": sender, "to": handle, "body": "e2e-stopped"}, &out)
	if len(out.NotListening) != 1 || out.NotListening[0] != handle {
		t.Errorf("not_listening with a stopped service = %v, want %s", out.NotListening, handle)
	}
	if got := strings.TrimSpace(string(f.command(t, f.opencode, "service", "status"))); got != "stopped" {
		t.Errorf("the service is %q after the message, want it stopped", got)
	}
}

// openCodeE2E is a project with a running Stratus server and `opencode serve`.
type openCodeE2E struct {
	ctx             context.Context // bounds the run after the build, so that cleanup always happens
	dir, project    string
	port, ocPort    string // of Stratus and of OpenCode
	opencode, ocLog string
	password        string
	env             []string
	server          *exec.Cmd // opencode serve
	cmds            []*exec.Cmd
	logs            []string
	starts          int
}

func newOpenCodeE2E(t *testing.T, model http.Handler) *openCodeE2E {
	t.Helper()
	if os.Getenv("STRATUS_OPENCODE_E2E") != "1" {
		t.Skip("STRATUS_OPENCODE_E2E is not 1")
	}
	opencode, err := api.FindOpenCode()
	if err != nil {
		t.Skip(err)
	}
	// A short folder keeps the terminal socket paths of Stratus under their limit.
	dir, err := os.MkdirTemp("", "stratus-oc")
	if err != nil {
		t.Fatal(err)
	}
	f := &openCodeE2E{dir: dir, project: filepath.Join(dir, "shop"), opencode: opencode,
		port: freeE2EPort(t), ocPort: freeE2EPort(t)}
	t.Cleanup(func() { f.stop(t) })

	// docker fails: serve and init must stay away from the machine's STT container.
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{bin, f.project, filepath.Join(dir, "home"), filepath.Join(dir, "config", "opencode")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(opencode, filepath.Join(bin, "opencode")); err != nil {
		t.Fatal(err)
	}
	// The build has its own limit: with a cold cache it takes long. Both limits together stay
	// under the -timeout of 90 s, so that the cleanup always runs.
	buildCtx, cancelBuild := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancelBuild()
	build := exec.CommandContext(buildCtx, "go", "build", "-o", filepath.Join(bin, "stratus"), ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	f.ctx = ctx
	// Built from scratch, so that no key or setting of the user leaks in.
	f.env = []string{
		"PATH=" + bin + ":/usr/bin:/bin",
		"HOME=" + filepath.Join(dir, "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "data"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "state"),
		"XDG_CACHE_HOME=" + filepath.Join(dir, "cache"),
		"OPENCODE_DISABLE_AUTOUPDATE=1",
		"OPENCODE_DISABLE_MODELS_FETCH=1",
	}

	llm := httptest.NewServer(model)
	t.Cleanup(llm.Close)
	config := `{"$schema":"https://opencode.ai/config.json","autoupdate":false,"model":"fake/fake",` +
		`"enabled_providers":["fake"],` +
		`"providers":{"fake":{"name":"Fake","package":"@opencode/ai/providers/openai-compatible",` +
		`"settings":{"baseURL":"` + llm.URL + `/v1","apiKey":"x"},"models":{"fake":{"name":"fake"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, "config", "opencode", "opencode.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	f.command(t, "git", "init", "-q")
	// init installs the plugin; the port it writes is replaced by a free one.
	f.command(t, filepath.Join(bin, "stratus"), "init")
	if _, err := os.Stat(filepath.Join(f.project, opencodePluginFile)); err != nil {
		t.Fatalf("stratus init installed no plugin: %v", err)
	}
	cfgPath := filepath.Join(f.project, ".stratus.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte(`"port": 41777`), []byte(`"port": `+f.port), 1)
	if !bytes.Contains(raw, []byte(f.port)) {
		t.Fatalf("no port to replace in .stratus.json:\n%s", raw)
	}
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	f.start(t, "stratus.log", filepath.Join(bin, "stratus"), "serve")
	waitForHealth(t, f.port)
	f.startOpenCode(t)
	return f
}

// freeE2EPort is a free port outside those of the machine's Stratus servers.
func freeE2EPort(t *testing.T) string {
	t.Helper()
	for {
		port := freeTCPPort(t)
		if n, _ := strconv.Atoi(port); n < 41777 || n > 41790 {
			return port
		}
	}
}

// process prepares a command in the project, in its own process group.
func (f *openCodeE2E) process(name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(f.ctx, name, args...)
	cmd.Dir, cmd.Env = f.project, f.env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// command runs a command to its end.
func (f *openCodeE2E) command(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	cmd := f.process(name, args...)
	out, err := cmd.CombinedOutput()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // whatever it left in its group
	}
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", filepath.Base(name), args, err, out)
	}
	return out
}

// start starts a server whose output goes to the named log.
func (f *openCodeE2E) start(t *testing.T, log string, name string, args ...string) *exec.Cmd {
	t.Helper()
	path := filepath.Join(f.dir, log)
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close() // the child keeps its own handle
	cmd := f.process(name, args...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f.cmds, f.logs = append(f.cmds, cmd), append(f.logs, path)
	return cmd
}

var openCodePassword = regexp.MustCompile(`server password (\S+)`)

func (f *openCodeE2E) startOpenCode(t *testing.T) {
	t.Helper()
	f.starts++
	log := fmt.Sprintf("opencode-%d.log", f.starts)
	f.server = f.start(t, log, f.opencode, "serve", "--port", f.ocPort)
	deadline := time.Now().Add(20 * time.Second)
	for {
		out, _ := os.ReadFile(filepath.Join(f.dir, log))
		if m := openCodePassword.FindSubmatch(out); m != nil {
			f.password = string(m[1])
		}
		conn, err := net.DialTimeout("tcp", "127.0.0.1:"+f.ocPort, time.Second)
		if err == nil {
			conn.Close()
			if f.password != "" {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("opencode serve is not up: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (f *openCodeE2E) restartOpenCode(t *testing.T) {
	t.Helper()
	killGroup(f.server)
	f.password = ""
	f.startOpenCode(t)
}

// run sends one prompt to a session and waits for the end of its turn.
func (f *openCodeE2E) run(t *testing.T, session, prompt string) []byte {
	t.Helper()
	cmd := f.process(f.opencode, "run", "--server", "http://127.0.0.1:"+f.ocPort,
		"--session", session, "--format", "json", prompt)
	cmd.Env = append(slices.Clone(f.env), "OPENCODE_PASSWORD="+f.password)
	out, err := cmd.CombinedOutput()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err != nil {
		t.Fatalf("opencode run: %v\n%s", err, out)
	}
	return out
}

// opencodeAPI reads a path of `opencode serve` for the project.
func (f *openCodeE2E) opencodeAPI(t *testing.T, path string) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(f.ctx, "GET", "http://127.0.0.1:"+f.ocPort+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("opencode", f.password)
	req.Header.Set("x-opencode-directory", f.project)
	return e2eResponse(t, req)
}

// awaitMCP waits until OpenCode reports the MCP server stratus as connected.
func (f *openCodeE2E) awaitMCP(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		out := f.opencodeAPI(t, "/api/mcp")
		if bytes.Contains(out, []byte(`"name":"stratus","status":{"status":"connected"}`)) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the MCP server stratus is not connected: %s", out)
		}
	}
}

// api calls the Stratus server and decodes its answer into out, unless out is nil.
func (f *openCodeE2E) api(t *testing.T, method, path string, body, out any) {
	t.Helper()
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		in = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(f.ctx, method, "http://127.0.0.1:"+f.port+path, in)
	if err != nil {
		t.Fatal(err)
	}
	raw := e2eResponse(t, req)
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s: %v\n%s", method, path, err, raw)
		}
	}
}

func e2eResponse(t *testing.T, req *http.Request) []byte {
	t.Helper()
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %v\n%s", req.Method, req.URL.Path, res.StatusCode, err, raw)
	}
	return raw
}

type e2ePeer struct {
	SessionKey string `json:"session_key"`
	Runtime    string `json:"runtime"`
	Handle     string `json:"handle"`
	Active     bool   `json:"active"`
}

func (f *openCodeE2E) peer(t *testing.T, key string) e2ePeer {
	t.Helper()
	var out struct {
		Peers []e2ePeer `json:"peers"`
	}
	f.api(t, "GET", "/api/peers", nil, &out)
	for _, p := range out.Peers {
		if p.SessionKey == key {
			return p
		}
	}
	t.Fatalf("no peer %s; peers: %+v", key, out.Peers)
	return e2ePeer{}
}

// processes are the processes with the temporary HOME: all of them are of this run.
func (f *openCodeE2E) processes() map[int]string {
	found := map[int]string{}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		env, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil || !bytes.Contains(env, []byte("HOME="+filepath.Join(f.dir, "home")+"\x00")) {
			continue
		}
		line, _ := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		found[pid] = strings.TrimSpace(strings.ReplaceAll(string(line), "\x00", " "))
	}
	return found
}

// stop kills every process of the run, shows the logs of a failed one and removes its folder.
func (f *openCodeE2E) stop(t *testing.T) {
	for _, cmd := range f.cmds {
		killGroup(cmd)
	}
	// A process that left its group is found by its environment.
	deadline := time.Now().Add(3 * time.Second)
	for left := f.processes(); len(left) > 0; left = f.processes() {
		if time.Now().After(deadline) {
			t.Errorf("processes outlived their process groups: %v", left)
			for pid := range left {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if t.Failed() {
		for _, path := range f.logs {
			out, _ := os.ReadFile(path)
			t.Logf("%s:\n%s", filepath.Base(path), out)
		}
	}
	_ = os.RemoveAll(f.dir)
}

func killGroup(cmd *exec.Cmd) {
	if cmd.ProcessState != nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Wait()
}

// fakeModel is an OpenAI-compatible model that answers every request with OK and records it.
type fakeModel struct {
	mu       sync.Mutex
	requests []modelRequest
}

type modelRequest struct {
	system, rest string // the text of the system messages and of the others
}

func (m *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/models" {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"fake","object":"model"}]}`)
		return
	}
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"` // a string or a list of parts
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var req modelRequest
	for _, msg := range body.Messages {
		text, ok := msg.Content.(string)
		if parts, isList := msg.Content.([]any); !ok && isList {
			for _, part := range parts {
				if p, ok := part.(map[string]any); ok {
					s, _ := p["text"].(string)
					text += s + "\n"
				}
			}
		}
		if msg.Role == "system" {
			req.system += text + "\n"
		} else {
			req.rest += text + "\n"
		}
	}
	m.mu.Lock()
	m.requests = append(m.requests, req)
	m.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	for _, choice := range []string{
		`{"index":0,"delta":{"role":"assistant","content":"OK"}}`,
		`{"index":0,"delta":{},"finish_reason":"stop"}`,
	} {
		fmt.Fprintf(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"model\":\"fake\",\"choices\":[%s]}\n\n", choice)
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

// find returns the first request with rest among its messages and system in its system text.
func (m *fakeModel) find(rest, system string) (modelRequest, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.requests {
		if strings.Contains(r.rest, rest) && strings.Contains(r.system, system) {
			return r, true
		}
	}
	return modelRequest{}, false
}

// await is find, polled until limit.
func (m *fakeModel) await(t *testing.T, limit time.Duration, rest, system string) modelRequest {
	t.Helper()
	for deadline := time.Now().Add(limit); ; time.Sleep(50 * time.Millisecond) {
		if r, ok := m.find(rest, system); ok {
			return r
		}
		if time.Now().After(deadline) {
			m.mu.Lock()
			defer m.mu.Unlock()
			var last string
			if n := len(m.requests); n > 0 {
				last = m.requests[n-1].rest
			}
			t.Fatalf("the model did not get %q within %v; %d requests, the messages of the last one:\n%s",
				rest, limit, len(m.requests), last)
		}
	}
}
