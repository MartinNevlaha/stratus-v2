package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opencodeStratusOnly is the opencode.json that the last version with OpenCode
// support wrote into an empty project.
const opencodeStratusOnly = "testdata/opencode-stratus-only.json"

func copyFixture(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(opencodeStratusOnly)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	dst := filepath.Join(dir, "opencode.json")
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatalf("write opencode.json: %v", err)
	}
	return dst
}

func TestPruneOpenCodeConfig_DeletesFileWrittenOnlyByStratus(t *testing.T) {
	dir := t.TempDir()
	path := copyFixture(t, dir)

	changed, err := pruneOpenCodeConfig(dir)
	if err != nil {
		t.Fatalf("pruneOpenCodeConfig: %v", err)
	}
	if !changed {
		t.Error("changed = false, want true")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("opencode.json still exists (stat error: %v)", err)
	}
}

func TestPruneOpenCodeConfig_KeepsUserEntries(t *testing.T) {
	dir := t.TempDir()
	path := copyFixture(t, dir)

	var cfg map[string]any
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	cfg["agent"].(map[string]any)["reviewer"] = map[string]any{"mode": "subagent"}
	cfg["mcp"].(map[string]any)["github"] = map[string]any{"type": "remote", "url": "https://example.com/mcp"}
	cfg["plugin"] = append(cfg["plugin"].([]any), "my-plugin")
	out, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	changed, err := pruneOpenCodeConfig(dir)
	if err != nil {
		t.Fatalf("pruneOpenCodeConfig: %v", err)
	}
	if !changed {
		t.Error("changed = false, want true")
	}

	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("opencode.json should stay: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("parse result: %v", err)
	}
	agents, _ := got["agent"].(map[string]any)
	if len(agents) != 1 || agents["reviewer"] == nil {
		t.Errorf("agent = %v, want only reviewer", agents)
	}
	servers, _ := got["mcp"].(map[string]any)
	if len(servers) != 1 || servers["github"] == nil {
		t.Errorf("mcp = %v, want only github", servers)
	}
	plugins, _ := got["plugin"].([]any)
	if len(plugins) != 1 || plugins[0] != "my-plugin" {
		t.Errorf("plugin = %v, want only my-plugin", plugins)
	}
	if _, ok := got["tools"]; ok {
		t.Errorf("tools should be gone, got %v", got["tools"])
	}
	if strings.Contains(string(data), "playwright") || strings.Contains(string(data), ".opencode/plugin") {
		t.Errorf("our entries are still in the file:\n%s", data)
	}

	again, err := pruneOpenCodeConfig(dir)
	if err != nil || again {
		t.Errorf("second run = (%v, %v), want (false, nil)", again, err)
	}
}

func TestPruneOpenCodeConfig_NoFileIsNoChange(t *testing.T) {
	changed, err := pruneOpenCodeConfig(t.TempDir())
	if err != nil || changed {
		t.Errorf("pruneOpenCodeConfig = (%v, %v), want (false, nil)", changed, err)
	}
}

func TestPruneOpenCodeConfig_InvalidJSONIsLeftAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := pruneOpenCodeConfig(dir)
	if err == nil || changed {
		t.Errorf("pruneOpenCodeConfig = (%v, %v), want (false, error)", changed, err)
	}
	if data, _ := os.ReadFile(path); string(data) != "{not json" {
		t.Errorf("file was changed: %q", data)
	}
}

func TestCheckTarget_RejectsOpenCode(t *testing.T) {
	tests := []struct {
		target  string
		wantErr string // "" means accepted
	}{
		{"opencode", "OpenCode needs no target; stratus init and stratus refresh install its plugin when OpenCode is on this machine"},
		{"both", "OpenCode needs no target; stratus init and stratus refresh install its plugin when OpenCode is on this machine"},
		{"claude-code", ""},
		{"codex", ""},
		{"x", `unknown target "x"`},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			err := checkTarget(tt.target)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("checkTarget(%q) = %v, want nil", tt.target, err)
			case tt.wantErr != "" && (err == nil || err.Error() != tt.wantErr):
				t.Errorf("checkTarget(%q) = %v, want %q", tt.target, err, tt.wantErr)
			}
		})
	}
}

func TestCmdRefresh_CleansOpenCodeConfigForEveryTarget(t *testing.T) {
	for _, target := range []string{"claude-code", "codex"} {
		t.Run(target, func(t *testing.T) {
			root := t.TempDir()
			path := copyFixture(t, root) // before Chdir: the fixture path is relative
			t.Chdir(root)
			if err := os.WriteFile(filepath.Join(root, ".stratus.json"), []byte(`{"language":"sk"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			oldArgs := os.Args
			os.Args = []string{"stratus", "refresh", "--target", target}
			t.Cleanup(func() { os.Args = oldArgs })

			cmdRefresh()

			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("opencode.json written by stratus survived refresh --target %s (stat error: %v)", target, err)
			}
		})
	}
}
