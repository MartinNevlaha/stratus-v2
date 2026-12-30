package main

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/MartinNevlaha/stratus-v2/api"
	"github.com/MartinNevlaha/stratus-v2/config"
	"github.com/MartinNevlaha/stratus-v2/db"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
	"github.com/MartinNevlaha/stratus-v2/terminal"
	"github.com/MartinNevlaha/stratus-v2/vexor"
	"io"
	"io/fs"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type e2eFixture struct {
	root, bin string
	env       []string
}

func newCodexE2E(t *testing.T) *e2eFixture {
	t.Helper()
	root := t.TempDir()
	bin := os.Getenv("STRATUS_E2E_BINARY")
	if bin == "" {
		bin = filepath.Join(t.TempDir(), "stratus")
		cmd := exec.Command("go", "build", "-o", bin, ".")
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	d, e := db.Open(filepath.Join(root, "data/state.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { d.Close() })
	c := orchestration.NewCoordinator(d)
	static, _ := fs.Sub(staticFiles, "static")
	cfg := config.Default()
	cfg.ProjectRoot = root
	cfg.DataDir = filepath.Join(root, "data")
	termMgr, e := terminal.NewManager(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	srv := api.NewServer(d, c, vexor.New("stratus-no-vexor", "", 1, 1), api.NewHub(), termMgr, root, "", "", static, Version, Version, nil, &cfg)
	server := httptest.NewServer(srv.Handler())
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	b, _ := json.Marshal(map[string]any{"port": port, "data_dir": cfg.DataDir})
	os.WriteFile(filepath.Join(root, ".stratus.json"), b, 0600)
	// An empty HOME, so that init and refresh do not find the OpenCode of this machine.
	env := append(os.Environ(), "HOME="+t.TempDir(), "STRATUS_PORT="+u.Port(), "STRATUS_DATA_DIR="+cfg.DataDir)
	return &e2eFixture{root, bin, env}
}
func (f *e2eFixture) command(t *testing.T, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.bin, args...)
	cmd.Dir = f.root
	cmd.Env = append(f.env, "PATH="+filepath.Dir(f.bin))
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(args, e, string(out))
	}
	return out
}

type e2eMCP struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func (f *e2eFixture) mcp(t *testing.T, runtime string) *e2eMCP {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	args := []string{"mcp-serve"}
	if runtime != "" {
		args = append(args, "--runtime", runtime)
	}
	cmd := exec.CommandContext(ctx, f.bin, args...)
	cmd.Dir = f.root
	cmd.Env = f.env
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait(); cancel() })
	m := &e2eMCP{cmd, in, bufio.NewReader(out)}
	m.request(t, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	return m
}
func (m *e2eMCP) request(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	json.NewEncoder(m.in).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	line, e := m.out.ReadBytes('\n')
	if e != nil {
		t.Fatal(e)
	}
	var response map[string]any
	if e = json.Unmarshal(line, &response); e != nil {
		t.Fatal(e, string(line))
	}
	if response["error"] != nil {
		t.Fatal(response)
	}
	return response["result"].(map[string]any)
}
func (m *e2eMCP) tool(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	r := m.request(t, "tools/call", map[string]any{"name": name, "arguments": args})
	if r["isError"] == true {
		t.Fatal(r)
	}
	content := r["content"].([]any)[0].(map[string]any)["text"].(string)
	var out map[string]any
	if e := json.Unmarshal([]byte(content), &out); e != nil {
		t.Fatal(e, content)
	}
	return out
}
func TestCodexE2E_DisableLeavesLegacyUsable(t *testing.T) {
	f := newCodexE2E(t)
	f.command(t, "init", "--target", "claude-code", "--force")
	snapshot := func() map[string]string {
		out := map[string]string{}
		for _, dir := range []string{".claude"} {
			filepath.WalkDir(filepath.Join(f.root, dir), func(p string, d fs.DirEntry, e error) error {
				if e != nil {
					return e
				}
				if !d.IsDir() {
					b, _ := os.ReadFile(p)
					out[p] = sha256hex(b)
				}
				return nil
			})
		}
		return out
	}
	before := snapshot()
	f.command(t, "init", "--target", "codex", "--force")
	f.command(t, "refresh", "--target", "codex")
	configPath := filepath.Join(f.root, ".codex/config.toml")
	b, _ := os.ReadFile(configPath)
	b = append(b, []byte("enabled = false\n")...)
	os.WriteFile(configPath, b, 0600)
	os.WriteFile(filepath.Join(f.root, ".codex/hooks.json"), []byte(`{"hooks":{}}`), 0600)
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("legacy assets changed")
	}
	legacy := f.mcp(t, "")
	legacy.tool(t, "list_workflows", map[string]any{})
}
func TestCodexE2E_CLITargetMatrix(t *testing.T) {
	f := newCodexE2E(t)
	for _, target := range []string{"default", "claude-code", "codex"} {
		root := t.TempDir()
		ff := *f
		ff.root = root
		for _, force := range []bool{false, true} {
			args := []string{"init"}
			if target != "default" {
				args = append(args, "--target", target)
			}
			if force {
				args = append(args, "--force")
			}
			ff.command(t, args...)
		}
		args := []string{"refresh"}
		if target != "default" {
			args = append(args, "--target", target)
		}
		ff.command(t, args...)
		for _, dir := range []string{".claude", ".opencode", ".codex"} {
			_, e := os.Stat(filepath.Join(root, dir))
			want := (target != "codex" && dir == ".claude") || (target == "codex" && dir == ".codex")
			if (e == nil) != want {
				t.Fatalf("target=%s dir=%s exists=%v want=%v", target, dir, e == nil, want)
			}
		}
	}
}

func TestCodexE2E_CLIRejectsOpenCodeTargets(t *testing.T) {
	f := newCodexE2E(t)
	for _, target := range []string{"opencode", "both", "x"} {
		for _, verb := range []string{"init", "refresh"} {
			root := t.TempDir()
			cmd := exec.Command(f.bin, verb, "--target", target)
			cmd.Dir = root
			cmd.Env = append(f.env, "PATH="+filepath.Dir(f.bin))
			out, e := cmd.CombinedOutput()
			if e == nil {
				t.Errorf("%s --target %s succeeded:\n%s", verb, target, out)
			}
			if !strings.Contains(string(out), "error:") {
				t.Errorf("%s --target %s printed no error:\n%s", verb, target, out)
			}
			if _, e := os.Stat(filepath.Join(root, ".stratus.json")); e == nil {
				t.Errorf("%s --target %s wrote .stratus.json", verb, target)
			}
		}
	}
}
