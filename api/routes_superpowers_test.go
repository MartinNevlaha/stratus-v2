package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
)

const (
	spSha     = "22f0b463e7a5e579904dd6211a520321035526f7"
	spMktName = "claude-plugins-official"
)

// writeInstalled writes ~/.claude/plugins/installed_plugins.json under home.
func writeInstalled(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "plugins")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installed_plugins.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("write installed_plugins.json: %v", err)
	}
}

// writeMarketplace writes a marketplace.json with the given plugins array.
func writeMarketplace(t *testing.T, home, mkt, plugins string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "plugins", "marketplaces", mkt, ".claude-plugin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := `{"name": "` + mkt + `", "plugins": ` + plugins + `}`
	if err := os.WriteFile(filepath.Join(dir, "marketplace.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("write marketplace.json: %v", err)
	}
}

const twoInstalls = `{"version": 2, "plugins": {
  "superpowers@claude-plugins-official": [
    {"scope": "user", "installPath": "/x/7.0.2", "version": "7.0.2", "gitCommitSha": "22f0b463e7a5e579904dd6211a520321035526f7"},
    {"scope": "project", "projectPath": "/home/me/stratus-v2", "installPath": "/x/7.0.2", "version": "7.0.2", "gitCommitSha": "22f0b463e7a5e579904dd6211a520321035526f7"}
  ],
  "other@claude-plugins-official": [{"scope": "user", "version": "1.0.0"}]
}}`

func TestReadSuperpowersInstalls_UserAndProject(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)

	got, err := readSuperpowersInstalls(home)
	if err != nil {
		t.Fatalf("readSuperpowersInstalls: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d installs, want 2: %+v", len(got), got)
	}
	if got[0].Scope != "user" || got[0].Version != "7.0.2" || got[0].Marketplace != spMktName || got[0].ProjectPath != "" {
		t.Errorf("user install = %+v", got[0])
	}
	if got[0].GitCommitSha != spSha {
		t.Errorf("user sha = %q, want %q", got[0].GitCommitSha, spSha)
	}
	if got[1].Scope != "project" || got[1].ProjectPath != "/home/me/stratus-v2" {
		t.Errorf("project install = %+v", got[1])
	}
}

func TestReadSuperpowersInstalls_MissingFile(t *testing.T) {
	got, err := readSuperpowersInstalls(t.TempDir())
	if err != nil {
		t.Fatalf("missing file must not be an error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %+v, want none", got)
	}
}

func TestReadSuperpowersInstalls_InvalidJSON(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, `{not json`)
	if _, err := readSuperpowersInstalls(home); err == nil {
		t.Fatal("want an error for invalid JSON")
	}
}

func TestMarketplaceSuperpowersVersion_NullAndSet(t *testing.T) {
	home := t.TempDir()
	writeMarketplace(t, home, "official", `[
	  {"name": "other", "version": "9.9.9"},
	  {"name": "superpowers", "version": null, "source": {"source": "url", "url": "https://github.com/obra/superpowers.git", "sha": "`+spSha+`"}}]`)
	writeMarketplace(t, home, "obra", `[{"name": "superpowers", "version": "7.1.0"}]`)
	writeMarketplace(t, home, "without", `[{"name": "other"}]`)

	if v, sha := marketplaceSuperpowers(home, "official"); v != "" || sha != spSha {
		t.Errorf("official = %q/%q, want empty version and the sha", v, sha)
	}
	if v, sha := marketplaceSuperpowers(home, "obra"); v != "7.1.0" || sha != "" {
		t.Errorf("obra = %q/%q, want 7.1.0 and no sha", v, sha)
	}
	if v, sha := marketplaceSuperpowers(home, "without"); v != "" || sha != "" {
		t.Errorf("without = %q/%q, want empty", v, sha)
	}
	if v, sha := marketplaceSuperpowers(home, "missing"); v != "" || sha != "" {
		t.Errorf("missing = %q/%q, want empty", v, sha)
	}
}

