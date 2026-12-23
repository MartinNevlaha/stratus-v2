package shell

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/projects"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/servers"
	"github.com/MartinNevlaha/stratus-v2/cmd/stratus-app/internal/watch"
)

const testToken = "secret-token"

type fakeServers struct {
	mu         sync.Mutex
	port       int
	ensureErr  error
	restartErr error
	ensured    []string
	restarted  [][2]string // root, want
	onEnsure   func()
}

func (f *fakeServers) Ensure(ctx context.Context, root string) (int, error) {
	f.mu.Lock()
	f.ensured = append(f.ensured, root)
	hook := f.onEnsure
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return f.port, f.ensureErr
}

func (f *fakeServers) Restart(ctx context.Context, root, want string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restarted = append(f.restarted, [2]string{root, want})
	return f.restartErr
}

type fakeState struct {
	mu        sync.Mutex
	snapshot  []watch.ProjectState
	calls     []string // "starting:<root>:true", "error:<root>:<msg>"
	snapshots int
}

func (f *fakeState) Snapshot() []watch.ProjectState {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshots++
	return f.snapshot
}

func (f *fakeState) SetStarting(root string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("starting:%s:%v", root, on))
}

func (f *fakeState) SetError(root, msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("error:%s:%s", root, msg))
}

func (f *fakeState) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

type env struct {
	srv     *Server
	ts      *httptest.Server
	reg     *projects.Registry
	servers *fakeServers
	state   *fakeState
	root    string // a registered project
	dataDir string
	opts    Options
	dir     string // holds the registry file and the project folder
}

// newEnv builds a Server with one registered project, served over a real
// listener (the handlers need the connection's local address).
func newEnv(t *testing.T, mutate func(*Options)) *env {
	t.Helper()
	dir := t.TempDir()
	root := makeProject(t, dir, "alpha")
	reg, err := projects.Load(filepath.Join(dir, "projects.json"))
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	p, err := reg.Add(root)
	if err != nil {
		t.Fatalf("add project: %v", err)
	}
	e := &env{
		reg:     reg,
		servers: &fakeServers{port: 41999},
		state:   &fakeState{},
		root:    p.Root,
		dataDir: filepath.Join(dir, "data"),
		dir:     dir,
	}
	e.opts = Options{
		Token: testToken,
		Assets: fstest.MapFS{
			"app.html":      {Data: []byte("<html>shell</html>")},
			"assets/app.js": {Data: []byte("console.log(1)")},
			"logo.png":      {Data: []byte("PNG")},
		},
		Projects:  reg,
		Servers:   e.servers,
		State:     e.state,
		DataDir:   e.dataDir,
		Installed: func() string { return "0.27.0" },
	}
	if mutate != nil {
		mutate(&e.opts)
	}
	e.srv = New(e.opts)
	e.ts = httptest.NewServer(e.srv.Handler())
	t.Cleanup(e.ts.Close)
	return e
}

func makeProject(t *testing.T, parent, name string) string {
	t.Helper()
	root := filepath.Join(parent, name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".stratus.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write .stratus.json: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return resolved
}

// call sends an authorized request and returns the response and its body.
func (e *env) call(t *testing.T, method, path, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Stratus-App-Token", testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, string(data)
}

func wantStatus(t *testing.T, resp *http.Response, body string, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status = %d, want %d (body %q)", resp.StatusCode, want, body)
	}
}

func decode(t *testing.T, body string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
}

