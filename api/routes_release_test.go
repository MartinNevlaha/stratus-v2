package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/release"
	"github.com/MartinNevlaha/stratus-v2/waits"
)

// releaseTestServer is waitsTestServer with the release routes on the mux as well.
func releaseTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	s, _ := waitsTestServer(t)
	mux := http.NewServeMux()
	s.registerWaitsRoutes(mux)
	s.registerReleaseRoutes(mux)
	return s, mux
}

type releaseVerdict struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	WaitID   string `json:"wait_id"`
}

func releaseCheckBody(session, kind, mode string) string {
	return releaseCheckKinds(session, mode, "git push origin main", kind)
}

// releaseCheckKinds is the check body of a command that holds the given kinds.
func releaseCheckKinds(session, mode, command string, kinds ...string) string {
	quoted := make([]string, len(kinds))
	for i, k := range kinds {
		quoted[i] = `"` + k + `"`
	}
	return `{"session_id":"` + session + `","agent_id":"a1","terminal_id":"t1","command":"` + command +
		`","kinds":[` + strings.Join(quoted, ",") + `],"permission_mode":"` + mode + `"}`
}

func checkRelease(t *testing.T, h http.Handler, body string) releaseVerdict {
	t.Helper()
	w := doWait(h, "POST", "/api/release/check", body)
	if w.Code != http.StatusOK {
		t.Fatalf("check = %d %s", w.Code, w.Body.String())
	}
	var v releaseVerdict
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	return v
}

func startFlow(t *testing.T, s *Server, title, session string) *flow.Flow {
	t.Helper()
	f, err := s.flows.Start(flow.StartInput{Title: title, Reason: "r", SessionID: session, Steps: []string{"plan"}})
	if err != nil {
		t.Fatalf("start flow: %v", err)
	}
	return f
}

// awaitWait starts GET /api/waits/{id}/await and returns its result channel.
func awaitWait(h http.Handler, id string) <-chan waits.Result {
	ch := make(chan waits.Result, 1)
	go func() {
		w := doWait(h, "GET", "/api/waits/"+id+"/await", "")
		var res waits.Result
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		ch <- res
	}()
	return ch
}

func recvResult(t *testing.T, ch <-chan waits.Result) waits.Result {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(3 * time.Second):
		t.Fatal("await did not return")
		return waits.Result{}
	}
}

func TestReleaseCheck_AskByDefault(t *testing.T) {
	s, h := releaseTestServer(t)
	for _, mode := range []string{"default", "acceptEdits", "auto", "plan", ""} {
		v := checkRelease(t, h, releaseCheckBody("s1", "push", mode))
		want := "Stratus, pravidlo 3: push potrebuje tvoj súhlas. Povoľ to tu v termináli alebo cez Remote Control."
		if v.Decision != "ask" || v.Reason != want || v.WaitID != "" {
			t.Errorf("mode %q: verdict = %+v, want ask with the rule 3 text", mode, v)
		}
	}
	v := checkRelease(t, h, releaseCheckBody("s1", "merge-main", "default"))
	if v.Reason != "Stratus, pravidlo 3: zlúčenie do hlavnej vetvy potrebuje tvoj súhlas. Povoľ to tu v termináli alebo cez Remote Control." {
		t.Errorf("merge-main reason = %q", v.Reason)
	}
	if n := len(s.waits.List()); n != 0 {
		t.Errorf("asking opened %d waits, want none", n)
	}
}

func TestReleaseCheck_InvalidInput400(t *testing.T) {
	_, h := releaseTestServer(t)
	for name, body := range map[string]string{
		"unknown kind": releaseCheckBody("s1", "rebase", "default"),
		"no session":   releaseCheckBody("", "push", "default"),
		"no command":   `{"session_id":"s1","command":"  ","kinds":["push"]}`,
		"no kinds":     `{"session_id":"s1","command":"git push","kinds":[]}`,
		"one bad kind": releaseCheckKinds("s1", "default", "git push", "push", "rebase"),
		"bad json":     `{`,
	} {
		if w := doWait(h, "POST", "/api/release/check", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, w.Code, w.Body.String())
		}
	}
}

