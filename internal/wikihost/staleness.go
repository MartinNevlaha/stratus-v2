package wikihost

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"time"
)

// runGitCmd executes a git command in the given directory and returns its stdout.
func runGitCmd(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

// checkStartupStaleness compares the stored HEAD SHA against the current one
// and boosts the staleness score of any wiki pages whose source files changed.
func (h *Host) checkStartupStaleness(parent context.Context) {
	if h.database == nil {
		return
	}

	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()

	// Get current HEAD.
	currentSHA, err := runGitCmd(ctx, h.projectRoot, "rev-parse", "HEAD")
	if err != nil {
		slog.Warn("startup staleness: git rev-parse failed, skipping", "err", err)
		return
	}
	currentSHA = strings.TrimSpace(currentSHA)

	// Get stored HEAD.
	storedSHA, err := h.database.GetWikiState("wiki_last_head_sha")
	if err != nil {
		slog.Warn("startup staleness: get baseline failed", "err", err)
	}

	// Always update stored HEAD before returning.
	defer func() {
		if setErr := h.database.SetWikiState("wiki_last_head_sha", currentSHA); setErr != nil {
			slog.Warn("startup staleness: set baseline failed", "err", setErr)
		}
	}()

	// First run or same SHA — nothing to diff.
	if storedSHA == "" || storedSHA == currentSHA {
		return
	}

	// Get changed files.
	diffCtx, diffCancel := context.WithTimeout(parent, 5*time.Second)
	defer diffCancel()

	diffOutput, err := runGitCmd(diffCtx, h.projectRoot, "diff", "--name-only", storedSHA, currentSHA)
	if err != nil {
		slog.Warn("startup staleness: git diff failed", "storedSHA", storedSHA, "err", err)
		return
	}

	changedFiles := strings.Split(strings.TrimSpace(diffOutput), "\n")
	if len(changedFiles) == 0 || (len(changedFiles) == 1 && changedFiles[0] == "") {
		return
	}

	// Cap at 500 files to avoid query bloat.
	if len(changedFiles) > 500 {
		changedFiles = changedFiles[:500]
	}

	// Find wiki pages that reference any of the changed files.
	pageIDs, err := h.database.FindPagesBySourceFiles(changedFiles)
	if err != nil {
		slog.Warn("startup staleness: find pages failed", "err", err)
		return
	}

	if len(pageIDs) == 0 {
		return
	}

	// Boost staleness for each affected page.
	for _, id := range pageIDs {
		page, getErr := h.database.GetWikiPage(id)
		if getErr != nil || page == nil {
			continue
		}
		newScore := page.StalenessScore + 0.3
		if newScore > 1.0 {
			newScore = 1.0
		}
		if updateErr := h.database.UpdateWikiPageStaleness(id, newScore); updateErr != nil {
			slog.Warn("startup staleness: update failed", "page_id", id, "err", updateErr)
		}
	}

	slog.Info("startup staleness: updated wiki pages",
		"changed_files", len(changedFiles),
		"affected_pages", len(pageIDs),
	)
}