func TestAPI_RejectsMissingToken(t *testing.T) {
	e := newEnv(t, nil)
	for _, path := range []string{"/api/state", "/api/known", "/api/nope"} {
		resp, err := http.Get(e.ts.URL + path)
		if err != nil {
			t.Fatalf("get %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s without token = %d, want 403", path, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/state", nil)
	req.Header.Set("X-Stratus-App-Token", "wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("wrong token = %d, want 403", resp.StatusCode)
	}
}

func TestAPI_RejectsForeignHost(t *testing.T) {
	e := newEnv(t, nil)
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/state", nil)
	req.Host = "evil.example:1234"
	req.Header.Set("X-Stratus-App-Token", testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign host = %d, want 403", resp.StatusCode)
	}
}

func TestAPI_RejectsWrongPort(t *testing.T) {
	e := newEnv(t, nil)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(e.ts.URL, "http://"))
	other := "1"
	if port == "1" {
		other = "2"
	}
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/state", nil)
	req.Host = "127.0.0.1:" + other
	req.Header.Set("X-Stratus-App-Token", testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("wrong port = %d, want 403", resp.StatusCode)
	}
}

func TestAPI_AcceptsLocalhostHost(t *testing.T) {
	e := newEnv(t, nil)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(e.ts.URL, "http://"))
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/state", nil)
	req.Host = "localhost:" + port
	req.Header.Set("X-Stratus-App-Token", testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("localhost host = %d, want 200", resp.StatusCode)
	}
}

func TestAPI_EmptyConfiguredTokenRejectsEverything(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.Token = "" })
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/state", nil)
	req.Header.Set("X-Stratus-App-Token", "")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("empty token = %d, want 403", resp.StatusCode)
	}
}

func TestAPI_QueryTokenOnlyOnEvents(t *testing.T) {
	e := newEnv(t, nil)
	resp, err := http.Get(e.ts.URL + "/api/state?t=" + testToken)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("?t= on /api/state = %d, want 403", resp.StatusCode)
	}
}

func TestAPI_UnknownPathWithTokenIs404(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "GET", "/api/nope", "")
	wantStatus(t, resp, body, http.StatusNotFound)
}

func TestIndex_ServesShellWithoutToken(t *testing.T) {
	e := newEnv(t, nil)
	resp, err := http.Get(e.ts.URL + "/?t=abc")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if string(data) != "<html>shell</html>" {
		t.Errorf("body = %q", data)
	}
}

func TestIndex_Missing503(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.Assets = fstest.MapFS{} })
	resp, err := http.Get(e.ts.URL + "/")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("Content-Type = %q", resp.Header.Get("Content-Type"))
	}
	if string(data) != "Rozhranie appky nie je zostavené: spusti make install-app." {
		t.Errorf("body = %q", data)
	}
}

func TestStatic_ServesAssetsAndLogoOnly(t *testing.T) {
	e := newEnv(t, nil)
	cases := []struct {
		path string
		want int
	}{
		{"/assets/app.js", 200},
		{"/logo.png", 200},
		{"/assets/", 404},     // no directory listing
		{"/assets", 404},      // a directory
		{"/assets/nope", 404}, // missing
		{"/app.html", 404},    // only GET / serves the page
		{"/other", 404},
	}
	for _, c := range cases {
		resp, err := http.Get(e.ts.URL + c.path)
		if err != nil {
			t.Fatalf("get %s: %v", c.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("GET %s = %d, want %d", c.path, resp.StatusCode, c.want)
		}
	}
}

func TestAddProject_CreatesAndPublishes(t *testing.T) {
	e := newEnv(t, nil)
	other := makeProject(t, t.TempDir(), "beta")
	c := e.srv.addClient()
	defer e.srv.removeClient(c)

	resp, body := e.call(t, "POST", "/api/projects", `{"root":`+jsonStr(other)+`}`)
	wantStatus(t, resp, body, http.StatusCreated)
	var p projects.Project
	decode(t, body, &p)
	if p.Root != other || p.Name != "beta" {
		t.Errorf("project = %+v", p)
	}
	if !e.reg.Has(other) {
		t.Error("project was not registered")
	}
	select {
	case frame := <-c.ch:
		if !strings.HasPrefix(string(frame), "event: state\n") {
			t.Errorf("frame = %q", frame)
		}
	default:
		t.Error("no state published after adding a project")
	}
}

func TestAddProject_NoStratusJSONExplains(t *testing.T) {
	e := newEnv(t, nil)
	bare := t.TempDir()
	resp, body := e.call(t, "POST", "/api/projects", `{"root":`+jsonStr(bare)+`}`)
	wantStatus(t, resp, body, http.StatusBadRequest)
	var out struct{ Error string }
	decode(t, body, &out)
	want := "V priečinku nie je Stratus (chýba .stratus.json). Spusti v ňom stratus init."
	if out.Error != want {
		t.Errorf("error = %q, want %q", out.Error, want)
	}
}

func TestAddProject_EmptyRootAndBadJSON(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "POST", "/api/projects", `{"root":""}`)
	wantStatus(t, resp, body, http.StatusBadRequest)
	if body != `{"error":"root is required"}`+"\n" && body != `{"error":"root is required"}` {
		t.Errorf("body = %q", body)
	}
	resp, body = e.call(t, "POST", "/api/projects", `{nope`)
	wantStatus(t, resp, body, http.StatusBadRequest)
}