func TestReleaseCheck_AllowWithFlowGrant(t *testing.T) {
	s, h := releaseTestServer(t)
	f := startFlow(t, s, "Vydanie", "s1")
	if v := checkRelease(t, h, releaseCheckBody("s1", "push", "default")); v.Decision != "ask" {
		t.Fatalf("before the grant: %+v, want ask", v)
	}
	if _, err := s.flows.GrantRelease(f.ID, release.Deploy); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"default", "bypassPermissions"} {
		if v := checkRelease(t, h, releaseCheckBody("s1", "deploy", mode)); v.Decision != "allow" || v.WaitID != "" {
			t.Errorf("mode %q with a grant: %+v, want allow", mode, v)
		}
	}
	if v := checkRelease(t, h, releaseCheckBody("s1", "push", "default")); v.Decision != "ask" {
		t.Errorf("push with only a deploy grant: %+v, want ask", v)
	}
	if v := checkRelease(t, h, releaseCheckBody("other", "push", "default")); v.Decision != "ask" {
		t.Errorf("another session: %+v, want ask", v)
	}
	if n := len(s.waits.List()); n != 0 {
		t.Errorf("allowing opened %d waits, want none", n)
	}
}

func TestReleaseCheck_HoldInBypassMode(t *testing.T) {
	s, h := releaseTestServer(t)
	startFlow(t, s, "Vydanie verzie", "s1")

	v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))
	if v.Decision != "hold" || v.WaitID == "" {
		t.Fatalf("verdict = %+v, want hold with a wait id", v)
	}
	var out struct {
		Waits []waits.Wait `json:"waits"`
	}
	if err := json.Unmarshal(doWait(h, "GET", "/api/waits", "").Body.Bytes(), &out); err != nil || len(out.Waits) != 1 {
		t.Fatalf("waits = %+v, %v", out, err)
	}
	w := out.Waits[0]
	if w.ID != v.WaitID || w.Kind != waits.KindRelease || w.State != waits.StateHeld || w.ReleaseKind != "push" ||
		w.Command != "git push origin main" || w.FlowTitle != "Vydanie verzie" || w.TerminalID != "t1" || w.AgentID != "a1" {
		t.Errorf("wait = %+v", w)
	}
}

func TestReleaseCheck_HoldWithoutWindowReleasesAfterTheGrace(t *testing.T) {
	s, h := releaseTestServer(t)
	s.awaitCheck = 10 * time.Millisecond
	var checks atomic.Int32
	s.clientCount = func() int { checks.Add(1); return 0 }
	v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))

	res := recvResult(t, awaitWait(h, v.WaitID))

	if !res.Released || res.TimedOut || res.Decision != "" {
		t.Fatalf("result = %+v, want released for want of a window", res)
	}
	if n := checks.Load(); n != awaitClientMisses {
		t.Errorf("released after %d checks without a window, want %d in a row", n, awaitClientMisses)
	}
}

func TestReleaseCheck_HoldSurvivesAWindowReload(t *testing.T) {
	s, h := releaseTestServer(t)
	s.awaitCheck = 10 * time.Millisecond
	var checks atomic.Int32
	s.clientCount = func() int {
		n := checks.Add(1)
		if n >= 2 && n <= awaitClientMisses { // the window reloads: one check short of the grace
			return 0
		}
		return 1
	}
	v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))
	ch := awaitWait(h, v.WaitID)

	for deadline := time.Now().Add(3 * time.Second); checks.Load() < 3*awaitClientMisses; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d window checks within 3 s, want %d", checks.Load(), 3*awaitClientMisses)
		}
	}
	select {
	case res := <-ch:
		t.Fatalf("the hold ended during a reload: %+v", res)
	default:
	}
	if w := doWait(h, "POST", "/api/waits/"+v.WaitID+"/decide", `{"decision":"once"}`); w.Code != http.StatusOK {
		t.Fatalf("decide after the reload = %d %s", w.Code, w.Body.String())
	}
	if res := recvResult(t, ch); res.Decision != "once" || res.Released {
		t.Fatalf("result = %+v, want decision once", res)
	}
}

func TestHandleAwaitWait_NoWindowGraceIsFiveSeconds(t *testing.T) {
	if grace := awaitClientMisses * awaitClientCheck; grace != 5*time.Second {
		t.Fatalf("no-window grace = %v, want 5s", grace)
	}
}