type spStatus struct {
	Installed []struct {
		Scope             string `json:"scope"`
		Version           string `json:"version"`
		Marketplace       string `json:"marketplace"`
		ProjectPath       string `json:"project_path"`
		GitCommitSha      string `json:"git_commit_sha"`
		MarketplaceOffers string `json:"marketplace_offers"`
		MarketplaceBehind bool   `json:"marketplace_behind"`
	} `json:"installed"`
	Latest       string `json:"latest"`
	LatestURL    string `json:"latest_url"`
	Verified     []string
	Marketplaces map[string]struct{ Version, Sha string }
	UpdateAvail  bool `json:"update_available"`
	Updating     bool `json:"updating"`
}

func fakeGitHub(t *testing.T, status int, body string) (*httptest.Server, *int) {
	t.Helper()
	hits := 0
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func spServer(t *testing.T, home, ghURL string) *Server {
	t.Helper()
	return &Server{hub: NewHub(), userHome: home, superpowersReleaseURL: ghURL, superpowersClient: &http.Client{Timeout: time.Second}}
}

func getStatus(t *testing.T, s *Server) spStatus {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleSuperpowers(w, httptest.NewRequest(http.MethodGet, "/api/superpowers", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var got spStatus
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v: %s", err, w.Body.String())
	}
	return got
}

func TestSuperpowersStatus_UpdateAvailable(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	writeMarketplace(t, home, spMktName, `[{"name": "superpowers", "source": {"source": "url", "sha": "`+spSha+`"}}]`)
	gh, hits := fakeGitHub(t, 200, `{"tag_name": "v7.1.0", "html_url": "https://github.com/obra/superpowers/releases/tag/v7.1.0"}`)
	s := spServer(t, home, gh.URL)

	got := getStatus(t, s)
	if got.Latest != "7.1.0" || !strings.HasSuffix(got.LatestURL, "v7.1.0") {
		t.Errorf("latest = %q url = %q", got.Latest, got.LatestURL)
	}
	if !got.UpdateAvail {
		t.Error("update_available = false, want true (7.1.0 > 7.0.2)")
	}
	if strings.Join(got.Verified, ",") != "7.0.2,7.1.0" {
		t.Errorf("verified = %v", got.Verified)
	}
	if len(got.Installed) != 2 {
		t.Fatalf("installed = %+v", got.Installed)
	}
	if m := got.Marketplaces[spMktName]; m.Sha != spSha || m.Version != "" {
		t.Errorf("marketplaces = %+v", got.Marketplaces)
	}
	// The marketplace has no version but pins the installed commit, so it offers the installed version.
	for _, in := range got.Installed {
		if !in.MarketplaceBehind || in.MarketplaceOffers != "7.0.2" {
			t.Errorf("install %+v: want behind offering 7.0.2", in)
		}
	}

	// A second call inside six hours does not ask GitHub again.
	getStatus(t, s)
	if *hits != 1 {
		t.Errorf("GitHub hits = %d, want 1 (cached)", *hits)
	}
}

func TestSuperpowersStatus_MarketplaceHasLatest(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	writeMarketplace(t, home, spMktName, `[{"name": "superpowers", "version": "7.1.0"}]`)
	gh, _ := fakeGitHub(t, 200, `{"tag_name": "v7.1.0", "html_url": "u"}`)

	got := getStatus(t, spServer(t, home, gh.URL))
	if !got.UpdateAvail {
		t.Error("update_available = false, want true")
	}
	for _, in := range got.Installed {
		if in.MarketplaceBehind {
			t.Errorf("install %+v: marketplace offers 7.1.0, must not be behind", in)
		}
	}
}

func TestSuperpowersStatus_MarketplaceVersionOlderThanLatest(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	writeMarketplace(t, home, spMktName, `[{"name": "superpowers", "version": "7.0.2"}]`)
	gh, _ := fakeGitHub(t, 200, `{"tag_name": "v7.1.0", "html_url": "u"}`)

	got := getStatus(t, spServer(t, home, gh.URL))
	if !got.Installed[0].MarketplaceBehind || got.Installed[0].MarketplaceOffers != "7.0.2" {
		t.Errorf("install = %+v, want behind offering 7.0.2", got.Installed[0])
	}
}

func TestSuperpowersStatus_UsesHighestInstalledVersion(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, `{"version": 2, "plugins": {"superpowers@m": [
	  {"scope": "user", "version": "7.0.2"}, {"scope": "project", "projectPath": "/p", "version": "7.1.0"}]}}`)
	gh, _ := fakeGitHub(t, 200, `{"tag_name": "v7.1.0", "html_url": "u"}`)

	if got := getStatus(t, spServer(t, home, gh.URL)); got.UpdateAvail {
		t.Error("update_available = true, but the highest installed version is already the latest")
	}
}

func TestSuperpowersStatus_GitHubFailure(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	gh, _ := fakeGitHub(t, 500, `boom`)

	got := getStatus(t, spServer(t, home, gh.URL))
	if got.Latest != "" || got.UpdateAvail {
		t.Errorf("latest = %q update = %v, want empty and false", got.Latest, got.UpdateAvail)
	}
	for _, in := range got.Installed {
		if in.MarketplaceBehind {
			t.Errorf("install %+v behind without a known latest", in)
		}
	}
}

func TestSuperpowersStatus_NoInstalls(t *testing.T) {
	gh, _ := fakeGitHub(t, 200, `{"tag_name": "v7.1.0", "html_url": "u"}`)
	w := httptest.NewRecorder()
	spServer(t, t.TempDir(), gh.URL).handleSuperpowers(w, httptest.NewRequest(http.MethodGet, "/api/superpowers", nil))
	if !strings.Contains(w.Body.String(), `"installed":[]`) {
		t.Errorf("installed must be an empty array: %s", w.Body.String())
	}
}

// spRecorder is a fake runCommand that records "name args dir" lines.
type spRecorder struct {
	mu    sync.Mutex
	calls []string
	fail  map[string]error // by args joined, returns an error
	gate  chan struct{}    // when set, every command waits for it
}

func (r *spRecorder) run(name string, args []string, dir string, onLine func(string)) error {
	if r.gate != nil {
		<-r.gate
	}
	key := strings.Join(args, " ")
	r.mu.Lock()
	r.calls = append(r.calls, fmt.Sprintf("%s %s %s", name, key, dir))
	r.mu.Unlock()
	onLine("out: " + key)
	return r.fail[key]
}

func (r *spRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// hubTap registers a fake client and returns its message channel.
func hubTap(h *Hub) chan Message {
	ch := make(chan Message, 64)
	h.mu.Lock()
	h.clients[&wsClient{send: ch}] = struct{}{}
	h.mu.Unlock()
	return ch
}

func postUpdate(s *Server) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handleSuperpowersUpdate(w, httptest.NewRequest(http.MethodPost, "/api/superpowers/update", nil))
	return w
}

// waitDone returns every superpowers_update payload up to and including the one with done.
func waitDone(t *testing.T, ch chan Message) []map[string]any {
	t.Helper()
	var out []map[string]any
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m := <-ch:
			if m.Type != "superpowers_update" {
				t.Fatalf("unexpected message type %q", m.Type)
			}
			p := m.Payload.(map[string]any)
			out = append(out, p)
			if p["done"] == true {
				return out
			}
		case <-deadline:
			t.Fatalf("no done message; got %v", out)
		}
	}
}