func TestAddProject_OtherErrorIs500(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "POST", "/api/projects", `{"root":"/definitely/not/there"}`)
	wantStatus(t, resp, body, http.StatusInternalServerError)
	if !strings.Contains(body, "/definitely/not/there") {
		t.Errorf("body = %q", body)
	}
}

func TestAddProject_OversizedBodyRejected(t *testing.T) {
	e := newEnv(t, nil)
	big := `{"root":"` + strings.Repeat("a", 70<<10) + `"}`
	resp, body := e.call(t, "POST", "/api/projects", big)
	wantStatus(t, resp, body, http.StatusBadRequest)
}

func TestRemoveProject_UnregistersAndPublishes(t *testing.T) {
	e := newEnv(t, nil)
	c := e.srv.addClient()
	defer e.srv.removeClient(c)

	resp, body := e.call(t, "DELETE", "/api/projects?root="+url.QueryEscape(e.root), "")
	wantStatus(t, resp, body, http.StatusNoContent)
	if e.reg.Has(e.root) {
		t.Error("project still registered")
	}
	if len(e.servers.ensured)+len(e.servers.restarted) != 0 {
		t.Error("removing a project must not touch its server")
	}
	select {
	case <-c.ch:
	default:
		t.Error("no state published after removing a project")
	}
	resp, body = e.call(t, "DELETE", "/api/projects", "")
	wantStatus(t, resp, body, http.StatusBadRequest)
}

func TestKnown_ListsUnregisteredProjects(t *testing.T) {
	e := newEnv(t, nil)
	other := makeProject(t, t.TempDir(), "gamma")
	writeInfo := func(dir, root string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(map[string]string{"project_root": root})
		if err := os.WriteFile(filepath.Join(dir, "project_info.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeInfo(filepath.Join(e.dataDir, "one"), other)
	writeInfo(filepath.Join(e.dataDir, "two"), e.root) // registered: excluded

	resp, body := e.call(t, "GET", "/api/known", "")
	wantStatus(t, resp, body, http.StatusOK)
	var out struct{ Projects []projects.Project }
	decode(t, body, &out)
	if len(out.Projects) != 1 || out.Projects[0].Root != other {
		t.Errorf("known = %+v", out.Projects)
	}
}

func TestKnown_EmptyIsArray(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "GET", "/api/known", "")
	wantStatus(t, resp, body, http.StatusOK)
	if !strings.Contains(body, `"projects":[]`) {
		t.Errorf("body = %q", body)
	}
}

func TestOpenProject_StartsServerAndRemembersLastOpen(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "POST", "/api/projects/open", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusOK)
	var out struct {
		Port int
		URL  string
	}
	decode(t, body, &out)
	if out.Port != 41999 || out.URL != "http://127.0.0.1:41999/" {
		t.Errorf("open = %+v", out)
	}
	if e.reg.LastOpen() != e.root {
		t.Errorf("LastOpen = %q, want %q", e.reg.LastOpen(), e.root)
	}
	got := e.state.recorded()
	want := []string{
		"starting:" + e.root + ":true",
		"starting:" + e.root + ":false",
		"error:" + e.root + ":",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("state calls = %v, want %v", got, want)
	}
	if len(e.servers.ensured) != 1 || e.servers.ensured[0] != e.root {
		t.Errorf("ensured = %v", e.servers.ensured)
	}
}

func TestOpenProject_StartingIsOnWhileEnsureRuns(t *testing.T) {
	e := newEnv(t, nil)
	var during []string
	e.servers.onEnsure = func() { during = e.state.recorded() }
	resp, body := e.call(t, "POST", "/api/projects/open", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusOK)
	if len(during) != 1 || during[0] != "starting:"+e.root+":true" {
		t.Errorf("calls during Ensure = %v", during)
	}
}

func TestOpenProject_UnknownRoot404(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "POST", "/api/projects/open", `{"root":"/not/registered"}`)
	wantStatus(t, resp, body, http.StatusNotFound)
	if !strings.Contains(body, "project is not registered") {
		t.Errorf("body = %q", body)
	}
	if len(e.servers.ensured) != 0 || len(e.state.recorded()) != 0 {
		t.Error("an unregistered root must reach neither the manager nor the state")
	}
}