func TestHandleAwaitWait_ReleaseHoldIgnoresQuestionWait(t *testing.T) {
	s, h := releaseTestServer(t)
	s.cfg.Questions.WaitSeconds = 0 // questions are never held; release commands still are
	s.clientCount = func() int { return 1 }
	v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))

	ch := awaitWait(h, v.WaitID)
	time.Sleep(100 * time.Millisecond)
	if w := doWait(h, "POST", "/api/waits/"+v.WaitID+"/decide", `{"decision":"once"}`); w.Code != http.StatusOK {
		t.Fatalf("decide = %d %s", w.Code, w.Body.String())
	}
	if res := recvResult(t, ch); res.Decision != "once" || res.Released {
		t.Fatalf("result = %+v, want decision once", res)
	}
}

func TestWaitsDecide_FlowGrantsTheFlow(t *testing.T) {
	s, h := releaseTestServer(t)
	s.clientCount = func() int { return 1 }
	f := startFlow(t, s, "Vydanie", "s1")
	v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))

	ch := awaitWait(h, v.WaitID)
	w := doWait(h, "POST", "/api/waits/"+v.WaitID+"/decide", `{"decision":"flow"}`)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"ok":true}` {
		t.Fatalf("decide = %d %s", w.Code, w.Body.String())
	}
	if res := recvResult(t, ch); res.Decision != "flow" {
		t.Fatalf("result = %+v, want decision flow", res)
	}
	got, err := s.flows.Get(f.ID)
	if _, ok := got.ReleaseGrants[release.Push]; err != nil || !ok || len(got.ReleaseGrants) != 1 {
		t.Fatalf("flow grants = %+v, %v, want push only", got.ReleaseGrants, err)
	}
	if v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions")); v.Decision != "allow" {
		t.Errorf("push after the grant: %+v, want allow", v)
	}
	if v := checkRelease(t, h, releaseCheckBody("s1", "deploy", "default")); v.Decision != "ask" {
		t.Errorf("deploy after a push grant: %+v, want ask", v)
	}
}

func TestWaitsDecide_InvalidDecision400(t *testing.T) {
	s, h := releaseTestServer(t)
	v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions")) // no flow
	q := openQuestion(t, h, oneQuestion)
	listenHub(s.hub)
	held := openQuestion(t, h, oneQuestion)

	for name, c := range map[string]struct {
		id, body string
		code     int
	}{
		"unknown decision":    {v.WaitID, `{"decision":"maybe"}`, http.StatusBadRequest},
		"bad json":            {v.WaitID, `{`, http.StatusBadRequest},
		"unknown wait":        {"nope", `{"decision":"once"}`, http.StatusNotFound},
		"flow without a flow": {v.WaitID, `{"decision":"flow"}`, http.StatusConflict},
		"question wait":       {held.ID, `{"decision":"once"}`, http.StatusBadRequest},
		"question flow":       {held.ID, `{"decision":"flow"}`, http.StatusBadRequest},
		"terminal question":   {q.ID, `{"decision":"once"}`, http.StatusBadRequest},
	} {
		if w := doWait(h, "POST", "/api/waits/"+c.id+"/decide", c.body); w.Code != c.code {
			t.Errorf("%s = %d %s, want %d", name, w.Code, w.Body.String(), c.code)
		}
	}
	if w, ok := s.waits.Get(v.WaitID); !ok || w.State != waits.StateHeld {
		t.Fatalf("after the rejected decisions the wait is %+v (%v), want still held", w, ok)
	}
	if w := doWait(h, "POST", "/api/waits/"+v.WaitID+"/decide", `{"decision":"deny"}`); w.Code != http.StatusOK {
		t.Fatalf("deny = %d %s", w.Code, w.Body.String())
	}
	if w := doWait(h, "POST", "/api/waits/"+v.WaitID+"/decide", `{"decision":"once"}`); w.Code != http.StatusConflict {
		t.Errorf("second decision = %d %s, want 409", w.Code, w.Body.String())
	}
}

func TestWaitsDecide_FailedDecideGrantsNothing(t *testing.T) {
	s, h := releaseTestServer(t)
	f := startFlow(t, s, "Vydanie", "s1")
	decided := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))
	if w := doWait(h, "POST", "/api/waits/"+decided.WaitID+"/decide", `{"decision":"once"}`); w.Code != http.StatusOK {
		t.Fatalf("once = %d %s", w.Code, w.Body.String())
	}
	released := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))
	if err := s.waits.Release(released.WaitID); err != nil {
		t.Fatal(err)
	}

	for name, id := range map[string]string{"decided": decided.WaitID, "released": released.WaitID} {
		if w := doWait(h, "POST", "/api/waits/"+id+"/decide", `{"decision":"flow"}`); w.Code != http.StatusConflict {
			t.Errorf("%s: flow = %d %s, want 409", name, w.Code, w.Body.String())
		}
	}
	if w := doWait(h, "POST", "/api/waits/nope/decide", `{"decision":"flow"}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown wait: flow = %d, want 404", w.Code)
	}
	if got, err := s.flows.Get(f.ID); err != nil || len(got.ReleaseGrants) != 0 {
		t.Fatalf("flow grants = %+v (%v), want none after refused decisions", got.ReleaseGrants, err)
	}
}

