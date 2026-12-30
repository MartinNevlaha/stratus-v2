package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/config"
)

// writeInstalled puts content at rel under root and returns its sha256.
func writeInstalled(t *testing.T, root, rel, content string) string {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return sha256hex([]byte(content))
}

// captureStdout returns what fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		read <- string(b)
	}()
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	w.Close()
	return <-read
}

func exists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, rel))
	return err == nil
}

func TestPruneRemovedAssets_DeletesUnchangedOrphan(t *testing.T) {
	root := t.TempDir()
	h := writeInstalled(t, root, ".claude/skills/learn/SKILL.md", "old")
	stored := map[string]string{"skills/learn/SKILL.md": h}
	shipped := map[string]bool{"skills/spec/SKILL.md": true}

	res, err := pruneRemovedAssets(root, stored, shipped)
	if err != nil {
		t.Fatal(err)
	}
	if exists(root, ".claude/skills/learn/SKILL.md") || exists(root, ".claude/skills/learn") {
		t.Fatal("orphan file or its empty folder still exists")
	}
	if !exists(root, ".claude/skills") {
		t.Fatal("root folder .claude/skills must stay")
	}
	if !slices.Equal(res.Removed, []string{".claude/skills/learn/SKILL.md"}) {
		t.Fatalf("Removed = %v", res.Removed)
	}
	if !slices.Equal(res.DropKeys, []string{"skills/learn/SKILL.md"}) {
		t.Fatalf("DropKeys = %v", res.DropKeys)
	}
	if len(res.Kept) != 0 {
		t.Fatalf("Kept = %v", res.Kept)
	}
}

func TestPruneRemovedAssets_KeepsModifiedOrphan(t *testing.T) {
	root := t.TempDir()
	h := writeInstalled(t, root, ".claude/skills/learn/SKILL.md", "old")
	writeInstalled(t, root, ".claude/skills/learn/SKILL.md", "edited by the user")
	stored := map[string]string{"skills/learn/SKILL.md": h}

	res, err := pruneRemovedAssets(root, stored, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(root, ".claude/skills/learn/SKILL.md") {
		t.Fatal("modified file was deleted")
	}
	if !slices.Equal(res.Kept, []string{".claude/skills/learn/SKILL.md"}) {
		t.Fatalf("Kept = %v", res.Kept)
	}
	if len(res.DropKeys) != 0 || len(res.Removed) != 0 {
		t.Fatalf("DropKeys = %v, Removed = %v", res.DropKeys, res.Removed)
	}
}

func TestPruneRemovedAssets_DropsKeyOfMissingFile(t *testing.T) {
	root := t.TempDir()
	stored := map[string]string{"skills/learn/SKILL.md": "abc"}

	res, err := pruneRemovedAssets(root, stored, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.DropKeys, []string{"skills/learn/SKILL.md"}) {
		t.Fatalf("DropKeys = %v", res.DropKeys)
	}
	if len(res.Removed) != 0 || len(res.Kept) != 0 {
		t.Fatalf("Removed = %v, Kept = %v", res.Removed, res.Kept)
	}
}

func TestPruneRemovedAssets_LeavesShippedAndForeignKeys(t *testing.T) {
	root := t.TempDir()
	h1 := writeInstalled(t, root, ".claude/skills/spec/SKILL.md", "spec")
	h2 := writeInstalled(t, root, "notes/x.md", "mine")
	stored := map[string]string{"skills/spec/SKILL.md": h1, "notes/x.md": h2}
	shipped := map[string]bool{"skills/spec/SKILL.md": true}

	res, err := pruneRemovedAssets(root, stored, shipped)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed)+len(res.Kept)+len(res.DropKeys) != 0 {
		t.Fatalf("expected no action, got %+v", res)
	}
	if !exists(root, ".claude/skills/spec/SKILL.md") || !exists(root, "notes/x.md") {
		t.Fatal("a shipped or foreign file was deleted")
	}
}