func TestOpenProject_StartFailureSetsError(t *testing.T) {
	e := newEnv(t, nil)
	e.servers.ensureErr = errors.New("server did not start")
	resp, body := e.call(t, "POST", "/api/projects/open", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusBadGateway)
	if !strings.Contains(body, "server did not start") {
		t.Errorf("body = %q", body)
	}
	got := strings.Join(e.state.recorded(), "|")
	want := "starting:" + e.root + ":true|starting:" + e.root + ":false|error:" + e.root + ":server did not start"
	if got != want {
		t.Errorf("state calls = %q, want %q", got, want)
	}
}

func TestOpenProject_EmptyRoot400(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "POST", "/api/projects/open", `{}`)
	wantStatus(t, resp, body, http.StatusBadRequest)
}

func TestOpenProject_LastOpenFailureStillOpens(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root")
	}
	e := newEnv(t, nil)
	if err := os.Chmod(e.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(e.dir, 0o700) })
	resp, body := e.call(t, "POST", "/api/projects/open", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusOK)
	if e.reg.LastOpen() != "" {
		t.Errorf("LastOpen = %q, want it unchanged after the failed save", e.reg.LastOpen())
	}
}

func TestEvents_SendsStateThenFocus(t *testing.T) {
	e := newEnv(t, nil)
	e.state.snapshot = []watch.ProjectState{{Root: e.root, Name: "alpha", Running: true}}
	br, cancel := openEvents(t, e)
	defer cancel()

	name, data := readEvent(t, br)
	if name != "state" {
		t.Fatalf("first event = %q, want state", name)
	}
	var st struct {
		Projects []struct {
			Root    string
			Running bool
		}
	}
	decode(t, data, &st)
	if len(st.Projects) != 1 || st.Projects[0].Root != e.root || !st.Projects[0].Running {
		t.Errorf("state = %s", data)
	}

	e.srv.Focus(e.root, "term-1")
	name, data = readEvent(t, br)
	if name != "focus" {
		t.Fatalf("event = %q, want focus", name)
	}
	var f struct {
		Root       string `json:"root"`
		TerminalID string `json:"terminal_id"`
	}
	decode(t, data, &f)
	if f.Root != e.root || f.TerminalID != "term-1" {
		t.Errorf("focus = %+v", f)
	}
}

func TestEvents_PublishReachesClient(t *testing.T) {
	e := newEnv(t, nil)
	br, cancel := openEvents(t, e)
	defer cancel()
	readEvent(t, br) // initial state

	e.srv.Publish([]watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Port: 4000}})
	name, data := readEvent(t, br)
	if name != "state" || !strings.Contains(data, `"port":4000`) {
		t.Errorf("event = %q %s", name, data)
	}
}

func TestEvents_Headers(t *testing.T) {
	e := newEnv(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.ts.URL+"/api/events?t="+testToken, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get events: %v", err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

func TestEvents_RequiresToken(t *testing.T) {
	e := newEnv(t, nil)
	resp, err := http.Get(e.ts.URL + "/api/events")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("events without token = %d, want 403", resp.StatusCode)
	}
}

func TestEvents_KeepaliveComment(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.keepalive = 20 * time.Millisecond })
	br, cancel := openEvents(t, e)
	defer cancel()
	readEvent(t, br) // initial state
	frame := readFrame(t, br)
	if len(frame) != 1 || !strings.HasPrefix(frame[0], ":") {
		t.Errorf("frame = %q, want a comment line", frame)
	}
}