func TestWaitsDecide_FlowOnEndedFlowAllowsOnce(t *testing.T) {
	s, h := releaseTestServer(t)
	s.clientCount = func() int { return 1 }
	f := startFlow(t, s, "Vydanie", "s1")
	v := checkRelease(t, h, releaseCheckBody("s1", "push", "bypassPermissions"))
	if _, err := s.flows.Close(f.ID); err != nil {
		t.Fatal(err)
	}

	ch := awaitWait(h, v.WaitID)
	w := doWait(h, "POST", "/api/waits/"+v.WaitID+"/decide", `{"decision":"flow"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "allowed once") {
		t.Fatalf("decide = %d %s, want 409 saying the command is allowed once", w.Code, w.Body.String())
	}
	if res := recvResult(t, ch); res.Decision != "flow" {
		t.Fatalf("result = %+v, want decision flow (the hook allows this one command)", res)
	}
	if got, err := s.flows.Get(f.ID); err != nil || len(got.ReleaseGrants) != 0 {
		t.Errorf("ended flow got a grant: %+v (%v)", got.ReleaseGrants, err)
	}
}

func TestReleaseGrant_EndedFlow409(t *testing.T) {
	s, h := releaseTestServer(t)
	f := startFlow(t, s, "Vydanie", "s1")

	for name, body := range map[string]string{
		"unknown kind": `{"kind":"rebase"}`,
		"no kind":      `{}`,
		"no body":      ``,
	} {
		if w := doWait(h, "POST", "/api/flows/"+f.ID+"/release-grant", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, w.Code, w.Body.String())
		}
	}
	w := doWait(h, "POST", "/api/flows/"+f.ID+"/release-grant", `{"kind":"merge-main"}`)
	var got flow.Flow
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("grant = %d %s", w.Code, w.Body.String())
	}
	if _, ok := got.ReleaseGrants[release.MergeMain]; !ok || len(got.ReleaseGrants) != 1 {
		t.Fatalf("grants = %+v, want merge-main only", got.ReleaseGrants)
	}
	if v := checkRelease(t, h, releaseCheckBody("s1", "merge-main", "default")); v.Decision != "allow" {
		t.Errorf("merge-main after its grant: %+v, want allow", v)
	}
	if _, err := s.flows.Close(f.ID); err != nil {
		t.Fatal(err)
	}
	if w := doWait(h, "POST", "/api/flows/"+f.ID+"/release-grant", `{"kind":"push"}`); w.Code != http.StatusConflict {
		t.Errorf("ended flow = %d %s, want 409", w.Code, w.Body.String())
	}
	if w := doWait(h, "POST", "/api/flows/nope/release-grant", `{"kind":"push"}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown flow = %d, want 404", w.Code)
	}
}

