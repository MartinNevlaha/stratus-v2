package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func hookRoot(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	root := filepath.Join(t.TempDir(), "project with spaces")
	os.MkdirAll(filepath.Join(root, "nested"), 0755)
	os.WriteFile(filepath.Join(root, ".stratus.json"), []byte(fmt.Sprintf(`{"port":%d}`, port)), 0600)
	return root
}
func TestCodexHook_ProjectRootWithSpaces(t *testing.T) {
	root := hookRoot(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) })
	cfg, e := ResolveProject(filepath.Join(root, "nested"))
	if e != nil || cfg.ProjectRoot != root || cfg.Port == 41777 {
		t.Fatal(cfg.ProjectRoot, cfg.Port, e)
	}
}
func TestCodexHook_UnknownSchema(t *testing.T) {
	var out, stderr bytes.Buffer
	if code := Run("activity", strings.NewReader(`{"hook_event_name":"Unknown"}`), &out, &stderr); code != 0 {
		t.Fatal(code)
	}
	if strings.Contains(out.String(), `"continue":false`) {
		t.Fatal(out.String())
	}
}

// Older installs still register a guard on PreToolUse. It must neither block nor print.
func TestCodexHook_GuardIsANoOp(t *testing.T) {
	var calls atomic.Int32
	root := hookRoot(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.Error(w, "unexpected", 500) })
	raw, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "cwd": root, "session_id": "s1", "agent_type": "delivery-backend-engineer", "tool_name": "apply_patch", "tool_input": map[string]any{"command": "*** Begin Patch\n*** Add File: a.go\n+x\n*** End Patch"}})
	var out, stderr bytes.Buffer
	if code := Run("guard", bytes.NewReader(raw), &out, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if out.Len() != 0 || calls.Load() != 0 {
		t.Fatalf("guard printed %q and made %d API calls, want nothing", out.String(), calls.Load())
	}
}

// countingReader serves n bytes and counts how many were read.
type countingReader struct{ left, read int }

func (r *countingReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.left)
	r.left -= n
	r.read += n
	return n, nil
}

// Codex writes the payload to the hook's stdin; a hook that exits without reading it
// can make that write fail once the payload outgrows the pipe buffer.
func TestCodexHook_GuardReadsItsInputBeforeExiting(t *testing.T) {
	const size = 200 << 10 // well over the 64 KiB pipe buffer
	in := &countingReader{left: size}
	var out, stderr bytes.Buffer
	if code := Run("guard", in, &out, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if in.read != size {
		t.Fatalf("read %d of %d bytes", in.read, size)
	}
	if out.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("stdout %q, stderr %q, want nothing", out.String(), stderr.String())
	}
}

func TestCodexHook_UnknownKindIsANoOp(t *testing.T) {
	for _, kind := range []string{"post", "telemetry", ""} {
		var out, stderr bytes.Buffer
		if code := Run(kind, strings.NewReader(`{"hook_event_name":"PostToolUse"}`), &out, &stderr); code != 0 || out.Len() != 0 {
			t.Errorf("kind %q: exit %d, stdout %q, stderr %q", kind, code, out.String(), stderr.String())
		}
	}
}

func TestCodexHook_ContextCarriesOnlyComms(t *testing.T) {
	cs := &commsServer{messages: waitingMessage}
	root := hookRoot(t, cs.handler)
	out, _ := runHook(t, "context", "SessionStart", root, "")
	if !strings.Contains(out, "Stratus comms") {
		t.Fatalf("comms notice missing: %s", out)
	}
	for _, banned := range []string{"register_workflow", "bind_workflow_session", "Owned workflow", "workflow"} {
		if strings.Contains(out, banned) {
			t.Fatalf("context mentions %q: %s", banned, out)
		}
	}
	for _, r := range cs.requests {
		if strings.Contains(r, "/api/integrations/") {
			t.Fatalf("context still calls the Codex integration API: %s", r)
		}
	}
}

func TestCodexHook_ActivityIgnoresSubagentsAndOtherEvents(t *testing.T) {
	cs := &commsServer{messages: waitingMessage}
	root := hookRoot(t, cs.handler)
	subagent := `,"agent_id":"a1","agent_type":"worker","turn_id":"t1"`
	for event, extra := range map[string]string{
		"PostToolUse":       subagent, // a subagent shares the parent's session id and must not claim its inbox
		"SessionEnd":        subagent,
		"SubagentStart":     subagent,
		"SubagentStop":      subagent,
		"Stop":              "",
		"PermissionRequest": "",
		"Interrupt":         "",
	} {
		out, _ := runHook(t, "activity", event, root, extra)
		if strings.TrimSpace(out) != "{}" {
			t.Errorf("%s: got %s, want {}", event, out)
		}
	}
	if len(cs.requests) != 0 {
		t.Fatalf("these events called the API: %v", cs.requests)
	}
}

func TestCodexWorktree_HookDiscoversMainConfiguration(t *testing.T) {
	cs := &commsServer{}
	root := hookRoot(t, cs.handler)
	wt := filepath.Join(t.TempDir(), "linked checkout")
	for _, args := range [][]string{
		{"init", "--quiet", root},
		{"-C", root, "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "fixture"},
		{"-C", root, "worktree", "add", "--quiet", "--detach", wt},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	cwd := filepath.Join(wt, "nested")
	if err := os.MkdirAll(cwd, 0755); err != nil {
		t.Fatal(err)
	}
	runHook(t, "context", "SessionStart", cwd, "")
	if !cs.saw("POST /api/peers") {
		t.Fatalf("a session in a linked worktree did not reach the main checkout's Stratus: %v", cs.requests)
	}
}

func TestCodexWorktree_RejectsUnregisteredGitdir(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", root).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	foreign, metadata := t.TempDir(), t.TempDir()
	for path, value := range map[string]string{
		filepath.Join(foreign, ".git"):       "gitdir: " + metadata,
		filepath.Join(metadata, "commondir"): filepath.Join(root, ".git"),
		filepath.Join(metadata, "gitdir"):    filepath.Join(foreign, ".git"),
	} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if path, ok := linkedProjectConfig(foreign); ok {
		t.Fatal("unregistered config discovery accepted", path)
	}
}
