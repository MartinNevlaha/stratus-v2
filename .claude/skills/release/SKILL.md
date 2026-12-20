---
name: release
description: "Release a new Stratus version: checks, `make release`, GitHub Release verification, and (only with the user's approval) deploy to running servers. Repository-only, started by the user."
argument-hint: x.y.z
disable-model-invocation: true
---

# /release — release a Stratus version

Release version: `$ARGUMENTS`

The release pushes, tags and publishes, and the deploy replaces an installed binary and restarts servers. Every one of those steps needs the user's explicit approval first (ask in Slovak, wait for the answer). When any check or command fails, stop, say which one and why, and ask the user. Never work around a failing check, never skip it, never fix a release by hand-tagging.

## 1. Version

The version must be given as `x.y.z` (digits only, e.g. `1.2.3`; no `v` prefix). If the argument is missing or has another shape, ask the user for it and do not continue until you have it. In the commands below `x.y.z` stands for that version.

## 2. Checks

Run them in this order. If one fails, stop and tell the user which one and why.

1. The work is on `origin/main`. Run `git fetch origin` first.
   - Releasing from the main checkout (the checkout is clean): `git branch --show-current` must be `main` (otherwise `make release` would commit the bump on, tag and push whatever branch is checked out), `git rev-list --count origin/main..main` must be `0` (no local `main` commits that are not pushed) and `git rev-list --count main..origin/main` must be `0` (nothing missing locally).
   - Releasing from a temporary worktree (step 3; the checked-out branch does not matter there): `git rev-list --count origin/main..main` must be `0` as well, and when the work lives on another branch, `git merge-base --is-ancestor <work branch> origin/main` must succeed — that is how to confirm the branch is already contained in `origin/main`.
   - If a check fails, stop and ask. In the usual case (work merged into local `main` but not pushed) ask the user to approve `git push origin main`, push only after the yes, then run check 1 again. A release made from `origin/main` would silently leave unpushed work out.
2. `git status` is clean. If it is not, show the user the `git status` output and ask which of the uncommitted changes are foreign work that must stay untouched (step 3). Do not decide that yourself.
3. Changes under `frontend/src` are committed. `make release` stages only `cmd/stratus/static/` and `cmd/stratus/version.go`, so a source change left uncommitted would ship as a built bundle without its source (or, on the worktree path, be left out). If `git status` shows uncommitted `frontend/src` files, say so to the user and stop.
4. `go test ./...`
5. `cd frontend && npx vitest run && npm run check`
6. `make test-app` — only when `cmd/stratus-app` changed since the last tag: `git diff --stat "$(git describe --tags --abbrev=0)" -- cmd/stratus-app`.
7. `make check-transcript` — reads the newest local Claude Code transcript and checks that Stratus still gets tokens and a model from it.

## 3. Foreign uncommitted work in the main checkout

If the user confirmed in step 2 that the main checkout has uncommitted work that is not part of this release, do not touch it (no stash, no reset, no checkout over it). Release from a temporary worktree of `origin/main` instead (the step 2 check 1 must have passed):

```bash
git fetch origin
git worktree add -b release-vX.Y.Z <temp dir> origin/main
```

Dependencies: if `git diff --quiet origin/main -- frontend/package-lock.json` (run in the main checkout; it compares the working tree) exits 0, symlink the main checkout's modules; if it differs, run `npm ci` in `<temp dir>/frontend` instead.

```bash
ln -s "$(pwd)/frontend/node_modules" <temp dir>/frontend/node_modules   # only when the lock file is unchanged
cd <temp dir>
GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=push.default GIT_CONFIG_VALUE_0=upstream make release VERSION=X.Y.Z
```

The `push.default=upstream` override is needed because the new branch is not named like its upstream, so `git push` in `make release` would otherwise refuse. Run the step 2 checks in this worktree too. Afterwards clean up, in this order:

```bash
unlink <temp dir>/frontend/node_modules   # the symlink only, never `rm -r` it (skip when you ran `npm ci`)
cd <main checkout>
git worktree remove <temp dir>           # add --force only after telling the user why (e.g. an `npm ci` node_modules)
git branch -d release-vX.Y.Z
```

