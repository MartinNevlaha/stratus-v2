package hooks

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

// releaseCalls records what the fake Stratus API received.
type releaseCalls struct {
	mu      sync.Mutex
	n       int32
	checked map[string]any
	records []map[string]any
	awaited string
}

// releaseServer fakes POST /api/release/check (answering check), GET /api/waits/w1/await
// (answering await) and POST /api/release/record.
func releaseServer(t *testing.T, check, await string) (*httptest.Server, *releaseCalls) {
	t.Helper()
	calls := &releaseCalls{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls.n, 1)
		raw, _ := io.ReadAll(r.Body)
		calls.mu.Lock()
		defer calls.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/release/check":
			_ = json.Unmarshal(raw, &calls.checked)
			_, _ = w.Write([]byte(check))
		case r.Method == http.MethodGet && r.URL.Path == "/api/waits/w1/await":
			calls.awaited = r.URL.String()
			_, _ = w.Write([]byte(await))
		case r.Method == http.MethodPost && r.URL.Path == "/api/release/record":
			var rec map[string]any
			_ = json.Unmarshal(raw, &rec)
			calls.records = append(calls.records, rec)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, calls
}

// checkedKinds returns the kinds the guard sent to POST /api/release/check.
func (c *releaseCalls) checkedKinds() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, _ := c.checked["kinds"].([]any)
	out := make([]string, len(raw))
	for i, k := range raw {
		out[i], _ = k.(string)
	}
	return out
}

// mainRepo returns a directory inside a repository whose main branch is checked out.
func mainRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

// releaseEnv keeps the guard away from the developer's project and real server: no
// deploy commands, no git branch, denial audits to a closed port.
func releaseEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLAUDE_PROJECT_DIR", dir)
	t.Setenv("STRATUS_PROJECT_ROOT", "")
	t.Setenv("STRATUS_PORT", "1")
	return dir
}

// writeDeployEntries writes a .stratus.json with these release.deploy_commands into dir.
func writeDeployEntries(t *testing.T, dir string, entries ...string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"release": map[string]any{"deploy_commands": entries}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".stratus.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func bashEvent(eventName, command, cwd string) HookEvent {
	return HookEvent{
		HookEventName: eventName, SessionID: "s1", AgentID: "a1", ToolName: "Bash", Cwd: cwd,
		PermissionMode: "bypassPermissions", ToolInput: map[string]any{"command": command},
	}
}

const holdW1 = `{"decision":"hold","reason":"","wait_id":"w1"}`

func TestReleaseGuard_AllowWithGrant(t *testing.T) {
	dir := releaseEnv(t)
	srv, _ := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")

	got := releaseGuard(bashEvent("PreToolUse", "git push origin main", dir), srv.URL, "t1", &http.Client{})

	if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" ||
		got.PreToolUse.PermissionDecisionReason != "Stratus: povolené do konca flow." {
		t.Fatalf("decision = %+v (%+v), want allow until the end of the flow", got, got.PreToolUse)
	}
}

