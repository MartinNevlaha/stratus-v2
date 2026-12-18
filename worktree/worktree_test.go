package worktree

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// gitIn runs git in dir and fails the test on error.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// newRepo makes a git repository with one commit holding README.md.
func newRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "config", "user.email", "t@example.com")
	gitIn(t, root, "config", "user.name", "Test")
	gitIn(t, root, "config", "commit.gpgsign", "false")
	write(t, filepath.Join(root, "README.md"), "hello\n", 0o644)
	gitIn(t, root, "add", "README.md")
	gitIn(t, root, "commit", "-q", "-m", "init")
	return root
}

func TestPrepare_CreatesBranchFromHead(t *testing.T) {
	root := newRepo(t)
	head := gitIn(t, root, "rev-parse", "HEAD")

	dir, branch, created, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if want := filepath.Join(root, ".stratus", "worktrees", "flow-1"); dir != want {
		t.Errorf("dir = %q, want %q", dir, want)
	}
	if branch != "flow/flow-1" || !created {
		t.Errorf("branch = %q created = %v, want flow/flow-1 true", branch, created)
	}
	if got := gitIn(t, dir, "rev-parse", "HEAD"); got != head {
		t.Errorf("worktree HEAD = %s, want %s", got, head)
	}
	if got := gitIn(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "flow/flow-1" {
		t.Errorf("worktree branch = %s", got)
	}
	if !exists(filepath.Join(dir, "README.md")) {
		t.Error("README.md missing from the worktree")
	}
}

func TestPrepare_ReusesWorktreeAndBranch(t *testing.T) {
	root := newRepo(t)
	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatalf("first Prepare: %v", err)
	}
	write(t, filepath.Join(dir, "work.txt"), "in progress", 0o644)

	dir2, branch2, created, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatalf("second Prepare: %v", err)
	}
	if dir2 != dir || branch2 != "flow/flow-1" || created {
		t.Errorf("got %q %q created=%v, want %q flow/flow-1 false", dir2, branch2, created, dir)
	}
	if !exists(filepath.Join(dir, "work.txt")) {
		t.Error("reuse lost the worktree content")
	}
}