Run the `make release` line only after the user approved the release (step 4). If the main checkout is clean and on `main`, skip this step and release from it.

## 4. Release

Ask the user: „Vydať v1.2.3? Pushne commit a tag a vytvorí GitHub Release.“ (with the real version). Wait for a yes.

Release only with:

```bash
make release VERSION=x.y.z
```

It bumps `cmd/stratus/version.go`, builds the frontend, commits `cmd/stratus/static/` and `version.go`, tags `vx.y.z`, pushes the commit and the tag and creates the GitHub Release (`gh release create --generate-notes`). Never tag by hand and never run its steps one by one.

## 5. Verify the release

- `gh release view vx.y.z` shows the release.
- The release commit contains the built frontend: `git show --stat --oneline vx.y.z -- cmd/stratus/static | head`. The frontend build is deterministic, so an empty result is expected when `frontend/` did not change since the previous tag. It is a failed release only when `frontend/` did change: `git diff --quiet "$(git describe --tags --abbrev=0 vx.y.z^)" vx.y.z -- frontend` exits non-zero and the `static` diff is still empty — then stop and tell the user.

## 6. Deploy — only after the user's explicit approval

1. List the running servers first (read-only). Find them with `pgrep -f "stratus serve"`; get each server's port from `ss -ltnp` (by its pid) and read `GET /api/health` (`version`, `project_root`, `pid`). For each add whether one of its Claude Code sessions is busy: a session belongs to a server when the `cwd` in `~/.claude/sessions/<pid>.json` is the server's `project_root` or lies under it (including its `.stratus/worktrees/`); it is busy when its `status` is `busy`. Leave out the session that runs this release — otherwise its own project could never pass. Do not rely on a list from memory.
2. Ask: „Nasadiť v1.2.3 na tieto servery: <pid, project_root, verzia, zaneprázdnené relácie>?“ — name the servers. Without a clear yes, skip the rest of this step and say in the final message that the deploy is left to the user. A restart runs `stratus refresh` in the server's `project_root`, which writes Stratus-managed files there. For a server whose `project_root` has uncommitted work (`git -C <project_root> status --short`), skip it unless the user approved that server by name.
3. Build the binary from the tag, not from the working tree (the working tree may hold foreign work):
   ```bash
   git archive vx.y.z --prefix=stratus-src/ | tar -x -C <temp dir>
   cd <temp dir>/stratus-src && go build -o <temp dir>/stratus ./cmd/stratus
   ```
4. Find the binary to replace: the one the servers run. Compare `readlink -f "$(command -v stratus)"` with `readlink /proc/<pid>/exe` of each server. If they all point to the same file, that is the one. If they differ, stop and ask the user which to replace (a restart re-execs the server's own binary, so replacing another file would change nothing). Copy it to `<binary>.bak-v<old version>`, then put the new one in place with `mv` (never `cp` over a running binary).
5. Restart each approved server with `POST http://127.0.0.1:<port>/api/system/restart` (the server runs `stratus refresh` and re-execs the new binary, keeping its pid; terminals and sessions survive). Do it only while none of that server's sessions is busy (as mapped in item 1). If one works, leave that server for later and tell the user.
6. After each restart, poll `GET /api/health` until `version` is `x.y.z`. If it does not arrive, stop and report; do not restart again or kill the process.
7. Never start a server yourself from this session's environment: terminals inherit the server's environment, and one started from a Claude Code session would hand every terminal that session's `CLAUDE_*` variables (claude would then take itself for a nested session). If a server has to be started, ask the user to start it from their own terminal or the window.
8. The desktop window keeps showing the old page after a restart: the user has to close and reopen it.

## 7. Final message

Tell the user in Slovak: the version, the release commit (short SHA), the link to the GitHub Release, which servers were restarted (and which were left alone, with the reason), and what remains for them: closing and reopening the window, servers skipped because a session was busy or because their project had uncommitted work, a deploy they did not approve, and — if a temporary worktree was used — that it was removed. When `cmd/stratus-app` changed since the previous tag (the new tag exists now, so look it up as `git describe --tags --abbrev=0 vx.y.z^` and diff it against `vx.y.z`), list „binárka okna nebola nasadená“ as left for the user (this skill does not rebuild the window).
