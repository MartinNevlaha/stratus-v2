package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCodexInstall_ExistingProjectPreserved(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, ".stratus.json"), []byte(`{"port":42881,"data_dir":"custom-data","fixture_secret":"fake-value","sync_state":{"asset_hashes":{"skills/spec/SKILL.md":"legacy"},"synced_version":"old"}}`), 0600)
	if e := installCodex(root, false); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".stratus.json"))
	var v map[string]any
	json.Unmarshal(b, &v)
	if v["port"] != float64(42881) || v["fixture_secret"] != "fake-value" || v["data_dir"] != "custom-data" {
		t.Fatal(v)
	}
	sync := v["sync_state"].(map[string]any)
	if sync["asset_hashes"].(map[string]any)["skills/spec/SKILL.md"] != "legacy" || sync["synced_version"] != "old" {
		t.Fatal(sync)
	}
	if _, e := os.Stat(filepath.Join(root, ".claude")); !os.IsNotExist(e) {
		t.Fatal("Claude assets changed")
	}
	if e := installCodex(root, false); e != nil {
		t.Fatal(e)
	}
}
func TestCodexInstall_DefaultTargetsUnchanged(t *testing.T) {
	old := os.Args
	t.Cleanup(func() { os.Args = old })
	os.Args = []string{"stratus", "init"}
	_, target := parseInitFlags()
	if target != "claude-code" {
		t.Fatal(target)
	}
}
func TestCodexInstall_WritesNoProjectAssets(t *testing.T) {
	root := t.TempDir()
	if e := installCodex(root, false); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(root, ".codex/stratus")); !os.IsNotExist(e) {
		t.Fatal(".codex/stratus written; Codex keeps only the MCP entry and the hooks")
	}
	for _, p := range []string{".codex/config.toml", ".codex/hooks.json", ".stratus.json"} {
		if _, e := os.Stat(filepath.Join(root, p)); e != nil {
			t.Fatalf("%s missing: %v", p, e)
		}
	}
	b, _ := os.ReadFile(filepath.Join(root, ".stratus.json"))
	if strings.Contains(string(b), "codex-assets/") {
		t.Fatalf("hashes recorded for assets that are not installed: %s", b)
	}
}
func TestCodexInstall_LeavesOldAssetsToThePrune(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".codex/stratus"), 0755)
	old := filepath.Join(root, ".codex/stratus/instructions.md")
	os.WriteFile(old, []byte("my custom instructions"), 0600)
	for i := 0; i < 2; i++ {
		if e := installCodex(root, i == 1); e != nil {
			t.Fatal(e)
		}
	}
	if b, _ := os.ReadFile(old); string(b) != "my custom instructions" {
		t.Fatal(string(b))
	}
}
func TestCodexInstall_PreflightFailureWritesNothing(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".codex"), 0755)
	p := filepath.Join(root, ".codex/config.toml")
	os.WriteFile(p, []byte("[invalid"), 0600)
	if e := installCodex(root, false); e == nil {
		t.Fatal("invalid config accepted")
	}
	if _, e := os.Stat(filepath.Join(root, ".stratus.json")); !os.IsNotExist(e) {
		t.Fatal("shared config written")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "[invalid" {
		t.Fatal(string(b))
	}
}
func TestCodexInstall_PartialWriteCanResume(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".codex"), 0755)
	merged, e := mergeCodexTOML(nil)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(root, ".codex/config.toml"), merged, 0600)
	if e := installCodex(root, false); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(root, ".codex/hooks.json")); e != nil {
		t.Fatal(e)
	}
}
func TestCodexInstall_SymlinkRejects(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(root, ".codex"))
	if e := installCodex(root, false); e == nil {
		t.Fatal("external symlink followed")
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestCodexHooksJSON_RegistersInboxHandlerForUserPromptSubmit(t *testing.T) {
	cfg := decodeCodexHooks(t, codexHooksJSON())
	ups := cfg.Hooks["UserPromptSubmit"]
	if len(ups) != 1 || len(ups[0].Hooks) != 1 || ups[0].Hooks[0].Command != "stratus codex-hook inbox" {
		t.Fatalf("UserPromptSubmit hook: %+v", ups)
	}
	if cfg.Hooks["SessionStart"][0].Hooks[0].AdditionalContextLimit < 4000 {
		t.Fatal("SessionStart additionalContextLimit too small for comms notice")
	}
}

type codexHooksFile struct {
	Hooks map[string][]struct {
		Hooks []struct {
			Command                string `json:"command"`
			AdditionalContextLimit int    `json:"additionalContextLimit"`
		} `json:"hooks"`
	} `json:"hooks"`
}

func decodeCodexHooks(t *testing.T, b []byte) codexHooksFile {
	t.Helper()
	var cfg codexHooksFile
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCodexHooksJSON_RegistersOnlyMessagingEvents(t *testing.T) {
	cfg := decodeCodexHooks(t, codexHooksJSON())
	want := map[string]string{
		"SessionStart":     "stratus codex-hook context",
		"UserPromptSubmit": "stratus codex-hook inbox",
		"PostToolUse":      "stratus codex-hook activity",
		"SessionEnd":       "stratus codex-hook activity",
	}
	got := map[string]string{}
	for event, groups := range cfg.Hooks {
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s: %+v", event, groups)
		}
		got[event] = groups[0].Hooks[0].Command
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestMergeCodexHooks_InboxIsIdempotent(t *testing.T) {
	merged, e := mergeCodexHooks(nil, codexHooksJSON())
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if merged, e = mergeCodexHooks(merged, codexHooksJSON()); e != nil {
			t.Fatal(e)
		}
	}
	cfg := decodeCodexHooks(t, merged)
	if n := len(cfg.Hooks["UserPromptSubmit"]); n != 1 {
		t.Fatalf("UserPromptSubmit has %d groups after three merges, want 1: %s", n, merged)
	}
	for event, groups := range cfg.Hooks {
		if len(groups) != 1 {
			t.Errorf("%s has %d groups, want 1", event, len(groups))
		}
	}
}

func TestMergeCodexHooks_StripsRemovedEvents(t *testing.T) {
	src := []byte(`{"hooks":{
		"PreToolUse":[{"hooks":[{"type":"command","command":"stratus codex-hook guard"},{"type":"command","command":"my-linter"}]}],
		"SubagentStop":[{"hooks":[{"type":"command","command":"stratus codex-hook activity"}]}]
	}}`)
	merged, e := mergeCodexHooks(src, codexHooksJSON())
	if e != nil {
		t.Fatal(e)
	}
	cfg := decodeCodexHooks(t, merged)
	pre := cfg.Hooks["PreToolUse"]
	if len(pre) != 1 || len(pre[0].Hooks) != 1 || pre[0].Hooks[0].Command != "my-linter" {
		t.Fatalf("PreToolUse = %+v, want only the user hook", pre)
	}
	for _, g := range cfg.Hooks["SubagentStop"] {
		for _, h := range g.Hooks {
			t.Fatalf("SubagentStop still has %q", h.Command)
		}
	}
}
