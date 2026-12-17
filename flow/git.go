package flow

import (
	"os"
	"path/filepath"
	"strings"
)

// GitBranch returns the branch checked out in root, or "" when HEAD is
// detached or cannot be read. It only reads files. root/.git is a directory,
// or a file "gitdir: <dir>" (a linked worktree) whose relative dir is taken
// from root; HEAD of that git dir holds "ref: refs/heads/<name>".
func GitBranch(root string) string {
	gitDir := filepath.Join(root, ".git")
	fi, err := os.Stat(gitDir)
	if err != nil {
		return ""
	}
	if !fi.IsDir() {
		b, err := os.ReadFile(gitDir)
		if err != nil {
			return ""
		}
		dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		if !ok {
			return ""
		}
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return ""
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		gitDir = dir
	}
	head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: refs/heads/")
	if !ok {
		return ""
	}
	return name
}