func TestSuperpowersUpdate_RunsCommandsInOrder(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	rec := &spRecorder{}
	s := spServer(t, home, "")
	s.lookClaude = func() (string, error) { return "/bin/claude", nil }
	s.runCommand = rec.run
	ch := hubTap(s.hub)

	if w := postUpdate(s); w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"accepted":true`) {
		t.Fatalf("POST = %d %s", w.Code, w.Body.String())
	}
	msgs := waitDone(t, ch)

	want := []string{
		"/bin/claude plugin marketplace update claude-plugins-official ",
		"/bin/claude plugin update superpowers@claude-plugins-official --scope user --json ",
		"/bin/claude plugin update superpowers@claude-plugins-official --scope project --json /home/me/stratus-v2",
	}
	if got := rec.snapshot(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q\nwant %q", got, want)
	}
	last := msgs[len(msgs)-1]
	if _, hasErr := last["error"]; hasErr {
		t.Errorf("done message has an error: %v", last)
	}
	var lines int
	for _, m := range msgs {
		if _, ok := m["msg"]; ok {
			lines++
		}
	}
	if lines < 3 {
		t.Errorf("only %d output lines broadcast, want at least 3: %v", lines, msgs)
	}
}

func TestSuperpowersUpdate_ReportsFailure(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	rec := &spRecorder{fail: map[string]error{
		"plugin update superpowers@claude-plugins-official --scope user --json": errors.New("exit status 1"),
	}}
	s := spServer(t, home, "")
	s.lookClaude = func() (string, error) { return "/bin/claude", nil }
	s.runCommand = rec.run
	ch := hubTap(s.hub)

	postUpdate(s)
	last := waitDone(t, ch)
	got := last[len(last)-1]
	if e, _ := got["error"].(string); !strings.Contains(e, "exit status 1") {
		t.Errorf("done = %v, want an error naming the failure", got)
	}
	// The remaining install is still updated.
	if n := len(rec.snapshot()); n != 3 {
		t.Errorf("calls = %d, want 3 (a failure does not stop the others)", n)
	}
}

func TestSuperpowersUpdate_NoClaudeBinary(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	s := spServer(t, home, "")
	s.lookClaude = func() (string, error) { return "", errors.New("claude is neither on PATH nor in ~/.local/bin") }
	ch := hubTap(s.hub)

	postUpdate(s)
	last := waitDone(t, ch)
	if e, _ := last[len(last)-1]["error"].(string); !strings.Contains(e, "claude") {
		t.Errorf("done = %v, want an error about claude", last[len(last)-1])
	}
}

func TestSuperpowersUpdate_ConflictWhileRunning(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	rec := &spRecorder{gate: make(chan struct{})}
	s := spServer(t, home, "")
	s.lookClaude = func() (string, error) { return "/bin/claude", nil }
	s.runCommand = rec.run
	ch := hubTap(s.hub)

	if w := postUpdate(s); w.Code != http.StatusAccepted {
		t.Fatalf("first POST = %d", w.Code)
	}
	if w := postUpdate(s); w.Code != http.StatusConflict {
		t.Errorf("second POST = %d, want 409", w.Code)
	}
	gh, _ := fakeGitHub(t, 500, "")
	s.superpowersReleaseURL = gh.URL
	if !getStatus(t, s).Updating {
		t.Error("status.updating = false while the update runs")
	}

	close(rec.gate)
	waitDone(t, ch)
	// The lock is released after the end message goes out.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if w := postUpdate(s); w.Code == http.StatusAccepted {
			waitDone(t, ch)
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("update lock was never released")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestUpdateEnv_DropsClaudeSessionVariables(t *testing.T) {
	in := []string{"PATH=/usr/bin", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CODE_SSE_PORT=1", "CLAUDE_CONFIG_DIR=/c", "HOME=/h"}
	got := strings.Join(claudeUpdateEnv(in), " ")
	want := "PATH=/usr/bin CLAUDE_CONFIG_DIR=/c HOME=/h"
	if got != want {
		t.Errorf("env = %q, want %q", got, want)
	}
}

func TestRunClaudeCommand_StreamsOutputAndReportsExit(t *testing.T) {
	var lines []string
	err := runClaudeCommand("sh", []string{"-c", "echo one; echo two >&2; exit 3"}, t.TempDir(), func(l string) { lines = append(lines, l) })
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("err = %v, want exit status 3", err)
	}
	if strings.Join(lines, ",") != "one,two" {
		t.Errorf("lines = %v, want one,two", lines)
	}
}

func TestRunClaudeCommandLimited_ReturnsWhenDescendantHoldsOutput(t *testing.T) {
	start := time.Now()
	err := runClaudeCommandLimited(200*time.Millisecond, 200*time.Millisecond, "sh",
		[]string{"-c", "sleep 5 & sleep 5"}, t.TempDir(), func(string) {})
	if err == nil {
		t.Error("want an error for a command that was killed")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v, want the timeout plus the wait delay (well under the 5 s the descendant sleeps)", took)
	}
}

func TestSuperpowersUpdate_ReleasesLockBeforeDone(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, `{"plugins": {"superpowers@m": [{"scope": "user", "version": "7.0.2"}]}}`)
	s := spServer(t, home, "")
	s.lookClaude = func() (string, error) { return "/bin/claude", nil }
	gh, _ := fakeGitHub(t, 500, "")
	s.superpowersReleaseURL = gh.URL
	ch := hubTap(s.hub)

	// The last command takes the hub's lock and keeps it, so the done broadcast cannot go out
	// until the test lets it. The guard must already be released by then.
	var held atomic.Bool
	unlock := func() {
		if held.CompareAndSwap(true, false) {
			s.hub.mu.Unlock()
		}
	}
	s.runCommand = func(name string, args []string, dir string, onLine func(string)) error {
		if args[1] == "update" {
			s.hub.mu.Lock()
			held.Store(true)
		}
		return nil
	}
	t.Cleanup(unlock)

	postUpdate(s)
	deadline := time.Now().Add(2 * time.Second)
	for getStatus(t, s).Updating {
		if time.Now().After(deadline) {
			t.Fatal("status.updating still true while the done broadcast is pending")
		}
		time.Sleep(5 * time.Millisecond)
	}
	unlock()
	waitDone(t, ch)
}

func TestReadSuperpowersInstalls_LocalScope(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, `{"plugins": {"superpowers@m": [{"scope": "local", "projectPath": "/p", "version": "7.1.0"}]}}`)
	got, err := readSuperpowersInstalls(home)
	if err != nil || len(got) != 1 || got[0].Scope != "local" || got[0].ProjectPath != "/p" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func runUpdateFor(t *testing.T, installed string) (calls []string, msgs []map[string]any) {
	t.Helper()
	home := t.TempDir()
	writeInstalled(t, home, installed)
	rec := &spRecorder{}
	s := spServer(t, home, "")
	s.lookClaude = func() (string, error) { return "/bin/claude", nil }
	s.runCommand = rec.run
	ch := hubTap(s.hub)
	postUpdate(s)
	msgs = waitDone(t, ch)
	return rec.snapshot(), msgs
}

func allText(msgs []map[string]any) string {
	var b strings.Builder
	for _, m := range msgs {
		fmt.Fprintf(&b, "%v\n", m)
	}
	return b.String()
}

func TestSuperpowersUpdate_LocalScopeRunsInProjectDir(t *testing.T) {
	calls, msgs := runUpdateFor(t, `{"plugins": {"superpowers@m": [{"scope": "local", "projectPath": "/home/me/app", "version": "7.1.0"}]}}`)
	want := []string{
		"/bin/claude plugin marketplace update m ",
		"/bin/claude plugin update superpowers@m --scope local --json /home/me/app",
	}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if _, hasErr := msgs[len(msgs)-1]["error"]; hasErr {
		t.Errorf("unexpected error: %v", msgs[len(msgs)-1])
	}
}

func TestSuperpowersUpdate_SkipsUnknownScope(t *testing.T) {
	calls, msgs := runUpdateFor(t, `{"plugins": {"superpowers@m": [{"scope": "managed", "version": "7.1.0"}]}}`)
	if len(calls) != 0 {
		t.Errorf("calls = %q, want none", calls)
	}
	if !strings.Contains(allText(msgs), "managed") {
		t.Errorf("no log line naming the skipped scope: %v", msgs)
	}
}

func TestSuperpowersUpdate_SkipsInvalidMarketplaceName(t *testing.T) {
	calls, msgs := runUpdateFor(t, `{"plugins": {"superpowers@--evil flag": [{"scope": "user", "version": "7.1.0"}], "superpowers@ok": [{"scope": "user", "version": "7.1.0"}]}}`)
	want := []string{
		"/bin/claude plugin marketplace update ok ",
		"/bin/claude plugin update superpowers@ok --scope user --json ",
	}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q, want %q", calls, want)
	}
	if !strings.Contains(allText(msgs), "--evil flag") {
		t.Errorf("no log line naming the skipped marketplace: %v", msgs)
	}
}

func TestSuperpowersUpdate_ProjectWithoutPathFails(t *testing.T) {
	calls, msgs := runUpdateFor(t, `{"plugins": {"superpowers@m": [{"scope": "project", "version": "7.1.0"}]}}`)
	for _, c := range calls {
		if strings.Contains(c, "plugin update") {
			t.Errorf("must not run an update without a project path: %q", calls)
		}
	}
	if e, _ := msgs[len(msgs)-1]["error"].(string); !strings.Contains(e, "no project path") {
		t.Errorf("done = %v, want an error about the missing path", msgs[len(msgs)-1])
	}
}

func TestMarketplaceSuperpowers_ToleratesStringSources(t *testing.T) {
	home := t.TempDir()
	writeMarketplace(t, home, "official", `[
	  {"name": "asana", "source": "./external_plugins/asana"},
	  {"name": "superpowers", "source": {"source": "url", "url": "https://github.com/obra/superpowers.git", "sha": "`+spSha+`"}}]`)
	if v, sha := marketplaceSuperpowers(home, "official"); v != "" || sha != spSha {
		t.Errorf("official = %q/%q, want empty version and the sha", v, sha)
	}
}

func TestSuperpowersStatus_MarketplaceOffersOtherCommit(t *testing.T) {
	home := t.TempDir()
	writeInstalled(t, home, twoInstalls)
	writeMarketplace(t, home, spMktName, `[{"name": "superpowers", "source": {"source": "url", "sha": "abcdef1234567890"}}]`)
	gh, _ := fakeGitHub(t, 200, `{"tag_name": "v7.1.0", "html_url": "u"}`)

	got := getStatus(t, spServer(t, home, gh.URL))
	if in := got.Installed[0]; !in.MarketplaceBehind || in.MarketplaceOffers != "commit abcdef1" {
		t.Errorf("install = %+v, want behind offering commit abcdef1", in)
	}
}

// writeSettings writes a Claude Code settings file with the given enabledPlugins object.
func writeSettings(t *testing.T, path, enabledPlugins string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"enabledPlugins": `+enabledPlugins+`}`), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestSuperpowersStatus_EnabledState(t *testing.T) {
	const key = `"superpowers@claude-plugins-official"`
	cases := []struct {
		name                        string
		user, project, local        string // enabledPlugins objects; "" writes no file
		root                        string // the server's project; the project install is /home/me/stratus-v2
		wantUser, wantProject, here bool
	}{
		{"enabled only in its project", `{}`, `{` + key + `: true}`, "", "/home/me/stratus-v2", false, true, true},
		{"enabled only in another project", `{}`, `{` + key + `: true}`, "", "/home/me/other", false, true, false},
		{"enabled for the user", `{` + key + `: true}`, "", "", "/home/me/other", true, true, true},
		{"the project turns the user's off", `{` + key + `: true}`, `{` + key + `: false}`, "", "/home/me/stratus-v2", true, false, false},
		{"local settings win over the project", `{}`, `{` + key + `: true}`, `{` + key + `: false}`, "/home/me/stratus-v2", false, false, false},
		{"no settings at all", "", "", "", "/home/me/stratus-v2", false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			proj := filepath.Join(home, "stratus-v2")
			writeInstalled(t, home, strings.ReplaceAll(twoInstalls, "/home/me/stratus-v2", proj))
			if c.user != "" {
				writeSettings(t, filepath.Join(home, ".claude", "settings.json"), c.user)
			}
			if c.project != "" {
				writeSettings(t, filepath.Join(proj, ".claude", "settings.json"), c.project)
			}
			if c.local != "" {
				writeSettings(t, filepath.Join(proj, ".claude", "settings.local.json"), c.local)
			}
			gh, _ := fakeGitHub(t, 200, `{"tag_name": "v7.0.2", "html_url": "u"}`)
			s := spServer(t, home, gh.URL)
			s.cfg = &config.Config{ProjectRoot: strings.Replace(c.root, "/home/me", home, 1)}

			w := httptest.NewRecorder()
			s.handleSuperpowers(w, httptest.NewRequest(http.MethodGet, "/api/superpowers", nil))
			var got struct {
				Installed []struct {
					Scope   string `json:"scope"`
					Enabled bool   `json:"enabled"`
				} `json:"installed"`
				EnabledHere bool `json:"enabled_here"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Installed) != 2 {
				t.Fatalf("decode %s: %v", w.Body.String(), err)
			}
			if got.Installed[0].Enabled != c.wantUser || got.Installed[1].Enabled != c.wantProject || got.EnabledHere != c.here {
				t.Errorf("user enabled = %v, project enabled = %v, enabled_here = %v; want %v, %v, %v",
					got.Installed[0].Enabled, got.Installed[1].Enabled, got.EnabledHere, c.wantUser, c.wantProject, c.here)
			}
		})
	}
}
