package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/api"
	"github.com/MartinNevlaha/stratus-v2/config"
)

const (
	pluginRel = ".opencode/plugins/stratus/index.ts"
	pluginKey = "opencode-assets/stratus/index.ts"
)

// TestMain keeps the OpenCode of this machine out of the tests of init and refresh.
func TestMain(m *testing.M) {
	findOpenCode = func() (string, error) { return "", errors.New("no OpenCode in tests") }
	os.Exit(m.Run())
}

func withOpenCode(t *testing.T) {
	t.Helper()
	old := findOpenCode
	findOpenCode = func() (string, error) { return "/fake/opencode", nil }
	t.Cleanup(func() { findOpenCode = old })
}

func shippedPlugin(t *testing.T) string {
	t.Helper()
	data, err := opencodeFS.ReadFile(pluginKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOpenCodePlugin_NodeTests(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	out, err := exec.Command(node, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	// Node runs TypeScript files without a flag since 23.6.
	parts := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(string(out)), "v"), ".", 3)
	if len(parts) < 2 {
		t.Fatalf("node --version = %q", out)
	}
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	if major < 23 || (major == 23 && minor < 6) {
		t.Skipf("node %s cannot run TypeScript", strings.TrimSpace(string(out)))
	}

	cmd := exec.Command(node, "--test", "tests/opencode/plugin.test.mjs")
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}

func TestOpenCodePlugin_RepoCopyMatches(t *testing.T) {
	if got := readFile(t, filepath.Join("..", ".."), pluginRel); got != shippedPlugin(t) {
		t.Errorf("%s differs from the shipped cmd/stratus/%s", pluginRel, pluginKey)
	}
}

func TestInstallOpenCodePlugin_NotInstalledWritesNothing(t *testing.T) {
	root := t.TempDir()
	hashes := map[string]string{}

	skipped, err := installOpenCodePlugin(root, nil, hashes)

	if err != nil || len(skipped) != 0 || len(hashes) != 0 {
		t.Fatalf("installOpenCodePlugin = %v, %v, hashes %v; want nothing", skipped, err, hashes)
	}
	if exists(root, ".opencode") {
		t.Error(".opencode was created on a machine without OpenCode")
	}
}

func TestInstallOpenCodePlugin_WritesWhenOpenCodeIsThere(t *testing.T) {
	withOpenCode(t)
	root := t.TempDir()
	hashes := map[string]string{}

	skipped, err := installOpenCodePlugin(root, nil, hashes)

	if err != nil || len(skipped) != 0 {
		t.Fatalf("installOpenCodePlugin = %v, %v", skipped, err)
	}
	want := shippedPlugin(t)
	if got := readFile(t, root, pluginRel); got != want {
		t.Error("the installed plugin differs from the shipped one")
	}
	if hashes[pluginKey] != sha256hex([]byte(want)) {
		t.Errorf("hashes = %v", hashes)
	}
	if exists(root, "opencode.json") {
		t.Error("opencode.json was written")
	}
}

// A plugin that was deleted comes back where OpenCode is, though its hash is still stored.
func TestInstallOpenCodePlugin_RestoresDeleted(t *testing.T) {
	withOpenCode(t)
	root := t.TempDir()

	if _, err := installOpenCodePlugin(root, map[string]string{pluginKey: sha256hex([]byte(shippedPlugin(t)))}, map[string]string{}); err != nil {
		t.Fatal(err)
	}

	if !exists(root, pluginRel) {
		t.Error("the plugin was not installed")
	}
}

// An installed plugin is kept up to date even when OpenCode is not found.
func TestInstallOpenCodePlugin_UpdatesInstalledWithoutOpenCode(t *testing.T) {
	root := t.TempDir()
	stored := map[string]string{pluginKey: writeInstalled(t, root, pluginRel, "an older plugin")}

	skipped, err := installOpenCodePlugin(root, stored, map[string]string{})

	if err != nil || len(skipped) != 0 {
		t.Fatalf("installOpenCodePlugin = %v, %v", skipped, err)
	}
	if readFile(t, root, pluginRel) != shippedPlugin(t) {
		t.Error("the older plugin was not updated")
	}
}

func TestInstallOpenCodePlugin_KeepsCustomized(t *testing.T) {
	cases := []struct {
		name   string
		stored map[string]string
	}{
		{"changed by the user", map[string]string{pluginKey: sha256hex([]byte("an older plugin"))}},
		{"a file of someone else", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withOpenCode(t)
			root := t.TempDir()
			writeInstalled(t, root, pluginRel, "my own plugin")
			hashes := map[string]string{}

			skipped, err := installOpenCodePlugin(root, tc.stored, hashes)

			if err != nil || !slices.Equal(skipped, []string{pluginKey}) {
				t.Fatalf("installOpenCodePlugin = %v, %v; want the plugin reported", skipped, err)
			}
			if got := readFile(t, root, pluginRel); got != "my own plugin" {
				t.Errorf("the file was overwritten: %q", got)
			}
			if len(hashes) != 0 {
				t.Errorf("hashes = %v", hashes)
			}
		})
	}
}