func TestReleaseGuard_AskPassesServerReason(t *testing.T) {
	dir := releaseEnv(t)
	reason := "Stratus, pravidlo 3: push potrebuje tvoj súhlas. Povoľ to tu v termináli alebo cez Remote Control."
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"`+reason+`","wait_id":""}`, "")
	ev := bashEvent("PreToolUse", "git push origin main", dir)
	ev.PermissionMode = "default"

	got := releaseGuard(ev, srv.URL, "t1", &http.Client{})

	if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "ask" || got.PreToolUse.PermissionDecisionReason != reason {
		t.Fatalf("decision = %+v (%+v), want ask with the server's reason", got, got.PreToolUse)
	}
	want := map[string]any{"session_id": "s1", "agent_id": "a1", "terminal_id": "t1",
		"command": "git push origin main", "permission_mode": "default"}
	for k, v := range want {
		if calls.checked[k] != v {
			t.Errorf("checked[%q] = %v, want %v", k, calls.checked[k], v)
		}
	}
	if got := calls.checkedKinds(); !reflect.DeepEqual(got, []string{"push"}) {
		t.Errorf("checked kinds = %v, want [push]", got)
	}
}

func TestReleaseGuard_HoldOnceAllows(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, holdW1, `{"decision":"once","released":false}`)

	got := releaseGuard(bashEvent("PreToolUse", "gh pr merge 12", dir), srv.URL, "t1", &http.Client{})

	if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" {
		t.Fatalf("decision = %+v (%+v), want allow", got, got.PreToolUse)
	}
	if calls.awaited != "/api/waits/w1/await" {
		t.Errorf("await URL = %q, want the 3b route without parameters", calls.awaited)
	}
}

func TestReleaseGuard_HoldFlowAllows(t *testing.T) {
	dir := releaseEnv(t)
	srv, _ := releaseServer(t, holdW1, `{"decision":"flow","released":false}`)

	got := releaseGuard(bashEvent("PreToolUse", "git push", dir), srv.URL, "t1", &http.Client{})

	if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" ||
		got.PreToolUse.PermissionDecisionReason != "Stratus: povolené do konca flow." {
		t.Fatalf("decision = %+v (%+v), want allow until the end of the flow", got, got.PreToolUse)
	}
}

func TestReleaseGuard_HoldDenyBlocks(t *testing.T) {
	dir := releaseEnv(t)
	srv, _ := releaseServer(t, holdW1, `{"decision":"deny","released":false}`)

	got := releaseGuard(bashEvent("PreToolUse", "git push", dir), srv.URL, "t1", &http.Client{})

	if got.Continue || got.PreToolUse != nil || got.Reason != "Používateľ push v okne Stratusu nepovolil." {
		t.Fatalf("decision = %+v, want a block with the deny text", got)
	}
	recs := readDenialLog(t, stratusDataDir())
	if last := recs[len(recs)-1]; last["hook"] != "release_guard" || last["reason"] != got.Reason {
		t.Errorf("denial record = %v, want release_guard with the reason", last)
	}
}

func TestReleaseGuard_HoldTimeoutBlocks(t *testing.T) {
	dir := releaseEnv(t)
	srv, _ := releaseServer(t, holdW1, `{"released":true,"timed_out":true}`)

	got := releaseGuard(bashEvent("PreToolUse", "git push", dir), srv.URL, "t1", &http.Client{})

	want := "Na povolenie v okne sa čakalo 10 minút. Opýtaj sa používateľa a príkaz zopakuj, keď súhlasí."
	if got.Continue || got.Reason != want {
		t.Fatalf("decision = %+v, want a block with the timeout text", got)
	}
}

func TestReleaseGuard_NoWindowBlocks(t *testing.T) {
	dir := releaseEnv(t)
	srv, _ := releaseServer(t, holdW1, `{"released":true}`)

	got := releaseGuard(bashEvent("PreToolUse", "gh pr merge 12", dir), srv.URL, "t1", &http.Client{})

	want := "Relácia beží v režime bez povolení a okno Stratusu nie je otvorené, preto zlúčenie PR čaká na povolenie v okne. Otvor okno a príkaz zopakuj."
	if got.Continue || got.Reason != want {
		t.Fatalf("decision = %+v, want a block with the no-window text", got)
	}
}

func TestReleaseGuard_ServerDownBlocks(t *testing.T) {
	dir := releaseEnv(t)
	want := "Stratus server neodpovedá, preto push čaká. Spusti server (stratus serve) a príkaz zopakuj."
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close()

	cases := map[string]string{"server down": downURL}
	for name, answers := range map[string][2]string{
		"check not JSON":     {`{"error":"x"`, ""},
		"unknown decision":   {`{"decision":"maybe"}`, ""},
		"ask without reason": {`{"decision":"ask","reason":""}`, ""},
		"hold without id":    {`{"decision":"hold","wait_id":""}`, ""},
		"await not found":    {`{"decision":"hold","wait_id":"other"}`, ""},
		"await says nothing": {holdW1, `{}`},
	} {
		srv, _ := releaseServer(t, answers[0], answers[1])
		cases[name] = srv.URL
	}
	for name, url := range cases {
		got := releaseGuard(bashEvent("PreToolUse", "git push", dir), url, "t1", &http.Client{})
		if got.Continue || got.PreToolUse != nil || got.Reason != want {
			t.Errorf("%s: decision = %+v, want a block with the server-down text", name, got)
		}
	}
}

func TestReleaseGuard_NonReleaseMakesNoRequest(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"x"}`, "")

	write := bashEvent("PreToolUse", "git push", dir)
	write.ToolName = "Write"
	for _, ev := range []HookEvent{
		bashEvent("PreToolUse", "ls -la", dir),
		bashEvent("PreToolUse", "git status && git log", dir),
		bashEvent("PreToolUse", "git merge feature", dir), // not on main
		bashEvent("PostToolUse", "git commit -m x", dir),
		bashEvent("PreToolUse", "", dir),
		write,
	} {
		got := releaseGuard(ev, srv.URL, "t1", &http.Client{})
		if !got.Continue || got.PreToolUse != nil {
			t.Errorf("%s %q: decision = %+v, want a plain allow", ev.HookEventName, ev.ToolInput["command"], got)
		}
	}
	if calls.n != 0 {
		t.Fatalf("%d requests, want none", calls.n)
	}
}

