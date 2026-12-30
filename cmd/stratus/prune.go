package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MartinNevlaha/stratus-v2/config"
)

// assetRoots maps an embedded root to the folder refresh installs it in,
// relative to the project root. Roots of removed features stay, so refresh
// can delete what they installed.
var assetRoots = map[string]string{
	"skills": ".claude/skills", "agents": ".claude/agents", "rules": ".claude/rules",
	"mods": ".claude/skills", "codex-assets": ".codex/stratus", opencodeRoot: ".opencode/plugins",
	"agents-opencode": ".opencode/agents", "commands-opencode": ".opencode/commands",
	"plugins-opencode": ".opencode/plugin", "prompts-opencode": ".opencode/prompts",
}

type pruneResult struct {
	Removed  []string // files deleted, relative to the project root
	Kept     []string // changed files left in place, relative to the project root
	DropKeys []string // sync_state.asset_hashes keys to delete
}

// shippedAssets returns the key of every file this binary embeds, in the
// format writeAssetsTo stores in sync_state.asset_hashes (for example
// "skills/spec/SKILL.md"). A task that deletes an embedded tree deletes it
// from the list below too.
func shippedAssets() map[string]bool {
	shipped := make(map[string]bool)
	for _, tree := range []struct {
		fsys embed.FS
		root string
	}{
		{skillsFS, "skills"},
		{agentsFS, "agents"},
		{rulesFS, "rules"},
		{modsFS, "mods"},
		{opencodeFS, opencodeRoot},
	} {
		// A walk error means the root does not match its embed (a typo or a rename).
		// Carrying on would drop the whole tree from the list, and pruneRemovedAssets
		// would then delete every pristine installed copy of it: fail closed.
		err := fs.WalkDir(tree.fsys, tree.root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				shipped[p] = true
			}
			return err
		})
		if err != nil {
			panic(fmt.Sprintf("shippedAssets: walk embedded tree %q: %v", tree.root, err))
		}
	}
	return shipped
}

// pruneRemovedAssets deletes the installed copies of assets this version no
// longer ships, as long as the user did not change them. It looks only at
// stored keys that are not shipped and sit under a root of assetRoots.
// It returns what it did even when it fails half way, so the caller can
// still forget the keys of the files already deleted.
func pruneRemovedAssets(projectRoot string, stored map[string]string, shipped map[string]bool) (pruneResult, error) {
	var res pruneResult
	keys := make([]string, 0, len(stored))
	for key := range stored {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	touched := make(map[string]bool) // roots with a deleted file or a dropped key
	for _, key := range keys {
		if shipped[key] {
			continue
		}
		root, rest, ok := strings.Cut(key, "/")
		folder, known := assetRoots[root]
		if !ok || !known || !filepath.IsLocal(rest) {
			continue
		}
		rel := path.Join(folder, rest)
		disk := filepath.Join(projectRoot, filepath.FromSlash(rel))

		data, err := os.ReadFile(disk)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			res.DropKeys = append(res.DropKeys, key)
			touched[root] = true
		case err != nil:
			res.Kept = append(res.Kept, rel)
		case sha256hex(data) != stored[key]:
			res.Kept = append(res.Kept, rel)
		default:
			if err := os.Remove(disk); err != nil {
				return res, fmt.Errorf("delete %s: %w", rel, err)
			}
			removeEmptyDirs(filepath.Dir(disk), filepath.Join(projectRoot, filepath.FromSlash(folder)))
			res.Removed = append(res.Removed, rel)
			res.DropKeys = append(res.DropKeys, key)
			touched[root] = true
		}
	}
	removeEmptyRoots(projectRoot, touched, shipped)
	return res, nil
}

// removeEmptyDirs removes dir and its parents while they are empty, stopping
// before stop.
func removeEmptyDirs(dir, stop string) {
	for dir != stop && strings.HasPrefix(dir, stop+string(filepath.Separator)) {
		if os.Remove(dir) != nil { // not empty (or gone): stop
			return
		}
		dir = filepath.Dir(dir)
	}
}

// removeEmptyRoots removes the install folder of every touched root whose
// tree no longer ships at all, once the folder is empty, and then its parent
// when that is empty too. A folder any shipped root installs into stays.
func removeEmptyRoots(projectRoot string, touched map[string]bool, shipped map[string]bool) {
	live := make(map[string]bool) // folders of roots that still ship something
	for key := range shipped {
		// The OpenCode plugin is installed only where OpenCode is, so its folder is no
		// reason to keep an empty .opencode.
		if root, _, ok := strings.Cut(key, "/"); ok && root != opencodeRoot {
			if folder, known := assetRoots[root]; known {
				live[folder] = true
			}
		}
	}
	for root := range touched {
		folder := assetRoots[root]
		if live[folder] {
			continue
		}
		// os.Remove deletes an empty folder only.
		if os.Remove(filepath.Join(projectRoot, filepath.FromSlash(folder))) != nil {
			continue
		}
		parent := path.Dir(folder)
		if parent == "." || containsLiveFolder(live, parent) {
			continue
		}
		_ = os.Remove(filepath.Join(projectRoot, filepath.FromSlash(parent))) // fails while non-empty
	}
}

// containsLiveFolder reports whether a folder that still receives shipped
// files sits at or below parent.
func containsLiveFolder(live map[string]bool, parent string) bool {
	for folder := range live {
		if folder == parent || strings.HasPrefix(folder, parent+"/") {
			return true
		}
	}
	return false
}

// pruneAssets runs pruneRemovedAssets for refresh: it forgets the hashes of
// the files it handled in .stratus.json and tells the user what happened.
func pruneAssets(projectRoot, cfgPath string, stored map[string]string) {
	res, err := pruneRemovedAssets(projectRoot, stored, shippedAssets())
	if err != nil {
		log.Printf("warning: could not remove assets of removed features: %v", err)
	}
	if len(res.DropKeys) > 0 {
		if err := saveSyncState(cfgPath, func(cfg *config.Config) {
			if cfg.SyncState == nil {
				return
			}
			for _, key := range res.DropKeys {
				delete(cfg.SyncState.AssetHashes, key)
			}
		}); err != nil {
			log.Printf("warning: could not save sync state: %v", err)
		}
	}
	if len(res.Removed) > 0 {
		fmt.Printf("Removed %d files of features this version no longer ships:\n", len(res.Removed))
		for _, f := range res.Removed {
			fmt.Printf("  %s\n", f)
		}
	}
	if len(res.Kept) > 0 {
		fmt.Printf("Kept %d files you changed; delete them yourself if you no longer need them:\n", len(res.Kept))
		for _, f := range res.Kept {
			fmt.Printf("  %s\n", f)
		}
	}
}