func TestInitProject_InstallsOpenCodePlugin(t *testing.T) {
	withOpenCode(t)
	root := t.TempDir()
	t.Chdir(root)

	initProject(root, false, false)

	if !exists(root, pluginRel) {
		t.Fatal("init did not install the plugin")
	}
	if config.Load().SyncState.AssetHashes[pluginKey] == "" {
		t.Error("init did not record the plugin's hash")
	}

	// --force rewrites the Claude Code assets, but leaves a plugin the user changed. It is
	// reported when the shipped plugin is newer than the one the user started from.
	writeInstalled(t, root, pluginRel, "my own plugin")
	captureStdout(t, func() { initProject(root, true, false) })
	if got := readFile(t, root, pluginRel); got != "my own plugin" {
		t.Errorf("init --force overwrote the user's plugin: %q", got)
	}

	older := `{"sync_state":{"asset_hashes":{"` + pluginKey + `":"` + sha256hex([]byte("an older plugin")) + `"}}}`
	writeInstalled(t, root, ".stratus.json", older)
	out := captureStdout(t, func() { initProject(root, true, false) })
	if got := readFile(t, root, pluginRel); got != "my own plugin" {
		t.Errorf("init --force overwrote the user's plugin: %q", got)
	}
	if !strings.Contains(out, pluginKey) {
		t.Errorf("init --force did not report the skipped plugin:\n%s", out)
	}
}

func TestInitProject_WithoutOpenCodeAddsNoFolder(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	initProject(root, false, false)

	if exists(root, ".opencode") {
		t.Error("init created .opencode on a machine without OpenCode")
	}
}

func TestRefresh_UpdatesInstalledPlugin(t *testing.T) {
	for _, target := range []string{"claude-code", "codex"} {
		t.Run(target, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			older := writeInstalled(t, root, pluginRel, "an older plugin")
			cfg := `{"sync_state":{"synced_version":"old","asset_hashes":{"` + pluginKey + `":"` + older + `"}}}`
			writeInstalled(t, root, ".stratus.json", cfg)

			runRefresh(t, target)

			if readFile(t, root, pluginRel) != shippedPlugin(t) {
				t.Fatal("the older plugin was not updated")
			}
			if got := config.Load().SyncState.AssetHashes[pluginKey]; got != sha256hex([]byte(shippedPlugin(t))) {
				t.Errorf("stored hash = %q, want the shipped one", got)
			}

			// The user's own change stays, and the refresh says so.
			writeInstalled(t, root, pluginRel, "my own plugin")
			raw := readFile(t, root, ".stratus.json")
			writeInstalled(t, root, ".stratus.json", strings.Replace(raw, sha256hex([]byte(shippedPlugin(t))), older, 1))

			out := runRefresh(t, target)

			if got := readFile(t, root, pluginRel); got != "my own plugin" {
				t.Errorf("refresh overwrote the user's plugin: %q", got)
			}
			if !strings.Contains(out, pluginKey) {
				t.Errorf("refresh did not report the skipped plugin:\n%s", out)
			}
			if !slices.Contains(config.Load().SyncState.SkippedFiles, pluginKey) {
				t.Errorf("skipped_files = %v", config.Load().SyncState.SkippedFiles)
			}
		})
	}
}

// Refresh installs the plugin where OpenCode appeared later; for Codex it only updates one.
func TestRefresh_InstallsPluginForClaudeCodeOnly(t *testing.T) {
	for target, want := range map[string]bool{"claude-code": true, "codex": false} {
		t.Run(target, func(t *testing.T) {
			withOpenCode(t)
			root := t.TempDir()
			t.Chdir(root)
			writeInstalled(t, root, ".stratus.json", `{}`)

			runRefresh(t, target)

			if exists(root, pluginRel) != want {
				t.Errorf("plugin installed = %v, want %v", !want, want)
			}
		})
	}
}

func runRefresh(t *testing.T, target string) string {
	t.Helper()
	oldArgs := os.Args
	os.Args = []string{"stratus", "refresh", "--target", target}
	defer func() { os.Args = oldArgs }()
	return captureStdout(t, cmdRefresh)
}

func TestFindOpenCode_FallsBackToHome(t *testing.T) {
	home, onPath := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", onPath)
	install := func(dir string, mode os.FileMode) string {
		t.Helper()
		writeInstalled(t, dir, "opencode", "#!/bin/sh\nexit 1\n") // never run
		p := filepath.Join(dir, "opencode")
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	find := func(want string) {
		t.Helper()
		got, err := api.FindOpenCode()
		if want == "" {
			if err == nil {
				t.Errorf("FindOpenCode() = %q, want an error", got)
			}
			return
		}
		if err != nil || got != want {
			t.Errorf("FindOpenCode() = %q, %v; want %q", got, err, want)
		}
	}

	find("")
	install(filepath.Join(home, ".opencode", "bin"), 0o644)
	find("") // not executable
	find(install(filepath.Join(home, ".local", "bin"), 0o755))
	find(install(filepath.Join(home, ".opencode", "bin"), 0o755))
	find(install(onPath, 0o755))
}