func TestPrepare_AddsWorktreeToExistingBranch(t *testing.T) {
	root := newRepo(t)
	gitIn(t, root, "branch", "flow/flow-2")

	dir, branch, created, err := Prepare(context.Background(), root, "flow-2", "")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if branch != "flow/flow-2" || !created {
		t.Errorf("branch = %q created = %v", branch, created)
	}
	if got := gitIn(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "flow/flow-2" {
		t.Errorf("worktree branch = %s", got)
	}
}

func TestPrepare_UsesExistingFlowWorktree(t *testing.T) {
	root := newRepo(t)
	other := filepath.Join(t.TempDir(), "wt")
	gitIn(t, root, "worktree", "add", "-q", "-b", "feature/x", other)

	dir, branch, created, err := Prepare(context.Background(), root, "flow-3", other)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if dir != other || branch != "feature/x" || created {
		t.Errorf("got %q %q created=%v, want %q feature/x false", dir, branch, created, other)
	}
	if exists(filepath.Join(root, ".stratus", "worktrees", "flow-3")) {
		t.Error("a second worktree was created next to the existing one")
	}
}

func TestPrepare_IgnoresExistingEqualToRootOrMissing(t *testing.T) {
	root := newRepo(t)
	for name, existing := range map[string]string{
		"root":    root,
		"missing": filepath.Join(root, "nope"),
	} {
		id := "flow-" + name
		dir, _, created, err := Prepare(context.Background(), root, id, existing)
		if err != nil {
			t.Fatalf("%s: Prepare: %v", name, err)
		}
		if want := filepath.Join(root, ".stratus", "worktrees", id); dir != want || !created {
			t.Errorf("%s: dir = %q created = %v, want %q true", name, dir, created, want)
		}
	}
}

// The flow's recorded worktree is the main checkout in another spelling (Claude Code reports
// physical paths, the server's root may be a symlink): it is not reused.
func TestPrepare_IgnoresExistingThatIsRootThroughASymlink(t *testing.T) {
	root := newRepo(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ root, existing string }{
		"root is the symlink":     {link, root},
		"existing is the symlink": {root, link},
	} {
		id := "flow-" + strings.ReplaceAll(name, " ", "-")
		dir, branch, created, err := Prepare(context.Background(), tc.root, id, tc.existing)
		if err != nil {
			t.Fatalf("%s: Prepare: %v", name, err)
		}
		if want := filepath.Join(tc.root, ".stratus", "worktrees", id); dir != want || branch != "flow/"+id || !created {
			t.Errorf("%s: got %q %q created=%v, want %q flow/%s true", name, dir, branch, created, want, id)
		}
	}
	if got := gitIn(t, root, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Errorf("main checkout branch = %s, want main", got)
	}
}

// Only a linked worktree of root's repository is reused: not a directory inside the main
// checkout, and not a worktree of another repository.
func TestPrepare_IgnoresExistingThatIsNotALinkedWorktreeOfRoot(t *testing.T) {
	root := newRepo(t)
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	other := newRepo(t)
	otherTree := filepath.Join(t.TempDir(), "wt")
	gitIn(t, other, "worktree", "add", "-q", "-b", "feature/y", otherTree)

	for name, existing := range map[string]string{
		"subdirectory":          sub,
		"other repository":      other,
		"other repo's worktree": otherTree,
	} {
		id := "flow-" + strings.ReplaceAll(strings.ReplaceAll(name, " ", "-"), "'", "")
		dir, _, created, err := Prepare(context.Background(), root, id, existing)
		if err != nil {
			t.Fatalf("%s: Prepare: %v", name, err)
		}
		if want := filepath.Join(root, ".stratus", "worktrees", id); dir != want || !created {
			t.Errorf("%s: dir = %q created = %v, want %q true", name, dir, created, want)
		}
	}
}

// A worktree directory that was deleted but is still registered does not block the next launch.
func TestPrepare_RecreatesADeletedWorktree(t *testing.T) {
	root := newRepo(t)
	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatalf("first Prepare: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	dir2, branch, created, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatalf("Prepare after the directory was deleted: %v", err)
	}
	if dir2 != dir || branch != "flow/flow-1" || !created || !exists(filepath.Join(dir, "README.md")) {
		t.Errorf("got %q %q created=%v, want %q flow/flow-1 true with README.md", dir2, branch, created, dir)
	}
}

func TestPrepare_RejectsUnsafeFlowID(t *testing.T) {
	root := newRepo(t)
	for _, id := range []string{"", "../x", "a/b", ".."} {
		if _, _, _, err := Prepare(context.Background(), root, id, ""); err == nil {
			t.Errorf("flow id %q: want an error", id)
		}
	}
}

func TestPrepare_NotAGitRepoFails(t *testing.T) {
	if _, _, _, err := Prepare(context.Background(), t.TempDir(), "flow-1", ""); err == nil {
		t.Error("want an error outside a git repository")
	}
}

func sorted(s []string) []string {
	out := append([]string{}, s...)
	sort.Strings(out)
	return out
}

func TestCopyIncludes_OnlyIgnoredMatches(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), ".env\n*.local\nnode_modules/\n", 0o644)
	// .env.tracked matches the include patterns but is tracked, so it is not ignored.
	write(t, filepath.Join(root, ".worktreeinclude"), ".env\n.env.tracked\n*.local\n", 0o644)
	write(t, filepath.Join(root, ".env"), "SECRET=1\n", 0o600)
	write(t, filepath.Join(root, ".env.tracked"), "T=1\n", 0o644)
	write(t, filepath.Join(root, "cfg", "dev.local"), "x\n", 0o644)
	write(t, filepath.Join(root, "node_modules", "pkg", "i.js"), "x\n", 0o644) // ignored, no match
	gitIn(t, root, "add", ".env.tracked", ".gitignore", ".worktreeinclude")
	gitIn(t, root, "commit", "-q", "-m", "more")

	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatal(err)
	}
	copied, err := CopyIncludes(root, dir)
	if err != nil {
		t.Fatalf("CopyIncludes: %v", err)
	}
	if want := []string{".env", "cfg/dev.local"}; !reflect.DeepEqual(sorted(copied), want) {
		t.Errorf("copied = %v, want %v", sorted(copied), want)
	}
	info, err := os.Stat(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatalf(".env not copied: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf(".env mode = %v, want 0600", info.Mode().Perm())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".env")); string(b) != "SECRET=1\n" {
		t.Errorf(".env content = %q", b)
	}
	// The tracked file arrives through the checkout itself, not through the copy.
	if !exists(filepath.Join(dir, ".env.tracked")) {
		t.Error("tracked file missing from the checkout")
	}
	if exists(filepath.Join(dir, "node_modules")) {
		t.Error("an ignored file that matches no pattern was copied")
	}
}