func TestReleaseGuard_PostToolUseRecords(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, "", "")

	got := releaseGuard(bashEvent("PostToolUse", "git push origin main", dir), srv.URL, "t1", &http.Client{})

	if !got.Continue || got.PreToolUse != nil {
		t.Fatalf("decision = %+v, want a plain allow", got)
	}
	want := map[string]any{"session_id": "s1", "command": "git push origin main", "kind": "push"}
	if len(calls.records) != 1 {
		t.Fatalf("records = %v, want one", calls.records)
	}
	for k, v := range want {
		if calls.records[0][k] != v {
			t.Errorf("recorded[%q] = %v, want %v", k, calls.records[0][k], v)
		}
	}

	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	if got := releaseGuard(bashEvent("PostToolUse", "git push", dir), down.URL, "t1", &http.Client{}); !got.Continue {
		t.Errorf("server down: decision = %+v, want allow (recording fails open)", got)
	}
}

func TestReleaseGuard_DeployCommandsFromStratusJSON(t *testing.T) {
	dir := releaseEnv(t)
	cfg := `{"release":{"deploy_commands":["make release"]}}`
	if err := os.WriteFile(filepath.Join(dir, ".stratus.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"r"}`, "")

	releaseGuard(bashEvent("PreToolUse", "make release VERSION=1.2.3", t.TempDir()), srv.URL, "t1", &http.Client{})

	if got := calls.checkedKinds(); !reflect.DeepEqual(got, []string{"deploy"}) {
		t.Fatalf("checked = %v, want kind deploy", calls.checked)
	}
}

func TestReleaseGuard_MergeOnMainFromSubdirectory(t *testing.T) {
	releaseEnv(t)
	repo := t.TempDir()
	sub := filepath.Join(repo, "web", "src")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"r"}`, "")

	releaseGuard(bashEvent("PreToolUse", "git merge feature", sub), srv.URL, "t1", &http.Client{})

	if got := calls.checkedKinds(); !reflect.DeepEqual(got, []string{"merge-main"}) {
		t.Fatalf("checked = %v, want kind merge-main", calls.checked)
	}
}

func TestReleaseGuard_GrantDoesNotApproveOtherSegments(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")

	got := releaseGuard(bashEvent("PreToolUse", "git add -A && git commit -m x && git push", dir), srv.URL, "t1", &http.Client{})

	if !got.Continue || got.PreToolUse != nil {
		t.Fatalf("compound command: decision = %+v (%+v), want a plain continue", got, got.PreToolUse)
	}
	if got := calls.checkedKinds(); !reflect.DeepEqual(got, []string{"push"}) {
		t.Errorf("checked = %v, want the push checked", calls.checked)
	}
	got = releaseGuard(bashEvent("PreToolUse", "  git push origin main\n", dir), srv.URL, "t1", &http.Client{})
	if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" {
		t.Errorf("padded push alone: decision = %+v (%+v), want allow", got, got.PreToolUse)
	}
}

func TestReleaseGuard_DeniesStratusDecisionEndpoints(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")
	const want = "Schválenie a povolenia dáva len používateľ: v termináli, cez Remote Control alebo v okne Stratusu."

	for _, mode := range []string{"default", "bypassPermissions"} {
		for _, command := range []string{
			"curl -X POST localhost:41777/api/flows/f1/approve",
			`curl -s http://127.0.0.1:41777/api/waits/w1/decide -d '{"decision":"once"}'`,
			"curl -X POST localhost:41777/api/flows/f1/release-grant -d '{\"kind\":\"push\"}'",
			"curl -X POST localhost:41777/api/waits/w1/answer",
			"curl -X POST localhost:41777/api/waits/w1/release",
		} {
			ev := bashEvent("PreToolUse", command, dir)
			ev.PermissionMode = mode
			ev.AgentType = "general-purpose"
			if got := releaseGuard(ev, srv.URL, "t1", &http.Client{}); got.Continue || got.Reason != want {
				t.Errorf("%s %q: decision = %+v, want a block", mode, command, got)
			}
		}
		for _, command := range []string{
			"curl -s localhost:41777/api/flows",
			"curl -s localhost:41777/api/waits",
			`grep -rn "/api/waits/" ./api ./release`,
			`git commit -m "feat: card calls POST /api/waits/{id}/decide"`,
		} {
			ev := bashEvent("PreToolUse", command, dir)
			ev.PermissionMode = mode
			if got := releaseGuard(ev, srv.URL, "t1", &http.Client{}); !got.Continue || got.PreToolUse != nil {
				t.Errorf("%s %q: decision = %+v, want a plain allow", mode, command, got)
			}
		}
	}
	if n := atomic.LoadInt32(&calls.n); n != 0 {
		t.Fatalf("%d requests to the Stratus API, want none", n)
	}
}