func TestEvents_UnregistersWhenClientLeaves(t *testing.T) {
	e := newEnv(t, nil)
	br, cancel := openEvents(t, e)
	readEvent(t, br)
	if n := e.srv.clientCount(); n != 1 {
		t.Fatalf("clients = %d, want 1", n)
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for e.srv.clientCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("client was not unregistered after the request ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPublish_DropsClientWithFullBuffer(t *testing.T) {
	e := newEnv(t, nil)
	slow := e.srv.addClient()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			e.srv.Publish(nil)
			e.srv.Focus(e.root, "t")
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Publish blocked on a client that does not read")
	}
	n := 0
	for range slow.ch { // closed once dropped
		n++
	}
	if n != clientBuffer {
		t.Errorf("slow client got %d frames, want %d", n, clientBuffer)
	}
	if e.srv.clientCount() != 0 {
		t.Error("slow client was not dropped")
	}
	e.srv.removeClient(slow) // safe after a drop
}

func TestPickFolder_CancelledReturns204(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.PickFolder = func() (string, error) { return "", nil } })
	resp, body := e.call(t, "POST", "/api/pick-folder", "")
	wantStatus(t, resp, body, http.StatusNoContent)
}

func TestPickFolder_ReturnsRoot(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.PickFolder = func() (string, error) { return "/home/x/proj", nil } })
	resp, body := e.call(t, "POST", "/api/pick-folder", "")
	wantStatus(t, resp, body, http.StatusOK)
	var out struct{ Root string }
	decode(t, body, &out)
	if out.Root != "/home/x/proj" {
		t.Errorf("root = %q", out.Root)
	}
}

func TestPickFolder_ErrorIs500(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.PickFolder = func() (string, error) { return "", errors.New("no dialog") } })
	resp, body := e.call(t, "POST", "/api/pick-folder", "")
	wantStatus(t, resp, body, http.StatusInternalServerError)
}

func TestClipboard_ReadAndWrite(t *testing.T) {
	var written string
	e := newEnv(t, func(o *Options) {
		o.ReadClipboard = func() (string, bool) { return "copied", true }
		o.WriteClipboard = func(s string) bool { written = s; return true }
	})
	resp, body := e.call(t, "GET", "/api/clipboard", "")
	wantStatus(t, resp, body, http.StatusOK)
	var out struct{ Text string }
	decode(t, body, &out)
	if out.Text != "copied" {
		t.Errorf("text = %q", out.Text)
	}
	resp, body = e.call(t, "POST", "/api/clipboard", `{"text":"hello"}`)
	wantStatus(t, resp, body, http.StatusNoContent)
	if written != "hello" {
		t.Errorf("written = %q", written)
	}
}

func TestClipboard_Failure503(t *testing.T) {
	e := newEnv(t, func(o *Options) {
		o.ReadClipboard = func() (string, bool) { return "", false }
		o.WriteClipboard = func(string) bool { return false }
	})
	resp, body := e.call(t, "GET", "/api/clipboard", "")
	wantStatus(t, resp, body, http.StatusServiceUnavailable)
	if !strings.Contains(body, "clipboard unavailable") {
		t.Errorf("body = %q", body)
	}
	resp, body = e.call(t, "POST", "/api/clipboard", `{"text":"x"}`)
	wantStatus(t, resp, body, http.StatusServiceUnavailable)
}

func TestClipboard_AcceptsLargeWrite(t *testing.T) {
	var n int
	e := newEnv(t, func(o *Options) { o.WriteClipboard = func(s string) bool { n = len(s); return true } })
	text := strings.Repeat("x", 1<<20)
	resp, body := e.call(t, "POST", "/api/clipboard", `{"text":"`+text+`"}`)
	wantStatus(t, resp, body, http.StatusNoContent)
	if n != len(text) {
		t.Errorf("written %d bytes, want %d", n, len(text))
	}
}

