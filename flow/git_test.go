package flow

import (
	"path/filepath"
	"testing"
)

func TestGitBranch_Directory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".git/HEAD"), "ref: refs/heads/feat/x\n")
	if got := GitBranch(root); got != "feat/x" {
		t.Fatalf("GitBranch = %q, want feat/x", got)
	}
}

func TestGitBranch_WorktreeFile(t *testing.T) {
	root := t.TempDir()
	wt := filepath.Join(root, "wt")
	writeFile(t, filepath.Join(wt, ".git"), "gitdir: ../main/.git/worktrees/wt\n")
	writeFile(t, filepath.Join(root, "main/.git/worktrees/wt/HEAD"), "ref: refs/heads/stage\n")
	if got := GitBranch(wt); got != "stage" {
		t.Fatalf("GitBranch = %q, want stage", got)
	}

	abs := filepath.Join(root, "abs")
	writeFile(t, filepath.Join(abs, ".git"), "gitdir: "+filepath.Join(root, "main/.git/worktrees/wt")+"\n")
	if got := GitBranch(abs); got != "stage" {
		t.Fatalf("absolute gitdir: GitBranch = %q, want stage", got)
	}
}

func TestGitBranch_Detached(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".git/HEAD"), "3444a99d5a3f0b6c0c1e8a8e4e2f7c9d1b2a3c4d\n")
	if got := GitBranch(root); got != "" {
		t.Fatalf("GitBranch = %q, want empty for a detached HEAD", got)
	}
}

func TestGitBranch_Unreadable(t *testing.T) {
	root := t.TempDir()
	if got := GitBranch(root); got != "" {
		t.Fatalf("no .git: GitBranch = %q, want empty", got)
	}
	writeFile(t, filepath.Join(root, ".git"), "not a gitdir line\n")
	if got := GitBranch(root); got != "" {
		t.Fatalf("bad .git file: GitBranch = %q, want empty", got)
	}
}