func TestReleaseGuard_SendsEveryKind(t *testing.T) {
	releaseEnv(t)
	repo := mainRepo(t)
	cfg := `{"release":{"deploy_commands":["make release"]}}`
	if err := os.WriteFile(filepath.Join(repo, ".stratus.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", repo)
	srv, calls := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")

	for command, want := range map[string][]string{
		"git merge feature && git push origin main": {"merge-main", "push"},
		"git push && make release":                  {"push", "deploy"},
	} {
		got := releaseGuard(bashEvent("PreToolUse", command, repo), srv.URL, "t1", &http.Client{})
		if kinds := calls.checkedKinds(); !reflect.DeepEqual(kinds, want) {
			t.Errorf("%q: checked kinds = %v, want %v", command, kinds, want)
		}
		if !got.Continue || got.PreToolUse != nil {
			t.Errorf("%q with every kind granted: decision = %+v (%+v), want a plain continue", command, got, got.PreToolUse)
		}
	}
}

func TestReleaseGuard_PostToolUseRecordsEveryKind(t *testing.T) {
	releaseEnv(t)
	repo := mainRepo(t)
	srv, calls := releaseServer(t, "", "")

	releaseGuard(bashEvent("PostToolUse", "git merge feature && git push origin main", repo), srv.URL, "t1", &http.Client{})

	if len(calls.records) != 2 || calls.records[0]["kind"] != "merge-main" || calls.records[1]["kind"] != "push" {
		t.Fatalf("records = %v, want merge-main then push", calls.records)
	}
}

func TestReleaseGuard_ExpansionIsNotTheWholeCommand(t *testing.T) {
	dir := releaseEnv(t)
	srv, _ := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")

	for _, command := range []string{
		"git push origin `git branch --show-current`",
		"git push origin $(git branch --show-current)",
		"GIT_SSH_COMMAND='ssh -i key' git push",
		"git push --receive-pack=<(x) origin",
		"git push origin >(tee log)",
	} {
		got := releaseGuard(bashEvent("PreToolUse", command, dir), srv.URL, "t1", &http.Client{})
		if !got.Continue || got.PreToolUse != nil {
			t.Errorf("%q: decision = %+v (%+v), want a plain continue", command, got, got.PreToolUse)
		}
	}
}

func TestReleaseGuard_GrantAllowsOnlyAPlainCommand(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")

	for _, command := range []string{
		"env GIT_SSH_COMMAND=x git push",
		"git -c core.sshCommand=x push",
		"git --config-env=core.sshCommand=E push",
		"git push --receive-pack=x origin",
		"git push --exec=x origin",
		"sudo git push",
		"time -p git push",
	} {
		got := releaseGuard(bashEvent("PreToolUse", command, dir), srv.URL, "t1", &http.Client{})
		if !got.Continue || got.PreToolUse != nil {
			t.Errorf("%q with a push grant: decision = %+v (%+v), want a plain continue", command, got, got.PreToolUse)
		}
		if kinds := calls.checkedKinds(); !reflect.DeepEqual(kinds, []string{"push"}) {
			t.Errorf("%q: checked kinds = %v, want the push checked", command, kinds)
		}
	}
	got := releaseGuard(bashEvent("PreToolUse", "git push origin main", dir), srv.URL, "t1", &http.Client{})
	if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" {
		t.Errorf("git push origin main: decision = %+v (%+v), want allow", got, got.PreToolUse)
	}
}

