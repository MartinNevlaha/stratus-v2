// Package worktree prepares the git worktree a flow's Koordinátor works in: the worktree
// itself, the untracked files it needs (.worktreeinclude and the .claude assets), and the
// dependency setup.
package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Prepare returns the worktree a flow works in and its branch. created reports whether this
// call made the worktree.
//
// An existing path that is a linked worktree of root's repository, and not root itself in
// another spelling, is used as it is. Otherwise the worktree is
// <root>/.stratus/worktrees/<flowID> on branch flow/<flowID>: reused when it is there, added
// to the branch when only the branch exists, else created from HEAD of root.
func Prepare(ctx context.Context, root, flowID, existing string) (dir, branch string, created bool, err error) {
	if existing != "" && isLinkedWorktreeOf(ctx, existing, root) {
		branch, err = currentBranch(ctx, existing)
		if err != nil {
			return "", "", false, fmt.Errorf("read branch of worktree %s: %w", existing, err)
		}
		return existing, branch, false, nil
	}

	if flowID == "" || flowID == "." || flowID == ".." || strings.ContainsAny(flowID, `/\`) {
		return "", "", false, fmt.Errorf("flow id %q cannot name a worktree", flowID)
	}
	dir = filepath.Join(root, ".stratus", "worktrees", flowID)
	branch = "flow/" + flowID
	if err := ignoreStratusDir(root); err != nil {
		return "", "", false, err
	}

	if _, statErr := os.Lstat(filepath.Join(dir, ".git")); statErr == nil {
		branch, err = currentBranch(ctx, dir)
		if err != nil {
			return "", "", false, fmt.Errorf("read branch of worktree %s: %w", dir, err)
		}
		return dir, branch, false, nil
	}

	// A worktree directory deleted without `git worktree remove` stays registered and blocks
	// the add below; prune forgets it.
	if _, _, err := runGit(ctx, root, nil, "worktree", "prune"); err != nil {
		return "", "", false, fmt.Errorf("prune worktrees of %s: %w", root, err)
	}
	_, code, err := runGit(ctx, root, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	switch {
	case err == nil && code == 0:
		_, _, err = runGit(ctx, root, nil, "worktree", "add", dir, branch)
	case err == nil && code == 1:
		_, _, err = runGit(ctx, root, nil, "worktree", "add", "-b", branch, dir, "HEAD")
	}
	if err != nil {
		return "", "", false, fmt.Errorf("add worktree %s on %s: %w", dir, branch, err)
	}
	return dir, branch, true, nil
}

// isLinkedWorktreeOf reports whether dir is a linked worktree (not the main checkout) of the
// repository root belongs to, and not root itself under another path spelling.
func isLinkedWorktreeOf(ctx context.Context, dir, root string) bool {
	if !isDir(dir) || sameFile(dir, root) {
		return false
	}
	gitDir, commonDir, err := gitDirs(ctx, dir)
	if err != nil || sameFile(gitDir, commonDir) {
		return false
	}
	_, rootCommonDir, err := gitDirs(ctx, root)
	return err == nil && sameFile(commonDir, rootCommonDir)
}

// gitDirs returns the absolute git directory of dir and the common directory it shares with
// the repository's other worktrees.
func gitDirs(ctx context.Context, dir string) (gitDir, commonDir string, err error) {
	out, _, err := runGit(ctx, dir, nil, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return "", "", fmt.Errorf("find git directories of %s: %w", dir, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		return "", "", fmt.Errorf("find git directories of %s: unexpected output %q", dir, out)
	}
	return lines[0], lines[1], nil
}

func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// ignoreStratusDir makes git ignore everything under <root>/.stratus, so the worktrees in it
// stay out of `git status` and `git add -A` of the main checkout. An existing
// .stratus/.gitignore is never changed.
func ignoreStratusDir(root string) error {
	path := filepath.Join(root, ".stratus", ".gitignore")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if _, err := f.WriteString("*\n"); err != nil {
		f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

// CopyIncludes copies the files that .worktreeinclude (gitignore syntax) names from root to
// dir, but only those git ignores, so a tracked file is never copied twice. A file that is
// already in dir stays as it is. Files under .stratus/ and .claude/worktrees/ (other
// worktrees) and nested repositories are skipped. It returns the relative paths it copied;
// a root without .worktreeinclude returns nil, nil.
func CopyIncludes(root, dir string) ([]string, error) {
	include := filepath.Join(root, ".worktreeinclude")
	if _, err := os.Stat(include); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("read %s: %w", include, err)
	}

	ctx := context.Background()
	out, _, err := runGit(ctx, root, nil, "ls-files", "-z", "--others", "--ignored", "--exclude-from="+include)
	if err != nil {
		return nil, fmt.Errorf("list files matching .worktreeinclude: %w", err)
	}
	var candidates []string
	for _, p := range splitNUL(out) {
		if strings.HasSuffix(p, "/") || isOtherWorktree(p) { // a nested repository, or another worktree
			continue
		}
		candidates = append(candidates, p)
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	// check-ignore exits 1 when it confirms none of the paths.
	stdin := []byte(strings.Join(candidates, "\x00") + "\x00")
	out, code, err := runGit(ctx, root, stdin, "check-ignore", "--stdin", "-z")
	if err != nil {
		return nil, fmt.Errorf("confirm ignored files: %w", err)
	}
	if code == 1 {
		return nil, nil
	}
	return copyNew(root, dir, splitNUL(out))
}

// CopyClaudeAssets copies the files under root/.claude that git does not track (what
// `stratus init` writes: agents, skills, plugin hooks) to dir, because a fresh worktree
// has only the tracked files. A file already in dir stays as it is, and .claude/worktrees/
// is skipped. A symlink is recreated as a symlink with the same target, never followed. It
// returns the relative paths it copied; a root without .claude returns nil, nil.
func CopyClaudeAssets(root, dir string) ([]string, error) {
	base := filepath.Join(root, ".claude")
	if !isDir(base) {
		return nil, nil
	}
	out, _, err := runGit(context.Background(), root, nil, "ls-files", "-z", "--", ".claude")
	if err != nil {
		return nil, fmt.Errorf("list tracked .claude files: %w", err)
	}
	tracked := map[string]bool{}
	for _, p := range splitNUL(out) {
		tracked[p] = true
	}

	var rels []string
	err = filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("relative path of %s: %w", path, err)
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".claude/worktrees" {
				return filepath.SkipDir
			}
			return nil
		}
		if (d.Type().IsRegular() || d.Type()&fs.ModeSymlink != 0) && !tracked[rel] {
			rels = append(rels, rel)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", base, err)
	}
	return copyNew(root, dir, rels)
}

// Step is one setup command and the directory it runs in.
type Step struct {
	Dir     string
	Command string
}

// Result is the outcome of one Step. ExitCode is -1 when the command did not start or was
// stopped; Err is nil on success.
type Result struct {
	Step     Step
	ExitCode int
	Err      error
}

// detectors maps a lock file to the command that installs from it, in the order they run.
var detectors = []struct{ file, command string }{
	{"go.mod", "go mod download"},
	{"package-lock.json", "npm ci"},
	{"pnpm-lock.yaml", "pnpm install --frozen-lockfile"},
	{"yarn.lock", "yarn install --frozen-lockfile"},
	{"uv.lock", "uv sync"},
	{"poetry.lock", "poetry install"},
}

// SetupCommands returns the steps that prepare dir. Configured commands win and run in dir.
// Without them the steps follow the lock files in dir and then in each first-level
// directory, in name order.
func SetupCommands(dir string, configured []string) []Step {
	if len(configured) > 0 {
		steps := make([]Step, len(configured))
		for i, c := range configured {
			steps[i] = Step{Dir: dir, Command: c}
		}
		return steps
	}

	dirs := []string{dir}
	if entries, err := os.ReadDir(dir); err == nil { // ReadDir sorts by name
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, filepath.Join(dir, e.Name()))
			}
		}
	}
	var steps []Step
	for _, d := range dirs {
		for _, det := range detectors {
			if info, err := os.Stat(filepath.Join(d, det.file)); err == nil && info.Mode().IsRegular() {
				steps = append(steps, Step{Dir: d, Command: det.command})
			}
		}
	}
	return steps
}

// setupMarker is the file in a worktree's own git directory that records a finished setup.
const setupMarker = "stratus-setup-done"

func setupMarkerPath(ctx context.Context, dir string) (string, error) {
	out, _, err := runGit(ctx, dir, nil, "rev-parse", "--git-dir")
	if err != nil {
		return "", fmt.Errorf("find git directory of %s: %w", dir, err)
	}
	gitDir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	return filepath.Join(gitDir, setupMarker), nil
}

// SetupDone reports whether setup finished in dir earlier (see MarkSetupDone).
func SetupDone(ctx context.Context, dir string) (bool, error) {
	path, err := setupMarkerPath(ctx, dir)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	return true, nil
}

// MarkSetupDone records that setup finished in dir, so the next launch skips it. The marker
// lives in the worktree's own git directory, outside the working tree.
func MarkSetupDone(ctx context.Context, dir string) error {
	path, err := setupMarkerPath(ctx, dir)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// Succeeded reports whether every one of steps ran and exited 0.
func Succeeded(steps []Step, results []Result) bool {
	if len(results) != len(steps) {
		return false
	}
	for _, r := range results {
		if r.Err != nil || r.ExitCode != 0 {
			return false
		}
	}
	return true
}

// Run runs each step with `sh -c`, streams its output to out and goes on after a failure.
// It stops early only when ctx ends. It returns one Result per step it ran.
func Run(ctx context.Context, steps []Step, out io.Writer) []Result {
	var results []Result
	for _, step := range steps {
		if ctx.Err() != nil {
			break
		}
		fmt.Fprintf(out, "Príprava: %s\n", step.Command)
		cmd := exec.CommandContext(ctx, "sh", "-c", step.Command)
		cmd.Dir = step.Dir
		cmd.Stdout = out
		cmd.Stderr = out
		res := Result{Step: step}
		if err := cmd.Run(); err != nil {
			res.Err = fmt.Errorf("run %q in %s: %w", step.Command, step.Dir, err)
			res.ExitCode = -1
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() >= 0 {
				res.ExitCode = exitErr.ExitCode()
			}
			fmt.Fprintf(out, "Príprava: „%s“ zlyhala (%d), pokračujem.\n", step.Command, res.ExitCode)
		}
		results = append(results, res)
	}
	return results
}

// copyNew copies the relative paths from root to dir, keeping the mode, and returns those it
// copied. A symlink is recreated with the same target text. A path that exists in dir, and
// anything that is neither a regular file nor a symlink, is left out.
func copyNew(root, dir string, rels []string) ([]string, error) {
	sort.Strings(rels)
	var copied []string
	for _, rel := range rels {
		src, dst := filepath.Join(root, rel), filepath.Join(dir, rel)
		info, err := os.Lstat(src)
		if err != nil {
			return copied, fmt.Errorf("stat %s: %w", src, err)
		}
		isLink := info.Mode()&fs.ModeSymlink != 0
		if !isLink && !info.Mode().IsRegular() {
			continue
		}
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if isLink {
			if err := copyLink(src, dst); err != nil {
				return copied, fmt.Errorf("copy %s: %w", rel, err)
			}
			copied = append(copied, rel)
			continue
		}
		if err := copyFile(src, dst, info.Mode().Perm()); err != nil {
			return copied, fmt.Errorf("copy %s: %w", rel, err)
		}
		copied = append(copied, rel)
	}
	return copied, nil
}

func copyLink(src, dst string) error {
	target, err := os.Readlink(src)
	if err != nil {
		return fmt.Errorf("read link %s: %w", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("create directory of %s: %w", dst, err)
	}
	if err := os.Symlink(target, dst); err != nil {
		return fmt.Errorf("link %s: %w", dst, err)
	}
	return nil
}

func copyFile(src, dst string, perm fs.FileMode) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("create directory of %s: %w", dst, err)
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("close %s: %w", dst, cerr)
		}
	}()
	if _, err := io.Copy(f, in); err != nil {
		return fmt.Errorf("write %s: %w", dst, err)
	}
	if err := f.Chmod(perm); err != nil { // the umask may have narrowed the mode
		return fmt.Errorf("set mode of %s: %w", dst, err)
	}
	return nil
}

func isOtherWorktree(rel string) bool {
	return strings.HasPrefix(rel, ".stratus/") || strings.HasPrefix(rel, ".claude/worktrees/")
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func splitNUL(b []byte) []string {
	var out []string
	for _, p := range bytes.Split(b, []byte{0}) {
		if len(p) > 0 {
			out = append(out, string(p))
		}
	}
	return out
}

func currentBranch(ctx context.Context, dir string) (string, error) {
	out, _, err := runGit(ctx, dir, nil, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// runGit runs git -C dir with args and returns its stdout. An exit status of 1 is not an
// error: it comes back as code 1 for the caller to read (show-ref and check-ignore use it
// for "no"). Any other failure is an error that carries git's stderr.
func runGit(ctx context.Context, dir string, stdin []byte, args ...string) (out []byte, code int, err error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && stderr.Len() == 0 {
			return stdout.Bytes(), 1, nil
		}
		return nil, -1, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), 0, nil
}