func TestPruneRemovedAssets_IgnoresKeyThatEscapesTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(filepath.Dir(root), "outside-"+filepath.Base(root)+".md")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(outside) })
	stored := map[string]string{"skills/../../../" + filepath.Base(outside): sha256hex([]byte("x"))}

	res, err := pruneRemovedAssets(root, stored, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("file outside the project was deleted")
	}
	if len(res.Removed) != 0 {
		t.Fatalf("Removed = %v", res.Removed)
	}
}

func TestPruneRemovedAssets_KeepsFolderWithOtherFiles(t *testing.T) {
	root := t.TempDir()
	h := writeInstalled(t, root, ".opencode/agents/a.md", "ours")
	writeInstalled(t, root, ".opencode/agents/mine.md", "theirs")
	stored := map[string]string{"agents-opencode/a.md": h}

	res, err := pruneRemovedAssets(root, stored, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if exists(root, ".opencode/agents/a.md") {
		t.Fatal("our file was not deleted")
	}
	if !exists(root, ".opencode/agents/mine.md") {
		t.Fatal("user's file was deleted")
	}
	if !slices.Equal(res.Removed, []string{".opencode/agents/a.md"}) {
		t.Fatalf("Removed = %v", res.Removed)
	}
}

func TestPruneRemovedAssets_RemovesEmptyRootOfRemovedTree(t *testing.T) {
	root := t.TempDir()
	h := writeInstalled(t, root, ".opencode/agents/a.md", "ours")
	stored := map[string]string{"agents-opencode/a.md": h}
	shipped := map[string]bool{"skills/spec/SKILL.md": true}

	if _, err := pruneRemovedAssets(root, stored, shipped); err != nil {
		t.Fatal(err)
	}
	if exists(root, ".opencode") {
		t.Fatal(".opencode should be gone once it held only our files")
	}
}

func TestPruneRemovedAssets_KeepsParentOfRootWhenItHoldsOtherFiles(t *testing.T) {
	root := t.TempDir()
	h := writeInstalled(t, root, ".codex/stratus/instructions.md", "ours")
	writeInstalled(t, root, ".codex/config.toml", "x = 1")
	stored := map[string]string{"codex-assets/instructions.md": h}

	if _, err := pruneRemovedAssets(root, stored, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if exists(root, ".codex/stratus") {
		t.Fatal(".codex/stratus should be gone")
	}
	if !exists(root, ".codex/config.toml") {
		t.Fatal(".codex must stay while config.toml lives there")
	}
}

func TestPruneRemovedAssets_KeepsFolderAnotherShippedRootInstallsInto(t *testing.T) {
	root := t.TempDir()
	// mods and skills both install into .claude/skills; mods still ships.
	h := writeInstalled(t, root, ".claude/skills/learn/SKILL.md", "old")
	stored := map[string]string{"skills/learn/SKILL.md": h}
	shipped := map[string]bool{"mods/stratus/hooks/hooks.json": true}

	if _, err := pruneRemovedAssets(root, stored, shipped); err != nil {
		t.Fatal(err)
	}
	if !exists(root, ".claude/skills") {
		t.Fatal(".claude/skills must stay while mods installs into it")
	}
}

func TestPruneRemovedAssets_MapsEveryRoot(t *testing.T) {
	cases := []struct{ key, path string }{
		{"mods/stratus/hooks/hooks.json", ".claude/skills/stratus/hooks/hooks.json"},
		{"codex-assets/workflows/e2e.md", ".codex/stratus/workflows/e2e.md"},
		{"plugins-opencode/stratus.ts", ".opencode/plugin/stratus.ts"},
		{"prompts-opencode/p.md", ".opencode/prompts/p.md"},
		{"agents-opencode/a.md", ".opencode/agents/a.md"},
		{"commands-opencode/c.md", ".opencode/commands/c.md"},
		{"opencode-assets/stratus/index.ts", ".opencode/plugins/stratus/index.ts"},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			root := t.TempDir()
			h := writeInstalled(t, root, tc.path, "content")
			res, err := pruneRemovedAssets(root, map[string]string{tc.key: h}, map[string]bool{})
			if err != nil {
				t.Fatal(err)
			}
			if exists(root, tc.path) {
				t.Fatalf("%s was not deleted", tc.path)
			}
			if !slices.Equal(res.Removed, []string{tc.path}) {
				t.Fatalf("Removed = %v, want [%s]", res.Removed, tc.path)
			}
		})
	}
}

