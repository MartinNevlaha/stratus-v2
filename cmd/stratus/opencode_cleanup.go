package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
)

// opencodePluginEntry is the plugin path earlier versions wrote into opencode.json.
const opencodePluginEntry = ".opencode/plugin/stratus.ts"

// checkTarget validates the --target flag of init and refresh.
func checkTarget(target string) error {
	switch target {
	case "claude-code", "codex":
		return nil
	case "opencode", "both":
		return errors.New("OpenCode needs no target; stratus init and stratus refresh install its plugin when OpenCode is on this machine")
	default:
		return fmt.Errorf("unknown target %q", target)
	}
}

// pruneOpenCodeConfig removes from <projectRoot>/opencode.json the entries that
// earlier versions of stratus wrote, and keeps everything the user added. It deletes
// the file when nothing but "$schema" is left. A missing file is no change.
func pruneOpenCodeConfig(projectRoot string) (changed bool, err error) {
	path := filepath.Join(projectRoot, "opencode.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}

	changed = deleteKeys(cfg, "mcp", "stratus", "playwright-test")
	changed = deleteKeys(cfg, "tools", "playwright*") || changed
	changed = deleteKeys(cfg, "agent", "playwright-test-planner", "playwright-test-generator", "playwright-test-healer") || changed
	if plugins, ok := cfg["plugin"].([]any); ok {
		kept := slices.DeleteFunc(slices.Clone(plugins), func(p any) bool { return p == opencodePluginEntry })
		if len(kept) != len(plugins) {
			changed = true
			if len(kept) == 0 {
				delete(cfg, "plugin")
			} else {
				cfg["plugin"] = kept
			}
		}
	}
	if !changed {
		return false, nil
	}

	if len(cfg) == 0 || (len(cfg) == 1 && cfg["$schema"] != nil) {
		if err := os.Remove(path); err != nil {
			return false, fmt.Errorf("delete %s: %w", path, err)
		}
		return true, nil
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return false, fmt.Errorf("encode %s: %w", path, err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		return false, fmt.Errorf("write %s: %w", path, err)
	}
	return true, nil
}

// deleteKeys deletes keys from the object at cfg[section] and drops the section
// when it ends up empty. It reports whether it deleted a key.
func deleteKeys(cfg map[string]any, section string, keys ...string) bool {
	obj, ok := cfg[section].(map[string]any)
	if !ok {
		return false
	}
	deleted := false
	for _, key := range keys {
		if _, ok := obj[key]; ok {
			delete(obj, key)
			deleted = true
		}
	}
	if deleted && len(obj) == 0 {
		delete(cfg, section)
	}
	return deleted
}

// cleanOpenCodeConfig runs pruneOpenCodeConfig for refresh and reports what happened.
// A broken opencode.json is a warning: it must not stop the refresh.
func cleanOpenCodeConfig(projectRoot string) {
	changed, err := pruneOpenCodeConfig(projectRoot)
	if err != nil {
		log.Printf("warning: could not clean opencode.json: %v", err)
		return
	}
	if changed {
		fmt.Println("Cleaned opencode.json")
	}
}