func TestCopyIncludes_MissingFileReturnsNil(t *testing.T) {
	root := newRepo(t)
	got, err := CopyIncludes(root, t.TempDir())
	if err != nil || got != nil {
		t.Errorf("got %v, %v; want nil, nil", got, err)
	}
}

func TestCopyIncludes_NeverOverwritesAndSkipsOtherWorktrees(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), ".env\n.stratus/\n.claude/worktrees/\n", 0o644)
	write(t, filepath.Join(root, ".worktreeinclude"), ".env\n", 0o644)
	gitIn(t, root, "add", ".gitignore", ".worktreeinclude")
	gitIn(t, root, "commit", "-q", "-m", "ignore")
	write(t, filepath.Join(root, ".env"), "ROOT=1\n", 0o644)
	// Matches inside other flows' worktrees must not be copied into this one.
	write(t, filepath.Join(root, ".stratus", "worktrees", "other", ".env"), "OTHER=1\n", 0o644)
	write(t, filepath.Join(root, ".claude", "worktrees", "w", ".env"), "W=1\n", 0o644)

	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".env"), "EDITED=1\n", 0o644)

	copied, err := CopyIncludes(root, dir)
	if err != nil {
		t.Fatalf("CopyIncludes: %v", err)
	}
	if len(copied) != 0 {
		t.Errorf("copied = %v, want nothing", copied)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".env")); string(b) != "EDITED=1\n" {
		t.Errorf("existing .env was overwritten: %q", b)
	}
	for _, p := range []string{".stratus/worktrees/other/.env", ".claude/worktrees/w/.env"} {
		if exists(filepath.Join(dir, p)) {
			t.Errorf("%s was copied into the worktree", p)
		}
	}
}

func TestCopyIncludes_SkipsNestedRepositories(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, ".gitignore"), "vendor-repo/\n", 0o644)
	write(t, filepath.Join(root, ".worktreeinclude"), "vendor-repo/\n", 0o644)
	nested := filepath.Join(root, "vendor-repo")
	write(t, filepath.Join(nested, "f.txt"), "x\n", 0o644)
	gitIn(t, nested, "init", "-q")
	gitIn(t, root, "add", ".gitignore", ".worktreeinclude")
	gitIn(t, root, "commit", "-q", "-m", "ignore")

	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatal(err)
	}
	copied, err := CopyIncludes(root, dir)
	if err != nil {
		t.Fatalf("CopyIncludes: %v", err)
	}
	if len(copied) != 0 || exists(filepath.Join(dir, "vendor-repo")) {
		t.Errorf("a nested repository was copied: %v", copied)
	}
}