func TestReleaseGuard_DefersToRuleTwo(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, holdW1, `{"decision":"once","released":false}`)

	for _, agent := range []string{"kontrola", "diagnostika", "navrh-a-plan"} {
		ev := bashEvent("PreToolUse", "git push origin main", dir)
		ev.AgentType = agent
		if denied := PhaseGuard(ev); denied.Continue {
			t.Fatalf("%s: phase_guard lets git push through, so release_guard may not defer", agent)
		}
		if got := releaseGuard(ev, srv.URL, "t1", &http.Client{}); !got.Continue || got.PreToolUse != nil {
			t.Errorf("%s git push: decision = %+v (%+v), want a plain continue (phase_guard denies it)", agent, got, got.PreToolUse)
		}
	}
	if n := atomic.LoadInt32(&calls.n); n != 0 {
		t.Fatalf("%d requests to the Stratus API, want none", n)
	}

	// Rule 2 lets a pull request merge through, so rule 3 still holds it.
	ev := bashEvent("PreToolUse", "gh pr merge 3", dir)
	ev.AgentType = "kontrola"
	if got := releaseGuard(ev, srv.URL, "t1", &http.Client{}); got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" {
		t.Errorf("kontrola gh pr merge: decision = %+v (%+v), want the hold's once", got, got.PreToolUse)
	}
	if calls.awaited != "/api/waits/w1/await" {
		t.Errorf("kontrola gh pr merge was not held for the window")
	}
}

// featureRepo returns a repository whose feature branch is checked out.
func featureRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestReleaseGuard_MergeIntoMainFromAnotherCheckout(t *testing.T) {
	releaseEnv(t)
	main, feature := mainRepo(t), featureRepo(t)
	home := t.TempDir()
	if err := os.Symlink(main, filepath.Join(home, "main")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	rel, err := filepath.Rel(feature, main)
	if err != nil {
		t.Fatal(err)
	}
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"r"}`, "")

	for _, command := range []string{
		"cd " + main + " && git merge feature",
		"git -C " + main + " merge feature",
		"cd " + rel + " && git merge feature",
		"cd ~/main && git merge feature",
	} {
		calls.checked = nil
		releaseGuard(bashEvent("PreToolUse", command, feature), srv.URL, "t1", &http.Client{})
		if got := calls.checkedKinds(); !reflect.DeepEqual(got, []string{"merge-main"}) {
			t.Errorf("%q from a feature worktree: checked kinds = %v, want merge-main", command, got)
		}
	}
	before := atomic.LoadInt32(&calls.n)
	releaseGuard(bashEvent("PreToolUse", "git -C "+feature+" merge x", main), srv.URL, "t1", &http.Client{})
	if n := atomic.LoadInt32(&calls.n); n != before {
		t.Errorf("git -C <feature worktree> merge from the main checkout: %d requests, want none", n-before)
	}
}

// The final review's probe: the Koordinátor, in its linked worktree on flow/flow-a, merges into
// the main checkout named in every way the finishing skill or a model writes it.
func TestReleaseGuard_MergeIntoMainFromTheCoordinatorWorktree(t *testing.T) {
	releaseEnv(t)
	root := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(root, "init", "-q", "-b", "main")
	git(root, "config", "user.email", "t@example.com")
	git(root, "config", "user.name", "Test")
	git(root, "config", "commit.gpgsign", "false")
	git(root, "commit", "-q", "--allow-empty", "-m", "init")
	wt := filepath.Join(root, ".stratus", "worktrees", "flow-a")
	git(root, "worktree", "add", "-q", "-b", "flow/flow-a", wt)
	t.Setenv("STRATUS_PROJECT_ROOT", root)
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"r"}`, "")

	const mainRoot = `MAIN_ROOT=$(git -C "$(git rev-parse --git-common-dir)/.." rev-parse --show-toplevel); `
	for _, command := range []string{
		`cd "$STRATUS_PROJECT_ROOT" && git merge flow/flow-a`,
		"git -C " + root + " merge flow/flow-a",
		"cd ../../.. && git merge flow/flow-a",
		`cd "$MAIN_ROOT" && git checkout main && git merge flow/flow-a`,
		mainRoot + `cd "$MAIN_ROOT" && git merge flow/flow-a`,
		mainRoot + `git -C "$MAIN_ROOT" merge flow/flow-a`,
	} {
		calls.checked = nil
		releaseGuard(bashEvent("PreToolUse", command, wt), srv.URL, "t1", &http.Client{})
		if got := calls.checkedKinds(); !reflect.DeepEqual(got, []string{"merge-main"}) {
			t.Errorf("%q from the coordinator's worktree: checked kinds = %v, want merge-main", command, got)
		}
	}
	before := atomic.LoadInt32(&calls.n)
	releaseGuard(bashEvent("PreToolUse", "git merge feature/x", wt), srv.URL, "t1", &http.Client{})
	if n := atomic.LoadInt32(&calls.n); n != before {
		t.Errorf("a merge into the worktree's own branch: %d requests, want none", n-before)
	}
}