// The plugin is installed only where OpenCode is, so shipping it keeps no empty .opencode.
func TestPruneRemovedAssets_ShippedPluginKeepsNoEmptyOpenCodeFolder(t *testing.T) {
	root := t.TempDir()
	h := writeInstalled(t, root, ".opencode/agents/a.md", "ours")

	if _, err := pruneRemovedAssets(root, map[string]string{"agents-opencode/a.md": h}, shippedAssets()); err != nil {
		t.Fatal(err)
	}
	if exists(root, ".opencode") {
		t.Fatal(".opencode should be gone once it held only our files")
	}
}

func TestShippedAssets_CoversEveryEmbeddedTree(t *testing.T) {
	got := shippedAssets()
	for _, key := range []string{
		"skills/code-review/SKILL.md",
		"agents/kontrola.md",
		"mods/stratus/hooks/hooks.json",
		"opencode-assets/stratus/index.ts",
	} {
		if !got[key] {
			t.Errorf("shippedAssets() lacks %s", key)
		}
	}
	// Every root shippedAssets walks must contribute at least one key; a tree
	// that goes missing from the list makes prune delete its installed files.
	// A task that removes a root from the walk removes it here too.
	for _, root := range []string{"skills", "agents", "rules", "mods", "opencode-assets"} {
		var found bool
		for key := range got {
			if strings.HasPrefix(key, root+"/") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("shippedAssets() has no key under %s/", root)
		}
	}
}

func TestShippedAssets_CoversDotDirectoriesOfMods(t *testing.T) {
	var found bool
	for key := range shippedAssets() {
		if strings.HasPrefix(key, "mods/") && strings.Contains(key, "/.claude-plugin/") {
			found = true
		}
	}
	if !found {
		t.Fatal("no mods/*/.claude-plugin/ file in shippedAssets()")
	}
}

// removedAssetPrefixes lists embedded trees of removed features; removal
// tasks append to it so the test below proves the tree is gone.
var removedAssetPrefixes = []string{
	"skills/learn/", "skills/team/", "skills/swarm/", "skills/e2e/",
	"skills/spec/", "skills/spec-complex/", "skills/bug/", "skills/resume/", "skills/summarize-workflow/",
	"skills/skill-creator/", "skills/frontend-design/", "skills/system-reminder/",
	"rules/workflow-governance.md",
	"agents-opencode/", "commands-opencode/", "plugins-opencode/", "prompts-opencode/",
	"codex-assets/",
}

func TestShippedAssets_ExcludesRemovedTrees(t *testing.T) {
	for key := range shippedAssets() {
		for _, prefix := range removedAssetPrefixes {
			if strings.HasPrefix(key, prefix) {
				t.Errorf("shippedAssets() still lists %s (removed tree %s)", key, prefix)
			}
		}
	}
}

// A removed skill that the user changed stays (and is reported); an unchanged one goes.
func TestPruneRemovedAssets_RemovedSkill_KeepsTheUsersCopy(t *testing.T) {
	root := t.TempDir()
	writeInstalled(t, root, ".claude/skills/frontend-design/SKILL.md", "my own design rules")
	origHash := sha256hex([]byte("the shipped frontend-design"))
	pristineHash := writeInstalled(t, root, ".claude/skills/system-reminder/SKILL.md", "the shipped system-reminder")
	stored := map[string]string{
		"skills/frontend-design/SKILL.md": origHash,
		"skills/system-reminder/SKILL.md": pristineHash,
	}

	res, err := pruneRemovedAssets(root, stored, shippedAssets())
	if err != nil {
		t.Fatal(err)
	}
	if !exists(root, ".claude/skills/frontend-design/SKILL.md") {
		t.Fatal("the user's changed copy was deleted")
	}
	if !slices.Contains(res.Kept, ".claude/skills/frontend-design/SKILL.md") {
		t.Fatalf("Kept = %v", res.Kept)
	}
	if exists(root, ".claude/skills/system-reminder/SKILL.md") {
		t.Fatal("the unchanged copy was kept")
	}
	if !slices.Contains(res.Removed, ".claude/skills/system-reminder/SKILL.md") {
		t.Fatalf("Removed = %v", res.Removed)
	}
}