func TestState_MarksOutdatedServers(t *testing.T) {
	e := newEnv(t, nil)
	e.state.snapshot = []watch.ProjectState{{
		Root: e.root, Name: "alpha", Running: true, Version: "0.26.0", Port: 4001,
		Sessions: []watch.Session{{SessionID: "s1", State: "working"}},
	}}
	resp, body := e.call(t, "GET", "/api/state", "")
	wantStatus(t, resp, body, http.StatusOK)
	var st struct {
		InstalledVersion string `json:"installed_version"`
		LastOpen         string `json:"last_open"`
		StratusMissing   bool   `json:"stratus_missing"`
		Projects         []struct {
			Root     string
			Outdated bool
			Port     int
			Sessions []watch.Session
		}
	}
	decode(t, body, &st)
	if st.InstalledVersion != "0.27.0" || st.StratusMissing {
		t.Errorf("state = %s", body)
	}
	if len(st.Projects) != 1 || !st.Projects[0].Outdated || st.Projects[0].Port != 4001 || len(st.Projects[0].Sessions) != 1 {
		t.Errorf("projects = %+v", st.Projects)
	}
}

func TestState_CurrentOrStoppedServerIsNotOutdated(t *testing.T) {
	e := newEnv(t, nil)
	e.state.snapshot = []watch.ProjectState{{Root: e.root, Name: "alpha", Running: false, Version: "0.1.0"}}
	_, body := e.call(t, "GET", "/api/state", "")
	if !strings.Contains(body, `"outdated":false`) {
		t.Errorf("stopped server must not be outdated: %s", body)
	}
	e.state.snapshot = []watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Version: "0.27.0"}}
	_, body = e.call(t, "GET", "/api/state", "")
	if !strings.Contains(body, `"outdated":false`) {
		t.Errorf("current server must not be outdated: %s", body)
	}
}

func TestState_RegistryOrderAndMissingSnapshot(t *testing.T) {
	e := newEnv(t, nil)
	second := makeProject(t, t.TempDir(), "beta")
	if _, err := e.reg.Add(second); err != nil {
		t.Fatal(err)
	}
	if err := e.reg.SetLastOpen(second); err != nil {
		t.Fatal(err)
	}
	// Snapshot holds only beta, and a project that is no longer registered.
	e.state.snapshot = []watch.ProjectState{
		{Root: "/gone", Name: "gone", Running: true},
		{Root: second, Name: "beta", Running: true, Version: "0.27.0"},
	}
	resp, body := e.call(t, "GET", "/api/state", "")
	wantStatus(t, resp, body, http.StatusOK)
	var st struct {
		LastOpen string `json:"last_open"`
		Projects []struct {
			Root     string
			Name     string
			Running  bool
			Sessions []watch.Session
		}
	}
	decode(t, body, &st)
	if st.LastOpen != second {
		t.Errorf("last_open = %q", st.LastOpen)
	}
	if len(st.Projects) != 2 || st.Projects[0].Root != e.root || st.Projects[1].Root != second {
		t.Fatalf("projects = %+v", st.Projects)
	}
	if st.Projects[0].Running || st.Projects[0].Name != "alpha" {
		t.Errorf("project without a snapshot = %+v", st.Projects[0])
	}
	if !st.Projects[1].Running {
		t.Errorf("project with a snapshot = %+v", st.Projects[1])
	}
	if strings.Contains(body, `"sessions":null`) {
		t.Errorf("sessions must be an array, never null: %s", body)
	}
	if strings.Contains(body, "/gone") {
		t.Errorf("unregistered project leaked into the state: %s", body)
	}
}

func TestState_EmptyProjectsIsArray(t *testing.T) {
	e := newEnv(t, nil)
	if err := e.reg.Remove(e.root); err != nil {
		t.Fatal(err)
	}
	_, body := e.call(t, "GET", "/api/state", "")
	if !strings.Contains(body, `"projects":[]`) {
		t.Errorf("body = %q", body)
	}
}

func TestState_StratusMissingFlag(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.StratusMissing = true })
	_, body := e.call(t, "GET", "/api/state", "")
	if !strings.Contains(body, `"stratus_missing":true`) {
		t.Errorf("body = %q", body)
	}
}

func TestRestart_OldServerGets409(t *testing.T) {
	e := newEnv(t, nil)
	e.servers.restartErr = fmt.Errorf("restart: %w", servers.ErrRestartUnsupported)
	resp, body := e.call(t, "POST", "/api/servers/restart", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusConflict)
	want := "Server beží na príliš starej verzii na reštart z appky. Reštartuj ho tlačidlom Aktualizovať v Nastaveniach jeho dashboardu."
	if !strings.Contains(body, want) {
		t.Errorf("body = %q", body)
	}
}