func TestCopyClaudeAssets_UntrackedOnly(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, ".claude", "settings.json"), `{"tracked":true}`, 0o644)
	gitIn(t, root, "add", ".claude/settings.json")
	gitIn(t, root, "commit", "-q", "-m", "settings")
	// Untracked assets written by `stratus init`.
	write(t, filepath.Join(root, ".claude", "agents", "koordinator.md"), "agent\n", 0o644)
	write(t, filepath.Join(root, ".claude", "skills", "stratus", "hooks", "run.sh"), "#!/bin/sh\n", 0o755)
	write(t, filepath.Join(root, ".claude", "agents", "kept.md"), "from root\n", 0o644)
	write(t, filepath.Join(root, ".claude", "worktrees", "x", "y"), "other worktree\n", 0o644)

	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".claude", "agents", "kept.md"), "edited here\n", 0o644)
	// Make the tracked file differ in the worktree to prove it is not overwritten.
	write(t, filepath.Join(dir, ".claude", "settings.json"), `{"edited":true}`, 0o644)

	copied, err := CopyClaudeAssets(root, dir)
	if err != nil {
		t.Fatalf("CopyClaudeAssets: %v", err)
	}
	want := []string{".claude/agents/koordinator.md", ".claude/skills/stratus/hooks/run.sh"}
	if !reflect.DeepEqual(sorted(copied), want) {
		t.Errorf("copied = %v, want %v", sorted(copied), want)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".claude", "agents", "koordinator.md")); string(b) != "agent\n" {
		t.Errorf("koordinator.md = %q", b)
	}
	if info, err := os.Stat(filepath.Join(dir, ".claude", "skills", "stratus", "hooks", "run.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("run.sh: %v, mode %v; want 0755", err, info)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".claude", "settings.json")); string(b) != `{"edited":true}` {
		t.Errorf("tracked settings.json was overwritten: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".claude", "agents", "kept.md")); string(b) != "edited here\n" {
		t.Errorf("existing worktree file was overwritten: %q", b)
	}
	if exists(filepath.Join(dir, ".claude", "worktrees")) {
		t.Error(".claude/worktrees was copied")
	}
}

func TestCopyClaudeAssets_MissingDirReturnsNil(t *testing.T) {
	root := newRepo(t)
	got, err := CopyClaudeAssets(root, t.TempDir())
	if err != nil || got != nil {
		t.Errorf("got %v, %v; want nil, nil", got, err)
	}
}

func TestSetupCommands_DetectsRootAndFirstLevel(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module x\n", 0o644)
	write(t, filepath.Join(dir, "frontend", "package-lock.json"), "{}", 0o644)
	write(t, filepath.Join(dir, "admin", "pnpm-lock.yaml"), "", 0o644)
	write(t, filepath.Join(dir, "api", "uv.lock"), "", 0o644)
	write(t, filepath.Join(dir, "api", "sub", "yarn.lock"), "", 0o644) // second level: ignored
	write(t, filepath.Join(dir, "web", "yarn.lock"), "", 0o644)
	write(t, filepath.Join(dir, "web", "poetry.lock"), "", 0o644)

	got := SetupCommands(dir, nil)
	want := []Step{
		{Dir: dir, Command: "go mod download"},
		{Dir: filepath.Join(dir, "admin"), Command: "pnpm install --frozen-lockfile"},
		{Dir: filepath.Join(dir, "api"), Command: "uv sync"},
		{Dir: filepath.Join(dir, "frontend"), Command: "npm ci"},
		{Dir: filepath.Join(dir, "web"), Command: "yarn install --frozen-lockfile"},
		{Dir: filepath.Join(dir, "web"), Command: "poetry install"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %+v\nwant   %+v", got, want)
	}
}

func TestSetupCommands_NothingDetected(t *testing.T) {
	if got := SetupCommands(t.TempDir(), nil); len(got) != 0 {
		t.Errorf("steps = %+v, want none", got)
	}
}

func TestSetupCommands_ConfiguredWins(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module x\n", 0o644)
	got := SetupCommands(dir, []string{"make deps", "make gen"})
	want := []Step{{Dir: dir, Command: "make deps"}, {Dir: dir, Command: "make gen"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %+v, want %+v", got, want)
	}
}

func TestRun_FailureContinues(t *testing.T) {
	dir := t.TempDir()
	steps := []Step{
		{Dir: dir, Command: "echo first; exit 3"},
		{Dir: dir, Command: "pwd"},
	}
	var out bytes.Buffer
	results := Run(context.Background(), steps, &out)

	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	if results[0].ExitCode != 3 || results[0].Err == nil {
		t.Errorf("first result = %+v, want exit 3 with an error", results[0])
	}
	if results[1].ExitCode != 0 || results[1].Err != nil {
		t.Errorf("second result = %+v, want success", results[1])
	}
	text := out.String()
	for _, want := range []string{
		"Príprava: echo first; exit 3\n",
		"first\n",
		"Príprava: „echo first; exit 3“ zlyhala (3), pokračujem.\n",
		"Príprava: pwd\n",
		dir,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
}

func TestRun_CancelledContextStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	results := Run(ctx, []Step{{Dir: t.TempDir(), Command: "echo hi"}}, &out)
	if len(results) != 0 || strings.Contains(out.String(), "hi") {
		t.Errorf("results = %+v, output %q; want nothing run", results, out.String())
	}
}

func TestPrepare_KeepsStratusDirOutOfTheMainCheckout(t *testing.T) {
	root := newRepo(t) // does not ignore .stratus/
	if _, _, _, err := Prepare(context.Background(), root, "f1", ""); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, root, "status", "--porcelain"); strings.Contains(got, ".stratus") {
		t.Errorf("git status shows .stratus:\n%s", got)
	}
	gitIn(t, root, "add", "-A")
	if got := gitIn(t, root, "ls-files", "--stage", "--", ".stratus"); got != "" {
		t.Errorf("git add -A staged:\n%s", got)
	}
}

func TestPrepare_KeepsAnExistingStratusGitignore(t *testing.T) {
	root := newRepo(t)
	write(t, filepath.Join(root, ".stratus", ".gitignore"), "custom\n", 0o644)
	if _, _, _, err := Prepare(context.Background(), root, "f1", ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".stratus", ".gitignore")); string(b) != "custom\n" {
		t.Errorf(".stratus/.gitignore = %q, want it unchanged", b)
	}
}

func TestCopyClaudeAssets_RecreatesSymlinks(t *testing.T) {
	root := newRepo(t)
	// Untracked links, as projects keep for a shared skills directory.
	write(t, filepath.Join(root, ".claude", "skills", "real", "SKILL.md"), "skill\n", 0o644)
	if err := os.Symlink("real", filepath.Join(root, ".claude", "skills", "linked-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/shared/hooks.json", filepath.Join(root, ".claude", "skills", "linked-file")); err != nil {
		t.Fatal(err)
	}

	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatal(err)
	}
	copied, err := CopyClaudeAssets(root, dir)
	if err != nil {
		t.Fatalf("CopyClaudeAssets: %v", err)
	}
	want := []string{".claude/skills/linked-dir", ".claude/skills/linked-file", ".claude/skills/real/SKILL.md"}
	if !reflect.DeepEqual(sorted(copied), want) {
		t.Errorf("copied = %v, want %v", sorted(copied), want)
	}
	for name, target := range map[string]string{"linked-dir": "real", "linked-file": "/shared/hooks.json"} {
		got, err := os.Readlink(filepath.Join(dir, ".claude", "skills", name))
		if err != nil || got != target {
			t.Errorf("%s: link = %q (%v), want %q", name, got, err, target)
		}
	}
	// A second run keeps what is there.
	if again, err := CopyClaudeAssets(root, dir); err != nil || len(again) != 0 {
		t.Errorf("second run = %v, %v; want nothing", again, err)
	}
}

func TestSetupDone_MarkerLivesInTheWorktreeGitDir(t *testing.T) {
	root := newRepo(t)
	dir, _, _, err := Prepare(context.Background(), root, "flow-1", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if done, err := SetupDone(ctx, dir); err != nil || done {
		t.Fatalf("fresh worktree: done = %v, %v", done, err)
	}
	if err := MarkSetupDone(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if done, err := SetupDone(ctx, dir); err != nil || !done {
		t.Errorf("after mark: done = %v, %v", done, err)
	}
	if got := gitIn(t, dir, "status", "--porcelain"); got != "" {
		t.Errorf("the marker dirtied the worktree:\n%s", got)
	}
	// The main checkout has its own git dir and is not marked.
	if done, _ := SetupDone(ctx, root); done {
		t.Error("the main checkout reads as set up")
	}
}

func TestSucceeded(t *testing.T) {
	steps := []Step{{Command: "a"}, {Command: "b"}}
	ok := []Result{{}, {}}
	if !Succeeded(steps, ok) || !Succeeded(nil, nil) {
		t.Error("clean results should succeed")
	}
	if Succeeded(steps, ok[:1]) {
		t.Error("a run cut short should not succeed")
	}
	if Succeeded(steps, []Result{{}, {ExitCode: 1}}) {
		t.Error("a failed step should not succeed")
	}
}