func TestReleaseRecord_WritesHistory(t *testing.T) {
	s, h := releaseTestServer(t)
	f := startFlow(t, s, "Vydanie", "s1")

	w := doWait(h, "POST", "/api/release/record", `{"session_id":"s1","command":"git push origin main","kind":"push"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("record = %d %s", w.Code, w.Body.String())
	}
	got, err := s.flows.Get(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.History[len(got.History)-1]
	if last.Change != "Pravidlo 3: push – hotovo" || last.Reason != "git push origin main" {
		t.Errorf("history = %+v", last)
	}
	if w := doWait(h, "POST", "/api/release/record", `{"session_id":"other","command":"git push","kind":"push"}`); w.Code != http.StatusOK {
		t.Errorf("session without a flow = %d %s, want 200", w.Code, w.Body.String())
	}
	for name, body := range map[string]string{
		"unknown kind": `{"session_id":"s1","command":"git push","kind":"x"}`,
		"no session":   `{"command":"git push","kind":"push"}`,
		"bad json":     `{`,
	} {
		if w := doWait(h, "POST", "/api/release/record", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, w.Code)
		}
	}
}

// onMain makes the server's project a checkout of main.
func onMain(t *testing.T, s *Server) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(s.projectRoot, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.projectRoot, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// openPermission posts a permission request of session s1 and returns its wait.
func openPermission(t *testing.T, s *Server, h http.Handler, tool, detail, command string) waits.Wait {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"session_id": "s1", "tool_name": tool, "detail": detail, "command": command})
	w := doWait(h, "POST", "/api/waits/permissions", string(body))
	var out struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("open permission = %d %s", w.Code, w.Body.String())
	}
	got, ok := s.waits.Get(out.ID)
	if !ok {
		t.Fatalf("permission wait %s is not open", out.ID)
	}
	return got
}

func TestPermissionWait_GetsReleaseKind(t *testing.T) {
	s, h := releaseTestServer(t)
	s.cfg.Release.DeployCommands = []string{"make release"}
	onMain(t, s)
	for _, c := range []struct{ tool, command, want string }{
		{"Bash", "git push origin feature", "push"},
		{"Bash", "git merge feature", "merge-main"},
		{"Bash", "make release VERSION=1", "deploy"},
		{"Bash", "ls -la", ""},
		{"Write", "git push", ""},
	} {
		got := openPermission(t, s, h, c.tool, c.command, c.command)
		if got.ReleaseKind != c.want {
			t.Errorf("%s %q: release kind = %q, want %q", c.tool, c.command, got.ReleaseKind, c.want)
		}
	}
}

// gitOrFail runs git in dir and fails the test on error.
func gitOrFail(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := runGit(dir, args...); err != nil {
		t.Fatalf("in %s: %v", dir, err)
	}
}

func TestOpenPermission_ResolvesBranchesInSessionCwd(t *testing.T) {
	t.Setenv("STRATUS_PROJECT_ROOT", "")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	s, h := releaseTestServer(t)
	// The project root is on main; a coordinator's linked worktree inside it is on flow/f1.
	root := s.projectRoot
	gitOrFail(t, root, "init", "-q", "-b", "main")
	gitOrFail(t, root, "-c", "user.email=t@example.com", "-c", "user.name=Test", "-c", "commit.gpgsign=false",
		"commit", "-q", "--allow-empty", "-m", "init")
	worktree := filepath.Join(root, ".stratus", "worktrees", "f1")
	gitOrFail(t, root, "worktree", "add", "-q", "-b", "flow/f1", worktree)
	if err := os.MkdirAll(filepath.Join(worktree, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	gitOrFail(t, outside, "init", "-q", "-b", "feature")

	for _, c := range []struct{ name, cwd, want string }{
		{"the coordinator's worktree", worktree, ""},
		{"a subdirectory of the worktree", filepath.Join(worktree, "web"), ""},
		{"the project root", root, "merge-main"},
		{"a repository outside the root", outside, "merge-main"},
		{"a path that climbs out of the root", worktree + "/../../../..", "merge-main"},
		{"a relative path", ".stratus/worktrees/f1", "merge-main"},
		{"no cwd", "", "merge-main"},
	} {
		body, _ := json.Marshal(map[string]string{"session_id": "s1", "tool_name": "Bash",
			"detail": "git merge feature", "command": "git merge feature", "cwd": c.cwd})
		w := doWait(h, "POST", "/api/waits/permissions", string(body))
		var out struct{ ID string }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusCreated {
			t.Fatalf("%s: open permission = %d %s", c.name, w.Code, w.Body.String())
		}
		got, _ := s.waits.Get(out.ID)
		if kinds := strings.Join(got.ReleaseKinds, ","); got.ReleaseKind != c.want || kinds != c.want {
			t.Errorf("%s (cwd %q): release kind = %q, kinds = %q; want %q", c.name, c.cwd, got.ReleaseKind, kinds, c.want)
		}
	}
}

func TestPermissionWait_DetectsKindPastTheSummaryCut(t *testing.T) {
	s, h := releaseTestServer(t)
	command := strings.Repeat("echo krok; ", 26) + "git push origin feature"
	if len(command) < 300 {
		t.Fatalf("command has %d characters, want at least 300", len(command))
	}
	got := openPermission(t, s, h, "Bash", command[:160], command)
	if got.ReleaseKind != "push" || strings.Join(got.ReleaseKinds, ",") != "push" {
		t.Errorf("release kind = %q, kinds %v; want push from the full command", got.ReleaseKind, got.ReleaseKinds)
	}
}

func TestPermissionWait_ReleaseKindIsFirstNotGranted(t *testing.T) {
	s, h := releaseTestServer(t)
	onMain(t, s)
	f := startFlow(t, s, "Vydanie", "s1")
	if _, err := s.flows.GrantRelease(f.ID, release.MergeMain); err != nil {
		t.Fatal(err)
	}
	const command = "git merge feature && git push origin main"
	got := openPermission(t, s, h, "Bash", command, command)
	if got.ReleaseKind != "push" || strings.Join(got.ReleaseKinds, ",") != "merge-main,push" {
		t.Errorf("merge granted: release kind = %q, kinds %v; want push of merge-main,push", got.ReleaseKind, got.ReleaseKinds)
	}
	if _, err := s.flows.GrantRelease(f.ID, release.Push); err != nil {
		t.Fatal(err)
	}
	got = openPermission(t, s, h, "Bash", command, command)
	if got.ReleaseKind != "" || strings.Join(got.ReleaseKinds, ",") != "merge-main,push" {
		t.Errorf("all granted: release kind = %q, kinds %v; want no kind to grant", got.ReleaseKind, got.ReleaseKinds)
	}
}

func putRelease(s *Server, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.handlePutReleaseConfig(w, httptest.NewRequest(http.MethodPut, "/api/config/release", strings.NewReader(body)))
	return w
}

func TestConfigRelease_Validation(t *testing.T) {
	s := newConfigTestServer(t)
	w := httptest.NewRecorder()
	s.handleGetReleaseConfig(w, httptest.NewRequest(http.MethodGet, "/api/config/release", nil))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"deploy_commands":[]}` {
		t.Fatalf("get default = %d %s", w.Code, w.Body.String())
	}

	entries := make([]string, 21)
	for i := range entries {
		entries[i] = `"make release"`
	}
	for name, body := range map[string]string{
		"21 entries":   `{"deploy_commands":[` + strings.Join(entries, ",") + `]}`,
		"201 chars":    `{"deploy_commands":["` + strings.Repeat("a", 201) + `"]}`,
		"newline":      `{"deploy_commands":["make\nrelease"]}`,
		"blank":        `{"deploy_commands":["  "]}`,
		"missing":      `{}`,
		"null":         `{"deploy_commands":null}`,
		"not a list":   `{"deploy_commands":"make release"}`,
		"invalid json": `{`,
	} {
		w := putRelease(s, body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "error") {
			t.Errorf("%s = %d %s, want 400 with a message", name, w.Code, w.Body.String())
		}
		if len(s.cfg.Release.DeployCommands) != 0 {
			t.Fatalf("%s changed deploy_commands to %v", name, s.cfg.Release.DeployCommands)
		}
	}
	if w := putRelease(s, `{}`); !strings.Contains(w.Body.String(), "deploy_commands is required") {
		t.Errorf("missing field message = %s", w.Body.String())
	}

	w = putRelease(s, `{"deploy_commands":["make release","kubectl apply -f deploy/"]}`)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"deploy_commands":["make release","kubectl apply -f deploy/"]}` {
		t.Fatalf("put = %d %s", w.Code, w.Body.String())
	}
	saved, err := os.ReadFile(filepath.Join(s.projectRoot, ".stratus.json"))
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	var onDisk config.Config
	if err := json.Unmarshal(saved, &onDisk); err != nil || len(onDisk.Release.DeployCommands) != 2 {
		t.Errorf("saved deploy_commands = %v (%v), want 2", onDisk.Release.DeployCommands, err)
	}
	if w := putRelease(s, `{"deploy_commands":[]}`); w.Code != http.StatusOK || len(s.cfg.Release.DeployCommands) != 0 {
		t.Errorf("clear = %d %s, in memory %v", w.Code, w.Body.String(), s.cfg.Release.DeployCommands)
	}
}

func TestReleaseCheck_EveryKindMustBeGranted(t *testing.T) {
	s, h := releaseTestServer(t)
	f := startFlow(t, s, "Vydanie", "s1")
	merge := releaseCheckKinds("s1", "default", "git merge feature && git push origin main", "merge-main", "push")
	if _, err := s.flows.GrantRelease(f.ID, release.MergeMain); err != nil {
		t.Fatal(err)
	}

	v := checkRelease(t, h, merge)
	want := "Stratus, pravidlo 3: zlúčenie do hlavnej vetvy a push potrebujú tvoj súhlas. Povoľ to tu v termináli alebo cez Remote Control."
	if v.Decision != "ask" || v.Reason != want {
		t.Errorf("merge granted, push not: %+v, want ask naming both", v)
	}
	held := checkRelease(t, h, strings.Replace(merge, `"default"`, `"bypassPermissions"`, 1))
	wait, ok := s.waits.Get(held.WaitID)
	if held.Decision != "hold" || !ok || wait.ReleaseKind != "push" || strings.Join(wait.ReleaseKinds, ",") != "merge-main,push" {
		t.Fatalf("bypass: %+v, wait %+v, want a hold whose release kind is push", held, wait)
	}
	if _, err := s.flows.GrantRelease(f.ID, release.Push); err != nil {
		t.Fatal(err)
	}
	if v := checkRelease(t, h, merge); v.Decision != "allow" {
		t.Errorf("both granted: %+v, want allow", v)
	}

	deploy := releaseCheckKinds("s2", "default", "git push && make release", "push", "deploy")
	g := startFlow(t, s, "Nasadenie", "s2")
	if _, err := s.flows.GrantRelease(g.ID, release.Push); err != nil {
		t.Fatal(err)
	}
	if v := checkRelease(t, h, deploy); v.Decision != "ask" || !strings.Contains(v.Reason, "push a nasadenie potrebujú") {
		t.Errorf("push granted, deploy not: %+v, want ask naming both", v)
	}
	if _, err := s.flows.GrantRelease(g.ID, release.Deploy); err != nil {
		t.Fatal(err)
	}
	if v := checkRelease(t, h, deploy); v.Decision != "allow" {
		t.Errorf("both granted: %+v, want allow", v)
	}
}

func TestWaitsDecide_FlowGrantsTheFirstUngrantedKind(t *testing.T) {
	s, h := releaseTestServer(t)
	f := startFlow(t, s, "Vydanie", "s1")
	if _, err := s.flows.GrantRelease(f.ID, release.MergeMain); err != nil {
		t.Fatal(err)
	}
	v := checkRelease(t, h, releaseCheckKinds("s1", "bypassPermissions", "git merge x && git push && make release", "merge-main", "push", "deploy"))

	if w := doWait(h, "POST", "/api/waits/"+v.WaitID+"/decide", `{"decision":"flow"}`); w.Code != http.StatusOK {
		t.Fatalf("decide = %d %s", w.Code, w.Body.String())
	}
	got, err := s.flows.Get(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.ReleaseGrants[release.Push]; !ok || len(got.ReleaseGrants) != 2 {
		t.Errorf("grants = %+v, want merge-main and push", got.ReleaseGrants)
	}
}

func TestReleaseCheck_HoldKeepsTheWholeCommand(t *testing.T) {
	s, h := releaseTestServer(t)
	message := strings.Repeat("Popis zmeny, ktorý je dlhý. ", 40) // over 1,000 characters
	command := "git add -A && git commit -m \"$(cat <<'EOF'\nfeat: x\n\n" + message +
		"\n\nCo-Authored-By: Claude <noreply@anthropic.com>\nEOF\n)\" && git push origin HEAD:main --force"
	body, err := json.Marshal(map[string]any{
		"session_id": "s1", "command": command, "kinds": []string{"push"}, "permission_mode": "bypassPermissions",
		"release_segments": []string{"git push origin HEAD:main --force"},
	})
	if err != nil {
		t.Fatal(err)
	}

	v := checkRelease(t, h, string(body))

	if v.Decision != "hold" || len(command) < 1000 {
		t.Fatalf("verdict = %+v for a %d-byte command, want hold", v, len(command))
	}
	w := s.waits.List()[0]
	if w.Command != command || w.CommandTruncated {
		t.Errorf("held command = %d bytes ending %q, truncated %v; want the whole command", len(w.Command), w.Command[max(0, len(w.Command)-40):], w.CommandTruncated)
	}
	if len(w.ReleaseSegments) != 1 || w.ReleaseSegments[0] != "git push origin HEAD:main --force" {
		t.Errorf("release segments = %q, want the push", w.ReleaseSegments)
	}
}