func TestRestart_PassesInstalledVersion(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "POST", "/api/servers/restart", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusNoContent)
	if len(e.servers.restarted) != 1 || e.servers.restarted[0] != [2]string{e.root, "0.27.0"} {
		t.Errorf("restarted = %v", e.servers.restarted)
	}
}

func TestRestart_OtherErrorIs502(t *testing.T) {
	e := newEnv(t, nil)
	e.servers.restartErr = errors.New("did not come back")
	resp, body := e.call(t, "POST", "/api/servers/restart", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusBadGateway)
	if !strings.Contains(body, "did not come back") {
		t.Errorf("body = %q", body)
	}
}

func TestRestart_UnknownRoot404(t *testing.T) {
	e := newEnv(t, nil)
	resp, body := e.call(t, "POST", "/api/servers/restart", `{"root":"/not/registered"}`)
	wantStatus(t, resp, body, http.StatusNotFound)
	if len(e.servers.restarted) != 0 {
		t.Error("an unregistered root must not reach the manager")
	}
}

func TestOpenFolder_OpensRegisteredRoot(t *testing.T) {
	var opened []string
	e := newEnv(t, func(o *Options) {
		o.OpenFolder = func(root string) error { opened = append(opened, root); return nil }
	})
	resp, body := e.call(t, "POST", "/api/projects/folder", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusNoContent)
	if len(opened) != 1 || opened[0] != e.root {
		t.Errorf("opened = %v, want [%s]", opened, e.root)
	}
	if len(e.servers.ensured) != 0 {
		t.Error("opening the folder must not start the server")
	}
}

func TestOpenFolder_UnknownRoot404(t *testing.T) {
	called := false
	e := newEnv(t, func(o *Options) { o.OpenFolder = func(string) error { called = true; return nil } })
	resp, body := e.call(t, "POST", "/api/projects/folder", `{"root":"/not/registered"}`)
	wantStatus(t, resp, body, http.StatusNotFound)
	if called {
		t.Error("an unregistered root must not be opened")
	}
}

func TestOpenFolder_ErrorIs500(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.OpenFolder = func(string) error { return errors.New("no file manager") } })
	resp, body := e.call(t, "POST", "/api/projects/folder", `{"root":`+jsonStr(e.root)+`}`)
	wantStatus(t, resp, body, http.StatusInternalServerError)
	if !strings.Contains(body, "no file manager") {
		t.Errorf("body = %q", body)
	}
}

func TestNewToken_IsRandomHex(t *testing.T) {
	a, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewToken()
	if len(a) != 64 || a == b {
		t.Errorf("tokens %q %q: want two distinct 64-char hex strings", a, b)
	}
	if strings.Trim(a, "0123456789abcdef") != "" {
		t.Errorf("token %q is not hex", a)
	}
}

func TestListen_BindsLoopbackOnly(t *testing.T) {
	ln, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().(*net.TCPAddr)
	if !addr.IP.Equal(net.ParseIP("127.0.0.1")) || addr.Port == 0 {
		t.Errorf("addr = %v", addr)
	}
}

func TestAssets_EmbeddedDistHasGitignore(t *testing.T) {
	if _, err := fs.Stat(Assets(), ".gitignore"); err != nil {
		t.Errorf("embedded dist: %v", err)
	}
}

// openEvents connects to /api/events and returns a reader on the stream.
func openEvents(t *testing.T, e *env) (*bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	req, err := http.NewRequestWithContext(ctx, "GET", e.ts.URL+"/api/events?t="+testToken, nil)
	if err != nil {
		cancel()
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("get events: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("events status = %d", resp.StatusCode)
	}
	t.Cleanup(func() { resp.Body.Close(); cancel() })
	return bufio.NewReader(resp.Body), cancel
}

// readFrame reads the lines of one SSE frame (up to the blank line).
func readFrame(t *testing.T, br *bufio.Reader) []string {
	t.Helper()
	var lines []string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read event stream: %v (lines so far %q)", err, lines)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			return lines
		}
		lines = append(lines, line)
	}
}

