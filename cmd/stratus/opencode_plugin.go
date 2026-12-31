package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/api"
	"github.com/MartinNevlaha/stratus-v2/config"
)

// openCodeLoader runs the plugin of the main checkout in the worktrees that lack it.
//
//go:embed opencode-worktree/index.ts
var openCodeLoader string

const (
	openCodeLoaderFile = "plugins/stratus-worktree/index.ts" // in OpenCode's configuration folder

	opencodeRoot       = "opencode-assets" // the embedded tree, a key of assetRoots
	opencodePluginKey  = opencodeRoot + "/stratus/index.ts"
	opencodePluginFile = ".opencode/plugins/stratus/index.ts"
)

// findOpenCode is api.FindOpenCode; tests replace it, so that they do not depend on the machine.
var findOpenCode = api.FindOpenCode

// installOpenCodePlugin writes the comms plugin of OpenCode into the project at root, when
// OpenCode is on this machine or the plugin is there already. stored and hashes are the asset
// hashes of the last and of this run. It returns the key of a file it left alone because the
// user changed it or it is not ours.
func installOpenCodePlugin(root string, stored, hashes map[string]string) (skipped []string, err error) {
	// Never nil: writeAssetsTo would then overwrite a file of someone else.
	known := map[string]string{}
	if _, err := os.Stat(filepath.Join(root, opencodePluginFile)); errors.Is(err, fs.ErrNotExist) {
		if _, err := findOpenCode(); err != nil {
			return nil, nil // without OpenCode the project gets no .opencode folder
		}
	} else {
		known[opencodePluginKey] = stored[opencodePluginKey]
	}
	res, err := writeAssetsTo(opencodeFS, opencodeRoot, filepath.Join(root, assetRoots[opencodeRoot]), known)
	maps.Copy(hashes, res.hashes)
	if err != nil {
		return res.skipped, fmt.Errorf("install the OpenCode plugin: %w", err)
	}
	if err := installOpenCodeLoader(); err != nil {
		log.Printf("warning: OpenCode sessions in git worktrees get no messages: %v", err)
	}
	return res.skipped, nil
}

// installOpenCodeLoader writes the loader into the user's OpenCode configuration. All projects
// share it, so it is no asset of one: a file that differs from the shipped one is left alone. A
// release that changes the loader has to recognise the copies of the earlier ones.
func installOpenCodeLoader() error {
	dir, err := openCodeConfigDir()
	if err != nil {
		return err
	}
	file := filepath.Join(dir, openCodeLoaderFile)
	switch have, err := os.ReadFile(file); {
	case err == nil && string(have) == openCodeLoader:
		return nil
	case err == nil:
		fmt.Printf("  ⚠ skipped: %s keeps your changes\n", file)
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(openCodeLoader), 0o644); err != nil {
		return err
	}
	fmt.Printf("OpenCode loader for git worktrees written to %s\n", file)
	return nil
}

// openCodeConfigDir is where OpenCode keeps the user's configuration, on every system.
func openCodeConfigDir() (string, error) {
	if dir := os.Getenv("OPENCODE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "opencode"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "opencode"), nil
}

// refreshOpenCodePlugin updates an installed plugin for `refresh --target codex`, which does
// not install one, and records the outcome in the sync state of .stratus.json.
func refreshOpenCodePlugin(root, cfgPath string, stored map[string]string) error {
	if _, err := os.Stat(filepath.Join(root, opencodePluginFile)); err != nil {
		return nil
	}
	hashes := map[string]string{}
	skipped, err := installOpenCodePlugin(root, stored, hashes)
	if err != nil {
		return err
	}
	reportSkippedPlugin(skipped)
	return saveSyncState(cfgPath, func(cfg *config.Config) {
		if cfg.SyncState == nil {
			cfg.SyncState = &config.SyncState{}
		}
		if cfg.SyncState.AssetHashes == nil {
			cfg.SyncState.AssetHashes = map[string]string{}
		}
		maps.Copy(cfg.SyncState.AssetHashes, hashes)
		others := slices.DeleteFunc(cfg.SyncState.SkippedFiles, func(f string) bool {
			return strings.HasPrefix(f, opencodeRoot+"/")
		})
		cfg.SyncState.SkippedFiles = append(others, skipped...)
	})
}

func reportSkippedPlugin(skipped []string) {
	for _, f := range skipped {
		fmt.Printf("  ⚠ skipped: %s (%s keeps your changes)\n", f, opencodePluginFile)
	}
}
