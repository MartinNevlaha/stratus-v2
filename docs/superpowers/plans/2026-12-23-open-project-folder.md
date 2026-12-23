# Open Project Folder Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A folder button in each row of the window's project list opens that project's folder in the default file manager.

**Architecture:** The page posts the root to a new guarded route of the shell server, which accepts registered roots only and calls an injected `OpenFolder`. A small `folder` package runs `xdg-open` off the main thread and never kills it. The project's own server is not involved.

**Tech Stack:** Go (module `cmd/stratus-app`), Svelte 5, vitest.

**Spec:** docs/superpowers/specs/2026-12-23-open-project-folder-design.md

## Global Constraints

- Only registered projects can be opened, never an arbitrary path.
- No new dependency. Do not use Wails' `app.Env.OpenFileManager`: it blocks the main thread and kills the file manager after 10 s.
- The click neither selects the project nor starts its server.
- Texts the user sees in Slovak; code and commits in English; neutral names in tests.

## Review Focus

- The file manager stays in the foreground: the request still answers and the process lives on (Task 1, `TestOpen_LongRunningIsSuccess`).
- The folder was deleted or moved: a message with the path, nothing launched (Task 1, `TestOpen_MissingFolder`).
- `xdg-open` is missing or fails: the reason reaches the user (Tasks 1 and 2).
- The path has spaces or diacritics: passed as one unchanged argument (Task 1, `TestOpen_PassesPathAsOneArgument`).
- The project is stopped: the button still works and nothing starts (Task 2).

---

### Task 1: Open a registered project's folder from the shell server

**Náročnosť:** bežná — nový malý balík, jedna cesta API a zapojenie v main

**Files:**
- Create: `cmd/stratus-app/internal/folder/folder.go`
- Modify: `cmd/stratus-app/internal/shell/shell.go`, `cmd/stratus-app/main.go`
- Test: `cmd/stratus-app/internal/folder/folder_test.go`, `cmd/stratus-app/internal/shell/shell_test.go`

**Interfaces:**
- Produces: `folder.Open(path string) error`; `shell.Options.OpenFolder func(root string) error`; `POST /api/projects/folder` with `{"root"}` → 204, 400 without root, 404 unregistered, 500 `{"error"}` on failure.

- [ ] **Step 1: Write the failing folder tests.** They call the internal `open(bin, path string, grace time.Duration) error` with a shell script written to `t.TempDir()` as `bin`:
  - `TestOpen_MissingFolder`: error text is `Priečinok <path> neexistuje.` and the script did not run.
  - `TestOpen_FileIsNotAFolder`: error text is `<path> nie je priečinok.`
  - `TestOpen_PassesPathAsOneArgument`: folder `môj projekt`; the script records `$#` and `$1`; they equal `1` and the path.
  - `TestOpen_FailureIsReported`: script does `echo "no handler" >&2; exit 3`; the error contains `no handler`.
  - `TestOpen_MissingProgram`: a `bin` that does not exist gives an error.
  - `TestOpen_LongRunningIsSuccess`: script sleeps 1 s, then writes a file; with grace 50 ms `open` returns nil in under 1 s and the file appears later.
- [ ] **Step 2: Write the failing shell tests**, in the style of the `TestRestart_*` ones:
  - `TestOpenFolder_OpensRegisteredRoot`: 204, `OpenFolder` got `e.root`, and the fake server manager saw no `Ensure`.
  - `TestOpenFolder_UnknownRoot404`: `/not/registered` → 404, `OpenFolder` not called.
  - `TestOpenFolder_ErrorIs500`: the body contains the error's text.
- [ ] **Step 3: Run** `cd cmd/stratus-app && go test ./internal/folder ./internal/shell`. Expected: FAIL, `open` and `OpenFolder` undefined.
- [ ] **Step 4: Implement `folder`.** `Open` calls `open("xdg-open", path, 3*time.Second)`. `open` stats the path, starts the command without a context, and waits for it in a goroutine (so it is always reaped). Exit within `grace` decides the result; after `grace` return nil and leave it running. Send stderr to an `*os.File` (temporary, removed after the wait), not a buffer, so a child that inherits it cannot hold up `Wait`.
- [ ] **Step 5: Implement the route.** `handleOpenFolder` uses `registeredRoot`; in `main.go` set `OpenFolder: folder.Open`.
- [ ] **Step 6: Run** `make test-app` and `cd cmd/stratus-app && go vet ./...`. Expected: PASS.
- [ ] **Step 7: Commit** `feat(app): open a project's folder from the shell server`.

### Task 2: Folder button in the project row

**Náročnosť:** jednoduchá — jedno tlačidlo a jedno volanie podľa existujúceho vzoru

**Files:**
- Modify: `frontend/src/app/appApi.ts`, `frontend/src/app/ProjectRow.svelte`, `frontend/src/app/App.svelte`
- Test: `frontend/src/app/appApi.test.ts`, `ProjectRow.test.ts`, `App.test.ts` (same folder)

**Interfaces:**
- Consumes: `POST /api/projects/folder` from Task 1.
- Produces: `openFolder(root: string): Promise<void>`; `ProjectRow` prop `onOpenFolder: () => void`.

- [ ] **Step 1: Write the failing tests:**
  - appApi: `openFolder('/p/x')` sends POST to `/api/projects/folder` with body `{"root":"/p/x"}`.
  - ProjectRow: `button[aria-label="Otvoriť priečinok"]` has the title `Otvoriť priečinok /p/alfa`; a click calls `onOpenFolder` once and neither `onSelect` nor `onRemove`.
  - App (add `openFolder: vi.fn()` to the api mock): with a stopped project, a click calls `openFolder('/p/alfa')` and not `openProject`; when it rejects with `gone`, `window.alert` gets `Priečinok projektu alfa sa nepodarilo otvoriť: gone`.
- [ ] **Step 2: Run** `cd frontend && npx vitest run src/app`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** The button sits before `×`, holds an inline SVG folder icon (`aria-hidden`, `currentColor`), and shares `×`'s show-on-hover and focus rules; its hover colour is `#c9d1d9`, not red. `App` handles the error like `remove` does.
- [ ] **Step 4: Run** `npx vitest run && npm run check`. Expected: PASS, no new type errors.
- [ ] **Step 5: Commit** `feat(app): folder button in the project list`.
- [ ] **Step 6: Live check.** `npm run build:app`, build the window to the scratchpad and try the button on a running and a stopped project. The installed app is replaced (`make install-app`) only with the user's approval.
