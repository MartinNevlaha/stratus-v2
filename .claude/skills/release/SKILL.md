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

1. The work is merged into `main`: `git branch --show-current` is `main` (or the release is made from `origin/main`, see step 3), and `git fetch origin` shows nothing on `origin/main` that is missing locally.
2. `git status` is clean, or contains only foreign uncommitted work you must not touch (see step 3).
3. Changes under `frontend/src` are committed. `make release` stages only `cmd/stratus/static/` and `cmd/stratus/version.go`, so a source change left uncommitted would ship as a built bundle without its source.
4. `go test ./...`
5. `cd frontend && npx vitest run && npm run check`
6. `make test-app` — only when `cmd/stratus-app` changed since the last tag: `git diff --stat "$(git describe --tags --abbrev=0)" -- cmd/stratus-app`.
7. `make check-transcript` — reads the newest local Claude Code transcript and checks that Stratus still gets tokens and a model from it.

## 3. Foreign uncommitted work in the main checkout

If the main checkout has uncommitted work that is not part of this release, do not touch it (no stash, no reset, no checkout over it). Release from a temporary worktree of `origin/main` instead:

```bash
git fetch origin
git worktree add -b release-vX.Y.Z <temp dir> origin/main
ln -s "$(pwd)/frontend/node_modules" <temp dir>/frontend/node_modules
cd <temp dir>
GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=push.default GIT_CONFIG_VALUE_0=upstream make release VERSION=X.Y.Z
```

The `push.default=upstream` override is needed because the new branch is not named like its upstream, so `git push` in `make release` would otherwise refuse. Run the step 2 checks in this worktree too. Afterwards clean up, in this order:

```bash
unlink <temp dir>/frontend/node_modules   # the symlink only, never `rm -r` it
cd <main checkout>
git worktree remove <temp dir>
git branch -d release-vX.Y.Z
```

Run the `make release` line only after the user approved the release (step 4). If the main checkout is clean and on `main`, skip this step and release from it.

## 4. Release

Ask the user: „Vydať v x.y.z? Pushne commit a tag a vytvorí GitHub Release.“ Wait for a yes.

Release only with:

```bash
make release VERSION=x.y.z
```

It bumps `cmd/stratus/version.go`, builds the frontend, commits `cmd/stratus/static/` and `version.go`, tags `vx.y.z`, pushes the commit and the tag and creates the GitHub Release (`gh release create --generate-notes`). Never tag by hand and never run its steps one by one.

## 5. Verify the release

- `gh release view vx.y.z` shows the release.
- The release commit contains `cmd/stratus/static/`: `git show --stat --oneline vx.y.z -- cmd/stratus/static | head`. An empty result is a failed release — stop and tell the user.

## 6. Deploy — only after the user's explicit approval

Ask: „Nasadiť v x.y.z na bežiace servery?“ Without a clear yes, skip this step and say in the final message that the deploy is left to the user.

1. Build the binary from the tag, not from the working tree (the working tree may hold foreign work):
   ```bash
   git archive vx.y.z --prefix=stratus-src/ | tar -x -C <temp dir>
   cd <temp dir>/stratus-src && go build -o <temp dir>/stratus ./cmd/stratus
   ```
2. Find the installed binary (`command -v stratus`), copy it to `<installed binary>.bak-v<old version>`, then put the new one in place with `mv` (never `cp` over a running binary).
3. Find the running servers with `pgrep -f "stratus serve"`; get each server's port from `ss -ltnp` (by its pid) and confirm with `GET /api/health` (it reports `version`, `project_root` and `pid`). List them for the user; do not rely on a list from memory.
4. Restart each server with `POST http://127.0.0.1:<port>/api/system/restart` (the server runs `stratus refresh` and re-execs the new binary, keeping its pid; terminals and sessions survive). Do it only while none of that server's Claude Code sessions is working — no session in `~/.claude/sessions/<pid>.json` has status `busy`. If one works, leave that server for later and tell the user.
5. After each restart, poll `GET /api/health` until `version` is `x.y.z`. If it does not arrive, stop and report; do not restart again or kill the process.
6. Never start a server yourself from this session's environment: terminals inherit the server's environment, and one started from a Claude Code session would hand every terminal that session's `CLAUDE_*` variables (claude would then take itself for a nested session). If a server has to be started, ask the user to start it from their own terminal or the window.
7. The desktop window keeps showing the old page after a restart: the user has to close and reopen it.

## 7. Final message

Tell the user in Slovak: the version, the release commit (short SHA), the link to the GitHub Release, which servers were restarted (and which were left alone, with the reason), and what remains for them (closing and reopening the window, servers skipped because a session was working, a deploy they did not approve, and — if a temporary worktree was used — that it was removed).