// readEvent reads the next frame that is not a comment.
func readEvent(t *testing.T, br *bufio.Reader) (name, data string) {
	t.Helper()
	for {
		frame := readFrame(t, br)
		for _, l := range frame {
			switch {
			case strings.HasPrefix(l, "event: "):
				name = strings.TrimPrefix(l, "event: ")
			case strings.HasPrefix(l, "data: "):
				data = strings.TrimPrefix(l, "data: ")
			}
		}
		if name != "" {
			return name, data
		}
	}
}

func jsonStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// drain returns the last frame queued for c ("" when none).
func drain(c *client) string {
	last := ""
	for {
		select {
		case f := <-c.ch:
			last = string(f)
		default:
			return last
		}
	}
}

func TestAddProject_RepublishesLastPublishedStates(t *testing.T) {
	e := newEnv(t, nil)
	other := makeProject(t, t.TempDir(), "beta")
	// The watcher's snapshot is behind what was last published.
	e.state.snapshot = []watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Port: 1}}
	c := e.srv.addClient()
	defer e.srv.removeClient(c)
	e.srv.Publish([]watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Port: 4000}})

	resp, body := e.call(t, "POST", "/api/projects", `{"root":`+jsonStr(other)+`}`)
	wantStatus(t, resp, body, http.StatusCreated)
	last := drain(c)
	if !strings.Contains(last, `"port":4000`) || strings.Contains(last, `"port":1,`) {
		t.Errorf("last frame is not the newest published state: %s", last)
	}
	if !strings.Contains(last, other) {
		t.Errorf("last frame lacks the added project: %s", last)
	}
}

func TestRemoveProject_RepublishesLastPublishedStates(t *testing.T) {
	e := newEnv(t, nil)
	other := makeProject(t, t.TempDir(), "beta")
	if _, err := e.reg.Add(other); err != nil {
		t.Fatal(err)
	}
	e.state.snapshot = []watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Port: 1}}
	c := e.srv.addClient()
	defer e.srv.removeClient(c)
	e.srv.Publish([]watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Port: 4000}})

	resp, body := e.call(t, "DELETE", "/api/projects?root="+url.QueryEscape(other), "")
	wantStatus(t, resp, body, http.StatusNoContent)
	last := drain(c)
	if !strings.Contains(last, `"port":4000`) || strings.Contains(last, other) {
		t.Errorf("last frame = %s", last)
	}
}

func TestRepublish_BeforeAnyPublishListsProjectsAsStopped(t *testing.T) {
	e := newEnv(t, nil)
	e.state.snapshot = []watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Port: 1}}
	c := e.srv.addClient()
	defer e.srv.removeClient(c)
	e.srv.Republish()
	last := drain(c)
	if !strings.Contains(last, e.root) || !strings.Contains(last, `"running":false`) || strings.Contains(last, `"running":true`) {
		t.Errorf("frame = %s", last)
	}
}

func TestRepublish_StaysOrderedWithConcurrentPublish(t *testing.T) {
	var calls int
	var cmu sync.Mutex
	entered := make(chan struct{})   // the first Installed call is running
	release := make(chan struct{})   // lets it return
	second := make(chan struct{}, 1) // a second Installed call started meanwhile
	e := newEnv(t, func(o *Options) {
		o.Installed = func() string {
			cmu.Lock()
			calls++
			n := calls
			cmu.Unlock()
			switch n {
			case 1:
				close(entered)
				<-release
			case 2:
				second <- struct{}{}
			}
			return "0.27.0"
		}
	})
	// calls made while building the env's own state do not count
	cmu.Lock()
	calls = 0
	cmu.Unlock()

	c := e.srv.addClient()
	defer e.srv.removeClient(c)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); e.srv.Republish() }() // old: no states yet
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Republish never reached Installed")
	}
	go func() {
		defer wg.Done()
		e.srv.Publish([]watch.ProjectState{{Root: e.root, Name: "alpha", Running: true, Port: 4000}})
	}()
	select {
	case <-second:
		t.Error("Publish built its state while Republish held the publish lock")
	case <-time.After(100 * time.Millisecond): // Publish is expected to wait
	}
	close(release)
	wg.Wait()
	last := drain(c)
	if !strings.Contains(last, `"port":4000`) {
		t.Errorf("last frame is not the newer Publish: %s", last)
	}
}