func TestReleaseGuard_SendsTheReleaseSegments(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"r"}`, "")

	releaseGuard(bashEvent("PreToolUse", "git add -A && git commit -m x && git push origin HEAD:main --force", dir), srv.URL, "t1", &http.Client{})

	calls.mu.Lock()
	defer calls.mu.Unlock()
	if got, _ := calls.checked["release_segments"].([]any); len(got) != 1 || got[0] != "git push origin HEAD:main --force" {
		t.Fatalf("release_segments = %v, want the push segment", calls.checked["release_segments"])
	}
}

func TestReleaseGuard_ErrorStatusNamesServerError(t *testing.T) {
	dir := releaseEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"load flow failed"}`))
	}))
	t.Cleanup(srv.Close)

	got := releaseGuard(bashEvent("PreToolUse", "git push", dir), srv.URL, "t1", &http.Client{})

	want := "Stratus server neodpovedá, preto push čaká. Spusti server (stratus serve) a príkaz zopakuj. (load flow failed)"
	if got.Continue || got.Reason != want {
		t.Fatalf("decision = %+v, want a block with the server-down text and the error", got)
	}
}

func TestDeployEntries_FromProjectRootEnv(t *testing.T) {
	releaseEnv(t)
	// A coordinator works in a worktree nested in the project root, with no .stratus.json of
	// its own; CLAUDE_PROJECT_DIR is the worktree.
	root := t.TempDir()
	worktree := filepath.Join(root, ".stratus", "worktrees", "f1")
	if err := os.MkdirAll(filepath.Join(worktree, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeDeployEntries(t, root, "make release")
	elsewhere := t.TempDir()
	writeDeployEntries(t, elsewhere, "./other-deploy.sh")
	t.Setenv("CLAUDE_PROJECT_DIR", worktree)

	t.Setenv("STRATUS_PROJECT_ROOT", root)
	for _, cwd := range []string{worktree, filepath.Join(worktree, "web"), elsewhere} {
		if got := deployEntries(cwd); !reflect.DeepEqual(got, []string{"make release"}) {
			t.Errorf("STRATUS_PROJECT_ROOT set, cwd %s: entries = %v, want the project root's", cwd, got)
		}
	}
	srv, calls := releaseServer(t, `{"decision":"ask","reason":"r"}`, "")
	releaseGuard(bashEvent("PreToolUse", "make release VERSION=1.2.3", worktree), srv.URL, "t1", &http.Client{})
	if got := calls.checkedKinds(); !reflect.DeepEqual(got, []string{"deploy"}) {
		t.Errorf("deploy from the coordinator's worktree: checked kinds = %v, want deploy", got)
	}

	// Without it: the nearest .stratus.json up from cwd, then CLAUDE_PROJECT_DIR's.
	t.Setenv("STRATUS_PROJECT_ROOT", "")
	t.Setenv("CLAUDE_PROJECT_DIR", elsewhere)
	if got := deployEntries(filepath.Join(worktree, "web")); !reflect.DeepEqual(got, []string{"make release"}) {
		t.Errorf("nested in the project: entries = %v, want the nearest .stratus.json's", got)
	}
	if got := deployEntries(t.TempDir()); !reflect.DeepEqual(got, []string{"./other-deploy.sh"}) {
		t.Errorf("no .stratus.json up from cwd: entries = %v, want CLAUDE_PROJECT_DIR's", got)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	if got := deployEntries(t.TempDir()); got != nil {
		t.Errorf("no .stratus.json anywhere: entries = %v, want none", got)
	}
}

func TestReleaseGuard_GrantRejectsRedirect(t *testing.T) {
	dir := releaseEnv(t)
	srv, calls := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")

	for _, command := range []string{
		"git push origin main > ~/.bashrc",
		"git push origin main >> ~/.bashrc",
		"git push origin main>~/.bashrc",
		"git push origin main 2> err.log",
		"git push origin main &> out.log",
		"git push origin main < input",
		"git push origin main <<< x",
		"git push origin main > /dev/null/../../tmp/x",
		"gh pr merge 3 > notes.md",
	} {
		calls.checked = nil
		got := releaseGuard(bashEvent("PreToolUse", command, dir), srv.URL, "t1", &http.Client{})
		if !got.Continue || got.PreToolUse != nil {
			t.Errorf("%q with a grant: decision = %+v (%+v), want a plain continue", command, got, got.PreToolUse)
		}
		if kinds := calls.checkedKinds(); len(kinds) != 1 {
			t.Errorf("%q: checked kinds = %v, want the release checked", command, kinds)
		}
	}
	for _, command := range []string{
		"git push origin main 2>&1",
		"git push origin main >/dev/null",
		"git push origin main 2>/dev/null",
		"git push origin main > /dev/null 2>&1",
		"gh pr merge 3 2>&1",
	} {
		got := releaseGuard(bashEvent("PreToolUse", command, dir), srv.URL, "t1", &http.Client{})
		if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" {
			t.Errorf("%q with a grant: decision = %+v (%+v), want allow", command, got, got.PreToolUse)
		}
	}
}

func TestReleaseGuard_DeployGrantRejectsFileArgs(t *testing.T) {
	dir := releaseEnv(t)
	writeDeployEntries(t, dir, "make release")
	srv, calls := releaseServer(t, `{"decision":"allow","reason":"","wait_id":""}`, "")

	for _, command := range []string{
		"make release -f x.mk",
		"make release -fx.mk",
		"make release --file=x.mk",
		"make release --makefile x.mk",
		"make release -C /tmp/other",
		"make release --directory=/tmp/other",
		"make release --eval 'x: ; touch y'",
		"make release -E 'x: ; touch y'",
		"make release SHELL=/tmp/sh",
		"make release VERSION=1.2.3",
	} {
		calls.checked = nil
		got := releaseGuard(bashEvent("PreToolUse", command, dir), srv.URL, "t1", &http.Client{})
		if !got.Continue || got.PreToolUse != nil {
			t.Errorf("%q with a deploy grant: decision = %+v (%+v), want a plain continue", command, got, got.PreToolUse)
		}
		if kinds := calls.checkedKinds(); !reflect.DeepEqual(kinds, []string{"deploy"}) {
			t.Errorf("%q: checked kinds = %v, want deploy", command, kinds)
		}
	}
	for _, command := range []string{"make release", "make release -j4"} {
		got := releaseGuard(bashEvent("PreToolUse", command, dir), srv.URL, "t1", &http.Client{})
		if got.PreToolUse == nil || got.PreToolUse.PermissionDecision != "allow" {
			t.Errorf("%q with a deploy grant: decision = %+v (%+v), want allow", command, got, got.PreToolUse)
		}
	}
}