func TestPruneAssets_DropsPrunedKeysFromSyncState(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	h := writeInstalled(t, root, ".claude/skills/learn/SKILL.md", "old")
	cfgPath := filepath.Join(root, ".stratus.json")
	stored := map[string]string{"skills/learn/SKILL.md": h, "skills/code-review/SKILL.md": "kept-key"}
	if err := os.WriteFile(cfgPath, []byte(`{"language":"sk"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveSyncState(cfgPath, func(cfg *config.Config) {
		cfg.SyncState = &config.SyncState{SyncedVersion: "1.0.0", AssetHashes: stored}
	}); err != nil {
		t.Fatal(err)
	}

	pruneAssets(root, cfgPath, stored)

	got := config.Load().SyncState
	if got == nil {
		t.Fatal("sync state lost")
	}
	if _, ok := got.AssetHashes["skills/learn/SKILL.md"]; ok {
		t.Fatal("key of the deleted file is still stored")
	}
	if got.AssetHashes["skills/code-review/SKILL.md"] != "kept-key" {
		t.Fatalf("shipped key changed: %v", got.AssetHashes)
	}
	if exists(root, ".claude/skills/learn") {
		t.Fatal("orphan folder still exists")
	}
}

func TestCmdRefresh_CodexTargetPrunesOrphan(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	h := writeInstalled(t, root, ".claude/skills/learn/SKILL.md", "old")
	// What a v0.25 `init --target codex` installed and recorded.
	oldHash := writeInstalled(t, root, ".codex/stratus/instructions.md", "old codex instructions")
	cfg := `{"sync_state":{"synced_version":"old","asset_hashes":{"skills/learn/SKILL.md":"` + h + `","codex-assets/instructions.md":"` + oldHash + `"}}}`
	if err := os.WriteFile(filepath.Join(root, ".stratus.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	oldArgs := os.Args
	os.Args = []string{"stratus", "refresh", "--target", "codex"}
	t.Cleanup(func() { os.Args = oldArgs })

	cmdRefresh()

	if exists(root, ".claude/skills/learn") {
		t.Fatal("codex-target refresh did not prune the orphan")
	}
	if exists(root, ".codex/stratus") {
		t.Fatal("codex-target refresh left the old Codex assets in .codex/stratus")
	}
	if !exists(root, ".codex/hooks.json") || !exists(root, ".codex/config.toml") {
		t.Fatal("codex MCP entry and hooks were not installed")
	}
	hashes := config.Load().SyncState.AssetHashes
	for _, key := range []string{"skills/learn/SKILL.md", "codex-assets/instructions.md"} {
		if _, ok := hashes[key]; ok {
			t.Fatalf("key %s of a pruned file is still stored", key)
		}
	}
}

func TestCmdRefresh_KeepsSectionsOfRemovedFeatures(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	insight := `{"llm":{"provider":"openai","base_url":"https://llm.example.invalid/v1","api_key":"test-key"}}`
	cfg := `{"port":41790,"insight":` + insight + `}`
	if err := os.WriteFile(filepath.Join(root, ".stratus.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	oldArgs := os.Args
	os.Args = []string{"stratus", "refresh"}
	t.Cleanup(func() { os.Args = oldArgs })

	cmdRefresh()

	raw, err := os.ReadFile(filepath.Join(root, ".stratus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("config is not valid JSON after refresh: %v\n%s", err, raw)
	}
	var gotInsight, wantInsight any
	if err := json.Unmarshal(got["insight"], &gotInsight); err != nil {
		t.Fatalf("insight section is missing or invalid after refresh: %v\n%s", err, raw)
	}
	if err := json.Unmarshal([]byte(insight), &wantInsight); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotInsight, wantInsight) {
		t.Fatalf("insight = %v, want %v", gotInsight, wantInsight)
	}
	if config.Load().SyncState == nil {
		t.Fatal("refresh did not write sync_state")
	}
}

func TestRefresh_PrunesWorkflowSkillsAndRule(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	// What an older refresh installed and recorded.
	files := map[string]string{
		"skills/spec/SKILL.md":               ".claude/skills/spec/SKILL.md",
		"skills/spec-complex/SKILL.md":       ".claude/skills/spec-complex/SKILL.md",
		"skills/bug/SKILL.md":                ".claude/skills/bug/SKILL.md",
		"skills/resume/SKILL.md":             ".claude/skills/resume/SKILL.md",
		"skills/summarize-workflow/SKILL.md": ".claude/skills/summarize-workflow/SKILL.md",
		"rules/workflow-governance.md":       ".claude/rules/workflow-governance.md",
	}
	hashes := make(map[string]string)
	for key, rel := range files {
		hashes[key] = writeInstalled(t, root, rel, "pristine "+key)
	}
	// The user changed the bug skill after it was installed.
	writeInstalled(t, root, ".claude/skills/bug/SKILL.md", "edited by the user")

	asset := make([]string, 0, len(hashes))
	for key, h := range hashes {
		asset = append(asset, `"`+key+`":"`+h+`"`)
	}
	cfg := `{"sync_state":{"synced_version":"old","asset_hashes":{` + strings.Join(asset, ",") + `}}}`
	if err := os.WriteFile(filepath.Join(root, ".stratus.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	oldArgs := os.Args
	os.Args = []string{"stratus", "refresh"}
	t.Cleanup(func() { os.Args = oldArgs })

	out := captureStdout(t, cmdRefresh)

	// The restart path logs this output; it must name the file the user changed.
	if !strings.Contains(out, "Kept 1 files you changed; delete them yourself if you no longer need them:\n  .claude/skills/bug/SKILL.md\n") {
		t.Errorf("refresh output does not list the kept file:\n%s", out)
	}
	for key, rel := range files {
		if key == "skills/bug/SKILL.md" {
			continue
		}
		if exists(root, rel) {
			t.Errorf("%s was not pruned", rel)
		}
	}
	if exists(root, ".claude/skills/spec") {
		t.Error("empty skill folder .claude/skills/spec still exists")
	}
	got, err := os.ReadFile(filepath.Join(root, ".claude/skills/bug/SKILL.md"))
	if err != nil || string(got) != "edited by the user" {
		t.Fatalf("user-modified bug skill was not kept intact: %q, %v", got, err)
	}
	stored := config.Load().SyncState.AssetHashes
	for key := range files {
		if key == "skills/bug/SKILL.md" {
			continue
		}
		if _, ok := stored[key]; ok {
			t.Errorf("key %s of a pruned file is still stored", key)
		}
	}
}

// refresh removes the installed copy of a delivery agent this version no longer ships, as
// long as the user did not change it.
func TestPruneRemovedAssets_RemovesPristineDeliveryAgent(t *testing.T) {
	root := t.TempDir()
	pristine := writeInstalled(t, root, ".claude/agents/delivery-debugger.md", "as installed")
	edited := writeInstalled(t, root, ".claude/agents/delivery-qa-engineer.md", "as installed")
	writeInstalled(t, root, ".claude/agents/delivery-qa-engineer.md", "edited by the user")
	stored := map[string]string{
		"agents/delivery-debugger.md":    pristine,
		"agents/delivery-qa-engineer.md": edited,
	}

	res, err := pruneRemovedAssets(root, stored, shippedAssets())
	if err != nil {
		t.Fatal(err)
	}
	if exists(root, ".claude/agents/delivery-debugger.md") {
		t.Error("the pristine delivery agent was not removed")
	}
	if !exists(root, ".claude/agents/delivery-qa-engineer.md") {
		t.Error("an edited delivery agent was removed")
	}
	if !slices.Equal(res.Kept, []string{".claude/agents/delivery-qa-engineer.md"}) {
		t.Errorf("Kept = %v", res.Kept)
	}
}
